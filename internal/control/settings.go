package control

import (
	"context"
	"crypto/x509"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/buildinfo"
	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
	"github.com/tideecho/tideecho/internal/worker"
)

// TargetSpec is the clean JSON representation of one detection target managed via Web.
type TargetSpec struct {
	Purpose    string `json:"purpose"`
	URL        string `json:"url"`
	SizeBytes  int64  `json:"size_bytes,omitempty"`
	Match      string `json:"match,omitempty"`
	Service    string `json:"service,omitempty"`
	ItemID     string `json:"item_id,omitempty"`
	HTTPHeader string `json:"http_header,omitempty"`
}

// TargetPreset groups curated public detection targets so an administrator can
// review every URL and apply them in one click during onboarding or settings.
type TargetPreset struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Targets     []TargetSpec `json:"targets"`
}

// TargetPresets returns the built-in curated target presets. Nothing is active
// until the administrator explicitly enables or saves it.
func TargetPresets() []TargetPreset {
	return []TargetPreset{
		{
			ID:          "basic",
			Name:        "基础连通性与出口归属",
			Description: "包含延迟探测、出口 IP/地区归属与 DNS 地区检测（经节点解析随机子域名，由 EDNS 回显服务给出节点实际使用的解析器），轻量低流量",
			Targets: []TargetSpec{
				{Purpose: "latency", URL: "https://www.gstatic.com/generate_204"},
				{Purpose: "exit_echo", URL: "https://www.cloudflare.com/cdn-cgi/trace"},
				{Purpose: "dns", URL: engine.DefaultDNSEchoURL},
			},
		},
		{
			ID:          "bandwidth",
			Name:        "带宽测速（下载与上传）",
			Description: "使用 Cloudflare 公共测速端点按指定时长持续采样下载与上传吞吐",
			Targets: []TargetSpec{
				{Purpose: "download", URL: cloudflareDownloadURL},
				{Purpose: "upload", URL: cloudflareUploadURL},
			},
		},
		{
			ID:          "streaming",
			Name:        "常见流媒体与 AI 服务解锁",
			Description: "Netflix、YouTube、Disney+、ChatGPT、OpenAI、Claude、Copilot、TikTok、Spotify、Bilibili、Viu 轻量 HTTP/API 解锁探测",
			Targets: []TargetSpec{
				{Purpose: "service", Service: "netflix", URL: "https://www.netflix.com/title/81280792"},
				{Purpose: "service", Service: "youtube", URL: "https://www.youtube.com/premium"},
				{Purpose: "service", Service: "disney", URL: "https://www.disneyplus.com/"},
				{Purpose: "service", Service: "chatgpt", URL: "https://chatgpt.com/"},
				{Purpose: "service", Service: "openai", URL: "https://api.openai.com/v1/models"},
				{Purpose: "service", Service: "claude", URL: "https://claude.ai/login"},
				{Purpose: "service", Service: "copilot", URL: "https://copilot.microsoft.com/"},
				{Purpose: "service", Service: "tiktok", URL: "https://www.tiktok.com/"},
				{Purpose: "service", Service: "spotify", URL: "https://open.spotify.com/"},
				{Purpose: "service", Service: "bilibili", URL: "https://api.bilibili.com/x/web-interface/zone"},
				{Purpose: "service", Service: "viu", URL: "https://www.viu.com/"},
			},
		},
		{
			ID:          "quality_nat",
			Name:        "IP 质量与 UDP NAT 探测",
			Description: "使用公开免 Key STUN 服务器探测 UDP NAT 类型（Full Cone / Restricted / Symmetric）与免 Key IP 质量接口（my.ippure.com 主源 + ip-api.com 备源，自动回退），需管理员审查并启用后生效",
			Targets: []TargetSpec{
				{Purpose: "udp_echo", URL: "stun://stun.miwifi.com:3478"},
				{Purpose: "udp_echo", URL: "stun://stun.syncthing.net:3478"},
				{Purpose: "ip_risk", URL: "https://my.ippure.com/v1/info"},
				{Purpose: "ip_risk", URL: "http://ip-api.com/json/?fields=status,countryCode,isp,org,as,mobile,proxy,hosting"},
			},
		},
	}
}

func mergePresetAndCustomTargets(presetIDs []string, custom []TargetSpec) ([]TargetSpec, error) {
	byID := map[string]TargetPreset{}
	for _, p := range TargetPresets() {
		byID[p.ID] = p
	}
	var out []TargetSpec
	seen := map[string]bool{}
	add := func(t TargetSpec) {
		key := strings.ToLower(strings.TrimSpace(t.Purpose)) + "|" + strings.ToLower(strings.TrimSpace(t.Service)) + "|" + strings.ToLower(strings.TrimSpace(t.ItemID)) + "|" + strings.TrimSpace(t.URL)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, t)
	}
	for _, id := range presetIDs {
		p, ok := byID[strings.TrimSpace(id)]
		if !ok {
			return nil, requestError(CodeInvalid, "unknown target preset %q", id)
		}
		for _, t := range p.Targets {
			add(t)
		}
	}
	for _, t := range custom {
		add(t)
	}
	return out, nil
}

func toEngineTargets(in []TargetSpec) ([]engine.Target, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]engine.Target, 0, len(in))
	for i, raw := range in {
		var t engine.Target
		switch strings.ToLower(strings.TrimSpace(raw.Purpose)) {
		case "latency":
			t.Purpose = engine.PurposeLatency
		case "download":
			t.Purpose = engine.PurposeDownload
		case "upload":
			t.Purpose = engine.PurposeUpload
		case "entry_echo":
			t.Purpose = engine.PurposeEntryEcho
		case "exit_echo_v4":
			t.Purpose = engine.PurposeExitV4
		case "exit_echo_v6":
			t.Purpose = engine.PurposeExitV6
		case "exit_echo":
			t.Purpose = engine.PurposeExitEcho
		case "udp_echo":
			t.Purpose = engine.PurposeUDPEcho
		case "dns":
			t.Purpose = engine.PurposeDNS
		case "ip_risk":
			t.Purpose = engine.PurposeIPRisk
		case "speedtest":
			t.Purpose = engine.PurposeSpeedtest
		case "ssh":
			t.Purpose = engine.PurposeSSH
		case "service":
			t.Purpose = engine.PurposeService
			if strings.TrimSpace(raw.Service) == "" && strings.TrimSpace(raw.ItemID) == "" {
				return nil, requestError(CodeInvalid, "target #%d: service target requires service or item_id", i+1)
			}
		default:
			return nil, requestError(CodeInvalid, "target #%d: unknown purpose %q", i+1, raw.Purpose)
		}
		t.URL = strings.TrimSpace(raw.URL)
		t.SizeBytes = raw.SizeBytes
		t.Match = raw.Match
		t.Service = strings.TrimSpace(raw.Service)
		t.ItemID = strings.TrimSpace(raw.ItemID)
		t.HTTPHeader = raw.HTTPHeader
		out = append(out, t)
	}
	for _, problem := range engine.ValidateTargets(out) {
		return nil, requestError(CodeInvalid, "%s", problem.Error())
	}
	return out, nil
}

func fromEngineTargets(in []engine.Target) []TargetSpec {
	if len(in) == 0 {
		return []TargetSpec{}
	}
	out := make([]TargetSpec, 0, len(in))
	for _, t := range in {
		out = append(out, TargetSpec{
			Purpose:    string(t.Purpose),
			URL:        t.URL,
			SizeBytes:  t.SizeBytes,
			Match:      t.Match,
			Service:    t.Service,
			ItemID:     t.ItemID,
			HTTPHeader: t.HTTPHeader,
		})
	}
	return out
}

