// Package telegram is a minimal Bot API client (raw HTTP, no third-party library):
// only the methods the bot uses. Errors never contain the bot token.
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	base  string // e.g. https://api.telegram.org
	token string
	http  *http.Client
}

func NewClient(apiBase, token string) *Client {
	return &Client{
		base:  strings.TrimRight(apiBase, "/"),
		token: token,
		// Long-poll requests carry their own server-side timeout; this is the outer bound.
		http: &http.Client{Timeout: 90 * time.Second},
	}
}

// APIError is a Bot API error response ({"ok":false,...}).
type APIError struct {
	Method      string
	Code        int
	Description string
	RetryAfter  time.Duration // set on 429
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s: %d %s", e.Method, e.Code, e.Description)
}

// Retryable reports whether an error from this client is worth retrying:
// network failures, 429 and 5xx are; other API errors (400 bad request, 403 bot
// blocked by user, …) are permanent.
func Retryable(err error) bool {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Code == http.StatusTooManyRequests || ae.Code >= 500
	}
	return err != nil && !errors.Is(err, context.Canceled)
}

type apiResponse struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  *struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

// call POSTs params as JSON to method and decodes result into out (may be nil).
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	body, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.callRaw(ctx, method, "application/json", bytes.NewReader(body), out)
}

// callRaw POSTs an already-encoded body (JSON or multipart).
func (c *Client) callRaw(ctx context.Context, method, contentType string, body io.Reader, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/bot"+c.token+"/"+method, body)
	if err != nil {
		return c.redact(err)
	}
	req.Header.Set("Content-Type", contentType)
	resp, err := c.http.Do(req)
	if err != nil {
		return c.redact(err) // *url.Error includes the full URL, i.e. the token
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return c.redact(err)
	}
	var ar apiResponse
	if err := json.Unmarshal(raw, &ar); err != nil {
		return &APIError{Method: method, Code: resp.StatusCode, Description: "non-JSON response"}
	}
	if !ar.OK {
		ae := &APIError{Method: method, Code: ar.ErrorCode, Description: ar.Description}
		if ae.Code == 0 {
			ae.Code = resp.StatusCode
		}
		if ar.Parameters != nil && ar.Parameters.RetryAfter > 0 {
			ae.RetryAfter = time.Duration(ar.Parameters.RetryAfter) * time.Second
		}
		return ae
	}
	if out != nil {
		return json.Unmarshal(ar.Result, out)
	}
	return nil
}

func (c *Client) redact(err error) error {
	if c.token == "" {
		return err
	}
	msg := strings.ReplaceAll(err.Error(), c.token, "<redacted>")
	if errors.Is(err, context.Canceled) {
		return fmt.Errorf("%s: %w", msg, context.Canceled)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s: %w", msg, context.DeadlineExceeded)
	}
	return errors.New(msg)
}

// GetUpdates long-polls for new updates. Every update with id < offset is
// confirmed (Telegram stops resending it).
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]json.RawMessage, error) {
	var out []json.RawMessage
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset":          offset,
		"timeout":         int(timeout.Seconds()),
		"allowed_updates": AllowedUpdates,
	}, &out)
	return out, err
}

// SendMessage sends plain text (no parse_mode, so user text can't break formatting)
// and returns the sent message's id.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) (int64, error) {
	var m struct {
		MessageID int64 `json:"message_id"`
	}
	err := c.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": text}, &m)
	return m.MessageID, err
}

// SendChatAction shows a status like "typing…" for ~5 seconds (or until the next
// message). Actions: typing, record_voice, upload_photo, upload_video, upload_voice.
// SendButtons sends a text message with an inline keyboard (rows of buttons).
func (c *Client) SendButtons(ctx context.Context, chatID int64, text string, rows [][]Button) (int64, error) {
	var m struct {
		MessageID int64 `json:"message_id"`
	}
	err := c.call(ctx, "sendMessage", map[string]any{
		"chat_id": chatID, "text": text,
		"reply_markup": map[string]any{"inline_keyboard": rows},
	}, &m)
	return m.MessageID, err
}

// AnswerCallback acknowledges a button tap (stops the spinner); text, if set, shows
// as a small toast.
func (c *Client) AnswerCallback(ctx context.Context, callbackID, text string) error {
	p := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		p["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", p, nil)
}

// ClearButtons removes the inline keyboard from a message. "message is not modified"
// (already cleared) counts as success.
func (c *Client) ClearButtons(ctx context.Context, chatID, messageID int64) error {
	err := c.call(ctx, "editMessageReplyMarkup", map[string]any{
		"chat_id": chatID, "message_id": messageID,
		"reply_markup": map[string]any{"inline_keyboard": [][]Button{}},
	}, nil)
	var ae *APIError
	if errors.As(err, &ae) && strings.Contains(ae.Description, "not modified") {
		return nil
	}
	return err
}

// CopyMessage re-sends a message (photo, document…) to another chat without the
// "forwarded from" header, and returns the new message id.
func (c *Client) CopyMessage(ctx context.Context, chatID, fromChatID, messageID int64) (int64, error) {
	var m struct {
		MessageID int64 `json:"message_id"`
	}
	err := c.call(ctx, "copyMessage", map[string]any{"chat_id": chatID, "from_chat_id": fromChatID, "message_id": messageID}, &m)
	return m.MessageID, err
}

func (c *Client) SendChatAction(ctx context.Context, chatID int64, action string) error {
	return c.call(ctx, "sendChatAction", map[string]any{"chat_id": chatID, "action": action}, nil)
}

// MaxText is Telegram's message length limit (characters after entity parsing).
const MaxText = 4096

