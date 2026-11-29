package qqofficial

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/ShitBot-Team/ShitBotUltra/sdk/adapter"
)

var literalMention = regexp.MustCompile(`<@!?[^<>\s]+>`)

func (c *Client) Send(ctx context.Context, target adapter.Conversation, message adapter.Message) (receipt adapter.Receipt, resultErr error) {
	defer func() {
		if resultErr != nil {
			c.diagnostic(errorCode(resultErr))
		}
	}()
	if target.Validate() != nil || target.Scope != c.cfg.AccountID || (target.Platform != "qq.official" && target.Platform != "qq.channel") {
		return receipt, adapter.ErrUnsupported
	}
	if (target.Platform == "qq.official" && target.Kind != "group" && target.Kind != "private") || (target.Platform == "qq.channel" && target.Kind != "channel" && target.Kind != "private") {
		return receipt, adapter.ErrUnsupported
	}
	if len(message.Segments) == 0 || len(message.Segments) > 64 {
		return receipt, errors.New("QQ_MESSAGE_INVALID")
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

	var sender adapter.Identity
	var sequence uint32
	if message.ReplyTo != "" {
		c.mu.Lock()
		entry := c.replies[target.Key()+"\x1f"+message.ReplyTo]
		if entry == nil || !entry.expires.After(time.Now()) {
			c.mu.Unlock()
			return receipt, errors.New("QQ_REPLY_EXPIRED_OR_UNRECOGNIZED")
		}
		if entry.sequence == ^uint32(0) {
			c.mu.Unlock()
			return receipt, adapter.ErrBusy
		}
		entry.sequence++
		sequence, sender = entry.sequence, entry.sender
		c.mu.Unlock()
	}
	var text strings.Builder
	var image *adapter.Segment
	for i := range message.Segments {
		segment := &message.Segments[i]
		switch segment.Type {
		case "text":
			value := segment.Text
			if target.Platform == "qq.official" {
				// Official group passive replies already mention the sender. Do
				// not display plugin-provided raw mention syntax as extra text.
				value = literalMention.ReplaceAllString(value, "")
			}
			text.WriteString(value)
		case "image":
			if image != nil {
				return receipt, adapter.ErrUnsupported
			}
			image = segment
		case "mention":
			if segment.Target == nil || segment.Target.Validate() != nil || segment.Target.Scope != target.Scope || segment.Target.Platform != target.Platform {
				return receipt, adapter.ErrUnsupported
			}
			if target.Platform == "qq.official" {
				if message.ReplyTo == "" || *segment.Target != sender {
					return receipt, adapter.ErrUnsupported
				}
				continue
			}
			text.WriteString("<@" + segment.Target.ID + ">")
		case "reply":
			// A visible quoted-message reference differs from authorization to
			// passively reply. Do not silently reinterpret a plugin's reference.
			return receipt, adapter.ErrUnsupported
		default:
			return receipt, adapter.ErrUnsupported
		}
		if text.Len() > 16000 {
			return receipt, errors.New("QQ_TEXT_TOO_LONG")
		}
	}
	if strings.TrimSpace(text.String()) == "" && image == nil {
		return receipt, errors.New("QQ_MESSAGE_EMPTY")
	}
	if image != nil {
		if len(image.Data) == 0 {
			u, err := url.Parse(image.URL)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
				return receipt, errors.New("QQ_MEDIA_URL_INVALID")
			}
		} else {
			limit := 16 << 20
			if target.Platform == "qq.official" {
				limit = 5 << 20
			}
			if len(image.Data) > limit {
				return receipt, errors.New("QQ_IMAGE_TOO_LARGE")
			}
			mime := http.DetectContentType(image.Data)
			if mime != "image/png" && mime != "image/jpeg" {
				return receipt, errors.New("QQ_IMAGE_FORMAT_UNSUPPORTED")
			}
		}
	}
	var body []byte
	var err error
	if target.Platform == "qq.official" {
		body, err = c.sendQQ(sendCtx, target, message.ReplyTo, sequence, text.String(), image)
	} else {
		body, err = c.sendChannel(sendCtx, target, message.ReplyTo, text.String(), image)
	}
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

func (c *Client) sendQQ(ctx context.Context, target adapter.Conversation, replyID string, sequence uint32, text string, image *adapter.Segment) ([]byte, error) {
	resource := "groups"
	if target.Kind == "private" {
		resource = "users"
	}
	base := "/v2/" + resource + "/" + url.PathEscape(target.ID)
	message := map[string]any{"msg_type": 0, "content": text}
	if replyID != "" {
		message["msg_id"], message["msg_seq"] = replyID, sequence
	}
	if image != nil {
		upload := map[string]any{"file_type": 1, "srv_send_msg": false}
		if len(image.Data) > 0 {
			filename := "ultra.png"
			if http.DetectContentType(image.Data) == "image/jpeg" {
				filename = "ultra.jpg"
			}
			upload["file_data"], upload["file_name"] = base64.StdEncoding.EncodeToString(image.Data), filename
		} else {
			upload["url"] = image.URL
		}
		// Upload cannot send a message: srv_send_msg is explicitly false.
		body, err := c.jsonRequest(ctx, http.MethodPost, base+"/files", upload, false)
		if err != nil {
			return nil, err
		}
		var result struct {
			FileInfo string `json:"file_info"`
		}
		if json.Unmarshal(body, &result) != nil || result.FileInfo == "" {
			return nil, errors.New("QQ_MEDIA_UPLOAD_INVALID")
		}
		message["msg_type"], message["media"] = 7, map[string]string{"file_info": result.FileInfo}
	}
	return c.jsonRequest(ctx, http.MethodPost, base+"/messages", message, true)
}

func (c *Client) sendChannel(ctx context.Context, target adapter.Conversation, replyID, text string, image *adapter.Segment) ([]byte, error) {
	path := "/channels/" + url.PathEscape(target.ID) + "/messages"
	if target.Kind == "private" {
		path = "/dms/" + url.PathEscape(target.ID) + "/messages"
	}
	message := map[string]any{"content": text}
	if replyID != "" {
		message["msg_id"] = replyID
	}
	if image == nil || len(image.Data) == 0 {
		if image != nil {
			message["image"] = image.URL
		}
		return c.jsonRequest(ctx, http.MethodPost, path, message, true)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("content", text); err != nil {
		return nil, err
	}
	if replyID != "" {
		if err := writer.WriteField("msg_id", replyID); err != nil {
			return nil, err
		}
	}
	filename := "ultra.png"
	if http.DetectContentType(image.Data) == "image/jpeg" {
		filename = "ultra.jpg"
	}
	part, err := writer.CreateFormFile("file_image", filename)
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
