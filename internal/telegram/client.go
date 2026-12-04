// Package telegram implements the TideEcho Telegram entry point. It talks to
// the Bot HTTP API with an injectable client and performs every operation
// through the control service Go API, so Telegram and the JSON API share the
// same task records, units and failure reasons (R1, R3, R4, R5, R7).
package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultBaseURL is the public Telegram Bot API endpoint.
const DefaultBaseURL = "https://api.telegram.org"

// maxResponseBytes bounds one Bot API response.
const maxResponseBytes = 8 << 20

// Client is a minimal Telegram Bot API client. BaseURL and HTTP are injectable
// so tests can exercise the real request/response code offline.
type Client struct {
	Token string
	// BaseURL defaults to DefaultBaseURL. Tests point it at an httptest server.
	BaseURL string
	// FileBaseURL defaults to BaseURL + "/file".
	FileBaseURL        string
	HTTP               *http.Client
	UploadKiBPerSecond int
}

// NewClient returns a client using the supplied HTTP client (nil gets a
// sensible default).
func NewClient(token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 70 * time.Second}
	}
	return &Client{Token: token, BaseURL: DefaultBaseURL, HTTP: httpClient}
}

// APIError is a non-ok Bot API response or HTTP failure.
type APIError struct {
	Method      string
	Code        int
	Description string
	RetryAfter  int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("telegram %s failed: %d %s", e.Method, e.Code, e.Description)
}

// User is a Telegram account.
type User struct {
	ID        int64  `json:"id"`
	IsBot     bool   `json:"is_bot"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	// LanguageCode is the IETF tag of the user's Telegram interface.
	LanguageCode string `json:"language_code,omitempty"`
}

// Chat is the conversation a message belongs to.
type Chat struct {
	ID    int64  `json:"id"`
	Type  string `json:"type"`
	Title string `json:"title"`
}

// Document is an uploaded file reference.
type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}

// PhotoSize is one size of an uploaded photo.
type PhotoSize struct {
	FileID   string `json:"file_id"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	FileSize int64  `json:"file_size"`
}

// Message is an incoming or sent message.
type Message struct {
	MessageID int64       `json:"message_id"`
	ThreadID  int64       `json:"message_thread_id,omitempty"`
	ReplyTo   *Message    `json:"reply_to_message,omitempty"`
	From      *User       `json:"from"`
	Chat      Chat        `json:"chat"`
	Date      int64       `json:"date"`
	Text      string      `json:"text"`
	Caption   string      `json:"caption"`
	Document  *Document   `json:"document"`
	Photo     []PhotoSize `json:"photo"`
}

// CallbackQuery is an inline button callback.
type CallbackQuery struct {
	ID      string   `json:"id"`
	From    *User    `json:"from"`
	Message *Message `json:"message"`
	Data    string   `json:"data"`
}

// Update is one Bot API update.
type Update struct {
	UpdateID      int64          `json:"update_id"`
	Message       *Message       `json:"message"`
	CallbackQuery *CallbackQuery `json:"callback_query"`
}

// File is a getFile result.
type File struct {
	FileID   string `json:"file_id"`
	FilePath string `json:"file_path"`
	FileSize int64  `json:"file_size"`
}

type envelope struct {
	OK          bool            `json:"ok"`
	Result      json.RawMessage `json:"result"`
	ErrorCode   int             `json:"error_code"`
	Description string          `json:"description"`
	Parameters  struct {
		RetryAfter int `json:"retry_after"`
	} `json:"parameters"`
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

func (c *Client) baseURL() string {
	if strings.TrimSpace(c.BaseURL) == "" {
		return DefaultBaseURL
	}
	return strings.TrimRight(c.BaseURL, "/")
}

func (c *Client) endpoint(method string) string {
	return c.baseURL() + "/bot" + c.Token + "/" + method
}

// Transport errors contain the request URL, which embeds the bot token.
func transportError(method string, err error) error {
	var requestErr *url.Error
	if errors.As(err, &requestErr) {
		err = requestErr.Err
	}
	return fmt.Errorf("telegram %s: %w", method, err)
}

// pacedBody limits writes on upload-constrained proxy routes. Context cancellation
// interrupts the wait even if a large report is still being sent.
type pacedBody struct {
	data           *bytes.Reader
	ctx            context.Context
	next           time.Time
	bytesPerSecond int64
}

func (p *pacedBody) Read(buf []byte) (int, error) {
	if p.data.Len() == 0 {
		return 0, io.EOF
	}
	if delay := time.Until(p.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-p.ctx.Done():
			return 0, p.ctx.Err()
		case <-timer.C:
		}
	}
	n, err := p.data.Read(buf[:min(len(buf), 2048)])
	p.next = time.Now().Add(time.Duration(n) * time.Second / time.Duration(p.bytesPerSecond))
	return n, err
}

