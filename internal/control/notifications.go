package control

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	DefaultMinCronIntervalMinutes = 15
	DefaultMaxSchedulesPerUser    = 10
	DefaultMaxSchedulesPerGroup   = 10
	DefaultMaxConsecutiveFailures = 3

	notificationSettingsKey = "notifications"
	webhookTimeout          = 10 * time.Second
)

// TelegramNotifier sends plain-text operational alerts via the live Telegram
// Bot without creating a reverse dependency from internal/control on
// internal/telegram.
type TelegramNotifier interface {
	SendNotification(ctx context.Context, chatID int64, text string) error
}

// SetTelegramNotifier binds or clears the live Telegram notification sender.
func (c *Controller) SetTelegramNotifier(n TelegramNotifier) {
	c.settingsMu.Lock()
	c.telegramNotifier = n
	c.settingsMu.Unlock()
}

func (c *Controller) getTelegramNotifier() TelegramNotifier {
	c.settingsMu.RLock()
	n := c.telegramNotifier
	c.settingsMu.RUnlock()
	return n
}

func (c *Controller) hasTelegramNotifier() bool {
	return c.getTelegramNotifier() != nil
}

// NotificationSettings configures global scheduled-inspection governance,
// Telegram alert delivery, and Webhook alert delivery. Sensitive webhook URLs
// and HMAC secrets are persisted in system_settings and always returned masked.
type NotificationSettings struct {
	SchedulesEnabled       bool `json:"schedules_enabled"`
	MinCronIntervalMinutes int  `json:"min_cron_interval_minutes"`
	MaxSchedulesPerUser    int  `json:"max_schedules_per_user"`
	MaxSchedulesPerGroup   int  `json:"max_schedules_per_group"`
	MaxConsecutiveFailures int  `json:"max_consecutive_failures"`

	TelegramEnabled    bool   `json:"telegram_enabled"`
	PublicBaseURL      string `json:"public_base_url,omitempty"`
	WebhookEnabled     bool   `json:"webhook_enabled"`
	WebhookURL         string `json:"webhook_url,omitempty"`
	ClearWebhookURL    bool   `json:"clear_webhook_url,omitempty"`
	HasWebhookURL      bool   `json:"has_webhook_url,omitempty"`
	WebhookURLHint     string `json:"webhook_url_hint,omitempty"`
	WebhookSecret      string `json:"webhook_secret,omitempty"`
	ClearWebhookSecret bool   `json:"clear_webhook_secret,omitempty"`
	HasWebhookSecret   bool   `json:"has_webhook_secret,omitempty"`
	WebhookSecretHint  string `json:"webhook_secret_hint,omitempty"`
}

// NotificationOverviewStats exposes read-only subscription & schedule counts
// for the admin dashboard and integrations settings page.
type NotificationOverviewStats struct {
	SubscriptionsTotal int  `json:"subscriptions_total"`
	SchedulesTotal     int  `json:"schedules_total"`
	SchedulesEnabled   int  `json:"schedules_enabled"`
	SchedulesPaused    int  `json:"schedules_paused"`
	TelegramBotRunning bool `json:"telegram_bot_running"`
}

// NotificationSettingsView is the sanitized response for
// GET/PUT /v1/admin/settings/notifications.
type NotificationSettingsView struct {
	NotificationSettings
	Stats NotificationOverviewStats `json:"stats"`
}

// TestNotificationRequest triggers a test notification delivery (admin only).
type TestNotificationRequest struct {
	Channel       string `json:"channel,omitempty"` // "webhook" (default) or "telegram"
	WebhookURL    string `json:"webhook_url,omitempty"`
	WebhookSecret string `json:"webhook_secret,omitempty"`
	TelegramChat  int64  `json:"telegram_chat_id,omitempty"`
}