// SplitText cuts s into chunks of at most max runes, preferring paragraph, then line,
// then word boundaries.
func SplitText(s string, max int) []string {
	r := []rune(strings.TrimSpace(s))
	var out []string
	for len(r) > max {
		cut := -1
		for _, sep := range []string{"\n\n", "\n", " "} {
			if i := strings.LastIndex(string(r[:max]), sep); i > 0 {
				cut = len([]rune(string(r[:max])[:i]))
				break
			}
		}
		if cut <= 0 {
			cut = max
		}
		out = append(out, strings.TrimSpace(string(r[:cut])))
		r = []rune(strings.TrimSpace(string(r[cut:])))
	}
	if len(r) > 0 {
		out = append(out, string(r))
	}
	return out
}

// MaxDownload is the Bot API's getFile download limit.
const MaxDownload = 20 << 20

// DownloadFile resolves a file_id with getFile and downloads it (≤ 20 MB).
func (c *Client) DownloadFile(ctx context.Context, fileID string) ([]byte, error) {
	var f struct {
		FilePath string `json:"file_path"`
		FileSize int64  `json:"file_size"`
	}
	if err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &f); err != nil {
		return nil, err
	}
	if f.FilePath == "" || f.FileSize > MaxDownload {
		return nil, &APIError{Method: "getFile", Code: 400, Description: "file not downloadable (missing path or over 20 MB)"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/file/bot"+c.token+"/"+f.FilePath, nil)
	if err != nil {
		return nil, c.redact(err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.redact(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &APIError{Method: "download", Code: resp.StatusCode, Description: http.StatusText(resp.StatusCode)}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, MaxDownload+1))
	if err != nil {
		return nil, c.redact(err)
	}
	return b, nil
}

// SendVoice uploads an OGG/Opus voice note (≤ 1 MB shows as a voice bubble) and
// returns the sent message's id.
// Photo is one picture of a media group.
type Photo struct {
	PNG     []byte
	Caption string // ≤ 1024 chars
}

// SendPhotos sends 1–10 pictures as one album (sendMediaGroup; a single picture goes as
// sendPhoto, since a group needs two). Returns the first message id.
func (c *Client) SendPhotos(ctx context.Context, chatID int64, photos []Photo) (int64, error) {
	if len(photos) == 0 || len(photos) > 10 {
		return 0, fmt.Errorf("SendPhotos: %d photos (want 1–10)", len(photos))
	}
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	attach := func(field, name string, png []byte) error {
		h := make(textproto.MIMEHeader)
		h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="%s.png"`, field, name))
		h.Set("Content-Type", "image/png")
		part, err := w.CreatePart(h)
		if err != nil {
			return err
		}
		_, err = part.Write(png)
		return err
	}
	method := "sendMediaGroup"
	if len(photos) == 1 {
		method = "sendPhoto"
		if photos[0].Caption != "" {
			w.WriteField("caption", photos[0].Caption)
		}
		if err := attach("photo", "p0", photos[0].PNG); err != nil {
			return 0, err
		}
	} else {
		media := make([]map[string]string, len(photos))
		for i, p := range photos {
			media[i] = map[string]string{"type": "photo", "media": fmt.Sprintf("attach://p%d", i), "caption": p.Caption}
		}
		mj, _ := json.Marshal(media)
		w.WriteField("media", string(mj))
		for i, p := range photos {
			if err := attach(fmt.Sprintf("p%d", i), fmt.Sprintf("p%d", i), p.PNG); err != nil {
				return 0, err
			}
		}
	}
	if err := w.Close(); err != nil {
		return 0, err
	}
	var first int64
	if method == "sendPhoto" {
		var m struct {
			MessageID int64 `json:"message_id"`
		}
		err := c.callRaw(ctx, method, w.FormDataContentType(), &body, &m)
		return m.MessageID, err
	}
	var ms []struct {
		MessageID int64 `json:"message_id"`
	}
	if err := c.callRaw(ctx, method, w.FormDataContentType(), &body, &ms); err != nil {
		return 0, err
	}
	if len(ms) > 0 {
		first = ms[0].MessageID
	}
	return first, nil
}

func (c *Client) SendVoice(ctx context.Context, chatID int64, ogg []byte, seconds int) (int64, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	w.WriteField("chat_id", strconv.FormatInt(chatID, 10))
	if seconds > 0 {
		w.WriteField("duration", strconv.Itoa(seconds))
	}
	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", `form-data; name="voice"; filename="reply.ogg"`)
	h.Set("Content-Type", "audio/ogg")
	part, err := w.CreatePart(h)
	if err != nil {
		return 0, err
	}
	part.Write(ogg)
	if err := w.Close(); err != nil {
		return 0, err
	}
	var m struct {
		MessageID int64 `json:"message_id"`
	}
	err = c.callRaw(ctx, "sendVoice", w.FormDataContentType(), &body, &m)
	return m.MessageID, err
}

// DeleteWebhook removes any webhook so getUpdates works (they are mutually exclusive).
// AllowedUpdates are the update types the bot handles, for getUpdates and setWebhook.
var AllowedUpdates = []string{"message", "callback_query"}

// SetWebhook points Telegram at url (prod, M8). Every delivery carries secret in the
// X-Telegram-Bot-Api-Secret-Token header. Pending updates are kept, so nothing sent
// while the bot was switching over is lost. Updates are handled one at a time by the
// inbox anyway, so a few connections are plenty.
func (c *Client) SetWebhook(ctx context.Context, url, secret string) error {
	return c.call(ctx, "setWebhook", map[string]any{
		"url":                  url,
		"secret_token":         secret,
		"allowed_updates":      AllowedUpdates,
		"drop_pending_updates": false,
		"max_connections":      4,
	}, nil)
}

func (c *Client) DeleteWebhook(ctx context.Context) error {
	return c.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}