// SubStoreSettings is the persisted Sub-Store configuration managed via Web.
type SubStoreSettings struct {
	BaseURL          string `json:"base_url"`
	Target           string `json:"target"`
	SubscriptionName string `json:"subscription_name"`
	ConvertContent   bool   `json:"convert_content"`
	TimeoutSeconds   int    `json:"timeout_seconds"`
}

// TelegramSettings is the persisted Telegram Bot configuration managed via Web.
type TelegramSettings struct {
	Token              string `json:"token,omitempty"`
	ClearToken         bool   `json:"clear_token,omitempty"`
	HasToken           bool   `json:"has_token,omitempty"`
	TokenHint          string `json:"token_hint,omitempty"`
	Username           string `json:"username"`
	MiniAppName        string `json:"mini_app_name"`
	BaseURL            string `json:"base_url"`
	FileBaseURL        string `json:"file_base_url"`
	PageSize           int    `json:"page_size"`
	UploadKiBPerSecond int    `json:"upload_kib_per_second"`
	DisableAutoReport  bool   `json:"disable_auto_report"`
}

// CompatReverseTarget configures one outbound msr-v1 reverse connection from
// this Shione instance to an upstream koipy or Shione reverse listener.
// Plaintext Token, BuildToken, CAPEM, and CAFile are never returned to clients.
type CompatReverseTarget struct {
	ID                 string `json:"id"`
	URL                string `json:"url"`
	Token              string `json:"token,omitempty"`
	ClearToken         bool   `json:"clear_token,omitempty"`
	HasToken           bool   `json:"has_token,omitempty"`
	TokenHint          string `json:"token_hint,omitempty"`
	BuildToken         string `json:"build_token,omitempty"`
	ClearBuildToken    bool   `json:"clear_build_token,omitempty"`
	HasBuildToken      bool   `json:"has_build_token,omitempty"`
	BuildTokenHint     string `json:"build_token_hint,omitempty"`
	SkipCertVerify     bool   `json:"skip_cert_verify,omitempty"`
	CAFile             string `json:"ca_file,omitempty"`
	CAPEM              string `json:"ca_pem,omitempty"`
	ClearCA            bool   `json:"clear_ca,omitempty"`
	HasCA              bool   `json:"has_ca,omitempty"`
	UploadEnabled      bool   `json:"upload_enabled,omitempty"`
	MaxConcurrentNodes int    `json:"max_concurrent_nodes,omitempty"`
	PoolSize           int    `json:"pool_size,omitempty"`
	BackendID          string `json:"backend_id,omitempty"`
	Version            string `json:"version,omitempty"`
	Enabled            bool   `json:"enabled"`
}

// CompatSettings is the persisted MiaoSpeed compat configuration (forward WSS
// listener plus optional outbound msr-v1 reverse client targets).
type CompatSettings struct {
	Enabled            bool                  `json:"enabled"`
	Listen             string                `json:"listen"`
	Path               string                `json:"path"`
	Token              string                `json:"token,omitempty"`
	ClearToken         bool                  `json:"clear_token,omitempty"`
	HasToken           bool                  `json:"has_token,omitempty"`
	TokenHint          string                `json:"token_hint,omitempty"`
	BuildToken         string                `json:"build_token,omitempty"`
	ClearBuildToken    bool                  `json:"clear_build_token,omitempty"`
	HasBuildToken      bool                  `json:"has_build_token,omitempty"`
	BuildTokenHint     string                `json:"build_token_hint,omitempty"`
	UploadEnabled      bool                  `json:"upload_enabled"`
	MaxConcurrentNodes int                   `json:"max_concurrent_nodes,omitempty"`
	BackendID          string                `json:"backend_id"`
	Version            string                `json:"version"`
	ReverseTargets     []CompatReverseTarget `json:"reverse_targets,omitempty"`
}

// RuntimeStatus reports live status of dynamically managed components.
type RuntimeStatus struct {
	TelegramRunning bool                         `json:"telegram_running"`
	TelegramError   string                       `json:"telegram_error,omitempty"`
	CompatRunning   bool                         `json:"compat_running"`
	CompatURL       string                       `json:"compat_url,omitempty"`
	CompatError     string                       `json:"compat_error,omitempty"`
	CompatReverse   []compat.ReverseClientStatus `json:"compat_reverse,omitempty"`
}

// KoipyReverseStatus reports live msr-v1 reverse pool state for one Koipy slave.
type KoipyReverseStatus struct {
	Connected        bool
	ControlConnected bool
	ActiveSessions   int
}

// KoipyReverseStatusProvider is an optional extension of SettingsApplier that
// exposes live reverse session counts and control-channel connectivity.
type KoipyReverseStatusProvider interface {
	KoipyReverseStatus(id string) KoipyReverseStatus
}

func (c *Controller) koipyReverseStatus(applier SettingsApplier, id string) KoipyReverseStatus {
	if applier == nil {
		return KoipyReverseStatus{}
	}
	if p, ok := applier.(KoipyReverseStatusProvider); ok {
		return p.KoipyReverseStatus(id)
	}
	if applier.KoipyReverseConnected(id) {
		return KoipyReverseStatus{Connected: true, ActiveSessions: 1}
	}
	return KoipyReverseStatus{}
}

// SettingsApplier lets the integration host apply Web-saved runtime settings
// live without restarting the process.
type SettingsApplier interface {
	ApplyTelegram(ctx context.Context, cfg TelegramSettings) error
	ApplyCompat(ctx context.Context, cfg CompatSettings) error
	ApplyRemoteTokens(tokens map[string]string)
	ApplyKoipySlaves(slaves map[string]KoipySlaveRecord) error
	KoipyReverseHandler(id string) http.Handler
	KoipyReverseConnected(id string) bool
	StaticKoipySlaves() map[string]KoipySlaveRecord
	RuntimeStatus() RuntimeStatus
	DefaultTelegram() TelegramSettings
	DefaultCompat() CompatSettings
}

// SetSettingsApplier registers the live runtime configuration applier.
func (c *Controller) SetSettingsApplier(a SettingsApplier) {
	c.settingsMu.Lock()
	c.applier = a
	c.settingsMu.Unlock()
}

// SetSubStoreConfig hot-updates the controller's Sub-Store importer settings.
func (c *Controller) SetSubStoreConfig(cfg *importer.SubStoreConfig) {
	c.settingsMu.Lock()
	c.cfg.SubStore = cfg
	c.settingsMu.Unlock()
}

func (c *Controller) currentSubStore() *importer.SubStoreConfig {
	c.settingsMu.RLock()
	defer c.settingsMu.RUnlock()
	if c.cfg.SubStore == nil {
		return nil
	}
	cp := *c.cfg.SubStore
	return &cp
}

func maskSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "••••"
	}
	return s[:4] + "••••" + s[len(s)-4:]
}

func (c *Controller) loadSettingJSON(ctx context.Context, key string, dst any) (bool, error) {
	var raw string
	err := c.store.reader().QueryRowContext(ctx, "SELECT value FROM system_settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal([]byte(raw), dst); err != nil {
		return false, err
	}
	return true, nil
}

