// Package telegram implements the TideEcho Telegram entry point. It talks to
// the Bot HTTP API with an injectable client and performs every operation
// through the control service Go API, so Telegram and the JSON API share the
// same task records, units and failure reasons (R1, R3, R4, R5, R7).
package telegram

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net"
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

	defaultHTTP     *http.Client
	pollHTTP        *http.Client
	interactiveHTTP *http.Client
	uploadHTTP      *http.Client
}

const (
	defaultMaxIdleConns        = 64
	defaultMaxIdleConnsPerHost = 32
	pollHTTPTimeout            = 45 * time.Second
	interactiveHTTPTimeout     = 12 * time.Second
	uploadHTTPTimeout          = 90 * time.Second
)

func newDefaultHTTPTransport() *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok && base != nil {
		tr = base.Clone()
	} else {
		tr = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	tr.MaxIdleConns = max(tr.MaxIdleConns, defaultMaxIdleConns)
	tr.MaxIdleConnsPerHost = max(tr.MaxIdleConnsPerHost, defaultMaxIdleConnsPerHost)
	tr.IdleConnTimeout = 90 * time.Second
	tr.ForceAttemptHTTP2 = true
	tr.TLSHandshakeTimeout = 10 * time.Second
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return tr
}

// NewClient returns a client using the supplied HTTP client. When httpClient is
// nil, three independent transport pools are configured for long-polling (45s),
// interactive RPCs (12s) and media uploads/downloads (90s) so slow uploads or
// long-polls never head-of-line block interactive replies.
func NewClient(token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		interactive := &http.Client{
			Timeout:   interactiveHTTPTimeout,
			Transport: newDefaultHTTPTransport(),
		}
		poll := &http.Client{
			Timeout:   pollHTTPTimeout,
			Transport: newDefaultHTTPTransport(),
		}
		upload := &http.Client{
			Timeout:   uploadHTTPTimeout,
			Transport: newDefaultHTTPTransport(),
		}
		return &Client{
			Token:           token,
			BaseURL:         DefaultBaseURL,
			HTTP:            interactive,
			defaultHTTP:     interactive,
			pollHTTP:        poll,
			interactiveHTTP: interactive,
			uploadHTTP:      upload,
		}
	}
	if httpClient.Transport == nil {
		cp := *httpClient
		cp.Transport = newDefaultHTTPTransport()
		httpClient = &cp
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
	MessageID         int64       `json:"message_id"`
	ThreadID          int64       `json:"message_thread_id,omitempty"`
	ReplyTo           *Message    `json:"reply_to_message,omitempty"`
	ForumTopicCreated *struct{}   `json:"forum_topic_created,omitempty"`
	SenderChat        *Chat       `json:"sender_chat,omitempty"`
	From              *User       `json:"from"`
	Chat              Chat        `json:"chat"`
	Date              int64       `json:"date"`
	Text              string      `json:"text"`
	Caption           string      `json:"caption"`
	Document          *Document   `json:"document"`
	Photo             []PhotoSize `json:"photo"`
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

func (c *Client) httpClientFor(method string) *http.Client {
	// Respect caller-injected HTTP clients (tests or custom proxies).
	if c.HTTP != nil && c.HTTP != c.defaultHTTP {
		return c.HTTP
	}
	switch method {
	case "getUpdates":
		if c.pollHTTP != nil {
			return c.pollHTTP
		}
	case "sendPhoto", "sendDocument", "sendMediaGroup", "download":
		if c.uploadHTTP != nil {
			return c.uploadHTTP
		}
	default:
		if c.interactiveHTTP != nil {
			return c.interactiveHTTP
		}
	}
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

type interactiveKey struct{}

// withInteractiveRetry marks ctx as handling a user update: answers, sends
// and edits made while handling it are retried once on a short rate limit or
// a temporary network error, so a tap rarely ends without feedback.
func withInteractiveRetry(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveKey{}, true)
}

// maxInteractiveRetryAfter bounds how long an interactive request waits for
// a Telegram rate limit before giving up.
const maxInteractiveRetryAfter = 2 * time.Second

// interactiveRetry decides whether a failed interactive request is retried
// once and after which delay. A 429 is retried after retry_after (at most
// 5s). Network errors are retried for idempotent edits and answers; a send
// is retried only when the connection was never established, so a message
// is never posted twice.
func interactiveRetry(ctx context.Context, method string, err error) (time.Duration, bool) {
	if err == nil || ctx.Err() != nil || ctx.Value(interactiveKey{}) == nil {
		return 0, false
	}
	switch method {
	case "sendMessage", "editMessageText", "answerCallbackQuery":
	default:
		return 0, false
	}
	var api *APIError
	if errors.As(err, &api) {
		if api.Code != 429 {
			return 0, false
		}
		delay := time.Duration(max(api.RetryAfter, 1)) * time.Second
		return delay, delay <= maxInteractiveRetryAfter
	}
	var op *net.OpError
	if method == "sendMessage" && !(errors.As(err, &op) && op.Op == "dial") {
		return 0, false
	}
	return 300 * time.Millisecond, true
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
	data           io.Reader
	remaining      int64
	ctx            context.Context
	next           time.Time
	bytesPerSecond int64
}

func (p *pacedBody) Read(buf []byte) (int, error) {
	if p.remaining == 0 {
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
	p.remaining -= int64(n)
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
	return c.doRequest(req, method)
}

func (c *Client) doRequest(req *http.Request, method string) (*envelope, error) {
	client := c.httpClientFor(method)
	if (method == "sendDocument" || method == "sendPhoto" || method == "sendMediaGroup") && c.UploadKiBPerSecond > 0 {
		rate := int64(min(c.UploadKiBPerSecond, 1<<20)) * 1024
		req.Body = io.NopCloser(&pacedBody{ctx: req.Context(), data: req.Body, remaining: req.ContentLength, bytesPerSecond: rate})
		req.GetBody = nil
		bounded := *client
		if bounded.Timeout > 0 {
			bounded.Timeout += time.Duration(req.ContentLength) * time.Second / time.Duration(rate)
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
	if delay, ok := interactiveRetry(ctx, method, err); ok {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return err
		case <-timer.C:
		}
		env, err = c.do(ctx, method, "application/json", body)
	}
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

// SendMessage sends HTML-formatted text and returns the sent message.
func (c *Client) SendMessage(ctx context.Context, chatID int64, text string) (*Message, error) {
	return c.sendCard(ctx, chatID, 0, text, nil)
}

// SendChatAction sends a typing or upload status indicator ("typing",
// "upload_photo", "upload_document") so users get immediate feedback during
// slow fetches or report uploads.
func (c *Client) SendChatAction(ctx context.Context, chatID, thread int64, action string) error {
	if action == "" {
		action = "typing"
	}
	payload := map[string]any{"chat_id": chatID, "action": action}
	if thread != 0 {
		payload["message_thread_id"] = thread
	}
	return c.call(ctx, "sendChatAction", payload, nil)
}

func (c *Client) sendCard(ctx context.Context, chatID, thread int64, text string, keys keyboard) (*Message, error) {
	return c.replyCard(ctx, chatID, thread, text, keys)
}
func (c *Client) replyCard(ctx context.Context, chatID, thread int64, text string, keys keyboard, origin ...int64) (*Message, error) {
	payload := map[string]any{
		"chat_id": chatID, "text": truncateHTML(text, 4000),
		"parse_mode":               "HTML",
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

// shouldSendAsPhoto returns true when a PNG fits strictly within Telegram's
// crisp inline photo threshold (<= 8 MiB, W+H <= 6000, aspect ratio <= 3.0)
// for both private chats and groups. Larger or taller reports fall back to
// lossless sendDocument so text stays sharp.
func shouldSendAsPhoto(data []byte, _ bool) bool {
	const (
		maxBytes      = 8 << 20
		maxDimensions = 6000
		maxRatio      = 3
	)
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
	return c.sendPageTo(ctx, chatID, filename, data, caption, 0, reply, nil)
}

type uploadDenied struct{ error }

func (e *uploadDenied) Unwrap() error { return e.error }

func (c *Client) sendPageTo(ctx context.Context, chatID int64, filename string, data []byte, caption string, thread, reply int64, recheck func() error) (int64, error) {
	if shouldSendAsPhoto(data, chatID < 0) {
		id, err := c.upload(ctx, chatID, filename, data, caption, "photo", thread, reply)
		if err == nil {
			return id, nil
		}
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != 400 {
			return 0, err
		}
		// Sending a document after a definite photo rejection is a new
		// upload. The audience may have changed during the first request.
		if recheck != nil {
			if err := recheck(); err != nil {
				return 0, &uploadDenied{err}
			}
		}
	}
	return c.upload(ctx, chatID, filename, data, caption, "document", thread, reply)
}

// sendDocumentTo uploads a lossless PNG report file via sendDocument to the
// target chat/topic, preserving thumbnails and upload rate pacing.
func (c *Client) sendDocumentTo(ctx context.Context, chatID int64, filename string, data []byte, caption string, thread, reply int64) (int64, error) {
	return c.upload(ctx, chatID, filename, data, caption, "document", thread, reply)
}

// Keep multipart framing and the already-rendered PNGs in separate slices so
// uploads can stream with a known Content-Length without copying entire pages.
type reportForm struct {
	*multipart.Writer
	framing bytes.Buffer
	chunks  [][]byte
}

func newReportForm() *reportForm {
	form := &reportForm{}
	form.Writer = multipart.NewWriter(&form.framing)
	return form
}

func (f *reportForm) addPNG(field, filename string, data []byte) error {
	header := textproto.MIMEHeader{}
	header.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": field, "filename": filename}))
	header.Set("Content-Type", "image/png")
	if _, err := f.CreatePart(header); err != nil {
		return err
	}
	f.chunks = append(f.chunks, f.framing.Bytes(), data)
	f.framing = bytes.Buffer{}
	return nil
}

func (f *reportForm) send(ctx context.Context, c *Client, method string) (*envelope, error) {
	if err := f.Close(); err != nil {
		return nil, err
	}
	f.chunks = append(f.chunks, f.framing.Bytes())
	open := func() (io.ReadCloser, error) {
		readers := make([]io.Reader, len(f.chunks))
		for i, chunk := range f.chunks {
			readers[i] = bytes.NewReader(chunk)
		}
		return io.NopCloser(io.MultiReader(readers...)), nil
	}
	body, _ := open()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.endpoint(method), body)
	if err != nil {
		return nil, err
	}
	req.GetBody = open
	for _, chunk := range f.chunks {
		req.ContentLength += int64(len(chunk))
	}
	req.Header.Set("Content-Type", f.FormDataContentType())
	return c.doRequest(req, method)
}

func (c *Client) upload(ctx context.Context, chatID int64, filename string, data []byte, caption, field string, thread, reply int64) (int64, error) {
	writer := newReportForm()
	if err := writer.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return 0, err
	}
	if thread > 0 {
		if err := writer.WriteField("message_thread_id", strconv.FormatInt(thread, 10)); err != nil {
			return 0, err
		}
	}
	if caption != "" {
		if err := writer.WriteField("caption", truncateHTML(caption, 1000)); err != nil {
			return 0, err
		}
		if err := writer.WriteField("parse_mode", "HTML"); err != nil {
			return 0, err
		}
	}
	if reply > 0 {
		if err := writer.WriteField("reply_parameters", fmt.Sprintf(`{"message_id":%d,"allow_sending_without_reply":true}`, reply)); err != nil {
			return 0, err
		}
	}
	if err := writer.addPNG(field, filename, data); err != nil {
		return 0, err
	}
	if field == "document" {
		if err := reportThumbnail(writer.Writer, data); err != nil {
			return 0, err
		}
	}
	method := "sendDocument"
	if field == "photo" {
		method = "sendPhoto"
	}
	env, err := writer.send(ctx, c, method)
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

type mediaItem struct {
	Filename string
	Data     []byte
	Caption  string
	AsPhoto  bool
}

// sendMediaGroup uploads 2..10 images (all photos or all documents) in a single
// Telegram media group request. Callers should fall back to single-page uploads
// on API errors (e.g. size limits or rate limiting).
func (c *Client) sendMediaGroup(ctx context.Context, chatID int64, items []mediaItem, thread, reply int64) ([]int64, error) {
	if len(items) < 2 || len(items) > 10 {
		return nil, errors.New("telegram: media group requires 2..10 items")
	}
	writer := newReportForm()
	if err := writer.WriteField("chat_id", strconv.FormatInt(chatID, 10)); err != nil {
		return nil, err
	}
	if thread > 0 {
		if err := writer.WriteField("message_thread_id", strconv.FormatInt(thread, 10)); err != nil {
			return nil, err
		}
	}
	if reply > 0 {
		if err := writer.WriteField("reply_parameters", fmt.Sprintf(`{"message_id":%d,"allow_sending_without_reply":true}`, reply)); err != nil {
			return nil, err
		}
	}
	media := make([]map[string]any, 0, len(items))
	for i, item := range items {
		attachName := fmt.Sprintf("file%d", i)
		kind := "document"
		if item.AsPhoto {
			kind = "photo"
		}
		entry := map[string]any{
			"type":  kind,
			"media": "attach://" + attachName,
		}
		if item.Caption != "" {
			entry["caption"] = truncateHTML(item.Caption, 1000)
			entry["parse_mode"] = "HTML"
		}
		if err := writer.addPNG(attachName, item.Filename, item.Data); err != nil {
			return nil, err
		}
		if kind == "document" {
			if thumb, err := buildReportThumbnail(item.Data); err == nil && len(thumb) > 0 {
				thumbName := fmt.Sprintf("thumb%d", i)
				th := textproto.MIMEHeader{}
				th.Set("Content-Disposition", fmt.Sprintf(`form-data; name="%s"; filename="preview.jpg"`, thumbName))
				th.Set("Content-Type", "image/jpeg")
				tp, err := writer.CreatePart(th)
				if err != nil {
					return nil, err
				}
				if _, err := tp.Write(thumb); err != nil {
					return nil, err
				}
				entry["thumbnail"] = "attach://" + thumbName
			}
		}
		media = append(media, entry)
	}
	mediaJSON, err := json.Marshal(media)
	if err != nil {
		return nil, err
	}
	if err := writer.WriteField("media", string(mediaJSON)); err != nil {
		return nil, err
	}
	env, err := writer.send(ctx, c, "sendMediaGroup")
	if err != nil {
		return nil, err
	}
	var msgs []Message
	if err := json.Unmarshal(env.Result, &msgs); err != nil {
		return nil, err
	}
	if len(msgs) != len(items) {
		return nil, errors.New("telegram: incomplete media group receipts")
	}
	ids := make([]int64, len(msgs))
	for i, m := range msgs {
		if m.MessageID <= 0 {
			return nil, errors.New("telegram: missing media group receipt")
		}
		ids[i] = m.MessageID
	}
	return ids, nil
}

// Telegram document thumbnails must be JPEG, at most 320 pixels on either side,
// and under 200 KiB (we target <=150 KiB). Large 2x PNGs (>6MP) use a streaming
// scanline sampler so thumbnails stay crisp without allocating the full bitmap.
func reportThumbnail(w *multipart.Writer, data []byte) error {
	thumb, err := buildReportThumbnail(data)
	if err != nil || len(thumb) == 0 {
		return nil
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="thumbnail"; filename="preview.jpg"`)
	h.Set("Content-Type", "image/jpeg")
	part, err := w.CreatePart(h)
	if err != nil {
		return err
	}
	_, err = part.Write(thumb)
	return err
}

const (
	maxThumbnailEdge  = 320
	maxThumbnailBytes = 150 * 1024
	maxStreamPixels   = 64 << 20
	maxDecodePixels   = 32 << 20
)

func buildReportThumbnail(data []byte) ([]byte, error) {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return nil, nil
	}
	pixels := int64(cfg.Width) * int64(cfg.Height)
	if pixels > maxStreamPixels {
		return nil, nil
	}
	edge := max(cfg.Width, cfg.Height, maxThumbnailEdge)
	tw := max(1, cfg.Width*maxThumbnailEdge/edge)
	th := max(1, cfg.Height*maxThumbnailEdge/edge)

	var thumb *image.RGBA
	if streamed, ok := decodePNGSampled(data, tw, th); ok {
		thumb = streamed
	} else if pixels <= maxDecodePixels {
		src, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			return nil, nil
		}
		bounds := src.Bounds()
		width, height := bounds.Dx(), bounds.Dy()
		thumb = image.NewRGBA(image.Rect(0, 0, tw, th))
		for y := 0; y < th; y++ {
			sy := bounds.Min.Y + y*height/th
			for x := 0; x < tw; x++ {
				sx := bounds.Min.X + x*width/tw
				thumb.Set(x, y, src.At(sx, sy))
			}
		}
	}
	if thumb == nil {
		return nil, nil
	}
	var out bytes.Buffer
	for _, q := range []int{82, 68, 54, 40, 28} {
		out.Reset()
		if err := jpeg.Encode(&out, thumb, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if out.Len() <= maxThumbnailBytes {
			return append([]byte(nil), out.Bytes()...), nil
		}
	}
	return append([]byte(nil), out.Bytes()...), nil
}

// decodePNGSampled decodes a non-interlaced 8-bit PNG one scanline at a time
// directly into a tw x th thumbnail, keeping memory usage O(width) even for
// large 2x multi-node PNG reports (>6MP).
func decodePNGSampled(data []byte, tw, th int) (*image.RGBA, bool) {
	const pngSig = "\x89PNG\r\n\x1a\n"
	if len(data) < len(pngSig) || string(data[:len(pngSig)]) != pngSig {
		return nil, false
	}
	pos := len(pngSig)
	var (
		width, height int
		colorType     byte
		hasIHDR       bool
		idat          [][]byte
	)
	for pos+12 <= len(data) {
		length := int(binary.BigEndian.Uint32(data[pos : pos+4]))
		if length < 0 || pos+12+length > len(data) {
			return nil, false
		}
		chunkType := string(data[pos+4 : pos+8])
		chunkData := data[pos+8 : pos+8+length]
		pos += 12 + length
		switch chunkType {
		case "IHDR":
			if length < 13 {
				return nil, false
			}
			width = int(binary.BigEndian.Uint32(chunkData[0:4]))
			height = int(binary.BigEndian.Uint32(chunkData[4:8]))
			bitDepth := chunkData[8]
			colorType = chunkData[9]
			compression := chunkData[10]
			filterMethod := chunkData[11]
			interlace := chunkData[12]
			if width <= 0 || height <= 0 || bitDepth != 8 || compression != 0 || filterMethod != 0 || interlace != 0 {
				return nil, false
			}
			hasIHDR = true
		case "IDAT":
			idat = append(idat, chunkData)
		case "IEND":
			pos = len(data)
		}
	}
	if !hasIHDR || len(idat) == 0 {
		return nil, false
	}
	var bpp int
	switch colorType {
	case 0:
		bpp = 1
	case 2:
		bpp = 3
	case 4:
		bpp = 2
	case 6:
		bpp = 4
	default:
		return nil, false
	}
	readers := make([]io.Reader, len(idat))
	for i, b := range idat {
		readers[i] = bytes.NewReader(b)
	}
	zr, err := zlib.NewReader(io.MultiReader(readers...))
	if err != nil {
		return nil, false
	}
	defer zr.Close()

	stride := width * bpp
	raw := make([]byte, 1+stride)
	prev := make([]byte, stride)
	curr := make([]byte, stride)
	thumb := image.NewRGBA(image.Rect(0, 0, tw, th))
	nextTY := 0
	for y := 0; y < height && nextTY < th; y++ {
		if _, err := io.ReadFull(zr, raw); err != nil {
			return nil, false
		}
		filter := raw[0]
		copy(curr, raw[1:])
		if !unfilterPNGScanline(filter, curr, prev, bpp) {
			return nil, false
		}
		for nextTY < th && nextTY*height/th == y {
			for tx := 0; tx < tw; tx++ {
				sx := tx * width / tw
				off := sx * bpp
				var c color.RGBA
				switch colorType {
				case 0:
					v := curr[off]
					c = color.RGBA{R: v, G: v, B: v, A: 255}
				case 2:
					c = color.RGBA{R: curr[off], G: curr[off+1], B: curr[off+2], A: 255}
				case 4:
					v, a := curr[off], curr[off+1]
					r := byte((uint16(v)*uint16(a) + 255*(255-uint16(a))) / 255)
					c = color.RGBA{R: r, G: r, B: r, A: 255}
				case 6:
					a := uint16(curr[off+3])
					if a == 255 {
						c = color.RGBA{R: curr[off], G: curr[off+1], B: curr[off+2], A: 255}
					} else {
						// Composite onto white for clean JPEG encoding.
						inv := 255 - a
						c = color.RGBA{
							R: byte((uint16(curr[off])*a + 255*inv) / 255),
							G: byte((uint16(curr[off+1])*a + 255*inv) / 255),
							B: byte((uint16(curr[off+2])*a + 255*inv) / 255),
							A: 255,
						}
					}
				}
				thumb.SetRGBA(tx, nextTY, c)
			}
			nextTY++
		}
		prev, curr = curr, prev
	}
	return thumb, true
}

func unfilterPNGScanline(filter byte, curr, prev []byte, bpp int) bool {
	switch filter {
	case 0:
		return true
	case 1:
		for i := bpp; i < len(curr); i++ {
			curr[i] += curr[i-bpp]
		}
		return true
	case 2:
		for i := range curr {
			curr[i] += prev[i]
		}
		return true
	case 3:
		for i := range curr {
			var left int
			if i >= bpp {
				left = int(curr[i-bpp])
			}
			curr[i] += byte((left + int(prev[i])) / 2)
		}
		return true
	case 4:
		for i := range curr {
			var left, upLeft int
			if i >= bpp {
				left = int(curr[i-bpp])
				upLeft = int(prev[i-bpp])
			}
			curr[i] += paethPredictor(left, int(prev[i]), upLeft)
		}
		return true
	default:
		return false
	}
}

func paethPredictor(a, b, c int) byte {
	p := a + b - c
	pa := p - a
	if pa < 0 {
		pa = -pa
	}
	pb := p - b
	if pb < 0 {
		pb = -pb
	}
	pc := p - c
	if pc < 0 {
		pc = -pc
	}
	if pa <= pb && pa <= pc {
		return byte(a)
	}
	if pb <= pc {
		return byte(b)
	}
	return byte(c)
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
	resp, err := c.httpClientFor("download").Do(req)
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

// truncateHTML truncates an HTML-formatted Telegram message to at most limit
// runes without slicing inside tags or character entities, and closes any
// tags left open so Telegram's HTML parser never rejects the message.
func truncateHTML(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	if limit <= 1 {
		return "…"
	}
	// Reserve room for ellipsis and closing tags.
	budget := max(1, limit-32)
	var out strings.Builder
	var stack []string
	written := 0
	for i := 0; i < len(runes) && written < budget; {
		r := runes[i]
		if r == '<' {
			end := i + 1
			for end < len(runes) && runes[end] != '>' {
				end++
			}
			if end < len(runes) {
				tag := string(runes[i : end+1])
				if written+len(runes[i:end+1]) > budget {
					break
				}
				inner := strings.TrimSpace(string(runes[i+1 : end]))
				if strings.HasPrefix(inner, "/") {
					name := strings.ToLower(strings.TrimSpace(inner[1:]))
					if len(stack) > 0 && stack[len(stack)-1] == name {
						stack = stack[:len(stack)-1]
					}
				} else if inner != "" && !strings.HasSuffix(inner, "/") {
					name := strings.ToLower(strings.Fields(inner)[0])
					stack = append(stack, name)
				}
				out.WriteString(tag)
				written += end + 1 - i
				i = end + 1
				continue
			}
		}
		if r == '&' {
			end := i + 1
			for end < len(runes) && end-i < 10 && runes[end] != ';' && runes[end] != ' ' && runes[end] != '<' {
				end++
			}
			if end < len(runes) && runes[end] == ';' {
				if written+end+1-i > budget {
					break
				}
				out.WriteString(string(runes[i : end+1]))
				written += end + 1 - i
				i = end + 1
				continue
			}
		}
		out.WriteRune(r)
		written++
		i++
	}
	out.WriteRune('…')
	for i := len(stack) - 1; i >= 0; i-- {
		out.WriteString("</" + stack[i] + ">")
	}
	return out.String()
}