// do sends a JSON request and decodes the Bot API envelope.
func (c *Client) do(ctx context.Context, method, contentType string, body []byte) (*envelope, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(method), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	client := c.httpClient()
	if (method == "sendDocument" || method == "sendPhoto") && c.UploadKiBPerSecond > 0 {
		rate := int64(min(c.UploadKiBPerSecond, 1<<20)) * 1024
		req.Body = io.NopCloser(&pacedBody{ctx: ctx, data: bytes.NewReader(body), bytesPerSecond: rate})
		req.GetBody = nil
		bounded := *client
		if bounded.Timeout > 0 {
			bounded.Timeout += time.Duration(len(body)) * time.Second / time.Duration(rate)
		}
		client = &bounded
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, transportError(method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("telegram %s: read response: %w", method, err)
	}
	var env envelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, &APIError{Method: method, Code: resp.StatusCode, Description: "invalid JSON response"}
	}
	if !env.OK {
		code := env.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return nil, &APIError{Method: method, Code: code, Description: env.Description, RetryAfter: env.Parameters.RetryAfter}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Method: method, Code: resp.StatusCode, Description: resp.Status}
	}
	return &env, nil
}

func (c *Client) call(ctx context.Context, method string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	env, err := c.do(ctx, method, "application/json", body)
	if err != nil {
		return err
	}
	if out != nil && len(env.Result) > 0 {
		if err := json.Unmarshal(env.Result, out); err != nil {
			return fmt.Errorf("telegram %s: decode result: %w", method, err)
		}
	}
	return nil
}

// GetUpdates long-polls for new updates.
func (c *Client) GetUpdates(ctx context.Context, offset int64, timeout time.Duration) ([]Update, error) {
	seconds := int(timeout / time.Second)
	if seconds < 0 {
		seconds = 0
	}
	payload := map[string]any{
		"offset": offset, "timeout": seconds,
		"allowed_updates": []string{"message", "callback_query"},
	}
	var updates []Update
	if err := c.call(ctx, "getUpdates", payload, &updates); err != nil {
		return nil, err
	}
	return updates, nil
}

// SendMessage sends plain text and returns the sent message.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) (*Message, error) {
	return c.sendCard(ctx, chatID, 0, text, nil)
}

func (c *Client) sendCard(ctx context.Context, chatID, thread int64, text string, keys keyboard) (*Message, error) {
	return c.replyCard(ctx, chatID, thread, text, keys)
}
func (c *Client) replyCard(ctx context.Context, chatID, thread int64, text string, keys keyboard, origin ...int64) (*Message, error) {
	payload := map[string]any{
		"chat_id": chatID, "text": truncateRunes(text, 4000),
		"disable_web_page_preview": true,
	}
	if len(keys) > 0 {
		payload["reply_markup"] = map[string]any{"inline_keyboard": keys}
	}
	if len(origin) > 0 && origin[0] > 0 {
		payload["reply_parameters"] = map[string]any{"message_id": origin[0], "allow_sending_without_reply": true}
	}
	if thread != 0 {
		payload["message_thread_id"] = thread
	}
	var message Message
	if err := c.call(ctx, "sendMessage", payload, &message); err != nil {
		return nil, err
	}
	if message.MessageID <= 0 {
		return nil, errors.New("telegram: missing message receipt")
	}
	return &message, nil
}

// SendPhoto uploads one PNG report as a photo message.
func (c *Client) SendPhoto(ctx context.Context, chatID int64, filename string, data []byte, caption string) error {
	_, err := c.upload(ctx, chatID, filename, data, caption, "photo", 0, 0)
	return err
}

// shouldSendAsPhoto returns true when a PNG fits comfortably within Telegram's
// inline photo limits without aggressive downscaling or rejection. Taller or
// larger reports (many nodes) are uploaded lossless via sendDocument.
func shouldSendAsPhoto(data []byte, group bool) bool {
	maxBytes, maxDimensions, maxRatio := 8<<20, 6400, 4
	if group {
		maxBytes, maxDimensions, maxRatio = 10_000_000, 10000, 20
	}
	if len(data) == 0 || len(data) > maxBytes {
		return false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return false
	}
	return cfg.Width+cfg.Height <= maxDimensions && max(cfg.Width, cfg.Height) <= maxRatio*min(cfg.Width, cfg.Height)
}