// TestNotificationResult reports the result of a test notification attempt.
type TestNotificationResult struct {
	OK         bool   `json:"ok"`
	Channel    string `json:"channel"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// WebhookPayload is the structured JSON body POSTed to the configured Webhook.
type WebhookPayload struct {
	Event            string                   `json:"event"`
	Timestamp        time.Time                `json:"timestamp"`
	TaskID           string                   `json:"task_id,omitempty"`
	ReportNumber     int64                    `json:"report_number,omitempty"`
	ReportURL        string                   `json:"report_url,omitempty"`
	GroupID          string                   `json:"group_id,omitempty"`
	SubscriptionID   string                   `json:"subscription_id,omitempty"`
	SubscriptionName string                   `json:"subscription_name,omitempty"`
	ScheduleID       string                   `json:"schedule_id,omitempty"`
	ScheduleName     string                   `json:"schedule_name,omitempty"`
	State            string                   `json:"state,omitempty"`
	Reasons          []string                 `json:"reasons,omitempty"`
	Paused           bool                     `json:"paused,omitempty"`
	PausedReason     string                   `json:"paused_reason,omitempty"`
	Summary          *SubscriptionLastSummary `json:"summary,omitempty"`
	Message          string                   `json:"message"`
}

func defaultNotificationSettings() NotificationSettings {
	return NotificationSettings{
		SchedulesEnabled:       true,
		MinCronIntervalMinutes: DefaultMinCronIntervalMinutes,
		MaxSchedulesPerUser:    DefaultMaxSchedulesPerUser,
		MaxSchedulesPerGroup:   DefaultMaxSchedulesPerGroup,
		MaxConsecutiveFailures: DefaultMaxConsecutiveFailures,
		TelegramEnabled:        true,
		WebhookEnabled:         false,
	}
}

func maskWebhookURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return maskSecret(raw)
	}
	if u.Path == "" || u.Path == "/" {
		if u.RawQuery != "" {
			return u.Scheme + "://" + u.Host + "/?••••"
		}
		return u.Scheme + "://" + u.Host
	}
	return u.Scheme + "://" + u.Host + "/••••"
}

func sanitizeNotificationSettings(s NotificationSettings) NotificationSettings {
	out := s
	out.HasWebhookURL = strings.TrimSpace(s.WebhookURL) != ""
	out.WebhookURLHint = maskWebhookURL(s.WebhookURL)
	out.WebhookURL = ""
	out.ClearWebhookURL = false

	out.HasWebhookSecret = strings.TrimSpace(s.WebhookSecret) != ""
	out.WebhookSecretHint = maskSecret(s.WebhookSecret)
	out.WebhookSecret = ""
	out.ClearWebhookSecret = false
	return out
}

// LoadNotificationSettings loads persisted notification & schedule governance
// settings, falling back to safe defaults when unset.
func (c *Controller) LoadNotificationSettings(ctx context.Context) NotificationSettings {
	cfg := defaultNotificationSettings()
	var stored NotificationSettings
	if ok, err := c.loadSettingJSON(ctx, notificationSettingsKey, &stored); err == nil && ok {
		cfg = stored
		if cfg.MinCronIntervalMinutes <= 0 {
			cfg.MinCronIntervalMinutes = DefaultMinCronIntervalMinutes
		}
		if cfg.MaxSchedulesPerUser < 0 {
			cfg.MaxSchedulesPerUser = DefaultMaxSchedulesPerUser
		}
		if cfg.MaxSchedulesPerGroup < 0 {
			cfg.MaxSchedulesPerGroup = DefaultMaxSchedulesPerGroup
		}
		if cfg.MaxConsecutiveFailures <= 0 {
			cfg.MaxConsecutiveFailures = DefaultMaxConsecutiveFailures
		}
	}
	return cfg
}

func (c *Controller) notificationOverviewStats(ctx context.Context) NotificationOverviewStats {
	stats := NotificationOverviewStats{
		TelegramBotRunning: c.hasTelegramNotifier(),
	}
	_ = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM subscriptions").Scan(&stats.SubscriptionsTotal)
	_ = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM schedules").Scan(&stats.SchedulesTotal)
	_ = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM schedules WHERE enabled=1").Scan(&stats.SchedulesEnabled)
	_ = c.store.reader().QueryRowContext(ctx, "SELECT count(*) FROM schedules WHERE enabled=0 AND paused_reason<>''").Scan(&stats.SchedulesPaused)
	return stats
}

// GetNotificationSettings returns sanitized notification & schedule governance
// settings plus overview statistics (admin only).
func (c *Controller) GetNotificationSettings(ctx context.Context, actor string) (NotificationSettingsView, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return NotificationSettingsView{}, err
	}
	cfg := c.LoadNotificationSettings(ctx)
	return NotificationSettingsView{
		NotificationSettings: sanitizeNotificationSettings(cfg),
		Stats:                c.notificationOverviewStats(ctx),
	}, nil
}

// SaveNotificationSettings validates and persists notification & schedule
// governance settings (admin only). Empty webhook URL/secret preserves existing
// stored credentials unless the corresponding clear flag is set.
func (c *Controller) SaveNotificationSettings(ctx context.Context, actor string, in NotificationSettings) (NotificationSettingsView, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return NotificationSettingsView{}, err
	}
	existing := c.LoadNotificationSettings(ctx)

	if in.MinCronIntervalMinutes <= 0 {
		in.MinCronIntervalMinutes = existing.MinCronIntervalMinutes
	}
	if in.MinCronIntervalMinutes < 1 || in.MinCronIntervalMinutes > 1440 {
		return NotificationSettingsView{}, requestError(CodeInvalid, "min_cron_interval_minutes must be between 1 and 1440")
	}
	if in.MaxSchedulesPerUser < 0 || in.MaxSchedulesPerUser > 200 {
		return NotificationSettingsView{}, requestError(CodeInvalid, "max_schedules_per_user must be between 0 and 200")
	}
	if in.MaxSchedulesPerGroup < 0 || in.MaxSchedulesPerGroup > 200 {
		return NotificationSettingsView{}, requestError(CodeInvalid, "max_schedules_per_group must be between 0 and 200")
	}
	if in.MaxConsecutiveFailures <= 0 {
		in.MaxConsecutiveFailures = existing.MaxConsecutiveFailures
	}
	if in.MaxConsecutiveFailures < 1 || in.MaxConsecutiveFailures > 20 {
		return NotificationSettingsView{}, requestError(CodeInvalid, "max_consecutive_failures must be between 1 and 20")
	}

	merged := NotificationSettings{
		SchedulesEnabled:       in.SchedulesEnabled,
		MinCronIntervalMinutes: in.MinCronIntervalMinutes,
		MaxSchedulesPerUser:    in.MaxSchedulesPerUser,
		MaxSchedulesPerGroup:   in.MaxSchedulesPerGroup,
		MaxConsecutiveFailures: in.MaxConsecutiveFailures,
		TelegramEnabled:        in.TelegramEnabled,
		PublicBaseURL:          strings.TrimRight(strings.TrimSpace(in.PublicBaseURL), "/"),
		WebhookEnabled:         in.WebhookEnabled,
		WebhookURL:             strings.TrimSpace(in.WebhookURL),
		WebhookSecret:          strings.TrimSpace(in.WebhookSecret),
	}
	if in.ClearWebhookURL {
		merged.WebhookURL = ""
	} else if merged.WebhookURL == "" {
		merged.WebhookURL = existing.WebhookURL
	}
	if in.ClearWebhookSecret {
		merged.WebhookSecret = ""
	} else if merged.WebhookSecret == "" {
		merged.WebhookSecret = existing.WebhookSecret
	}

	if merged.PublicBaseURL != "" {
		if err := validateHTTPURL(merged.PublicBaseURL); err != nil {
			return NotificationSettingsView{}, requestError(CodeInvalid, "invalid public_base_url: %s", err.Error())
		}
	}
	if merged.WebhookURL != "" {
		if err := validateHTTPURL(merged.WebhookURL); err != nil {
			return NotificationSettingsView{}, requestError(CodeInvalid, "invalid webhook_url: %s", err.Error())
		}
	}
	if merged.WebhookEnabled && merged.WebhookURL == "" {
		return NotificationSettingsView{}, requestError(CodeInvalid, "webhook_url is required when webhook is enabled")
	}

	if err := c.saveSettingJSON(ctx, actor, notificationSettingsKey, "settings.notifications", merged); err != nil {
		return NotificationSettingsView{}, err
	}
	return NotificationSettingsView{
		NotificationSettings: sanitizeNotificationSettings(merged),
		Stats:                c.notificationOverviewStats(ctx),
	}, nil
}

func validateHTTPURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("malformed URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("only http:// and https:// URLs are supported")
	}
	if strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("URL host is required")
	}
	return nil
}

// TestNotification sends a bounded synthetic test notification via Webhook or
// Telegram to verify connectivity and signature verification (admin only).
func (c *Controller) TestNotification(ctx context.Context, actor string, req TestNotificationRequest) (TestNotificationResult, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return TestNotificationResult{}, err
	}
	cfg := c.LoadNotificationSettings(ctx)
	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	if channel == "" {
		channel = "webhook"
	}

	switch channel {
	case "webhook":
		targetURL := strings.TrimSpace(req.WebhookURL)
		if targetURL == "" {
			targetURL = cfg.WebhookURL
		}
		if targetURL == "" {
			return TestNotificationResult{}, requestError(CodeInvalid, "webhook_url is not configured")
		}
		if err := validateHTTPURL(targetURL); err != nil {
			return TestNotificationResult{}, requestError(CodeInvalid, "invalid webhook_url: %s", err.Error())
		}
		secret := strings.TrimSpace(req.WebhookSecret)
		if secret == "" && strings.TrimSpace(req.WebhookURL) == "" {
			secret = cfg.WebhookSecret
		}
		payload := WebhookPayload{
			Event:     "webhook.test",
			Timestamp: c.now().UTC(),
			Message:   "Shione 定时巡检 Webhook 测试通知",
		}
		start := time.Now()
		statusCode, err := sendWebhookNotification(ctx, targetURL, secret, payload)
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			return TestNotificationResult{
				OK:         false,
				Channel:    "webhook",
				StatusCode: statusCode,
				LatencyMS:  elapsed,
				Error:      importer.Redact(err.Error()),
			}, nil
		}
		return TestNotificationResult{
			OK:         true,
			Channel:    "webhook",
			StatusCode: statusCode,
			LatencyMS:  elapsed,
		}, nil

	case "telegram":
		notifier := c.getTelegramNotifier()
		if notifier == nil {
			return TestNotificationResult{
				OK:      false,
				Channel: "telegram",
				Error:   "Telegram Bot 未运行",
			}, nil
		}
		chatID := req.TelegramChat
		if chatID == 0 {
			tgID, err := c.TelegramIDForActor(ctx, actor)
			if err != nil {
				return TestNotificationResult{}, requestError(CodeInvalid, "telegram_chat_id is required when admin has no bound Telegram account")
			}
			parsed, err := strconv.ParseInt(tgID, 10, 64)
			if err != nil || parsed == 0 {
				return TestNotificationResult{}, requestError(CodeInvalid, "invalid bound Telegram chat id")
			}
			chatID = parsed
		}
		start := time.Now()
		err := notifier.SendNotification(ctx, chatID, "🔔 Shione 定时巡检 Telegram 测试通知")
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			return TestNotificationResult{
				OK:        false,
				Channel:   "telegram",
				LatencyMS: elapsed,
				Error:     importer.Redact(err.Error()),
			}, nil
		}
		return TestNotificationResult{
			OK:        true,
			Channel:   "telegram",
			LatencyMS: elapsed,
		}, nil

	default:
		return TestNotificationResult{}, requestError(CodeInvalid, "unsupported notification channel %q", req.Channel)
	}
}

func sendWebhookNotification(ctx context.Context, targetURL, secret string, payload WebhookPayload) (int, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	reqCtx, cancel := context.WithTimeout(ctx, webhookTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "Shione-Notifier/1.0")
	if payload.Event != "" {
		req.Header.Set("X-Shione-Event", payload.Event)
	}
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		req.Header.Set("X-Shione-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := &http.Client{Timeout: webhookTimeout}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, fmt.Errorf("webhook returned HTTP %d", resp.StatusCode)
	}
	return resp.StatusCode, nil
}

// ---------------------------------------------------------------------------
// Task terminal observation hook & trend metrics aggregation

type terminalTaskSnapshot struct {
	TaskID         string
	ReportNumber   int64
	SubscriptionID string
	ScheduleID     string
	UserID         string
	GroupID        string
	State          model.TaskState
	FailureMessage string
	Ephemeral      bool
	UpdatedAt      time.Time
	Summary        SubscriptionLastSummary
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

func bandwidthMbps(v float64, unit model.Unit) float64 {
	if v <= 0 {
		return 0
	}
	if unit == model.UnitBytePerSec {
		return v * 8 / 1_000_000
	}
	return v
}

func computeSubscriptionSummary(rec *taskRecord, measurements []model.Measurement) SubscriptionLastSummary {
	summary := SubscriptionLastSummary{
		State:      rec.Task.State,
		NodesTotal: len(rec.Nodes),
	}
	if len(rec.Nodes) == 0 && len(measurements) == 0 {
		return summary
	}

	byNodeOK := make(map[string]bool, len(rec.Nodes))
	byNodeFail := make(map[string]bool, len(rec.Nodes))

	var (
		latSum, latMin float64
		latCount       int
		dlSum, dlPeak  float64
		dlCount        int
		ulSum, ulPeak  float64
		ulCount        int
		unlockByNode   = map[string]map[string]bool{}
	)

	for _, m := range measurements {
		if observationCompleted(m) {
			byNodeOK[m.NodeID] = true
		} else if m.Status != model.StatusSkipped && m.Status != model.StatusUnsupported {
			byNodeFail[m.NodeID] = true
		}

		// Latency: strictly ignore failed/timeout/0ms observations (R12).
		if (m.Kind == model.MetricLatency || m.Kind == model.MetricHTTP || m.ItemID == engine.ItemTCPPing || m.ItemID == engine.ItemHTTP) &&
			m.Status == model.StatusSuccess && m.HasValue && m.Value > 0 {
			latSum += m.Value
			latCount++
			if latMin == 0 || m.Value < latMin {
				latMin = m.Value
			}
		}

		// Download bandwidth (Mbps).
		if (m.Kind == model.MetricDownload || m.ItemID == engine.ItemDownload) &&
			m.Status == model.StatusSuccess && m.HasValue && m.Value > 0 {
			avg := bandwidthMbps(m.Value, m.Unit)
			if avg > 0 {
				dlSum += avg
				dlCount++
				if avg > dlPeak {
					dlPeak = avg
				}
			}
			if m.Stats != nil && m.Stats.Peak > 0 {
				pk := bandwidthMbps(m.Stats.Peak, m.Unit)
				if pk > dlPeak {
					dlPeak = pk
				}
			}
		}

		// Upload bandwidth (Mbps).
		if (m.Kind == model.MetricUpload || m.ItemID == engine.ItemUpload) &&
			m.Status == model.StatusSuccess && m.HasValue && m.Value > 0 {
			avg := bandwidthMbps(m.Value, m.Unit)
			if avg > 0 {
				ulSum += avg
				ulCount++
				if avg > ulPeak {
					ulPeak = avg
				}
			}
			if m.Stats != nil && m.Stats.Peak > 0 {
				pk := bandwidthMbps(m.Stats.Peak, m.Unit)
				if pk > ulPeak {
					ulPeak = pk
				}
			}
		}

		// Service unlock hits.
		if (m.Kind == model.MetricService || strings.HasPrefix(m.ItemID, "service.")) &&
			(m.Status == model.StatusSuccess || m.Status == model.StatusPartial) {
			if unlockByNode[m.ItemID] == nil {
				unlockByNode[m.ItemID] = map[string]bool{}
			}
			unlockByNode[m.ItemID][m.NodeID] = true
		}
	}

	for _, n := range rec.Nodes {
		if byNodeFail[n.InstanceID] {
			summary.NodesFailed++
		} else if byNodeOK[n.InstanceID] {
			summary.NodesHealthy++
		} else {
			summary.NodesFailed++
		}
	}
	if summary.NodesTotal > 0 {
		summary.PassRate = round2(float64(summary.NodesHealthy) * 100 / float64(summary.NodesTotal))
	}
	if latCount > 0 {
		summary.AvgLatencyMS = round2(latSum / float64(latCount))
		summary.MinLatencyMS = round2(latMin)
	}
	if dlCount > 0 {
		summary.AvgDownloadMbps = round2(dlSum / float64(dlCount))
		summary.PeakDownloadMbps = round2(dlPeak)
	}
	if ulCount > 0 {
		summary.AvgUploadMbps = round2(ulSum / float64(ulCount))
		summary.PeakUploadMbps = round2(ulPeak)
	}
	if len(unlockByNode) > 0 {
		summary.UnlockSummary = make(map[string]int, len(unlockByNode))
		totalHits := 0
		for itemID, nodes := range unlockByNode {
			summary.UnlockSummary[itemID] = len(nodes)
			totalHits += len(nodes)
		}
		summary.UnlockHits = totalHits
	}
	return summary
}

func (c *Controller) buildTerminalTaskSnapshot(rec *taskRecord, measurements []model.Measurement, ephemeral bool) *terminalTaskSnapshot {
	if rec == nil || (rec.SubscriptionID == "" && rec.ScheduleID == "") {
		return nil
	}
	failMsg := ""
	if rec.Task.Failure != nil {
		failMsg = importer.Redact(rec.Task.Failure.Message)
	}
	return &terminalTaskSnapshot{
		TaskID:         rec.Task.ID,
		ReportNumber:   rec.ReportNumber,
		SubscriptionID: rec.SubscriptionID,
		ScheduleID:     rec.ScheduleID,
		UserID:         rec.Task.UserID,
		GroupID:        rec.GroupID,
		State:          rec.Task.State,
		FailureMessage: failMsg,
		Ephemeral:      ephemeral,
		UpdatedAt:      rec.Task.UpdatedAt,
		Summary:        computeSubscriptionSummary(rec, measurements),
	}
}

// dispatchTerminalObservation schedules handleTaskTerminal outside any task
// lock. In production (AutoDispatch=true), it executes on a tracked goroutine
// with a bounded timeout so receipt ingestion never blocks on network I/O. In
// deterministic test mode (AutoDispatch=false), it runs synchronously so tests
// observe updated summaries, trends, and alerts immediately.
func (c *Controller) dispatchTerminalObservation(ctx context.Context, snap *terminalTaskSnapshot) {
	if snap == nil || snap.TaskID == "" {
		return
	}
	if _, loaded := c.terminalObserved.LoadOrStore(snap.TaskID, true); loaded {
		return
	}
	if !c.cfg.AutoDispatch {
		c.handleTaskTerminal(ctx, snap)
		return
	}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		runCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		c.handleTaskTerminal(runCtx, snap)
	}()
}

// handleTaskTerminal updates subscription health summaries, records trend
// points (skipped under zero-retention / ephemeral mode), updates schedule
// consecutive failure counters & circuit breaker, and dispatches alerts.
func (c *Controller) handleTaskTerminal(ctx context.Context, snap *terminalTaskSnapshot) {
	if snap == nil {
		return
	}
	now := snap.UpdatedAt
	if now.IsZero() {
		now = c.now()
	}
	zeroRetention := snap.Ephemeral || c.RetentionDays(ctx) == 0

	// 1. Update subscription health summary & persist trend point.
	if snap.SubscriptionID != "" {
		summaryJSON, _ := json.Marshal(snap.Summary)
		_, _ = c.store.db.ExecContext(ctx,
			"UPDATE subscriptions SET last_task_id=?, last_run_at=?, last_summary_json=?, updated_at=? WHERE id=?",
			snap.TaskID, now.UnixNano(), string(summaryJSON), now.UnixNano(), snap.SubscriptionID,
		)
		if !zeroRetention && snap.State != model.TaskCanceled {
			unlockJSON := "{}"
			if len(snap.Summary.UnlockSummary) > 0 {
				if raw, err := json.Marshal(snap.Summary.UnlockSummary); err == nil {
					unlockJSON = string(raw)
				}
			}
			_, _ = c.store.db.ExecContext(ctx, `INSERT INTO subscription_metrics(
				subscription_id, schedule_id, task_id, group_id, user_id, recorded_at, state,
				nodes_total, nodes_healthy, nodes_failed, pass_rate,
				avg_latency_ms, min_latency_ms, avg_download_mbps, peak_download_mbps,
				avg_upload_mbps, peak_upload_mbps, unlock_hits, unlock_summary_json
			) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				snap.SubscriptionID, snap.ScheduleID, snap.TaskID, snap.GroupID, snap.UserID, now.UnixNano(), string(snap.State),
				snap.Summary.NodesTotal, snap.Summary.NodesHealthy, snap.Summary.NodesFailed, snap.Summary.PassRate,
				snap.Summary.AvgLatencyMS, snap.Summary.MinLatencyMS, snap.Summary.AvgDownloadMbps, snap.Summary.PeakDownloadMbps,
				snap.Summary.AvgUploadMbps, snap.Summary.PeakUploadMbps, snap.Summary.UnlockHits, unlockJSON,
			)
		}
	}

	// 2. Update schedule state, circuit breaker & anomaly alerting.
	if snap.ScheduleID == "" {
		return
	}
	sc, err := c.loadSchedule(ctx, snap.ScheduleID)
	if err != nil {
		return
	}
	settings := c.LoadNotificationSettings(ctx)
	maxFailures := settings.MaxConsecutiveFailures
	if maxFailures <= 0 {
		maxFailures = DefaultMaxConsecutiveFailures
	}

	var (
		trippedBreaker bool
		pausedReason   = sc.PausedReason
		failures       = sc.ConsecutiveFailures
		enabledInt     = 0
	)
	if sc.Enabled {
		enabledInt = 1
	}

	switch snap.State {
	case model.TaskCompleted, model.TaskPartial:
		failures = 0
		if sc.Enabled {
			pausedReason = ""
		}
	case model.TaskFailed:
		failures++
		if sc.Enabled && failures >= maxFailures {
			enabledInt = 0
			trippedBreaker = true
			reason := snap.FailureMessage
			if reason == "" {
				reason = "任务执行失败"
			}
			pausedReason = fmt.Sprintf("连续失败 %d 次，已自动暂停：%s", failures, reason)
		}
	case model.TaskCanceled:
		// Manual cancellation neither resets nor trips the circuit breaker.
	}

	_, _ = c.store.db.ExecContext(ctx, `UPDATE schedules
		SET enabled=?, consecutive_failures=?, paused_reason=?, last_run_at=?, last_task_id=?, last_status=?, updated_at=?
		WHERE id=?`,
		enabledInt, failures, pausedReason, now.UnixNano(), snap.TaskID, string(snap.State), now.UnixNano(), sc.ID,
	)

	if snap.State == model.TaskCanceled {
		return
	}

	reasons := evaluateAlertThresholds(sc.AlertConfig, snap)
	if len(reasons) == 0 && !trippedBreaker {
		return
	}
	sc.ConsecutiveFailures = failures
	sc.PausedReason = pausedReason
	if trippedBreaker {
		sc.Enabled = false
	}
	c.deliverScheduleNotification(ctx, sc, settings, snap, reasons, trippedBreaker, pausedReason)
}

