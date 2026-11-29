package qqofficial

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func decodeEvent(cfg adapter.Config, botID string, frame payload) (adapter.Event, bool) {
	switch frame.T {
	case "GROUP_AT_MESSAGE_CREATE", "GROUP_MESSAGE_CREATE", "C2C_MESSAGE_CREATE", "AT_MESSAGE_CREATE", "MESSAGE_CREATE", "DIRECT_MESSAGE_CREATE":
	default:
		// GROUP_ADD_ROBOT / GROUP_DEL_ROBOT describe the bot, not members.
		// FRIEND_DEL does not prove that a member left a routed group.
		return adapter.Event{}, false
	}
	var wire struct {
		ID          string          `json:"id"`
		GroupOpenID string          `json:"group_openid"`
		ChannelID   string          `json:"channel_id"`
		GuildID     string          `json:"guild_id"`
		Content     string          `json:"content"`
		Timestamp   string          `json:"timestamp"`
		MsgSeq      json.RawMessage `json:"msg_seq"`
		Author      struct {
			ID             string `json:"id"`
			Username       string `json:"username"`
			Bot            bool   `json:"bot"`
			MemberRole     string `json:"member_role"`
			MemberNickname string `json:"member_nickname"`
		} `json:"author"`
		Member struct {
			Nick  string   `json:"nick"`
			Roles []string `json:"roles"`
		} `json:"member"`
		MessageScene struct {
			Ext []string `json:"ext"`
		} `json:"message_scene"`
		Attachments []struct {
			URL         string `json:"url"`
			ContentType string `json:"content_type"`
		} `json:"attachments"`
	}
	// A missing author.id is rejected. member_openid / user_openid are not
	// fallback identities and are deliberately absent from the decoding type.
	if json.Unmarshal(frame.D, &wire) != nil || !adapter.ValidID(wire.ID) || !adapter.ValidID(wire.Author.ID) || wire.Author.Bot || wire.Author.ID == botID {
		return adapter.Event{}, false
	}
	when, err := time.Parse(time.RFC3339Nano, wire.Timestamp)
	if err != nil {
		return adapter.Event{}, false
	}
	platform := "qq.official"
	kind, conversationID := "", ""
	switch frame.T {
	case "GROUP_AT_MESSAGE_CREATE", "GROUP_MESSAGE_CREATE":
		kind, conversationID = "group", wire.GroupOpenID
	case "C2C_MESSAGE_CREATE":
		kind, conversationID = "private", wire.Author.ID
	case "AT_MESSAGE_CREATE", "MESSAGE_CREATE":
		platform, kind, conversationID = "qq.channel", "channel", wire.ChannelID
	case "DIRECT_MESSAGE_CREATE":
		platform, kind, conversationID = "qq.channel", "private", wire.GuildID
	}
	identity := func(id string) adapter.Identity {
		return adapter.Identity{Platform: platform, Scope: cfg.AccountID, ID: id}
	}
	event := adapter.Event{
		ConnectionID: cfg.ID, ID: wire.ID, MessageID: wire.ID, Type: "message", OccurredAt: when.UTC(),
		Conversation: adapter.Conversation{Identity: identity(conversationID), Kind: kind},
		Sender:       adapter.Actor{Identity: identity(wire.Author.ID), DisplayName: wire.Author.Username, Roles: []string{"member"}},
	}
	if wire.Author.MemberNickname != "" {
		event.Sender.DisplayName = wire.Author.MemberNickname
	} else if wire.Member.Nick != "" {
		event.Sender.DisplayName = wire.Member.Nick
	}
	if event.Sender.DisplayName == "" {
		event.Sender.DisplayName = wire.Author.ID
	}
	role := wire.Author.MemberRole
	if platform == "qq.channel" {
		for _, id := range wire.Member.Roles {
			if id == "4" {
				role = "owner"
				break
			}
			if id == "2" || id == "5" {
				role = "admin"
			}
		}
	}
	switch role {
	case "owner":
		event.Sender.Roles = []string{"owner", "moderator", "member"}
	case "admin":
		event.Sender.Roles = []string{"moderator", "member"}
	}
	// New QQ message scenes can carry multiple distinct message indexes under
	// one native msg_id. Preserve the native ID for replies but deduplicate the
	// actual delivery by its message index (or sequence when no index exists).
	discriminator := ""
	for _, item := range wire.MessageScene.Ext {
		if strings.HasPrefix(item, "msg_idx=") {
			discriminator = item
			break
		}
	}
	if discriminator == "" && len(wire.MsgSeq) != 0 && string(wire.MsgSeq) != "null" {
		discriminator = "seq=" + string(wire.MsgSeq)
	}
	if discriminator != "" {
		sum := sha256.Sum256([]byte(wire.ID + "\x00" + discriminator))
		event.ID = "message:" + hex.EncodeToString(sum[:])
	}
	content := strings.TrimSpace(wire.Content)
	for _, self := range []string{botID, cfg.AccountID} {
		if self == "" {
			continue
		}
		for _, mention := range []string{"<@" + self + ">", "<@!" + self + ">"} {
			content = strings.TrimSpace(strings.TrimPrefix(content, mention))
		}
	}
	if len(content) > 16000 || len(wire.Attachments) > 32 || event.Conversation.Validate() != nil {
		return adapter.Event{}, false
	}
	if content != "" {
		event.Message.Segments = append(event.Message.Segments, adapter.Segment{Type: "text", Text: content})
	}
	for _, attachment := range wire.Attachments {
		if !strings.HasPrefix(attachment.ContentType, "image/") {
			continue
		}
		mediaURL := attachment.URL
		if strings.HasPrefix(mediaURL, "//") {
			mediaURL = "https:" + mediaURL
		}
		u, err := url.Parse(mediaURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			continue
		}
		event.Message.Segments = append(event.Message.Segments, adapter.Segment{Type: "image", URL: mediaURL})
	}
	return event, true
}

func (c *Client) remember(event adapter.Event) {
	ttl := time.Hour
	if event.Conversation.Platform == "qq.channel" {
		ttl = 5 * time.Minute
	}
	expires := event.OccurredAt.Add(ttl)
	if !expires.After(time.Now()) {
		return
	}
	key := event.Conversation.Key() + "\x1f" + event.ReplyID()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.replies[key]; exists {
		return
	}
	for id, entry := range c.replies {
		if !entry.expires.After(time.Now()) {
			delete(c.replies, id)
		}
	}
	if len(c.replies) >= maxReplyContexts {
		oldest := ""
		var at time.Time
		for id, entry := range c.replies {
			if oldest == "" || entry.expires.Before(at) {
				oldest, at = id, entry.expires
			}
		}
		delete(c.replies, oldest)
	}
	c.replies[key] = &replyContext{conversation: event.Conversation.Key(), sender: event.Sender.Identity, expires: expires}
}
