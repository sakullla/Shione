package control

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	SubSourceURL        = "url"
	SubSourceShareLinks = "share_links"
	SubSourceNativeYAML = "native_yaml"

	maxSubscriptionSourceBytes = 16 << 20 // 16 MiB
	maxSubscriptionNameRunes   = 100
	maxSubscriptionNoteRunes   = 500
	maxSubscriptionTags        = 20
	maxSubscriptionTagRunes    = 32

	subscriptionCipherDomain = "shione-subscription-source-v1"
)

// SubscriptionLastSummary stores the condensed health summary of the latest
// completed task associated with a subscription.
type SubscriptionLastSummary struct {
	State            model.TaskState `json:"state"`
	NodesTotal       int             `json:"nodes_total"`
	NodesHealthy     int             `json:"nodes_healthy"`
	NodesFailed      int             `json:"nodes_failed"`
	PassRate         float64         `json:"pass_rate"`
	AvgLatencyMS     float64         `json:"avg_latency_ms,omitempty"`
	MinLatencyMS     float64         `json:"min_latency_ms,omitempty"`
	AvgDownloadMbps  float64         `json:"avg_download_mbps,omitempty"`
	PeakDownloadMbps float64         `json:"peak_download_mbps,omitempty"`
	AvgUploadMbps    float64         `json:"avg_upload_mbps,omitempty"`
	PeakUploadMbps   float64         `json:"peak_upload_mbps,omitempty"`
	UnlockHits       int             `json:"unlock_hits,omitempty"`
	UnlockSummary    map[string]int  `json:"unlock_summary,omitempty"`
}

// Subscription is a saved personal or group proxy node source. Raw source
// content is AES-256-GCM encrypted at rest and never returned by list APIs.
type Subscription struct {
	ID               string                      `json:"id"`
	UserID           string                      `json:"user_id"`
	GroupID          string                      `json:"group_id,omitempty"`
	Name             string                      `json:"name"`
	Note             string                      `json:"note,omitempty"`
	Tags             []string                    `json:"tags"`
	SourceKind       string                      `json:"source_kind"`
	SourcePreview    string                      `json:"source_preview"`
	Source           string                      `json:"source,omitempty"`
	DefaultRuleID    string                      `json:"default_rule_id,omitempty"`
	DefaultPresetID  string                      `json:"default_preset_id,omitempty"`
	DefaultItems     []string                    `json:"default_items,omitempty"`
	DefaultBackends  []string                    `json:"default_backends,omitempty"`
	SubInfo          *model.SubscriptionUserInfo `json:"sub_info,omitempty"`
	SubInfoUpdatedAt *time.Time                  `json:"sub_info_updated_at,omitempty"`
	LastTaskID       string                      `json:"last_task_id,omitempty"`
	LastRunAt        *time.Time                  `json:"last_run_at,omitempty"`
	LastSummary      *SubscriptionLastSummary    `json:"last_summary,omitempty"`
	ScheduleCount    int                         `json:"schedule_count,omitempty"`
	CanEdit          bool                        `json:"can_edit"`
	CreatedAt        time.Time                   `json:"created_at"`
	UpdatedAt        time.Time                   `json:"updated_at"`
}