func (c *Controller) saveSettingJSON(ctx context.Context, actor, key, action string, val any) error {
	raw, err := json.Marshal(val)
	if err != nil {
		return err
	}
	now := c.now().UnixNano()
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `INSERT INTO system_settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, key, string(raw), now); err != nil {
		return err
	}
	if actor != "" && action != "" {
		if err = auditIdentity(tx, now, actor, "", action, key); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.store.bumpCatalogVersion()
	return nil
}

// LoadStoredSubStore returns the persisted Sub-Store settings if present.
func (c *Controller) LoadStoredSubStore(ctx context.Context) (SubStoreSettings, bool, error) {
	var s SubStoreSettings
	ok, err := c.loadSettingJSON(ctx, "substore", &s)
	return s, ok, err
}

// LoadStoredTelegram returns the persisted Telegram settings (including token) if present.
func (c *Controller) LoadStoredTelegram(ctx context.Context) (TelegramSettings, bool, error) {
	var s TelegramSettings
	ok, err := c.loadSettingJSON(ctx, "telegram", &s)
	return s, ok, err
}

// LoadStoredCompat returns the persisted Compat settings (including token) if present.
func (c *Controller) LoadStoredCompat(ctx context.Context) (CompatSettings, bool, error) {
	var s CompatSettings
	ok, err := c.loadSettingJSON(ctx, "compat", &s)
	return s, ok, err
}

// LoadStoredRemoteTokens returns persisted remote worker tokens keyed by backend ID.
func (c *Controller) LoadStoredRemoteTokens(ctx context.Context) (map[string]string, error) {
	out := map[string]string{}
	_, err := c.loadSettingJSON(ctx, "remote_tokens", &out)
	return out, err
}

// legacyDNSTargets are DNS targets of earlier built-in presets. They name an
// HTTPS trace page, not a DNS server, so DNS region checks always failed
// ("invalid dns tcp packet size"); they are migrated to the EDNS echo.
var legacyDNSTargets = map[string]bool{
	"https://1.1.1.1/cdn-cgi/trace":            true,
	"https://www.cloudflare.com/cdn-cgi/trace": true,
}

func isLegacyDNSTarget(purpose, url string) bool {
	return strings.EqualFold(strings.TrimSpace(purpose), "dns") && legacyDNSTargets[strings.TrimRight(strings.TrimSpace(url), "/")]
}

// migrateLegacyDNSTargets rewrites the legacy default DNS target in the
// stored shared targets and in every backend's targets to the EDNS echo
// default. Other targets and custom DNS targets are untouched. It is
// idempotent and runs at startup.
func (c *Controller) migrateLegacyDNSTargets(ctx context.Context) error {
	var specs []TargetSpec
	ok, err := c.loadSettingJSON(ctx, "targets", &specs)
	if err != nil {
		return err
	}
	changed := false
	for i := range specs {
		if isLegacyDNSTarget(specs[i].Purpose, specs[i].URL) {
			specs[i].URL = engine.DefaultDNSEchoURL
			changed = true
		}
	}
	if ok && changed {
		if err := c.saveSettingJSON(ctx, "", "targets", "", specs); err != nil {
			return err
		}
	}
	backends, err := c.store.listBackends()
	if err != nil {
		return err
	}
	for _, b := range backends {
		legacy := false
		for _, t := range b.Targets {
			if isLegacyDNSTarget(string(t.Purpose), t.URL) {
				legacy = true
			}
		}
		if !legacy {
			continue
		}
		err := c.updateBackend(ctx, b.ID, func(b *Backend) {
			for i := range b.Targets {
				if isLegacyDNSTarget(string(b.Targets[i].Purpose), b.Targets[i].URL) {
					b.Targets[i].URL = engine.DefaultDNSEchoURL
				}
			}
		})
		if err != nil && !IsCode(err, CodeNotFound) {
			return err
		}
	}
	return nil
}

func isLegacyCloudflare100MiBDownloadTarget(purpose, rawURL string) bool {
	return strings.EqualFold(strings.TrimSpace(purpose), "download") &&
		strings.TrimSpace(rawURL) == legacyCloudflare100MiBDownloadURL
}

// migrateLegacyCloudflareDownloadTargets rewrites the built-in 100 MiB
// Cloudflare download endpoint (which speed.cloudflare.com now rejects with
// HTTP 403 because bytes >= 100,000,000) to the 50 MiB chunk URL across both
// shared settings and backend targets. It is idempotent and runs at startup.
func (c *Controller) migrateLegacyCloudflareDownloadTargets(ctx context.Context) error {
	var specs []TargetSpec
	ok, err := c.loadSettingJSON(ctx, "targets", &specs)
	if err != nil {
		return err
	}
	changed := false
	for i := range specs {
		if isLegacyCloudflare100MiBDownloadTarget(specs[i].Purpose, specs[i].URL) {
			specs[i].URL = cloudflareDownloadURL
			changed = true
		}
	}
	if ok && changed {
		if err := c.saveSettingJSON(ctx, "", "targets", "", specs); err != nil {
			return err
		}
	}
	backends, err := c.store.listBackends()
	if err != nil {
		return err
	}
	for _, b := range backends {
		legacy := false
		for _, t := range b.Targets {
			if isLegacyCloudflare100MiBDownloadTarget(string(t.Purpose), t.URL) {
				legacy = true
				break
			}
		}
		if !legacy {
			continue
		}
		err := c.updateBackend(ctx, b.ID, func(b *Backend) {
			for i := range b.Targets {
				if isLegacyCloudflare100MiBDownloadTarget(string(b.Targets[i].Purpose), b.Targets[i].URL) {
					b.Targets[i].URL = cloudflareDownloadURL
				}
			}
		})
		if err != nil && !IsCode(err, CodeNotFound) {
			return err
		}
	}
	return nil
}

// LoadStoredTargets returns persisted shared detection targets if present.
func (c *Controller) LoadStoredTargets(ctx context.Context) ([]engine.Target, bool, error) {
	var specs []TargetSpec
	ok, err := c.loadSettingJSON(ctx, "targets", &specs)
	if err != nil || !ok {
		return nil, ok, err
	}
	targets, err := toEngineTargets(specs)
	return targets, true, err
}

const reportDefaultsSettingKey = "report_defaults"

// LoadStoredReportDefaults returns persisted instance-level report appearance
// defaults (unset fields remain empty so caller can merge onto built-in defaults).
func (c *Controller) LoadStoredReportDefaults(ctx context.Context) (model.ReportPreferences, error) {
	var prefs model.ReportPreferences
	ok, err := c.loadSettingJSON(ctx, reportDefaultsSettingKey, &prefs)
	if err != nil || !ok {
		return model.ReportPreferences{}, err
	}
	return sanitizeStoredReportPrefs(prefs), nil
}

// SaveReportDefaults validates and persists instance-level default PNG report
// appearance settings (admin only), returning the effective merged defaults.
func (c *Controller) SaveReportDefaults(ctx context.Context, actor string, in model.ReportPreferences) (model.ReportPreferences, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return model.ReportPreferences{}, err
	}
	if err := in.Validate(); err != nil {
		return model.ReportPreferences{}, requestError(CodeInvalid, "invalid report defaults: %s", err.Error())
	}
	clean := in.Normalized()
	if err := c.saveSettingJSON(ctx, actor, reportDefaultsSettingKey, "settings.report", clean); err != nil {
		return model.ReportPreferences{}, err
	}
	return model.DefaultReportPreferences().Merge(clean), nil
}

// SystemSettingsView is the complete sanitized configuration payload for the admin Settings Center.
type SystemSettingsView struct {
	Retention        RetentionStatus         `json:"retention"`
	Targets          []TargetSpec            `json:"targets"`
	TargetPresets    []TargetPreset          `json:"target_presets"`
	CustomProbes     []model.CustomProbe     `json:"custom_probes"`
	ProbePresetPacks []model.ProbePresetPack `json:"probe_preset_packs"`
	ReportDefaults   model.ReportPreferences `json:"report_defaults"`
	SubStore         SubStoreSettings        `json:"substore"`
	Telegram         TelegramSettings        `json:"telegram"`
	Compat           CompatSettings          `json:"compat"`
	Runtime          RuntimeStatus           `json:"runtime"`
	// Speed holds the instance-wide speed duration defaults and limits.
	Speed SpeedLimits `json:"speed"`
	// Task holds the instance-wide task admission settings.
	Task TaskSettings `json:"task"`
	// Geo reports where the country and ASN databases were loaded from and
	// the latest automatic update; an entry without source means the reports
	// show "未配置地区库".
	Geo []netinfo.SourceStatus `json:"geo"`
}

// SystemInfoView is lightweight non-secret metadata accessible to any signed-in user.
type SystemInfoView struct {
	RetentionDays   int  `json:"retention_days"`
	HasTargets      bool `json:"has_targets"`
	TelegramEnabled bool `json:"telegram_enabled"`
	BackendsOnline  int  `json:"backends_online"`
	BackendsTotal   int  `json:"backends_total"`
}

func (c *Controller) hasAnyTargets() bool {
	backends, err := c.store.listBackends()
	if err != nil {
		return false
	}
	for _, b := range backends {
		if backendHasTargets(b) {
			return true
		}
	}
	return false
}

// backendHasTargets reports whether a backend can run target-based items.
// Remote and koipy backends keep their targets themselves; local and agent
// backends use the targets stored here (pushed to the agent over its tunnel).
func backendHasTargets(b Backend) bool {
	return len(b.Targets) > 0 || b.Kind == model.BackendRemote || b.Kind == model.BackendMiaoSpeed
}

// SystemInfo returns lightweight workspace readiness and retention info for any signed-in user.
func (c *Controller) SystemInfo(ctx context.Context, actor string) (SystemInfoView, error) {
	if _, err := c.requireUser(actor); err != nil {
		return SystemInfoView{}, err
	}
	backends, err := c.store.listBackends()
	if err != nil {
		return SystemInfoView{}, err
	}
	online := 0
	hasTargets := false
	for _, b := range backends {
		if b.State == model.BackendOnline {
			online++
		}
		if backendHasTargets(b) {
			hasTargets = true
		}
	}
	tgRunning := false
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	if applier != nil {
		tgRunning = applier.RuntimeStatus().TelegramRunning
	}
	return SystemInfoView{
		RetentionDays:   c.RetentionDays(ctx),
		HasTargets:      hasTargets,
		TelegramEnabled: tgRunning,
		BackendsOnline:  online,
		BackendsTotal:   len(backends),
	}, nil
}

// AdminSettings returns the sanitized full system settings view (admin only).
func (c *Controller) AdminSettings(ctx context.Context, actor string) (SystemSettingsView, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return SystemSettingsView{}, err
	}
	ret, err := c.retentionStatus(ctx)
	if err != nil {
		return SystemSettingsView{}, err
	}

	// Shared targets: prefer stored targets; otherwise read from first local backend.
	var targets []TargetSpec
	ok, err := c.loadSettingJSON(ctx, "targets", &targets)
	if err != nil {
		return SystemSettingsView{}, err
	}
	if !ok {
		if backends, bErr := c.store.listBackends(); bErr == nil {
			for _, b := range backends {
				if b.Kind == model.BackendLocal && len(b.Targets) > 0 {
					targets = fromEngineTargets(b.Targets)
					break
				}
			}
		}
	}
	if targets == nil {
		targets = []TargetSpec{}
	}

	// SubStore
	sub := SubStoreSettings{Target: "ClashMeta", TimeoutSeconds: 30}
	if ok, err := c.loadSettingJSON(ctx, "substore", &sub); err != nil {
		return SystemSettingsView{}, err
	} else if !ok {
		if cur := c.currentSubStore(); cur != nil {
			sub = SubStoreSettings{
				BaseURL:          cur.BaseURL,
				Target:           cur.Target,
				SubscriptionName: cur.SubscriptionName,
				ConvertContent:   cur.ConvertContent,
				TimeoutSeconds:   int(cur.Timeout / time.Second),
			}
		}
	}
	if sub.Target == "" {
		sub.Target = "ClashMeta"
	}
	if sub.TimeoutSeconds <= 0 {
		sub.TimeoutSeconds = 30
	}

	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()

	// Telegram (sanitized)
	var tg TelegramSettings
	if ok, err := c.loadSettingJSON(ctx, "telegram", &tg); err != nil {
		return SystemSettingsView{}, err
	} else if !ok && applier != nil {
		tg = applier.DefaultTelegram()
	}
	tgSanitized := tg
	tgSanitized.HasToken = strings.TrimSpace(tg.Token) != ""
	tgSanitized.TokenHint = maskSecret(tg.Token)
	tgSanitized.Token = ""
	tgSanitized.ClearToken = false

	// Compat (sanitized)
	var comp CompatSettings
	if ok, err := c.loadSettingJSON(ctx, "compat", &comp); err != nil {
		return SystemSettingsView{}, err
	} else if !ok && applier != nil {
		comp = applier.DefaultCompat()
	}
	if comp.Path == "" {
		comp.Path = "/ws"
	}
	compSanitized := sanitizeCompatSettings(comp)

	var rt RuntimeStatus
	if applier != nil {
		rt = applier.RuntimeStatus()
	}
	speed, err := loadSpeedSettings(ctx, c.store.db)
	if err != nil {
		return SystemSettingsView{}, err
	}
	taskSettings, err := loadTaskSettings(ctx, c.store.db)
	if err != nil {
		return SystemSettingsView{}, err
	}
	customProbes, err := c.LoadStoredCustomProbes(ctx)
	if err != nil {
		return SystemSettingsView{}, err
	}
	reportDefaults, err := c.LoadStoredReportDefaults(ctx)
	if err != nil {
		return SystemSettingsView{}, err
	}

	return SystemSettingsView{
		Retention:        ret,
		Targets:          targets,
		TargetPresets:    TargetPresets(),
		CustomProbes:     customProbes,
		ProbePresetPacks: c.ProbePresetPacks(),
		ReportDefaults:   model.DefaultReportPreferences().Merge(reportDefaults),
		SubStore:         sub,
		Telegram:         tgSanitized,
		Compat:           compSanitized,
		Runtime:          rt,
		Speed:            speed,
		Task:             taskSettings,
		Geo:              c.GeoStatus(),
	}, nil
}

func targetsEqual(a, b []engine.Target) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// SaveTargets validates and persists shared detection targets, then immediately
// updates all local backends and any agent backends using shared targets so new
// capabilities take effect without restart.
func (c *Controller) SaveTargets(ctx context.Context, actor string, specs []TargetSpec) ([]TargetSpec, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	engineTargets, err := toEngineTargets(specs)
	if err != nil {
		return nil, err
	}
	clean := fromEngineTargets(engineTargets)
	c.configMu.Lock()
	defer c.configMu.Unlock()
	prevTargets, hadPrev, _ := c.LoadStoredTargets(ctx)
	if err := c.saveSettingJSON(ctx, actor, "targets", "settings.targets", clean); err != nil {
		return nil, err
	}
	backends, err := c.store.listBackends()
	if err != nil {
		return nil, err
	}
	now := c.now()
	for _, b := range backends {
		switch b.Kind {
		case model.BackendLocal:
			b.Targets = engineTargets
			b.LastSeen = now
			if err := c.store.putBackend(b, now, actor); err != nil {
				return nil, err
			}
			c.retireExecutor(b.ID)
		case model.BackendAgent:
			// Update agent backends using shared targets (empty or matching the
			// prior shared target set) while preserving per-agent custom overrides.
			if len(b.Targets) == 0 || !hadPrev || targetsEqual(b.Targets, prevTargets) {
				b.Targets = engineTargets
				if err := c.store.putBackend(b, now, actor); err != nil {
					return nil, err
				}
				if c.agents.get(b.ID) != nil {
					go func(id string) {
						pushCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
						defer cancel()
						_ = c.pushAgentConfig(pushCtx, id)
					}(b.ID)
				}
			}
		}
	}
	return clean, nil
}

// TargetTestResult reports the outcome of a bounded single-target connectivity check.
type TargetTestResult struct {
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code,omitempty"`
	LatencyMS  int64  `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
}

// TestTarget runs a safe, read-only connectivity probe against a single TargetSpec
// with a bounded 5-second timeout without modifying stored settings.
func (c *Controller) TestTarget(ctx context.Context, actor string, spec TargetSpec) (TargetTestResult, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return TargetTestResult{}, err
	}
	spec.Purpose = strings.TrimSpace(spec.Purpose)
	spec.URL = strings.TrimSpace(spec.URL)
	if spec.URL == "" {
		return TargetTestResult{}, requestError(CodeInvalid, "target URL is required")
	}
	if spec.Purpose != "" {
		if _, err := toEngineTargets([]TargetSpec{spec}); err != nil {
			return TargetTestResult{}, err
		}
	} else if err := engine.ValidateTargetHTTPHeader(spec.HTTPHeader); err != nil {
		return TargetTestResult{}, requestError(CodeInvalid, "target: %s", err.Error())
	}

	purpose := strings.ToLower(spec.Purpose)
	u, err := url.Parse(spec.URL)
	if err != nil {
		return TargetTestResult{}, requestError(CodeInvalid, "invalid target URL")
	}

	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// STUN targets perform a bounded direct STUN Binding probe.
	if strings.EqualFold(u.Scheme, "stun") {
		if purpose != "" && purpose != "udp_echo" {
			return TargetTestResult{}, requestError(CodeInvalid, "stun:// target is only supported for udp_echo purpose")
		}
		start := time.Now()
		_, _, probeErr := engine.ProbeSTUNDirect(probeCtx, spec.URL, 5*time.Second)
		elapsed := time.Since(start).Milliseconds()
		if probeErr != nil {
			errMsg := probeErr.Error()
			if strings.Contains(errMsg, "must be a stun://") || strings.Contains(errMsg, "empty stun host") || strings.Contains(errMsg, "invalid stun port") {
				return TargetTestResult{}, requestError(CodeInvalid, "%s", errMsg)
			}
			return TargetTestResult{OK: false, LatencyMS: elapsed, Error: importer.Redact(errMsg)}, nil
		}
		return TargetTestResult{OK: true, LatencyMS: elapsed}, nil
	}

	// Non-HTTP targets (ssh / udp_echo) use bounded direct socket dial checks.
	if purpose == "ssh" || u.Scheme == "ssh" || u.Scheme == "tcp" {
		addr := u.Host
		if addr == "" {
			addr = spec.URL
		}
		if _, _, splitErr := net.SplitHostPort(addr); splitErr != nil {
			addr = net.JoinHostPort(addr, "22")
		}
		start := time.Now()
		conn, dialErr := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(probeCtx, "tcp", addr)
		elapsed := time.Since(start).Milliseconds()
		if dialErr != nil {
			return TargetTestResult{OK: false, LatencyMS: elapsed, Error: importer.Redact(dialErr.Error())}, nil
		}
		_ = conn.Close()
		return TargetTestResult{OK: true, LatencyMS: elapsed}, nil
	}
	if purpose == "udp_echo" || u.Scheme == "udp" {
		addr := u.Host
		if addr == "" {
			addr = spec.URL
		}
		start := time.Now()
		conn, dialErr := (&net.Dialer{Timeout: 5 * time.Second}).DialContext(probeCtx, "udp", addr)
		elapsed := time.Since(start).Milliseconds()
		if dialErr != nil {
			return TargetTestResult{OK: false, LatencyMS: elapsed, Error: importer.Redact(dialErr.Error())}, nil
		}
		_ = conn.Close()
		return TargetTestResult{OK: true, LatencyMS: elapsed}, nil
	}

	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return TargetTestResult{}, requestError(CodeInvalid, "target URL must be http:// or https://")
	}

	method := http.MethodGet
	var body io.Reader
	if purpose == "upload" {
		method = http.MethodPost
		body = http.NoBody
	}
	req, err := http.NewRequestWithContext(probeCtx, method, spec.URL, body)
	if err != nil {
		return TargetTestResult{}, requestError(CodeInvalid, "invalid target URL")
	}
	for _, line := range strings.Split(spec.HTTPHeader, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if name, val, ok := strings.Cut(line, ":"); ok {
			name = strings.TrimSpace(name)
			if name != "" {
				req.Header.Set(name, strings.TrimSpace(val))
			}
		}
	}
	if purpose == "download" && req.Header.Get("Range") == "" {
		req.Header.Set("Range", "bytes=0-1023")
	}

	start := time.Now()
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return TargetTestResult{OK: false, LatencyMS: elapsed, Error: importer.Redact(err.Error())}, nil
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	return TargetTestResult{
		OK:         resp.StatusCode < 500,
		StatusCode: resp.StatusCode,
		LatencyMS:  elapsed,
	}, nil
}

// SaveSubStore validates, persists, and hot-applies Sub-Store conversion settings.
func (c *Controller) SaveSubStore(ctx context.Context, actor string, in SubStoreSettings) (SubStoreSettings, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return SubStoreSettings{}, err
	}
	in.BaseURL = strings.TrimSpace(in.BaseURL)
	if in.BaseURL != "" {
		u, err := url.Parse(in.BaseURL)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return SubStoreSettings{}, requestError(CodeInvalid, "invalid Sub-Store URL (must be http:// or https://)")
		}
	}
	in.Target = strings.TrimSpace(in.Target)
	if in.Target == "" {
		in.Target = "ClashMeta"
	}
	in.SubscriptionName = strings.TrimSpace(in.SubscriptionName)
	if in.TimeoutSeconds <= 0 {
		in.TimeoutSeconds = 30
	}
	if in.TimeoutSeconds > 120 {
		in.TimeoutSeconds = 120
	}
	if err := c.saveSettingJSON(ctx, actor, "substore", "settings.substore", in); err != nil {
		return SubStoreSettings{}, err
	}
	if in.BaseURL == "" {
		c.SetSubStoreConfig(nil)
	} else {
		c.SetSubStoreConfig(&importer.SubStoreConfig{
			BaseURL:          in.BaseURL,
			Target:           in.Target,
			SubscriptionName: in.SubscriptionName,
			ConvertContent:   in.ConvertContent,
			Timeout:          time.Duration(in.TimeoutSeconds) * time.Second,
		})
	}
	return in, nil
}

// SubStoreTestResult reports the reachability test outcome for a Sub-Store endpoint.
type SubStoreTestResult struct {
	OK        bool   `json:"ok"`
	Status    int    `json:"status,omitempty"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// TestSubStore probes the given (or saved) Sub-Store base URL with a short timeout.
func (c *Controller) TestSubStore(ctx context.Context, actor, rawURL string) (SubStoreTestResult, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return SubStoreTestResult{}, err
	}
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		if cur := c.currentSubStore(); cur != nil {
			rawURL = cur.BaseURL
		}
	}
	if rawURL == "" {
		return SubStoreTestResult{}, requestError(CodeInvalid, "Sub-Store URL is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return SubStoreTestResult{}, requestError(CodeInvalid, "invalid Sub-Store URL")
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return SubStoreTestResult{OK: false, Error: err.Error()}, nil
	}
	start := time.Now()
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return SubStoreTestResult{OK: false, LatencyMS: elapsed, Error: importer.Redact(err.Error())}, nil
	}
	resp.Body.Close()
	return SubStoreTestResult{
		OK:        resp.StatusCode < 500,
		Status:    resp.StatusCode,
		LatencyMS: elapsed,
	}, nil
}

