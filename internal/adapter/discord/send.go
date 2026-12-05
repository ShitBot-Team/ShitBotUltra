package discord

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

func (c *Client) Send(ctx context.Context, target adapter.Conversation, message adapter.Message) (receipt adapter.Receipt, resultErr error) {
	defer func() {
		if resultErr != nil {
			c.diagnostic(errorCode(resultErr))
		}
	}()
	if target.Validate() != nil || target.Platform != "discord" || target.Scope != c.cfg.AccountID {
		return receipt, adapter.ErrUnsupported
	}
	if target.Kind != "channel" && target.Kind != "thread" && target.Kind != "private" {
		return receipt, adapter.ErrUnsupported
	}
	if len(message.Segments) == 0 || len(message.Segments) > 64 {
		return receipt, errors.New("DISCORD_MESSAGE_INVALID")
	}
	if !c.ready.Load() {
		return receipt, adapter.ErrOffline
	}
	c.mu.RLock()
	runCtx, retryAfter := c.runContext, c.retryAfter
	c.mu.RUnlock()
	if runCtx == nil || runCtx.Err() != nil {
		return receipt, adapter.ErrOffline
	}
	if retryAfter.After(time.Now()) {
		return receipt, adapter.ErrBusy
	}
	select {
	case c.capacity <- struct{}{}:
		defer func() { <-c.capacity }()
	default:
		return receipt, adapter.ErrBusy
	}
	sendCtx, cancel := context.WithTimeout(ctx, c.cfg.RequestTimeout)
	stop := context.AfterFunc(runCtx, cancel)
	defer func() { stop(); cancel() }()
	if err := sendCtx.Err(); err != nil {
		return receipt, err
	}

	if message.ReplyTo != "" {
		c.mu.Lock()
		entry := c.replies[target.Key()+"\x1f"+message.ReplyTo]
		valid := entry != nil && entry.expires.After(time.Now())
		c.mu.Unlock()
		if !valid {
			return receipt, errors.New("DISCORD_REPLY_EXPIRED_OR_UNRECOGNIZED")
		}
	}

	var text strings.Builder
	var image *adapter.Segment
	for i := range message.Segments {
		segment := &message.Segments[i]
		switch segment.Type {
		case "text":
			text.WriteString(segment.Text)
		case "image":
			if image != nil {
				return receipt, adapter.ErrUnsupported
			}
			image = segment
		case "mention":
			if segment.Target == nil || segment.Target.Validate() != nil || segment.Target.Scope != target.Scope || segment.Target.Platform != target.Platform {
				return receipt, adapter.ErrUnsupported
			}
			text.WriteString("<@" + segment.Target.ID + ">")
		case "reply":
			return receipt, adapter.ErrUnsupported
		default:
			return receipt, adapter.ErrUnsupported
		}
		if utf8.RuneCountInString(text.String()) > 2000 {
			return receipt, errors.New("DISCORD_TEXT_TOO_LONG")
		}
	}

	if strings.TrimSpace(text.String()) == "" && image == nil {
		return receipt, errors.New("DISCORD_MESSAGE_EMPTY")
	}

	if image != nil {
		if len(image.Data) == 0 {
			u, err := url.Parse(image.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
				return receipt, errors.New("DISCORD_MEDIA_URL_INVALID")
			}
		} else {
			if len(image.Data) > 10<<20 {
				return receipt, errors.New("DISCORD_IMAGE_TOO_LARGE")
			}
			mime := http.DetectContentType(image.Data)
			if mime != "image/png" && mime != "image/jpeg" && mime != "image/gif" && mime != "image/webp" {
				return receipt, errors.New("DISCORD_IMAGE_FORMAT_UNSUPPORTED")
			}
		}
	}

	body, err := c.sendChannelMessage(sendCtx, target.ID, message.ReplyTo, text.String(), image)
	if err != nil {
		return receipt, err
	}
	var result struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &result) != nil || !adapter.ValidID(result.ID) {
		return receipt, adapter.ErrUnknownResult
	}
	c.diagnostic("")
	return adapter.Receipt{MessageID: result.ID}, nil
}

func (c *Client) sendChannelMessage(ctx context.Context, channelID, replyID, text string, image *adapter.Segment) ([]byte, error) {
	path := "/channels/" + url.PathEscape(channelID) + "/messages"
	payload := map[string]any{}
	if text != "" {
		payload["content"] = text
	}
	if replyID != "" {
		payload["message_reference"] = map[string]any{
			"message_id":         replyID,
			"fail_if_not_exists": false,
		}
	}
	if image == nil {
		return c.jsonRequest(ctx, http.MethodPost, path, payload, true)
	}
	if len(image.Data) == 0 {
		payload["embeds"] = []map[string]any{
			{"image": map[string]string{"url": image.URL}},
		}
		return c.jsonRequest(ctx, http.MethodPost, path, payload, true)
	}

	filename := "ultra.png"
	switch http.DetectContentType(image.Data) {
	case "image/jpeg":
		filename = "ultra.jpg"
	case "image/gif":
		filename = "ultra.gif"
	case "image/webp":
		filename = "ultra.webp"
	}
	payload["attachments"] = []map[string]any{
		{"id": 0, "filename": filename},
	}
	payloadJSON, err := json.Marshal(payload)
	if err != nil {
		return nil, errors.New("DISCORD_REQUEST_INVALID")
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("payload_json", string(payloadJSON)); err != nil {
		return nil, err
	}
	part, err := writer.CreateFormFile("files[0]", filename)
	if err != nil {
		return nil, err
	}
	if _, err := part.Write(image.Data); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return c.request(ctx, http.MethodPost, path, writer.FormDataContentType(), body.Bytes(), true)
}