// SubscriptionInput creates or updates a subscription library entry.
type SubscriptionInput struct {
	GroupID         string   `json:"group_id,omitempty"`
	Name            string   `json:"name"`
	Note            string   `json:"note,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	SourceKind      string   `json:"source_kind"`
	Source          string   `json:"source,omitempty"`
	DefaultRuleID   string   `json:"default_rule_id,omitempty"`
	DefaultPresetID string   `json:"default_preset_id,omitempty"`
	DefaultItems    []string `json:"default_items,omitempty"`
	DefaultBackends []string `json:"default_backends,omitempty"`
}

// SubscriptionListResponse is returned by GET /v1/subscriptions.
type SubscriptionListResponse struct {
	Subscriptions []Subscription `json:"subscriptions"`
	CanManage     bool           `json:"can_manage"`
	ZeroRetention bool           `json:"zero_retention"`
	RetentionDays int            `json:"retention_days"`
}

// SubscriptionRefreshResponse is returned by POST /v1/subscriptions/{id}/refresh-info.
type SubscriptionRefreshResponse struct {
	Available    bool         `json:"available"`
	Subscription Subscription `json:"subscription"`
	Message      string       `json:"message,omitempty"`
}

// SubscriptionRunRequest optionally overrides execution settings for
// POST /v1/subscriptions/{id}/run.
type SubscriptionRunRequest struct {
	Backends     []string            `json:"backends,omitempty"`
	Items        []string            `json:"items,omitempty"`
	RuleID       string              `json:"rule_id,omitempty"`
	PresetID     string              `json:"preset_id,omitempty"`
	Filter       *model.Filter       `json:"filter,omitempty"`
	Params       *Params             `json:"params,omitempty"`
	PerNodeLimit *model.PayloadBytes `json:"per_node_limit,omitempty"`
	Ephemeral    bool                `json:"ephemeral,omitempty"`
	Direct       *bool               `json:"direct,omitempty"`
}

// SubscriptionMetricPoint is one persisted historical trend data point.
type SubscriptionMetricPoint struct {
	ID               int64           `json:"id"`
	SubscriptionID   string          `json:"subscription_id"`
	ScheduleID       string          `json:"schedule_id,omitempty"`
	TaskID           string          `json:"task_id,omitempty"`
	RecordedAt       time.Time       `json:"recorded_at"`
	State            model.TaskState `json:"state"`
	NodesTotal       int             `json:"nodes_total"`
	NodesHealthy     int             `json:"nodes_healthy"`
	NodesFailed      int             `json:"nodes_failed"`
	PassRate         float64         `json:"pass_rate"`
	AvgLatencyMS     float64         `json:"avg_latency_ms"`
	MinLatencyMS     float64         `json:"min_latency_ms"`
	AvgDownloadMbps  float64         `json:"avg_download_mbps"`
	PeakDownloadMbps float64         `json:"peak_download_mbps"`
	AvgUploadMbps    float64         `json:"avg_upload_mbps"`
	PeakUploadMbps   float64         `json:"peak_upload_mbps"`
	UnlockHits       int             `json:"unlock_hits"`
	UnlockSummary    map[string]int  `json:"unlock_summary,omitempty"`
}

// SubscriptionTrendsResponse is returned by GET /v1/subscriptions/{id}/trends.
type SubscriptionTrendsResponse struct {
	SubscriptionID string                    `json:"subscription_id"`
	Window         string                    `json:"window"`
	ZeroRetention  bool                      `json:"zero_retention"`
	RetentionDays  int                       `json:"retention_days"`
	Points         []SubscriptionMetricPoint `json:"points"`
}

// ---------------------------------------------------------------------------
// AES-256-GCM at-rest encryption derived from control_secrets.node_key

func (c *Controller) subscriptionCipherKey(ctx context.Context) ([]byte, error) {
	var nodeKey []byte
	if err := c.store.reader().QueryRowContext(ctx, "SELECT node_key FROM control_secrets WHERE id=1").Scan(&nodeKey); err != nil {
		return nil, fmt.Errorf("control: load node key: %w", err)
	}
	if len(nodeKey) == 0 {
		return nil, errors.New("control: empty node key")
	}
	mac := hmac.New(sha256.New, nodeKey)
	mac.Write([]byte(subscriptionCipherDomain))
	return mac.Sum(nil), nil
}

func (c *Controller) encryptSubscriptionSource(ctx context.Context, plaintext string) ([]byte, error) {
	key, err := c.subscriptionCipherKey(ctx)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return sealed, nil
}

func (c *Controller) decryptSubscriptionSource(ctx context.Context, ciphertext []byte) (string, error) {
	key, err := c.subscriptionCipherKey(ctx)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonceSize := gcm.NonceSize()
	if len(ciphertext) < nonceSize+gcm.Overhead() {
		return "", errors.New("control: corrupted subscription ciphertext")
	}
	plain, err := gcm.Open(nil, ciphertext[:nonceSize], ciphertext[nonceSize:], nil)
	if err != nil {
		return "", fmt.Errorf("control: decrypt subscription source: %w", err)
	}
	return string(plain), nil
}

func normalizeSubscriptionSourceKind(raw, source string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case SubSourceURL, string(model.InputSubscriptionURL):
		return SubSourceURL, nil
	case SubSourceShareLinks:
		return SubSourceShareLinks, nil
	case SubSourceNativeYAML, string(model.InputClashMeta), string(model.InputBase64File):
		return SubSourceNativeYAML, nil
	case "", string(model.InputAuto):
		trimmed := strings.TrimSpace(source)
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			if !strings.Contains(trimmed, "\n") {
				return SubSourceURL, nil
			}
		}
		if strings.Contains(trimmed, "proxies:") {
			return SubSourceNativeYAML, nil
		}
		return SubSourceShareLinks, nil
	default:
		return "", requestError(CodeInvalid, "unsupported subscription source_kind %q", raw)
	}
}

func subscriptionInputKind(sourceKind string) model.InputKind {
	switch sourceKind {
	case SubSourceURL:
		return model.InputSubscriptionURL
	case SubSourceShareLinks:
		return model.InputShareLinks
	case SubSourceNativeYAML:
		return model.InputNativeYAML
	default:
		return model.InputAuto
	}
}

// buildSubscriptionPreview produces a credential-free summary for list views.
// It never includes query strings, tokens, passwords, or raw node endpoints.
func buildSubscriptionPreview(sourceKind, source string) string {
	trimmed := strings.TrimSpace(source)
	switch sourceKind {
	case SubSourceURL:
		host := importer.HostRef(trimmed)
		if host == "" {
			return "订阅链接"
		}
		return host
	case SubSourceShareLinks:
		lines := 0
		protos := map[string]int{}
		for _, line := range strings.Split(trimmed, "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			lines++
			if scheme, _, ok := strings.Cut(line, "://"); ok {
				s := strings.ToLower(strings.TrimSpace(scheme))
				if len(s) > 0 && len(s) <= 16 {
					protos[s]++
				}
			}
		}
		if len(protos) > 0 {
			keys := make([]string, 0, len(protos))
			for k := range protos {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			if len(keys) > 3 {
				keys = append(keys[:3], "...")
			}
			return fmt.Sprintf("%s · %d 条链接", strings.Join(keys, "/"), lines)
		}
		if lines <= 1 && len(trimmed) > 0 {
			return fmt.Sprintf("分享文本 (%s)", formatBytePreview(len(trimmed)))
		}
		return fmt.Sprintf("%d 条分享链接", lines)
	case SubSourceNativeYAML:
		return fmt.Sprintf("YAML 配置 (%s)", formatBytePreview(len(trimmed)))
	default:
		return formatBytePreview(len(trimmed))
	}
}

func formatBytePreview(n int) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1024*1024 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.2f MiB", float64(n)/(1024*1024))
}

func normalizeSubscriptionTags(tags []string) ([]string, error) {
	if len(tags) == 0 {
		return []string{}, nil
	}
	out := make([]string, 0, len(tags))
	seen := make(map[string]bool, len(tags))
	for _, raw := range tags {
		tag := strings.TrimSpace(raw)
		if tag == "" {
			continue
		}
		if len([]rune(tag)) > maxSubscriptionTagRunes {
			return nil, requestError(CodeInvalid, "subscription tag exceeds %d characters", maxSubscriptionTagRunes)
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
		if len(out) > maxSubscriptionTags {
			return nil, requestError(CodeInvalid, "at most %d tags are allowed", maxSubscriptionTags)
		}
	}
	return out, nil
}

func validateSubscriptionSource(sourceKind, source string) error {
	if strings.TrimSpace(source) == "" {
		return requestError(CodeInvalid, "subscription source is required")
	}
	if len(source) > maxSubscriptionSourceBytes {
		return requestError(CodeInvalid, "subscription source exceeds 16 MiB limit")
	}
	if sourceKind == SubSourceURL {
		u, err := url.Parse(strings.TrimSpace(source))
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return requestError(CodeInvalid, "subscription URL must be a valid http:// or https:// address")
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Store helpers

type subscriptionRow struct {
	sub    Subscription
	cipher []byte
}

const subscriptionSelect = `SELECT s.id, s.user_id, s.group_id, s.name, s.note, s.tags_json,
	s.source_kind, s.source_cipher, s.source_preview,
	s.default_rule_id, s.default_preset_id, s.default_items_json, s.default_backends_json,
	s.sub_info_json, s.sub_info_updated_at,
	s.last_task_id, s.last_run_at, s.last_summary_json,
	s.created_at, s.updated_at,
	(SELECT count(*) FROM schedules sc WHERE sc.subscription_id = s.id)
FROM subscriptions s`

func scanSubscriptionRow(row interface{ Scan(...any) error }) (subscriptionRow, error) {
	var (
		r                                 subscriptionRow
		tagsJSON, itemsJSON, backendsJSON string
		subInfoJSON, lastSummaryJSON      string
		subInfoAt, lastRunAt              int64
		createdAt, updatedAt              int64
	)
	err := row.Scan(
		&r.sub.ID, &r.sub.UserID, &r.sub.GroupID, &r.sub.Name, &r.sub.Note, &tagsJSON,
		&r.sub.SourceKind, &r.cipher, &r.sub.SourcePreview,
		&r.sub.DefaultRuleID, &r.sub.DefaultPresetID, &itemsJSON, &backendsJSON,
		&subInfoJSON, &subInfoAt,
		&r.sub.LastTaskID, &lastRunAt, &lastSummaryJSON,
		&createdAt, &updatedAt, &r.sub.ScheduleCount,
	)
	if err != nil {
		return subscriptionRow{}, err
	}
	r.sub.Tags = []string{}
	if strings.TrimSpace(tagsJSON) != "" {
		_ = json.Unmarshal([]byte(tagsJSON), &r.sub.Tags)
	}
	if r.sub.Tags == nil {
		r.sub.Tags = []string{}
	}
	if strings.TrimSpace(itemsJSON) != "" {
		_ = json.Unmarshal([]byte(itemsJSON), &r.sub.DefaultItems)
	}
	if strings.TrimSpace(backendsJSON) != "" {
		_ = json.Unmarshal([]byte(backendsJSON), &r.sub.DefaultBackends)
	}
	if strings.TrimSpace(subInfoJSON) != "" {
		var info model.SubscriptionUserInfo
		if json.Unmarshal([]byte(subInfoJSON), &info) == nil {
			r.sub.SubInfo = &info
		}
	}
	if subInfoAt > 0 {
		t := time.Unix(0, subInfoAt)
		r.sub.SubInfoUpdatedAt = &t
	}
	if lastRunAt > 0 {
		t := time.Unix(0, lastRunAt)
		r.sub.LastRunAt = &t
	}
	if strings.TrimSpace(lastSummaryJSON) != "" {
		var summary SubscriptionLastSummary
		if json.Unmarshal([]byte(lastSummaryJSON), &summary) == nil {
			r.sub.LastSummary = &summary
		}
	}
	r.sub.CreatedAt = time.Unix(0, createdAt)
	r.sub.UpdatedAt = time.Unix(0, updatedAt)
	return r, nil
}

func (c *Controller) loadSubscriptionRow(ctx context.Context, id string) (subscriptionRow, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return subscriptionRow{}, requestError(CodeInvalid, "subscription id is required")
	}
	r, err := scanSubscriptionRow(c.store.reader().QueryRowContext(ctx, subscriptionSelect+" WHERE s.id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return subscriptionRow{}, notFound("subscription " + id)
	}
	return r, err
}

// authorizeSubscription checks strict personal-creator vs group-admin/member
// isolation. Personal subscriptions are visible and editable ONLY by their
// creator. Group subscriptions are visible to authorized group members and
// editable ONLY by group/instance administrators.
func (c *Controller) authorizeSubscription(ctx context.Context, actor, id string, requireEdit bool) (subscriptionRow, string, Group, bool, error) {
	row, err := c.loadSubscriptionRow(ctx, id)
	if err != nil {
		return subscriptionRow{}, "", Group{}, false, err
	}
	if row.sub.GroupID == "" {
		u, err := c.requireAuthorized(actor)
		if err != nil {
			return subscriptionRow{}, "", Group{}, false, err
		}
		if row.sub.UserID != u.ID {
			return subscriptionRow{}, "", Group{}, false, requestError(CodeForbidden, "subscription belongs to another user")
		}
		return row, u.ID, Group{}, true, nil
	}
	canonical, g, isAdmin, err := c.scopeActorWithRole(ctx, actor, row.sub.GroupID, requireEdit)
	if err != nil {
		return subscriptionRow{}, "", Group{}, false, err
	}
	return row, canonical, g, isAdmin, nil
}

// ---------------------------------------------------------------------------
// Controller API methods

// ListSubscriptions returns sanitized subscriptions for a personal or group scope.
// Plaintext source content is never returned.
func (c *Controller) ListSubscriptions(ctx context.Context, actor, groupID, query, tag string) (SubscriptionListResponse, error) {
	groupID = strings.TrimSpace(groupID)
	canonical, _, isAdmin, err := c.scopeActorWithRole(ctx, actor, groupID, false)
	if err != nil {
		return SubscriptionListResponse{}, err
	}
	canManage := true
	if groupID != "" {
		canManage = isAdmin
	}

	var (
		sqlQuery string
		args     []any
	)
	if groupID == "" {
		sqlQuery = subscriptionSelect + " WHERE s.group_id = '' AND s.user_id = ? ORDER BY s.updated_at DESC"
		args = []any{canonical}
	} else {
		sqlQuery = subscriptionSelect + " WHERE s.group_id = ? ORDER BY s.updated_at DESC"
		args = []any{groupID}
	}
	rows, err := c.store.reader().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return SubscriptionListResponse{}, err
	}
	defer rows.Close()

	qLower := strings.ToLower(strings.TrimSpace(query))
	tagLower := strings.ToLower(strings.TrimSpace(tag))
	list := make([]Subscription, 0)
	for rows.Next() {
		r, err := scanSubscriptionRow(rows)
		if err != nil {
			return SubscriptionListResponse{}, err
		}
		r.sub.Source = "" // Never include plaintext source in list views.
		r.sub.CanEdit = canManage
		if qLower != "" {
			matched := strings.Contains(strings.ToLower(r.sub.Name), qLower) ||
				strings.Contains(strings.ToLower(r.sub.Note), qLower) ||
				strings.Contains(strings.ToLower(r.sub.SourcePreview), qLower)
			if !matched {
				for _, t := range r.sub.Tags {
					if strings.Contains(strings.ToLower(t), qLower) {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}
		if tagLower != "" {
			matched := false
			for _, t := range r.sub.Tags {
				if strings.ToLower(t) == tagLower {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		list = append(list, r.sub)
	}
	if err := rows.Err(); err != nil {
		return SubscriptionListResponse{}, err
	}
	days := c.RetentionDays(ctx)
	return SubscriptionListResponse{
		Subscriptions: list,
		CanManage:     canManage,
		ZeroRetention: days == 0,
		RetentionDays: days,
	}, nil
}

// GetSubscription returns one subscription. includeSource=true decrypts the
// source ONLY for authorized editors (personal creator or group/instance admin).
func (c *Controller) GetSubscription(ctx context.Context, actor, id string, includeSource bool) (Subscription, error) {
	row, _, _, canEdit, err := c.authorizeSubscription(ctx, actor, id, false)
	if err != nil {
		return Subscription{}, err
	}
	row.sub.CanEdit = canEdit
	if includeSource {
		if !canEdit {
			return Subscription{}, requestError(CodeForbidden, "only administrators may view raw group subscription source")
		}
		plain, err := c.decryptSubscriptionSource(ctx, row.cipher)
		if err != nil {
			return Subscription{}, err
		}
		row.sub.Source = plain
	}
	return row.sub, nil
}

// CreateSubscription validates, encrypts and persists a new subscription.
func (c *Controller) CreateSubscription(ctx context.Context, actor string, in SubscriptionInput) (Subscription, error) {
	groupID := strings.TrimSpace(in.GroupID)
	canonical, g, err := c.scopeActor(ctx, actor, groupID, groupID != "")
	if err != nil {
		return Subscription{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Subscription{}, requestError(CodeInvalid, "subscription name is required")
	}
	if len([]rune(name)) > maxSubscriptionNameRunes {
		return Subscription{}, requestError(CodeInvalid, "subscription name exceeds %d characters", maxSubscriptionNameRunes)
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > maxSubscriptionNoteRunes {
		return Subscription{}, requestError(CodeInvalid, "subscription note exceeds %d characters", maxSubscriptionNoteRunes)
	}
	tags, err := normalizeSubscriptionTags(in.Tags)
	if err != nil {
		return Subscription{}, err
	}
	sourceKind, err := normalizeSubscriptionSourceKind(in.SourceKind, in.Source)
	if err != nil {
		return Subscription{}, err
	}
	if err := validateSubscriptionSource(sourceKind, in.Source); err != nil {
		return Subscription{}, err
	}
	defaultBackends, err := c.validateOptionalScopedBackends(ctx, canonical, g, in.DefaultBackends)
	if err != nil {
		return Subscription{}, err
	}
	defaultRuleID := strings.TrimSpace(in.DefaultRuleID)
	if defaultRuleID != "" {
		if err := c.validateSubscriptionRuleScope(ctx, canonical, groupID, defaultRuleID); err != nil {
			return Subscription{}, err
		}
	}
	defaultItems := cleanStringList(in.DefaultItems)
	defaultPresetID := strings.TrimSpace(in.DefaultPresetID)

	if err := c.checkDuplicateSubscriptionName(ctx, canonical, groupID, name, ""); err != nil {
		return Subscription{}, err
	}

	cipherBlob, err := c.encryptSubscriptionSource(ctx, in.Source)
	if err != nil {
		return Subscription{}, err
	}
	preview := buildSubscriptionPreview(sourceKind, in.Source)
	tagsJSON, _ := json.Marshal(tags)
	itemsJSON, _ := json.Marshal(nonNilStrings(defaultItems))
	backendsJSON, _ := json.Marshal(nonNilStrings(defaultBackends))

	now := c.now()
	id := newID("sub")
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Subscription{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO subscriptions(
		id, user_id, group_id, name, note, tags_json,
		source_kind, source_cipher, source_preview,
		default_rule_id, default_preset_id, default_items_json, default_backends_json,
		created_at, updated_at
	) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, canonical, groupID, name, note, string(tagsJSON),
		sourceKind, cipherBlob, preview,
		defaultRuleID, defaultPresetID, string(itemsJSON), string(backendsJSON),
		now.UnixNano(), now.UnixNano(),
	); err != nil {
		return Subscription{}, err
	}
	if groupID != "" {
		if err := auditIdentity(tx, now.UnixNano(), canonical, groupID, "subscription.create", id); err != nil {
			return Subscription{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Subscription{}, err
	}
	row, err := c.loadSubscriptionRow(ctx, id)
	if err != nil {
		return Subscription{}, err
	}
	row.sub.CanEdit = true
	return row.sub, nil
}

// UpdateSubscription updates metadata and optionally replaces the encrypted source.
func (c *Controller) UpdateSubscription(ctx context.Context, actor, id string, in SubscriptionInput) (Subscription, error) {
	existing, canonical, g, _, err := c.authorizeSubscription(ctx, actor, id, true)
	if err != nil {
		return Subscription{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Subscription{}, requestError(CodeInvalid, "subscription name is required")
	}
	if len([]rune(name)) > maxSubscriptionNameRunes {
		return Subscription{}, requestError(CodeInvalid, "subscription name exceeds %d characters", maxSubscriptionNameRunes)
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > maxSubscriptionNoteRunes {
		return Subscription{}, requestError(CodeInvalid, "subscription note exceeds %d characters", maxSubscriptionNoteRunes)
	}
	tags, err := normalizeSubscriptionTags(in.Tags)
	if err != nil {
		return Subscription{}, err
	}
	if err := c.checkDuplicateSubscriptionName(ctx, canonical, existing.sub.GroupID, name, existing.sub.ID); err != nil {
		return Subscription{}, err
	}

	sourceKind := existing.sub.SourceKind
	cipherBlob := existing.cipher
	preview := existing.sub.SourcePreview
	if strings.TrimSpace(in.Source) != "" {
		sourceKind, err = normalizeSubscriptionSourceKind(in.SourceKind, in.Source)
		if err != nil {
			return Subscription{}, err
		}
		if err := validateSubscriptionSource(sourceKind, in.Source); err != nil {
			return Subscription{}, err
		}
		cipherBlob, err = c.encryptSubscriptionSource(ctx, in.Source)
		if err != nil {
			return Subscription{}, err
		}
		preview = buildSubscriptionPreview(sourceKind, in.Source)
	}

	defaultBackends, err := c.validateOptionalScopedBackends(ctx, canonical, g, in.DefaultBackends)
	if err != nil {
		return Subscription{}, err
	}
	defaultRuleID := strings.TrimSpace(in.DefaultRuleID)
	if defaultRuleID != "" {
		if err := c.validateSubscriptionRuleScope(ctx, canonical, existing.sub.GroupID, defaultRuleID); err != nil {
			return Subscription{}, err
		}
	}
	defaultItems := cleanStringList(in.DefaultItems)
	defaultPresetID := strings.TrimSpace(in.DefaultPresetID)

	tagsJSON, _ := json.Marshal(tags)
	itemsJSON, _ := json.Marshal(nonNilStrings(defaultItems))
	backendsJSON, _ := json.Marshal(nonNilStrings(defaultBackends))
	now := c.now()

	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return Subscription{}, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE subscriptions SET
		name=?, note=?, tags_json=?, source_kind=?, source_cipher=?, source_preview=?,
		default_rule_id=?, default_preset_id=?, default_items_json=?, default_backends_json=?,
		updated_at=?
		WHERE id=?`,
		name, note, string(tagsJSON), sourceKind, cipherBlob, preview,
		defaultRuleID, defaultPresetID, string(itemsJSON), string(backendsJSON),
		now.UnixNano(), existing.sub.ID,
	); err != nil {
		return Subscription{}, err
	}
	if existing.sub.GroupID != "" {
		if err := auditIdentity(tx, now.UnixNano(), canonical, existing.sub.GroupID, "subscription.update", existing.sub.ID); err != nil {
			return Subscription{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Subscription{}, err
	}
	row, err := c.loadSubscriptionRow(ctx, existing.sub.ID)
	if err != nil {
		return Subscription{}, err
	}
	row.sub.CanEdit = true
	return row.sub, nil
}

// DeleteSubscription removes a subscription (and cascades its schedules and
// trend points) while preserving already-created historical tasks intact.
func (c *Controller) DeleteSubscription(ctx context.Context, actor, id string) error {
	existing, canonical, _, _, err := c.authorizeSubscription(ctx, actor, id, true)
	if err != nil {
		return err
	}
	now := c.now()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM subscriptions WHERE id = ?", existing.sub.ID); err != nil {
		return err
	}
	if existing.sub.GroupID != "" {
		if err := auditIdentity(tx, now.UnixNano(), canonical, existing.sub.GroupID, "subscription.delete", existing.sub.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// RefreshSubscriptionInfo fetches Subscription-Userinfo for a URL subscription
// and caches the sanitized traffic/expiration summary. Non-URL sources or
// missing headers return gracefully without failing the subscription record.
func (c *Controller) RefreshSubscriptionInfo(ctx context.Context, actor, id string) (SubscriptionRefreshResponse, error) {
	existing, _, _, canEdit, err := c.authorizeSubscription(ctx, actor, id, true)
	if err != nil {
		return SubscriptionRefreshResponse{}, err
	}
	existing.sub.CanEdit = canEdit
	if existing.sub.SourceKind != SubSourceURL {
		return SubscriptionRefreshResponse{
			Available:    false,
			Subscription: existing.sub,
			Message:      "仅订阅链接支持查询流量与到期信息",
		}, nil
	}
	rawURL, err := c.decryptSubscriptionSource(ctx, existing.cipher)
	if err != nil {
		return SubscriptionRefreshResponse{}, err
	}
	imp := importer.New(importer.Options{SubStore: c.currentSubStore(), Fetch: c.cfg.Fetch})
	info, fetchErr := imp.FetchSubInfo(ctx, strings.TrimSpace(rawURL))
	if fetchErr != nil {
		return SubscriptionRefreshResponse{
			Available:    false,
			Subscription: existing.sub,
			Message:      importer.Redact(fetchErr.Error()),
		}, nil
	}
	now := c.now()
	if info == nil {
		if _, err := c.store.db.ExecContext(ctx, "UPDATE subscriptions SET sub_info_updated_at=? WHERE id=?", now.UnixNano(), existing.sub.ID); err != nil {
			return SubscriptionRefreshResponse{}, err
		}
		row, err := c.loadSubscriptionRow(ctx, existing.sub.ID)
		if err != nil {
			return SubscriptionRefreshResponse{}, err
		}
		row.sub.CanEdit = canEdit
		return SubscriptionRefreshResponse{
			Available:    false,
			Subscription: row.sub,
			Message:      "该订阅未提供流量信息",
		}, nil
	}
	rawInfo, err := json.Marshal(info)
	if err != nil {
		return SubscriptionRefreshResponse{}, err
	}
	if _, err := c.store.db.ExecContext(ctx,
		"UPDATE subscriptions SET sub_info_json=?, sub_info_updated_at=?, updated_at=? WHERE id=?",
		string(rawInfo), now.UnixNano(), now.UnixNano(), existing.sub.ID,
	); err != nil {
		return SubscriptionRefreshResponse{}, err
	}
	row, err := c.loadSubscriptionRow(ctx, existing.sub.ID)
	if err != nil {
		return SubscriptionRefreshResponse{}, err
	}
	row.sub.CanEdit = canEdit
	return SubscriptionRefreshResponse{
		Available:    true,
		Subscription: row.sub,
	}, nil
}

// RunSubscription decrypts the saved subscription source and submits a task
// linked to this subscription through the standard admission & quota pipeline.
func (c *Controller) RunSubscription(ctx context.Context, actor, id string, req SubscriptionRunRequest) (model.TaskStatus, error) {
	existing, canonical, g, _, err := c.authorizeSubscription(ctx, actor, id, false)
	if err != nil {
		return model.TaskStatus{}, err
	}
	plainSource, err := c.decryptSubscriptionSource(ctx, existing.cipher)
	if err != nil {
		return model.TaskStatus{}, err
	}
	ruleID := strings.TrimSpace(req.RuleID)
	if ruleID == "" {
		ruleID = existing.sub.DefaultRuleID
	}
	backends := cleanStringList(req.Backends)
	items := cleanStringList(req.Items)
	var filter model.Filter
	var params *Params
	perNodeLimit := req.PerNodeLimit

	if ruleID != "" {
		rule, rErr := c.visibleRule(ctx, canonical, ruleID)
		if rErr != nil {
			// If a stored default rule was deleted or is no longer accessible, only fail if explicitly requested.
			if strings.TrimSpace(req.RuleID) != "" {
				return model.TaskStatus{}, rErr
			}
			ruleID = ""
		} else {
			if len(backends) == 0 {
				backends = rule.Backends
			}
			if len(items) == 0 {
				items = rule.Items
			}
			filter = rule.Filter
			p := rule.Params
			params = &p
			if perNodeLimit == nil {
				perNodeLimit = rule.PerNodeLimit
			}
		}
	}
	if len(backends) == 0 && len(existing.sub.DefaultBackends) > 0 {
		backends = existing.sub.DefaultBackends
	}
	if len(items) == 0 {
		if len(existing.sub.DefaultItems) > 0 {
			items = existing.sub.DefaultItems
		} else {
			presetID := strings.TrimSpace(req.PresetID)
			if presetID == "" {
				presetID = existing.sub.DefaultPresetID
			}
			if presetID != "" {
				resolvedItems, sortBy := c.resolveQuickPresetItems(ctx, canonical, existing.sub.GroupID, g, backends, presetID)
				if len(resolvedItems) > 0 {
					items = resolvedItems
					if sortBy != "" {
						if params == nil {
							params = &Params{}
						}
						if params.SortBy == "" {
							params.SortBy = sortBy
						}
					}
				}
			}
		}
	}
	if req.Filter != nil {
		filter = *req.Filter
	}
	if req.Params != nil {
		p := *req.Params
		params = &p
	}

	direct := true
	if req.Direct != nil {
		direct = *req.Direct
	}
	submitReq := SubmitRequest{
		GroupID:        existing.sub.GroupID,
		PerNodeLimit:   perNodeLimit,
		Input:          InputRequest{Kind: subscriptionInputKind(existing.sub.SourceKind), Value: plainSource},
		Filter:         filter,
		Items:          items,
		Backends:       backends,
		Params:         params,
		RuleID:         ruleID,
		SubscriptionID: existing.sub.ID,
		Ephemeral:      req.Ephemeral,
		Direct:         direct,
	}
	runCtx := withTrustedSubscriptionRun(ctx, existing.sub.ID)
	return c.submitDirectWithNodes(runCtx, canonical, submitReq, "", false, nil, nil, nil)
}

type trustedSubscriptionRunKey struct{}

// withTrustedSubscriptionRun marks a server-initiated subscription execution
// (RunSubscription or RetestWithOptions preserving an existing task's
// SubscriptionID) bound to the exact subscription ID so drafts.go can permit
// non-admin group members to run protected group subscriptions without
// allowing untrusted client requests to attach arbitrary tasks to them.
func withTrustedSubscriptionRun(ctx context.Context, subscriptionID string) context.Context {
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" {
		return ctx
	}
	return context.WithValue(ctx, trustedSubscriptionRunKey{}, subscriptionID)
}

func isTrustedSubscriptionRun(ctx context.Context, subscriptionID string) bool {
	if ctx == nil {
		return false
	}
	subscriptionID = strings.TrimSpace(subscriptionID)
	if subscriptionID == "" {
		return false
	}
	v, _ := ctx.Value(trustedSubscriptionRunKey{}).(string)
	return v == subscriptionID
}

func (c *Controller) resolveQuickPresetItems(ctx context.Context, actor, groupID string, g Group, backends []string, presetID string) ([]string, string) {
	admin := c.actorIsAdmin(ctx, actor)
	ids := backends
	if len(ids) == 0 && groupID != "" {
		ids = g.Policy.Backends
	}
	sel, _, err := c.buildVisibleSelection(ctx, nil, ids, admin)
	if err != nil {
		return nil, ""
	}
	for _, p := range c.buildQuickPresets(sel.Offered) {
		if strings.EqualFold(p.ID, presetID) {
			return p.Items, p.SortBy
		}
	}
	return nil, ""
}

// SubscriptionTrends returns historical metric points for a subscription within
// the requested time window (7d, 30d, 90d, or all).
func (c *Controller) SubscriptionTrends(ctx context.Context, actor, id, window string) (SubscriptionTrendsResponse, error) {
	row, _, _, _, err := c.authorizeSubscription(ctx, actor, id, false)
	if err != nil {
		return SubscriptionTrendsResponse{}, err
	}
	days := c.RetentionDays(ctx)
	window = strings.ToLower(strings.TrimSpace(window))
	if window == "" {
		window = "30d"
	}
	var since int64
	now := c.now()
	switch window {
	case "7d":
		since = now.Add(-7 * 24 * time.Hour).UnixNano()
	case "30d":
		since = now.Add(-30 * 24 * time.Hour).UnixNano()
	case "90d":
		since = now.Add(-90 * 24 * time.Hour).UnixNano()
	case "all":
		since = 0
	default:
		return SubscriptionTrendsResponse{}, requestError(CodeInvalid, "window must be one of 7d, 30d, 90d, all")
	}

	if days == 0 {
		return SubscriptionTrendsResponse{
			SubscriptionID: row.sub.ID,
			Window:         window,
			ZeroRetention:  true,
			RetentionDays:  0,
			Points:         []SubscriptionMetricPoint{},
		}, nil
	}

	sqlQuery := `SELECT id, subscription_id, schedule_id, task_id, recorded_at, state,
		nodes_total, nodes_healthy, nodes_failed, pass_rate,
		avg_latency_ms, min_latency_ms, avg_download_mbps, peak_download_mbps,
		avg_upload_mbps, peak_upload_mbps, unlock_hits, unlock_summary_json
		FROM subscription_metrics WHERE subscription_id = ?`
	args := []any{row.sub.ID}
	if since > 0 {
		sqlQuery += " AND recorded_at >= ?"
		args = append(args, since)
	}
	sqlQuery += " ORDER BY recorded_at ASC LIMIT 500"
	rows, err := c.store.reader().QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return SubscriptionTrendsResponse{}, err
	}
	defer rows.Close()

	points := make([]SubscriptionMetricPoint, 0)
	for rows.Next() {
		var (
			pt         SubscriptionMetricPoint
			recordedAt int64
			state      string
			unlockJSON string
		)
		if err := rows.Scan(
			&pt.ID, &pt.SubscriptionID, &pt.ScheduleID, &pt.TaskID, &recordedAt, &state,
			&pt.NodesTotal, &pt.NodesHealthy, &pt.NodesFailed, &pt.PassRate,
			&pt.AvgLatencyMS, &pt.MinLatencyMS, &pt.AvgDownloadMbps, &pt.PeakDownloadMbps,
			&pt.AvgUploadMbps, &pt.PeakUploadMbps, &pt.UnlockHits, &unlockJSON,
		); err != nil {
			return SubscriptionTrendsResponse{}, err
		}
		pt.RecordedAt = time.Unix(0, recordedAt)
		pt.State = model.TaskState(state)
		if strings.TrimSpace(unlockJSON) != "" && unlockJSON != "{}" {
			_ = json.Unmarshal([]byte(unlockJSON), &pt.UnlockSummary)
		}
		points = append(points, pt)
	}
	if err := rows.Err(); err != nil {
		return SubscriptionTrendsResponse{}, err
	}
	return SubscriptionTrendsResponse{
		SubscriptionID: row.sub.ID,
		Window:         window,
		ZeroRetention:  false,
		RetentionDays:  days,
		Points:         points,
	}, nil
}

func (c *Controller) validateOptionalScopedBackends(ctx context.Context, actor string, g Group, ids []string) ([]string, error) {
	cleaned := cleanStringList(ids)
	if len(cleaned) == 0 {
		return []string{}, nil
	}
	return c.authorizeBackends(ctx, actor, g, cleaned)
}

func (c *Controller) validateSubscriptionRuleScope(ctx context.Context, actor, groupID, ruleID string) error {
	rule, err := c.store.loadRule(ruleID)
	if err != nil {
		return err
	}
	if rule.GroupID != groupID {
		return requestError(CodeForbidden, "rule belongs to a different space")
	}
	if groupID == "" && rule.OwnerID != actor && !c.actorIsAdmin(ctx, actor) {
		return requestError(CodeForbidden, "rule belongs to another user")
	}
	return nil
}

func (c *Controller) checkDuplicateSubscriptionName(ctx context.Context, userID, groupID, name, excludeID string) error {
	var exists bool
	var err error
	if groupID == "" {
		err = c.store.reader().QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM subscriptions WHERE group_id='' AND user_id=? AND LOWER(name)=LOWER(?) AND id<>?)",
			userID, name, excludeID).Scan(&exists)
	} else {
		err = c.store.reader().QueryRowContext(ctx,
			"SELECT EXISTS(SELECT 1 FROM subscriptions WHERE group_id=? AND LOWER(name)=LOWER(?) AND id<>?)",
			groupID, name, excludeID).Scan(&exists)
	}
	if err != nil {
		return err
	}
	if exists {
		return requestError(CodeConflict, "a subscription with this name already exists in this space")
	}
	return nil
}