// SaveTelegram validates, persists, and hot-reloads the Telegram bot configuration.
func (c *Controller) SaveTelegram(ctx context.Context, actor string, in TelegramSettings) (TelegramSettings, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return TelegramSettings{}, err
	}
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()

	var existing TelegramSettings
	ok, err := c.loadSettingJSON(ctx, "telegram", &existing)
	if err != nil {
		return TelegramSettings{}, err
	}
	if !ok && applier != nil {
		existing = applier.DefaultTelegram()
	}

	merged := TelegramSettings{
		Token:              strings.TrimSpace(in.Token),
		Username:           strings.TrimPrefix(strings.TrimSpace(in.Username), "@"),
		MiniAppName:        strings.TrimSpace(in.MiniAppName),
		BaseURL:            strings.TrimSpace(in.BaseURL),
		FileBaseURL:        strings.TrimSpace(in.FileBaseURL),
		PageSize:           in.PageSize,
		UploadKiBPerSecond: in.UploadKiBPerSecond,
		DisableAutoReport:  in.DisableAutoReport,
	}
	if merged.PageSize < 0 {
		merged.PageSize = 0
	}
	if merged.UploadKiBPerSecond < 0 {
		merged.UploadKiBPerSecond = 0
	}
	if in.ClearToken {
		merged.Token = ""
	} else if merged.Token == "" {
		merged.Token = existing.Token
	}
	for _, field := range []string{merged.BaseURL, merged.FileBaseURL} {
		if field != "" {
			u, uErr := url.Parse(field)
			if uErr != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
				return TelegramSettings{}, requestError(CodeInvalid, "invalid Telegram API URL")
			}
		}
	}
	if err := c.saveSettingJSON(ctx, actor, "telegram", "settings.telegram", merged); err != nil {
		return TelegramSettings{}, err
	}
	if applier != nil {
		if err := applier.ApplyTelegram(ctx, merged); err != nil {
			return TelegramSettings{}, requestError(CodeInvalid, "telegram reload failed: %s", err.Error())
		}
	}
	sanitized := merged
	sanitized.HasToken = merged.Token != ""
	sanitized.TokenHint = maskSecret(merged.Token)
	sanitized.Token = ""
	return sanitized, nil
}