func evaluateAlertThresholds(cfg AlertConfig, snap *terminalTaskSnapshot) []string {
	if !cfg.Enabled || snap == nil {
		return nil
	}
	var reasons []string
	if cfg.AlertOnAllFailed && (snap.State == model.TaskFailed || (snap.Summary.NodesTotal > 0 && snap.Summary.NodesHealthy == 0)) {
		reasons = append(reasons, "全部节点检测失败")
	}
	if cfg.MinPassRate > 0 && snap.Summary.PassRate < cfg.MinPassRate {
		reasons = append(reasons, fmt.Sprintf("可用率 %.1f%% 低于阈值 %.1f%%", snap.Summary.PassRate, cfg.MinPassRate))
	}
	if cfg.MaxMinLatencyMS > 0 {
		if snap.Summary.MinLatencyMS <= 0 {
			reasons = append(reasons, fmt.Sprintf("无有效延迟样本（阈值 %.0f ms）", cfg.MaxMinLatencyMS))
		} else if snap.Summary.MinLatencyMS > cfg.MaxMinLatencyMS {
			reasons = append(reasons, fmt.Sprintf("最低延迟 %.1f ms 超过阈值 %.0f ms", snap.Summary.MinLatencyMS, cfg.MaxMinLatencyMS))
		}
	}
	for _, itemID := range cfg.RequiredUnlocks {
		if snap.Summary.UnlockSummary[itemID] <= 0 {
			reasons = append(reasons, fmt.Sprintf("必解锁项 %s 未命中", itemID))
		}
	}
	return reasons
}