// ---------------------------------------------------------------------------
// HTTP routes for subscriptions

func (s *Server) subscriptionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		q := r.URL.Query()
		res, err := s.ctrl.ListSubscriptions(r.Context(), actor, q.Get("group_id"), q.Get("q"), q.Get("tag"))
		identityResponse(w, res, err)
	})
	mux.HandleFunc("POST /v1/subscriptions", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req SubscriptionInput
		if !decode(w, r, &req) {
			return
		}
		sub, err := s.ctrl.CreateSubscription(r.Context(), actor, req)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, sub)
	})
	mux.HandleFunc("GET /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		inc := r.URL.Query().Get("include_source")
		includeSource := inc == "1" || strings.EqualFold(inc, "true")
		sub, err := s.ctrl.GetSubscription(r.Context(), actor, r.PathValue("id"), includeSource)
		identityResponse(w, sub, err)
	})
	mux.HandleFunc("PUT /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req SubscriptionInput
		if !decode(w, r, &req) {
			return
		}
		sub, err := s.ctrl.UpdateSubscription(r.Context(), actor, r.PathValue("id"), req)
		identityResponse(w, sub, err)
	})
	mux.HandleFunc("DELETE /v1/subscriptions/{id}", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		err := s.ctrl.DeleteSubscription(r.Context(), actor, r.PathValue("id"))
		identityResponse(w, map[string]bool{"deleted": err == nil}, err)
	})
	mux.HandleFunc("POST /v1/subscriptions/{id}/refresh-info", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		res, err := s.ctrl.RefreshSubscriptionInfo(r.Context(), actor, r.PathValue("id"))
		identityResponse(w, res, err)
	})
	mux.HandleFunc("POST /v1/subscriptions/{id}/run", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		var req SubscriptionRunRequest
		if !decodeOptional(w, r, &req) {
			return
		}
		st, err := s.ctrl.RunSubscription(r.Context(), actor, r.PathValue("id"), req)
		if err != nil {
			writeError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusCreated, st)
	})
	mux.HandleFunc("GET /v1/subscriptions/{id}/trends", func(w http.ResponseWriter, r *http.Request) {
		actor, ok := s.identityActor(w, r)
		if !ok {
			return
		}
		res, err := s.ctrl.SubscriptionTrends(r.Context(), actor, r.PathValue("id"), r.URL.Query().Get("window"))
		identityResponse(w, res, err)
	})
}