func sanitizeCompatSettings(comp CompatSettings) CompatSettings {
	out := comp
	out.HasToken = strings.TrimSpace(comp.Token) != ""
	out.TokenHint = maskSecret(comp.Token)
	out.Token = ""
	out.ClearToken = false
	out.HasBuildToken = strings.TrimSpace(comp.BuildToken) != ""
	out.BuildTokenHint = maskSecret(comp.BuildToken)
	out.BuildToken = ""
	out.ClearBuildToken = false
	if len(comp.ReverseTargets) > 0 {
		out.ReverseTargets = make([]CompatReverseTarget, len(comp.ReverseTargets))
		for i, t := range comp.ReverseTargets {
			st := t
			st.HasToken = strings.TrimSpace(t.Token) != ""
			st.TokenHint = maskSecret(t.Token)
			st.Token = ""
			st.ClearToken = false
			st.HasBuildToken = strings.TrimSpace(t.BuildToken) != ""
			st.BuildTokenHint = maskSecret(t.BuildToken)
			st.BuildToken = ""
			st.ClearBuildToken = false
			st.HasCA = strings.TrimSpace(t.CAPEM) != "" || strings.TrimSpace(t.CAFile) != ""
			st.CAPEM = ""
			st.CAFile = ""
			st.ClearCA = false
			out.ReverseTargets[i] = st
		}
	}
	return out
}