func (c *Controller) buildReportURL(settings NotificationSettings, taskID string) string {
	base := strings.TrimRight(strings.TrimSpace(settings.PublicBaseURL), "/")
	if base == "" || taskID == "" {
		return ""
	}
	return base + "/#task/" + taskID
}

func (c *Controller) dispatchScheduleCircuitBreakerAlert(ctx context.Context, sc Schedule, settings NotificationSettings, pausedReason string) {
	c.deliverScheduleNotification(ctx, sc, settings, nil, []string{pausedReason}, true, pausedReason)
}

func (c *Controller) deliverScheduleNotification(ctx context.Context, sc Schedule, settings NotificationSettings, snap *terminalTaskSnapshot, reasons []string, paused bool, pausedReason string) {
	event := "schedule.alert"
	if paused {
		event = "schedule.paused"
	}

	subName := sc.SubscriptionName
	if subName == "" {
		subName = sc.SubscriptionID
	}
	var taskID string
	var reportNum int64
	var stateStr string
	var summaryPtr *SubscriptionLastSummary
	if snap != nil {
		taskID = snap.TaskID
		reportNum = snap.ReportNumber
		stateStr = string(snap.State)
		s := snap.Summary
		summaryPtr = &s
	}
	reportURL := c.buildReportURL(settings, taskID)

	var lines []string
	if paused {
		lines = append(lines, fmt.Sprintf("⚠️ 定时巡检已自动暂停：%s", sc.Name))
	} else {
		lines = append(lines, fmt.Sprintf("🚨 定时巡检异常告警：%s", sc.Name))
	}
	lines = append(lines, fmt.Sprintf("订阅源：%s", subName))
	if snap != nil {
		metricLine := fmt.Sprintf("状态：%s · 可用：%d/%d (%.1f%%)", snap.State, snap.Summary.NodesHealthy, snap.Summary.NodesTotal, snap.Summary.PassRate)
		if snap.Summary.MinLatencyMS > 0 {
			metricLine += fmt.Sprintf(" · 最低延迟 %.0fms", snap.Summary.MinLatencyMS)
		}
		if snap.Summary.PeakDownloadMbps > 0 {
			metricLine += fmt.Sprintf(" · 峰值 %.1fMbps", snap.Summary.PeakDownloadMbps)
		}
		lines = append(lines, metricLine)
	}
	if len(reasons) > 0 {
		lines = append(lines, "触发原因："+strings.Join(reasons, "；"))
	}
	if paused && pausedReason != "" {
		lines = append(lines, "熔断说明："+pausedReason)
	}
	if reportURL != "" {
		lines = append(lines, "报告链接："+reportURL)
	}
	message := strings.Join(lines, "\n")

	// Circuit-breaker pause alerts also notify Telegram/Webhook when configured
	// on the schedule even if threshold alerting was disabled.
	sendTG := settings.TelegramEnabled && (sc.AlertConfig.NotifyTelegram || paused)
	sendWH := settings.WebhookEnabled && strings.TrimSpace(settings.WebhookURL) != "" && (sc.AlertConfig.NotifyWebhook || paused)

	if sendTG {
		if notifier := c.getTelegramNotifier(); notifier != nil {
			if chatID := c.resolveScheduleTelegramChat(ctx, sc); chatID != 0 {
				_ = notifier.SendNotification(ctx, chatID, message)
			}
		}
	}

	if sendWH {
		payload := WebhookPayload{
			Event:            event,
			Timestamp:        c.now().UTC(),
			TaskID:           taskID,
			ReportNumber:     reportNum,
			ReportURL:        reportURL,
			GroupID:          sc.GroupID,
			SubscriptionID:   sc.SubscriptionID,
			SubscriptionName: subName,
			ScheduleID:       sc.ID,
			ScheduleName:     sc.Name,
			State:            stateStr,
			Reasons:          reasons,
			Paused:           paused,
			PausedReason:     pausedReason,
			Summary:          summaryPtr,
			Message:          message,
		}
		_, _ = sendWebhookNotification(ctx, settings.WebhookURL, settings.WebhookSecret, payload)
	}
}

