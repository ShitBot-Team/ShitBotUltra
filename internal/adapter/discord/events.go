package discord

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func decodeEvent(cfg adapter.Config, botID string, frame payload) (adapter.Event, bool) {
	if frame.T != "MESSAGE_CREATE" {
		return adapter.Event{}, false
	}
	var wire struct {
		ID        string `json:"id"`
		ChannelID string `json:"channel_id"`
		GuildID   string `json:"guild_id"`
		Type      int    `json:"type"`
		Content   string `json:"content"`
		Timestamp string `json:"timestamp"`
		Author    struct {
			ID         string `json:"id"`
			Username   string `json:"username"`
			GlobalName string `json:"global_name"`
			Bot        bool   `json:"bot"`
		} `json:"author"`
		Member struct {
			Nick        string `json:"nick"`
			Permissions string `json:"permissions"`
		} `json:"member"`
		Thread *struct {
			ID string `json:"id"`
		} `json:"thread"`
		Attachments []struct {
			URL         string `json:"url"`
			ContentType string `json:"content_type"`
		} `json:"attachments"`
	}
	if json.Unmarshal(frame.D, &wire) != nil || !adapter.ValidID(wire.ID) || !adapter.ValidID(wire.ChannelID) || !adapter.ValidID(wire.Author.ID) {
		return adapter.Event{}, false
	}
	if wire.Author.Bot || (botID != "" && wire.Author.ID == botID) {
		return adapter.Event{}, false
	}
	// Accept default (0) and inline reply (19) user messages cleanly.
	if wire.Type != 0 && wire.Type != 19 {
		return adapter.Event{}, false
	}
	when, err := time.Parse(time.RFC3339Nano, wire.Timestamp)
	if err != nil {
		return adapter.Event{}, false
	}

	kind := "channel"
	if wire.GuildID == "" {
		kind = "private"
	} else if wire.Thread != nil && wire.Thread.ID == wire.ChannelID {
		kind = "thread"
	}

	identity := func(id string) adapter.Identity {
		return adapter.Identity{Platform: "discord", Scope: cfg.AccountID, ID: id}
	}
	displayName := wire.Member.Nick
	if displayName == "" {
		displayName = wire.Author.GlobalName
	}
	if displayName == "" {
		displayName = wire.Author.Username
	}
	if displayName == "" {
		displayName = wire.Author.ID
	}

	roles := []string{"member"}
	if wire.Member.Permissions != "" {
		if perms, err := strconv.ParseUint(wire.Member.Permissions, 10, 64); err == nil {
			// Administrator (1<<3) or Manage Guild (1<<5).
			if perms&((1<<3)|(1<<5)) != 0 {
				roles = []string{"moderator", "member"}
			}
		}
	}

	event := adapter.Event{
		ConnectionID: cfg.ID,
		ID:           wire.ID,
		MessageID:    wire.ID,
		Type:         "message",
		OccurredAt:   when.UTC(),
		Conversation: adapter.Conversation{Identity: identity(wire.ChannelID), Kind: kind},
		Sender:       adapter.Actor{Identity: identity(wire.Author.ID), DisplayName: displayName, Roles: roles},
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
		if !strings.HasPrefix(strings.ToLower(attachment.ContentType), "image/") {
			continue
		}
		u, err := url.Parse(attachment.URL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
			continue
		}
		event.Message.Segments = append(event.Message.Segments, adapter.Segment{Type: "image", URL: attachment.URL})
	}
	if len(event.Message.Segments) == 0 {
		return adapter.Event{}, false
	}
	return event, true
}

func (c *Client) remember(event adapter.Event) {
	expires := event.OccurredAt.Add(time.Hour)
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
	c.replies[key] = &replyContext{conversation: event.Conversation.Key(), expires: expires}
}