// SaveCompat validates, persists, and hot-reloads the MiaoSpeed compatibility
// server and outbound reverse msr-v1 client targets.
func (c *Controller) SaveCompat(ctx context.Context, actor string, in CompatSettings) (CompatSettings, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return CompatSettings{}, err
	}
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()

	var existing CompatSettings
	ok, err := c.loadSettingJSON(ctx, "compat", &existing)
	if err != nil {
		return CompatSettings{}, err
	}
	if !ok && applier != nil {
		existing = applier.DefaultCompat()
	}

	if in.MaxConcurrentNodes < 0 {
		return CompatSettings{}, requestError(CodeInvalid, "compat max_concurrent_nodes must be non-negative")
	}

	merged := CompatSettings{
		Enabled:            in.Enabled,
		Listen:             strings.TrimSpace(in.Listen),
		Path:               strings.TrimSpace(in.Path),
		Token:              strings.TrimSpace(in.Token),
		BuildToken:         strings.TrimSpace(in.BuildToken),
		UploadEnabled:      in.UploadEnabled,
		MaxConcurrentNodes: in.MaxConcurrentNodes,
		BackendID:          strings.TrimSpace(in.BackendID),
		Version:            strings.TrimSpace(in.Version),
	}
	if merged.Path == "" {
		merged.Path = "/ws"
	}
	if !strings.HasPrefix(merged.Path, "/") {
		merged.Path = "/" + merged.Path
	}
	if in.ClearToken {
		merged.Token = ""
	} else if merged.Token == "" {
		merged.Token = existing.Token
	}
	if in.ClearBuildToken {
		merged.BuildToken = ""
	} else if merged.BuildToken == "" {
		merged.BuildToken = existing.BuildToken
	}
	if merged.Enabled {
		if merged.Listen == "" {
			return CompatSettings{}, requestError(CodeInvalid, "compat listen address is required when enabled")
		}
		if merged.Token == "" {
			return CompatSettings{}, requestError(CodeInvalid, "compat token is required when enabled")
		}
	}

	if len(in.ReverseTargets) > 0 {
		existingByID := make(map[string]CompatReverseTarget, len(existing.ReverseTargets))
		for _, t := range existing.ReverseTargets {
			existingByID[strings.TrimSpace(t.ID)] = t
		}
		seenIDs := make(map[string]bool, len(in.ReverseTargets))
		merged.ReverseTargets = make([]CompatReverseTarget, 0, len(in.ReverseTargets))
		for _, raw := range in.ReverseTargets {
			id := strings.TrimSpace(raw.ID)
			if err := validateKoipySlaveID(id); err != nil {
				return CompatSettings{}, requestError(CodeInvalid, "compat reverse target: %s", err.Error())
			}
			if seenIDs[id] {
				return CompatSettings{}, requestError(CodeInvalid, "duplicate compat reverse target id %q", id)
			}
			seenIDs[id] = true

			targetURL := strings.TrimSpace(raw.URL)
			if _, err := compat.ValidateReverseURL(targetURL); err != nil {
				return CompatSettings{}, requestError(CodeInvalid, "compat reverse target %q: %s", id, err.Error())
			}
			if raw.MaxConcurrentNodes < 0 {
				return CompatSettings{}, requestError(CodeInvalid, "compat reverse target %q: max_concurrent_nodes must be non-negative", id)
			}
			if raw.PoolSize < 0 || raw.PoolSize > 16 {
				return CompatSettings{}, requestError(CodeInvalid, "compat reverse target %q: pool_size must be between 0 and 16", id)
			}

			prev, hadPrev := existingByID[id]
			tok := strings.TrimSpace(raw.Token)
			if raw.ClearToken {
				tok = ""
			} else if tok == "" && hadPrev {
				tok = prev.Token
			}
			if raw.Enabled && tok == "" {
				return CompatSettings{}, requestError(CodeInvalid, "compat reverse target %q requires a token when enabled", id)
			}
			buildTok := strings.TrimSpace(raw.BuildToken)
			if raw.ClearBuildToken {
				buildTok = ""
			} else if buildTok == "" && hadPrev {
				buildTok = prev.BuildToken
			}
			caPEM := strings.TrimSpace(raw.CAPEM)
			caFile := prev.CAFile
			if raw.ClearCA {
				caPEM = ""
				caFile = ""
			} else if caPEM == "" && hadPrev {
				caPEM = prev.CAPEM
			}
			if caPEM != "" {
				pool := x509.NewCertPool()
				if !pool.AppendCertsFromPEM([]byte(caPEM)) {
					return CompatSettings{}, requestError(CodeInvalid, "compat reverse target %q has invalid CA certificate PEM", id)
				}
			}

			merged.ReverseTargets = append(merged.ReverseTargets, CompatReverseTarget{
				ID:                 id,
				URL:                targetURL,
				Token:              tok,
				BuildToken:         buildTok,
				SkipCertVerify:     raw.SkipCertVerify,
				CAFile:             caFile,
				CAPEM:              caPEM,
				UploadEnabled:      raw.UploadEnabled,
				MaxConcurrentNodes: raw.MaxConcurrentNodes,
				PoolSize:           raw.PoolSize,
				BackendID:          strings.TrimSpace(raw.BackendID),
				Version:            strings.TrimSpace(raw.Version),
				Enabled:            raw.Enabled,
			})
		}
	}

	if applier != nil {
		if err := applier.ApplyCompat(ctx, merged); err != nil {
			return CompatSettings{}, requestError(CodeInvalid, "compat reload failed: %s", err.Error())
		}
	}
	if err := c.saveSettingJSON(ctx, actor, "compat", "settings.compat", merged); err != nil {
		return CompatSettings{}, err
	}
	return sanitizeCompatSettings(merged), nil
}