func (c *Controller) resolveScheduleTelegramChat(ctx context.Context, sc Schedule) int64 {
	if sc.AlertConfig.TelegramChatID != 0 {
		if err := c.validateScheduleTelegramChatID(ctx, sc.UserID, sc.GroupID, sc.AlertConfig.TelegramChatID); err != nil {
			return 0
		}
		return sc.AlertConfig.TelegramChatID
	}
	if sc.GroupID != "" {
		if gid, err := strconv.ParseInt(sc.GroupID, 10, 64); err == nil && gid < 0 {
			return gid
		}
	}
	if tgID, err := c.TelegramIDForActor(ctx, sc.UserID); err == nil {
		if uid, err := strconv.ParseInt(tgID, 10, 64); err == nil && uid != 0 {
			return uid
		}
	}
	return 0
}

// ---------------------------------------------------------------------------
// Admin HTTP routes for notification & schedule governance settings

func (s *Server) notificationRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/admin/settings/notifications", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.actorID(r)
		if !ok {
			writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
			return
		}
		res, err := s.ctrl.GetNotificationSettings(r.Context(), actor)
		identityResponse(w, res, err)
	})
	mux.HandleFunc("PUT /v1/admin/settings/notifications", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.actorID(r)
		if !ok {
			writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
			return
		}
		var req NotificationSettings
		if !decode(w, r, &req) {
			return
		}
		res, err := s.ctrl.SaveNotificationSettings(r.Context(), actor, req)
		identityResponse(w, res, err)
	})
	mux.HandleFunc("POST /v1/admin/settings/notifications/test", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.actorID(r)
		if !ok {
			writeError(w, &RequestError{Code: CodeUnauthorized, Message: "authentication required"})
			return
		}
		var req TestNotificationRequest
		if !decodeOptional(w, r, &req) {
			return
		}
		res, err := s.ctrl.TestNotification(r.Context(), actor, req)
		identityResponse(w, res, err)
	})
}