func (c *Client) sendPage(ctx context.Context, chatID int64, filename string, data []byte, caption string, origin ...int64) (int64, error) {
	var reply int64
	if len(origin) > 0 {
		reply = origin[0]
	}
	return c.sendPageTo(ctx, chatID, filename, data, caption, 0, reply)
}

func (c *Client) sendPageTo(ctx context.Context, chatID int64, filename string, data []byte, caption string, thread, reply int64) (int64, error) {
	if shouldSendAsPhoto(data, chatID < 0) {
		id, err := c.upload(ctx, chatID, filename, data, caption, "photo", thread, reply)
		if err == nil {
			return id, nil
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != 400 {
			return 0, err
		}
		// Fall back to lossless file upload if Telegram rejects photo dimensions/format.
	}
	return c.upload(ctx, chatID, filename, data, caption, "document", thread, reply)
}
func (c *Client) upload(ctx context.Context, chatID int64, filename string, data []byte, caption, field string, thread, reply int64) (int64, error) {
	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)
	if err := writer.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return 0, err
	}
	if thread > 0 {
		if err := writer.WriteField("message_thread_id", strconv.FormatInt(thread, 10)); err != nil {
			return 0, err
		}
	}
	if caption != "" {
		if err := writer.WriteField("caption", truncateRunes(caption, 1000)); err != nil {
			return 0, err
		}
	}
	if reply > 0 {
		if err := writer.WriteField("reply_parameters", fmt.Sprintf(`{"message_id":%d,"allow_sending_without_reply":true}`, reply)); err != nil {
			return 0, err
		}
	}
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": filename}))
	header.Set("Content-Type", "image/png")
	part, err := writer.CreatePart(header)
	if err != nil {
		return 0, err
	}
	if _, err := part.Write(data); err != nil {
		return 0, err
	}
	if field == "document" {
		if err := reportThumbnail(writer, data); err != nil {
			return 0, err
		}
	}
	if err := writer.Close(); err != nil {
		return 0, err
	}
	method := "sendDocument"
	if field == "photo" {
		method = "sendPhoto"
	}
	env, err := c.do(ctx, method, writer.FormDataContentType(), buf.Bytes())
	if err != nil {
		return 0, err
	}
	var msg Message
	if err = json.Unmarshal(env.Result, &msg); err != nil {
		return 0, err
	}
	if msg.MessageID <= 0 {
		return 0, fmt.Errorf("telegram: missing attachment receipt")
	}
	return msg.MessageID, nil
}

// Telegram document thumbnails must be JPEG and at most 320 pixels on either side.
// Large/tall PNGs skip full-frame decode to avoid unnecessary memory spikes.
func reportThumbnail(w *multipart.Writer, data []byte) error {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > 6<<20 {
		return nil
	}
	src, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	edge := max(width, height, 320)
	thumb := image.NewRGBA(image.Rect(0, 0, max(1, width*320/edge), max(1, height*320/edge)))
	for y := 0; y < thumb.Bounds().Dy(); y++ {
		for x := 0; x < thumb.Bounds().Dx(); x++ {
			thumb.Set(x, y, src.At(x*width/thumb.Bounds().Dx(), y*height/thumb.Bounds().Dy()))
		}
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="thumbnail"; filename="preview.jpg"`)
	h.Set("Content-Type", "image/jpeg")
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	return jpeg.Encode(part, thumb, &jpeg.Options{Quality: 83})
}

// GetFile resolves a file id to a download path.
func (c *Client) GetFile(ctx context.Context, fileID string) (File, error) {
	var file File
	err := c.call(ctx, "getFile", map[string]any{"file_id": fileID}, &file)
	return file, err
}

// DownloadFile downloads a file returned by GetFile.
func (c *Client) DownloadFile(ctx context.Context, filePath string) ([]byte, error) {
	base := c.FileBaseURL
	if strings.TrimSpace(base) == "" {
		base = c.baseURL() + "/file"
	}
	url := strings.TrimRight(base, "/") + "/bot" + c.Token + "/" + strings.TrimLeft(filePath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, transportError("download", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &APIError{Method: "download", Code: resp.StatusCode, Description: resp.Status}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (16<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("telegram download: %w", err)
	}
	if len(data) > 16<<20 {
		return nil, errors.New("文件过大：请上传 16 MiB 以内的文件")
	}
	return data, nil
}

func truncateRunes(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 1 {
		return string(runes[:limit])
	}
	return string(runes[:limit-1]) + "…"
}