// AdminBackendDetail exposes full backend configuration for the admin edit form
// (tokens remain masked).
type AdminBackendDetail struct {
	BackendView
	Address            string       `json:"address,omitempty"`
	BaseURL            string       `json:"base_url,omitempty"`
	MaxConcurrentNodes int          `json:"max_concurrent_nodes"`
	Targets            []TargetSpec `json:"targets"`
	HasToken           bool         `json:"has_token,omitempty"`
	TokenHint          string       `json:"token_hint,omitempty"`
	HasBuildToken      bool         `json:"has_build_token,omitempty"`
	BuildTokenHint     string       `json:"build_token_hint,omitempty"`
	// SpeedLimits are the backend's own duration overrides (zero: instance
	// value). SpeedConfigurable is true for all backends including MiaoSpeed.
	SpeedLimits
	SpeedConfigurable bool `json:"speed_configurable"`
	// Migration is set for an agent run by the main program: the commands
	// that move it to the lightweight agent without a new enrollment code.
	Migration *AgentCommands `json:"migration,omitempty"`
	// Koipy carries sanitized MiaoSpeed slave settings for BackendMiaoSpeed rows.
	Koipy *KoipySlaveView `json:"koipy,omitempty"`
	// DiagnosticSummary carries read-only metadata from the backend's persisted
	// diagnostic policy when enabled.
	DiagnosticSummary *AdminDiagnosticSummary `json:"diagnostic_summary,omitempty"`
}

// AdminBackends returns full backend definitions for the admin UI.
func (c *Controller) AdminBackends(ctx context.Context, actor string) ([]AdminBackendDetail, error) {
	return c.adminBackends(ctx, actor, "")
}

// adminBackends lists backends; server is the control address used in
// migration commands (a placeholder when empty).
func (c *Controller) adminBackends(ctx context.Context, actor, server string) ([]AdminBackendDetail, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	list, err := c.store.listBackends()
	if err != nil {
		return nil, err
	}
	tokens, _ := c.LoadStoredRemoteTokens(ctx)
	webKoipy, _ := c.LoadStoredKoipySlaves(ctx)
	staticKoipy := c.staticKoipySlaves()
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	out := make([]AdminBackendDetail, 0, len(list))
	for _, b := range list {
		if b.Kind == model.BackendMiaoSpeed && c.slaveSupportsFor(b.ID) == nil {
			continue
		}
		tok := tokens[b.ID]
		hasToken := tok != ""
		tokenHint := maskSecret(tok)
		hasBuildToken := false
		buildTokenHint := ""
		var koipyView *KoipySlaveView
		if b.Kind == model.BackendMiaoSpeed {
			if rec, ok := staticKoipy[b.ID]; ok {
				var st KoipyReverseStatus
				if rec.Mode == KoipyModeReverse {
					st = c.koipyReverseStatus(applier, b.ID)
				}
				v := rec.ViewWithStatus(server, st)
				koipyView = &v
				hasToken = v.HasToken
				tokenHint = v.TokenHint
				hasBuildToken = v.HasBuildToken
				buildTokenHint = v.BuildTokenHint
			} else if rec, ok := webKoipy[b.ID]; ok {
				var st KoipyReverseStatus
				if rec.Mode == KoipyModeReverse {
					st = c.koipyReverseStatus(applier, b.ID)
				}
				v := rec.ViewWithStatus(server, st)
				koipyView = &v
				hasToken = v.HasToken
				tokenHint = v.TokenHint
				hasBuildToken = v.HasBuildToken
				buildTokenHint = v.BuildTokenHint
			}
		}
		var migration *AgentCommands
		if legacyAgent(b) {
			cmds := AgentMigrationCommands(server, buildinfo.Version)
			migration = &cmds
		}
		var diagSummary *AdminDiagnosticSummary
		if p, ok := c.diagnosticPolicy(ctx, b.ID); ok {
			diagSummary = &AdminDiagnosticSummary{
				Enabled:    p.Enabled,
				EntryCount: len(p.Entries),
				Probe:      p.Probe,
				Target:     p.Target,
				Family:     p.Family,
				Protocol:   p.Protocol,
				Port:       p.Port,
				MaxNodes:   p.MaxNodes,
			}
		}
		out = append(out, AdminBackendDetail{
			Migration:          migration,
			BackendView:        backendView(b),
			Address:            b.Address,
			BaseURL:            b.BaseURL,
			MaxConcurrentNodes: max(1, b.MaxConcurrentNodes),
			Targets:            fromEngineTargets(b.Targets),
			HasToken:           hasToken,
			TokenHint:          tokenHint,
			HasBuildToken:      hasBuildToken,
			BuildTokenHint:     buildTokenHint,
			SpeedLimits:        b.SpeedLimits,
			SpeedConfigurable:  speedConfigurable(b.Kind),
			Koipy:              koipyView,
			DiagnosticSummary:  diagSummary,
		})
	}
	return out, nil
}

// DeleteBackend removes a configured backend (admin only).
func (c *Controller) DeleteBackend(ctx context.Context, actor, id string) error {
	if _, err := c.requireAdmin(actor); err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return requestError(CodeInvalid, "backend id is required")
	}
	if c.isStaticKoipySlave(id) {
		return requestError(CodeConflict, "koipy backend %q is configured via koipy_config and cannot be deleted via Web", id)
	}
	if _, err := c.store.loadBackend(id); err != nil {
		return err
	}
	c.configMu.Lock()
	// An agent's credential goes with its backend in the same transaction, so a
	// reconnect after deletion is refused with credential_revoked.
	if err := c.deleteBackendRecord(ctx, actor, id); err != nil {
		c.configMu.Unlock()
		return err
	}
	c.agents.disconnect(id)
	c.retireExecutor(id)
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	tokens, err := c.LoadStoredRemoteTokens(ctx)
	if err == nil {
		if _, exists := tokens[id]; exists {
			delete(tokens, id)
			_ = c.saveSettingJSON(ctx, "", "remote_tokens", "", tokens)
			if applier != nil {
				applier.ApplyRemoteTokens(tokens)
			}
		}
	}
	slaves, err := c.LoadStoredKoipySlaves(ctx)
	if err == nil {
		if _, exists := slaves[id]; exists {
			delete(slaves, id)
			_ = c.saveKoipySlavesSetting(ctx, "", "", slaves)
			c.setDynamicSlaveSupportsFromRecords(slaves)
			if applier != nil {
				_ = applier.ApplyKoipySlaves(slaves)
			}
		}
	}
	c.configMu.Unlock()
	// Settle active runs outside configMu so task locks never nest inside it.
	_ = c.settleDeletedBackendTasks(context.WithoutCancel(ctx), id)
	return nil
}

func (c *Controller) deleteBackendRecord(ctx context.Context, actor, id string) error {
	tx, err := c.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM system_settings WHERE key=?", "diagnostic:"+id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM backends WHERE id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM agent_credentials WHERE backend_id=?", id); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM backend_quota WHERE backend_id=?", id); err != nil {
		return err
	}
	if err = pruneGroupBackendTx(ctx, tx, id); err != nil {
		return err
	}
	if err = pruneUserPreferencesBackendTx(ctx, tx, id, c.now()); err != nil {
		return err
	}
	if actor != "" {
		if err = auditIdentity(tx, c.now().UnixNano(), actor, "", "backend.delete", id); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.store.bumpCatalogVersion()
	c.invalidateCapabilities(id)
	return nil
}

// BackendProbeResult reports live connectivity and capability check results.
type BackendProbeResult struct {
	BackendView
	LatencyMS    int64               `json:"latency_ms"`
	Capabilities worker.Capabilities `json:"capabilities"`
	Error        string              `json:"error,omitempty"`
}

// ProbeBackend queries a backend's live capabilities and updates its status.
func (c *Controller) ProbeBackend(ctx context.Context, actor, id string) (BackendProbeResult, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return BackendProbeResult{}, err
	}
	b, err := c.store.loadBackend(id)
	if err != nil {
		return BackendProbeResult{}, err
	}
	exec, release, err := c.acquire(b)
	if err != nil {
		return BackendProbeResult{BackendView: backendView(b), Error: err.Error()}, nil
	}
	defer release()
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	var caps worker.Capabilities
	if b.Kind == model.BackendMiaoSpeed {
		// SlaveClient.Capabilities() is static+cached so preview/dispatch never
		// consume a reverse session; manual ProbeBackend calls ProbeVersion/Probe
		// explicitly to test live network reachability and refresh version.
		if pv, ok := exec.(interface {
			ProbeVersion(context.Context) (string, error)
		}); ok {
			var ver string
			ver, err = pv.ProbeVersion(probeCtx)
			if err == nil {
				if m, ok := exec.(worker.ManagedExecutor); ok {
					if mc, cErr := m.Capabilities(probeCtx); cErr == nil {
						caps = mc
					}
				}
				if ver != "" {
					caps.Version = ver
				}
				if caps.Cancellation || caps.SubscriptionDNS || caps.MultiThreadSpeed {
					c.setCachedCapabilities(b, caps)
				}
			} else {
				c.invalidateCapabilities(b.ID)
			}
		} else if p, ok := exec.(interface{ Probe(context.Context) error }); ok {
			err = p.Probe(probeCtx)
			if err != nil {
				c.invalidateCapabilities(b.ID)
			}
		} else if m, ok := exec.(worker.ManagedExecutor); ok {
			caps, err = m.Capabilities(probeCtx)
			if err == nil {
				c.setCachedCapabilities(b, caps)
			} else {
				c.invalidateCapabilities(b.ID)
			}
		} else {
			_, err = exec.Status(probeCtx, "_probe", b.ID, 1)
		}
	} else if m, ok := exec.(worker.ManagedExecutor); ok {
		caps, err = m.Capabilities(probeCtx)
		if err == nil {
			c.setCachedCapabilities(b, caps)
		} else {
			c.invalidateCapabilities(b.ID)
		}
	} else if pv, ok := exec.(interface {
		ProbeVersion(context.Context) (string, error)
	}); ok {
		var ver string
		ver, err = pv.ProbeVersion(probeCtx)
		if err == nil {
			caps.Version = ver
		}
	} else if p, ok := exec.(interface{ Probe(context.Context) error }); ok {
		err = p.Probe(probeCtx)
	} else {
		_, err = exec.Status(probeCtx, "_probe", b.ID, 1)
	}
	elapsed := time.Since(start).Milliseconds()
	now := c.now()
	if err != nil {
		if b.Kind == model.BackendAgent && c.agents.get(b.ID) != nil {
			// An agent's state follows its tunnel: a failed probe over a
			// live session (a busy agent timing out) is reported, not
			// recorded as offline.
			return BackendProbeResult{BackendView: backendView(b), LatencyMS: elapsed, Error: importer.Redact(err.Error())}, nil
		}
		if b.Kind == model.BackendMiaoSpeed && c.reverseKoipyBackendSet(ctx)[b.ID] && c.isReverseKoipyConnected(b.ID, b) {
			// A reverse MiaoSpeed slave's online state follows its msr-v1
			// sessions: a transient probe error while connected is reported,
			// not recorded as offline.
			return BackendProbeResult{BackendView: backendView(b), LatencyMS: elapsed, Error: importer.Redact(err.Error())}, nil
		}
		fail := &model.Failure{Code: CodeBackendOffline, Owner: model.OwnerBackend, BackendID: b.ID, Message: importer.Redact(err.Error())}
		c.configMu.Lock()
		if cur, lErr := c.store.loadBackend(b.ID); lErr == nil {
			cur.State = model.BackendOffline
			cur.Failure = redactFailure(fail)
			cur.ProbeCheckedAt = &now
			cur.ProbeLatencyMS = 0
			cur.ConsecutiveFailures++
			if pErr := c.store.putBackend(cur, now, ""); pErr == nil {
				b = cur
			}
		}
		c.configMu.Unlock()
		c.invalidateCapabilities(b.ID)
		return BackendProbeResult{BackendView: backendView(b), LatencyMS: elapsed, Error: importer.Redact(err.Error())}, nil
	}
	recordedLatency := int(elapsed)
	if recordedLatency < 1 {
		recordedLatency = 1
	}
	c.configMu.Lock()
	if cur, lErr := c.store.loadBackend(b.ID); lErr == nil {
		cur.State = model.BackendOnline
		cur.Failure = nil
		cur.LastSeen = now
		cur.ProbeCheckedAt = &now
		cur.ProbeLatencyMS = recordedLatency
		cur.ConsecutiveFailures = 0
		if v := clipText(caps.Version, 64); v != "" {
			cur.Version = v
		}
		if caps.Kernel.Name != "" {
			cur.Kernel = caps.Kernel
		}
		if pErr := c.store.putBackend(cur, now, ""); pErr == nil {
			b = cur
		}
	}
	c.configMu.Unlock()
	return BackendProbeResult{BackendView: backendView(b), LatencyMS: elapsed, Capabilities: caps}, nil
}

// SaveRemoteBackendToken updates and hot-applies a remote backend's bearer token.
func (c *Controller) SaveRemoteBackendToken(ctx context.Context, backendID, token string, clear bool) error {
	if !clear && strings.TrimSpace(token) == "" {
		return nil
	}
	tokens, err := c.LoadStoredRemoteTokens(ctx)
	if err != nil {
		return err
	}
	if clear {
		delete(tokens, backendID)
	} else {
		tokens[backendID] = strings.TrimSpace(token)
	}
	if err := c.saveSettingJSON(ctx, "", "remote_tokens", "", tokens); err != nil {
		return err
	}
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	if applier != nil {
		applier.ApplyRemoteTokens(tokens)
	}
	c.retireExecutor(backendID)
	return nil
}

func (c *Controller) retireExecutor(id string) {
	c.invalidateCapabilities(id)
	c.execMu.Lock()
	if old, ok := c.executors[id]; ok {
		delete(c.executors, id)
		old.retired = true
		if old.refs == 0 {
			_ = closeExecutor(old.exec)
		}
	}
	c.execMu.Unlock()
}

// Helper for audit strings when formatting target counts
func formatSettingSummary(kind string, count int) string {
	return fmt.Sprintf("%s:%d", kind, count)
}
