// Package integration wires the TideEcho control service, test backend,
// Telegram entry point, report renderer and forward WSS compatibility server
// into the deployable binary. It owns configuration loading, process roles and
// the HTTP process boundaries only; all task, detection and persistence
// behaviour stays in the imported packages.
package integration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/compat"
	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/importer"
	"github.com/tideecho/tideecho/internal/model"
)

// Role selects which processes one binary starts.
type Role string

const (
	// RoleControl runs the HTTP JSON API, Telegram entry point and, when
	// configured, the report endpoint and forward WSS compatibility listener.
	RoleControl Role = "control"
	// RoleBackend runs a test backend HTTP worker and, when configured, the
	// forward WSS compatibility listener in the same process.
	RoleBackend Role = "backend"
	// RoleStandalone runs the control service with an in-process local test
	// backend, for a single-machine deployment.
	RoleStandalone Role = "standalone"
)

// Config is the on-disk deployment configuration. Only deployment settings
// live here; node credentials and subscriptions arrive through the user-facing
// entry points and are stored in the restricted database.
type Config struct {
	KoipyConfig string `yaml:"koipy_config,omitempty"`
	slaves      []compat.Slave
	Role        Role      `yaml:"role"`
	DataDir     string    `yaml:"data_dir,omitempty"`
	Control     Control   `yaml:"control"`
	Telegram    Telegram  `yaml:"telegram"`
	SubStore    SubStore  `yaml:"substore"`
	Targets     []Target  `yaml:"targets,omitempty"`
	Backends    []Backend `yaml:"backends,omitempty"`
	Users       []User    `yaml:"users,omitempty"`
	Backend     Worker    `yaml:"backend"`
	Compat      Compat    `yaml:"compat"`
}

// CheckSlaves tests the configured credentials without executing network probes
// through any node. Reverse endpoints are verified through their live listener.
func (c Config) CheckSlaves(ctx context.Context, w io.Writer, timeout time.Duration) error {
	if len(c.slaves) == 0 {
		return errors.New("configure koipy_config first")
	}
	invoker, _, _ := strings.Cut(c.Telegram.Token, ":")
	var failed bool
	for i, s := range c.slaves {
		if s.Reverse {
			fmt.Fprintf(w, "slave %d: reverse (requires an incoming connection)\n", i+1)
			continue
		}
		client, err := compat.NewSlaveClient(s, invoker)
		if err == nil {
			check, cancel := context.WithTimeout(ctx, timeout)
			err = client.Probe(check)
			cancel()
			_ = client.Close()
		}
		if err != nil {
			fmt.Fprintf(w, "slave %d: %s\n", i+1, err)
			failed = true
			continue
		}
		fmt.Fprintf(w, "slave %d: signed task completed\n", i+1)
	}
	if failed {
		return errors.New("one or more forward slaves failed")
	}
	return nil
}

// Control configures the control service process.
type Control struct {
	Listen              string   `yaml:"listen"`
	DBPath              string   `yaml:"db_path,omitempty"`
	Admins              []string `yaml:"admins,omitempty"`
	AutoDispatch        *bool    `yaml:"auto_dispatch,omitempty"`
	TaskTimeoutSeconds  int      `yaml:"task_timeout_seconds,omitempty"`
	MaxAttempts         int      `yaml:"max_attempts,omitempty"`
	RecordRetentionDays *int     `yaml:"record_retention_days,omitempty"`
	InternalToken       string   `yaml:"internal_token,omitempty"`
	APIAuth             APIAuth  `yaml:"api_auth"`
	TLS                 TLS      `yaml:"tls"`
}

// DefaultConfig returns an out-of-the-box standalone configuration that starts
// cleanly without a YAML file and opens the browser first-run setup wizard.
func DefaultConfig() Config {
	days := 7
	return Config{
		Role:    RoleStandalone,
		DataDir: "data",
		Control: Control{
			Listen:              "127.0.0.1:8080",
			RecordRetentionDays: &days,
			APIAuth:             APIAuth{Mode: "session"},
		},
		Backend: Worker{ID: "local-1"},
	}
}

// ApplyEnv overlays SHIONE_* environment variables on top of c.
func (c *Config) ApplyEnv() error {
	if v := strings.TrimSpace(os.Getenv("SHIONE_ROLE")); v != "" {
		c.Role = Role(v)
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_DATA_DIR")); v != "" {
		c.DataDir = v
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_LISTEN")); v != "" {
		c.Control.Listen = v
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_DB_PATH")); v != "" {
		c.Control.DBPath = v
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_RETENTION_DAYS")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("SHIONE_RETENTION_DAYS: %w", err)
		}
		c.Control.RecordRetentionDays = &n
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_TELEGRAM_TOKEN")); v != "" {
		c.Telegram.Token = v
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_TELEGRAM_USERNAME")); v != "" {
		c.Telegram.Username = strings.TrimPrefix(v, "@")
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_TELEGRAM_MINI_APP_NAME")); v != "" {
		c.Telegram.MiniAppName = v
	}
	if v := strings.TrimSpace(os.Getenv("SHIONE_SUBSTORE_URL")); v != "" {
		c.SubStore.BaseURL = v
	}
	return nil
}

// APIAuth configures how the HTTP JSON API resolves the caller identity.
// "session" uses browser sessions. "bearer" also accepts configured API tokens.
// "header" trusts a reverse proxy supplied user header and must only be used
// behind a front end that strips client supplied values.
type APIAuth struct {
	Mode   string            `yaml:"mode"`
	Header string            `yaml:"header,omitempty"`
	Tokens map[string]string `yaml:"tokens,omitempty"`
}

// Telegram configures the Bot API client. An empty token disables the bot.
type Telegram struct {
	Username            string `yaml:"username,omitempty"`
	MiniAppName         string `yaml:"mini_app_name,omitempty"`
	Token               string `yaml:"token,omitempty"`
	BaseURL             string `yaml:"base_url,omitempty"`
	FileBaseURL         string `yaml:"file_base_url,omitempty"`
	PollTimeoutSeconds  int    `yaml:"poll_timeout_seconds,omitempty"`
	PollIntervalSeconds int    `yaml:"poll_interval_seconds,omitempty"`
	PageSize            int    `yaml:"page_size,omitempty"`
	UploadKiBPerSecond  int    `yaml:"upload_kib_per_second,omitempty"`
	DisableAutoReport   bool   `yaml:"disable_auto_report,omitempty"`
}

// SubStore configures the administrator's Sub-Store conversion service. An
// empty BaseURL fetches subscription URLs directly and imports native
// share-link/YAML content without conversion.
type SubStore struct {
	BaseURL          string `yaml:"base_url,omitempty"`
	Target           string `yaml:"target,omitempty"`
	SubscriptionName string `yaml:"subscription_name,omitempty"`
	ConvertContent   *bool  `yaml:"convert_content,omitempty"`
	TimeoutSeconds   int    `yaml:"timeout_seconds,omitempty"`
}

// Target is one administrator-configured detection endpoint. Purpose accepts
// the engine purposes: latency, download, upload, entry_echo, exit_echo,
// udp_echo, dns, ip_risk, speedtest, ssh and service. A service target names
// either Service (for example "netflix") or ItemID (for example
// "service.netflix").
type Target struct {
	Purpose    string `yaml:"purpose"`
	URL        string `yaml:"url"`
	SizeBytes  int64  `yaml:"size_bytes,omitempty"`
	Match      string `yaml:"match,omitempty"`
	Service    string `yaml:"service,omitempty"`
	ItemID     string `yaml:"item_id,omitempty"`
	HTTPHeader string `yaml:"http_header,omitempty"`
}

// Backend registers one execution location with the control service. Token is
// only used for kind "remote" and is sent to the worker as a bearer token.
type Backend struct {
	ID                 string   `yaml:"id"`
	Name               string   `yaml:"name,omitempty"`
	Kind               string   `yaml:"kind"`
	Address            string   `yaml:"address,omitempty"`
	State              string   `yaml:"state,omitempty"`
	Token              string   `yaml:"token,omitempty"`
	BaseURL            string   `yaml:"base_url,omitempty"`
	MaxConcurrentNodes int      `yaml:"max_concurrent_nodes,omitempty"`
	Targets            []Target `yaml:"targets,omitempty"`
}

// User creates a persisted user on startup. Admin users are authorized
// implicitly; Grant authorizes a non-admin user to submit tests.
type User struct {
	ID    string `yaml:"id"`
	Name  string `yaml:"name,omitempty"`
	Admin bool   `yaml:"admin,omitempty"`
	Grant bool   `yaml:"grant,omitempty"`
}

// Worker configures the test backend HTTP worker.
type Worker struct {
	ID                 string   `yaml:"id,omitempty"`
	Listen             string   `yaml:"listen,omitempty"`
	Token              string   `yaml:"token,omitempty"`
	MaxConcurrentNodes int      `yaml:"max_concurrent_nodes,omitempty"`
	Targets            []Target `yaml:"targets,omitempty"`
	TLS                TLS      `yaml:"tls"`
}

// CompatReverseTarget configures one outbound msr-v1 reverse connection from
// this process to an upstream koipy or Shione reverse listener.
type CompatReverseTarget struct {
	ID                 string `yaml:"id,omitempty"`
	URL                string `yaml:"url"`
	Token              string `yaml:"token,omitempty"`
	BuildToken         string `yaml:"build_token,omitempty"`
	SkipCertVerify     bool   `yaml:"skip_cert_verify,omitempty"`
	CAFile             string `yaml:"ca_file,omitempty"`
	CAPEM              string `yaml:"ca_pem,omitempty"`
	UploadEnabled      bool   `yaml:"upload_enabled,omitempty"`
	MaxConcurrentNodes int    `yaml:"max_concurrent_nodes,omitempty"`
	PoolSize           int    `yaml:"pool_size,omitempty"`
	BackendID          string `yaml:"backend_id,omitempty"`
	Version            string `yaml:"version,omitempty"`
	Enabled            *bool  `yaml:"enabled,omitempty"`
}

func (t CompatReverseTarget) isEnabled() bool {
	return t.Enabled == nil || *t.Enabled
}

// Compat configures the forward WSS MiaoSpeed compatibility listener and
// optional outbound msr-v1 reverse client targets.
type Compat struct {
	Enabled            bool                  `yaml:"enabled"`
	Listen             string                `yaml:"listen,omitempty"`
	Token              string                `yaml:"token,omitempty"`
	BuildToken         string                `yaml:"build_token,omitempty"`
	Path               string                `yaml:"path,omitempty"`
	UploadEnabled      bool                  `yaml:"upload_enabled,omitempty"`
	MaxConcurrentNodes int                   `yaml:"max_concurrent_nodes,omitempty"`
	BackendID          string                `yaml:"backend_id,omitempty"`
	Version            string                `yaml:"version,omitempty"`
	BaseURL            string                `yaml:"base_url,omitempty"`
	Targets            []Target              `yaml:"targets,omitempty"`
	TLS                TLS                   `yaml:"tls"`
	ReverseTargets     []CompatReverseTarget `yaml:"reverse_targets,omitempty"`
}

func (c Compat) hasEnabledReverseTargets() bool {
	for _, t := range c.ReverseTargets {
		if t.isEnabled() {
			return true
		}
	}
	return false
}

func (c Compat) enabledReverseTargetCount() int {
	n := 0
	for _, t := range c.ReverseTargets {
		if t.isEnabled() {
			n++
		}
	}
	return n
}

// TLS enables direct TLS termination when both files are supplied. An empty
// pair means plain HTTP, which is the documented reverse-proxy deployment.
type TLS struct {
	CertFile string `yaml:"cert_file,omitempty"`
	KeyFile  string `yaml:"key_file,omitempty"`
}

func (t TLS) Enabled() bool { return t.CertFile != "" && t.KeyFile != "" }

func (t TLS) validate(field string) error {
	if (t.CertFile == "") != (t.KeyFile == "") {
		return fmt.Errorf("%s: cert_file and key_file must be set together", field)
	}
	return nil
}

// LoadConfig reads and normalizes a YAML or JSON configuration file.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if cfg.KoipyConfig != "" {
		source := cfg.KoipyConfig
		if !filepath.IsAbs(source) {
			source = filepath.Join(filepath.Dir(path), source)
		}
		cfg.slaves, err = compat.ReadSlaves(source)
		if err != nil {
			return Config{}, fmt.Errorf("koipy_config: %w", err)
		}
		for _, s := range cfg.slaves {
			id := "koipy-" + s.ID
			for _, b := range cfg.Backends {
				if b.ID == id {
					return Config{}, fmt.Errorf("duplicate configured backend %q", id)
				}
			}
			cfg.Backends = append(cfg.Backends, Backend{ID: id, Name: s.Comment, Kind: string(model.BackendMiaoSpeed), State: string(model.BackendUnknown)})
		}
	}
	if err := cfg.Normalize(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// Normalize applies defaults and validates the configuration. Start calls it
// so programmatic callers get the same treatment as file loaders.
func (c *Config) Normalize() error {
	if c.Role == "" {
		c.Role = RoleStandalone
	}
	switch c.Role {
	case RoleControl, RoleBackend, RoleStandalone:
	default:
		return fmt.Errorf("unknown role %q", c.Role)
	}
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = "data"
	}
	if strings.TrimSpace(c.Control.Listen) == "" {
		c.Control.Listen = "127.0.0.1:8080"
	}
	if strings.TrimSpace(c.Control.DBPath) == "" {
		c.Control.DBPath = filepath.Join(c.DataDir, "tideecho.db")
	}
	if c.Control.AutoDispatch == nil {
		enabled := true
		c.Control.AutoDispatch = &enabled
	}
	if c.Control.TaskTimeoutSeconds <= 0 {
		c.Control.TaskTimeoutSeconds = int((30 * time.Minute) / time.Second)
	}
	if c.Control.MaxAttempts <= 0 {
		c.Control.MaxAttempts = 3
	}
	if strings.TrimSpace(c.Control.APIAuth.Mode) == "" {
		c.Control.APIAuth.Mode = "session"
		if len(c.Control.APIAuth.Tokens) > 0 {
			c.Control.APIAuth.Mode = "bearer"
		}
	}
	if strings.TrimSpace(c.Control.APIAuth.Header) == "" {
		c.Control.APIAuth.Header = "X-TideEcho-User"
	}
	if strings.TrimSpace(c.Backend.ID) == "" {
		c.Backend.ID = "backend-1"
	}
	if strings.TrimSpace(c.Backend.Listen) == "" && !c.Compat.Enabled && !c.Compat.hasEnabledReverseTargets() {
		c.Backend.Listen = "127.0.0.1:8443"
	}
	if c.Backend.MaxConcurrentNodes <= 0 {
		c.Backend.MaxConcurrentNodes = 1
	}
	if strings.TrimSpace(c.SubStore.Target) == "" {
		c.SubStore.Target = "ClashMeta"
	}
	if c.SubStore.ConvertContent == nil {
		enabled := c.SubStore.BaseURL != ""
		c.SubStore.ConvertContent = &enabled
	}
	if c.SubStore.TimeoutSeconds <= 0 {
		c.SubStore.TimeoutSeconds = 30
	}
	if strings.TrimSpace(c.Compat.Path) == "" {
		c.Compat.Path = "/"
	}
	if strings.TrimSpace(c.Compat.BackendID) == "" {
		c.Compat.BackendID = c.Backend.ID
	}
	for i := range c.Compat.ReverseTargets {
		t := &c.Compat.ReverseTargets[i]
		t.ID = strings.TrimSpace(t.ID)
		if t.ID == "" {
			t.ID = fmt.Sprintf("reverse-%d", i+1)
		}
		t.URL = strings.TrimSpace(t.URL)
		t.Token = strings.TrimSpace(t.Token)
		t.BuildToken = strings.TrimSpace(t.BuildToken)
		t.CAFile = strings.TrimSpace(t.CAFile)
		t.CAPEM = strings.TrimSpace(t.CAPEM)
		t.BackendID = strings.TrimSpace(t.BackendID)
		if t.BackendID == "" {
			t.BackendID = c.Compat.BackendID
		}
		t.Version = strings.TrimSpace(t.Version)
		if t.Enabled == nil {
			enabled := true
			t.Enabled = &enabled
		}
	}
	if c.Telegram.PollTimeoutSeconds <= 0 {
		c.Telegram.PollTimeoutSeconds = 30
	}
	if c.Telegram.PollIntervalSeconds <= 0 {
		c.Telegram.PollIntervalSeconds = 2
	}
	if c.Telegram.PageSize < 0 {
		c.Telegram.PageSize = 0
	}
	for i := range c.Backends {
		if strings.TrimSpace(c.Backends[i].Name) == "" {
			c.Backends[i].Name = c.Backends[i].ID
		}
		if strings.TrimSpace(c.Backends[i].State) == "" {
			c.Backends[i].State = string(model.BackendOnline)
		}
		if strings.TrimSpace(c.Backends[i].Kind) == "" {
			c.Backends[i].Kind = string(model.BackendLocal)
		}
		if c.Backends[i].MaxConcurrentNodes <= 0 {
			c.Backends[i].MaxConcurrentNodes = 1
		}
	}
	return c.Validate()
}

// Validate rejects configurations that cannot start. It does not contact any
// remote service.
func (c Config) Validate() error {
	switch c.Role {
	case RoleControl, RoleStandalone:
		if strings.TrimSpace(c.Control.Listen) == "" {
			return fmt.Errorf("control.listen is required for role %s", c.Role)
		}
		if strings.TrimSpace(c.Control.DBPath) == "" {
			return fmt.Errorf("control.db_path is required for role %s", c.Role)
		}
		for _, admin := range c.Control.Admins {
			if strings.TrimSpace(admin) == "" {
				return fmt.Errorf("control.admins contains an empty user id")
			}
		}
		if c.Control.RecordRetentionDays != nil {
			d := *c.Control.RecordRetentionDays
			if d != -1 && d != 0 && (d < 1 || d > 3650) {
				return fmt.Errorf("control.record_retention_days must be -1, 0, or 1..3650, got %d", d)
			}
		}
	case RoleBackend:
		if !c.Compat.Enabled && !c.Compat.hasEnabledReverseTargets() && strings.TrimSpace(c.Backend.Listen) == "" {
			return fmt.Errorf("backend role needs backend.listen, compat.enabled, or compat.reverse_targets")
		}
	default:
		return fmt.Errorf("unknown role %q", c.Role)
	}
	switch c.Control.APIAuth.Mode {
	case "bearer":
		if c.Role == RoleControl || c.Role == RoleStandalone {
			if len(c.Control.APIAuth.Tokens) == 0 {
				return fmt.Errorf("control.api_auth.mode=bearer needs at least one token")
			}
			for token, user := range c.Control.APIAuth.Tokens {
				if strings.TrimSpace(token) == "" || strings.TrimSpace(user) == "" {
					return fmt.Errorf("control.api_auth.tokens contains an empty token or user")
				}
			}
		}
	case "session", "header":
	default:
		return fmt.Errorf("control.api_auth.mode must be session, bearer or header, got %q", c.Control.APIAuth.Mode)
	}
	if err := c.Control.TLS.validate("control.tls"); err != nil {
		return err
	}
	if err := c.Backend.TLS.validate("backend.tls"); err != nil {
		return err
	}
	if err := c.Compat.TLS.validate("compat.tls"); err != nil {
		return err
	}
	if c.Compat.MaxConcurrentNodes < 0 {
		return fmt.Errorf("compat.max_concurrent_nodes must be non-negative")
	}
	if c.Compat.Enabled {
		if strings.TrimSpace(c.Compat.Token) == "" {
			return fmt.Errorf("compat.token is required when compat is enabled")
		}
		if strings.TrimSpace(c.Compat.Listen) == "" {
			return fmt.Errorf("compat.listen is required when compat is enabled")
		}
	}
	seenReverse := map[string]bool{}
	for i, rt := range c.Compat.ReverseTargets {
		id := strings.TrimSpace(rt.ID)
		if id == "" {
			return fmt.Errorf("compat.reverse_targets[%d]: id is required", i)
		}
		if seenReverse[id] {
			return fmt.Errorf("duplicate compat reverse target id %q", id)
		}
		seenReverse[id] = true
		if _, err := compat.ValidateReverseURL(rt.URL); err != nil {
			return fmt.Errorf("compat.reverse_targets[%d] (%s): %w", i, id, err)
		}
		if rt.isEnabled() && strings.TrimSpace(rt.Token) == "" {
			return fmt.Errorf("compat.reverse_targets[%d] (%s): token is required when enabled", i, id)
		}
		if rt.MaxConcurrentNodes < 0 {
			return fmt.Errorf("compat.reverse_targets[%d] (%s): max_concurrent_nodes must be non-negative", i, id)
		}
		if rt.PoolSize < 0 || rt.PoolSize > 16 {
			return fmt.Errorf("compat.reverse_targets[%d] (%s): pool_size must be between 0 and 16", i, id)
		}
	}
	if _, err := c.buildTargets(c.Targets); err != nil {
		return fmt.Errorf("targets: %w", err)
	}
	seen := map[string]bool{}
	for _, backend := range c.Backends {
		id := strings.TrimSpace(backend.ID)
		if id == "" {
			return fmt.Errorf("backends contains an empty id")
		}
		if seen[id] {
			return fmt.Errorf("duplicate backend id %q", id)
		}
		seen[id] = true
		switch model.BackendKind(backend.Kind) {
		case model.BackendLocal, model.BackendRemote, model.BackendMiaoSpeed:
		case model.BackendAgent:
			return fmt.Errorf("backend %q: agent backends join with an enrollment code and cannot be configured", id)
		default:
			return fmt.Errorf("backend %q has unknown kind %q", id, backend.Kind)
		}
		if model.BackendKind(backend.Kind) == model.BackendRemote && strings.TrimSpace(backend.Address) == "" {
			return fmt.Errorf("remote backend %q needs an address", id)
		}
		switch model.BackendState(backend.State) {
		case model.BackendOnline, model.BackendOffline, model.BackendDegraded, model.BackendUnknown:
		default:
			return fmt.Errorf("backend %q has unknown state %q", id, backend.State)
		}
		if _, err := c.buildTargets(backend.Targets); err != nil {
			return fmt.Errorf("backend %q targets: %w", id, err)
		}
	}
	if _, err := c.buildTargets(c.Backend.Targets); err != nil {
		return fmt.Errorf("backend.targets: %w", err)
	}
	if _, err := c.buildTargets(c.Compat.Targets); err != nil {
		return fmt.Errorf("compat.targets: %w", err)
	}
	seenUsers := map[string]bool{}
	for i, user := range c.Users {
		if strings.TrimSpace(user.ID) == "" {
			return fmt.Errorf("users[%d] has an empty id", i)
		}
		if seenUsers[user.ID] {
			return fmt.Errorf("duplicate user id %q", user.ID)
		}
		seenUsers[user.ID] = true
	}
	return nil
}

// Summary returns a credential-free description for startup logs.
func (c Config) Summary() string {
	parts := []string{"role=" + string(c.Role)}
	if c.Role == RoleControl || c.Role == RoleStandalone {
		parts = append(parts, "control="+c.Control.Listen, "db="+c.Control.DBPath)
	}
	if c.Role == RoleBackend && strings.TrimSpace(c.Backend.Listen) != "" {
		parts = append(parts, "worker="+c.Backend.Listen)
	}
	if c.Compat.Enabled {
		parts = append(parts, "compat="+c.Compat.Listen)
	}
	if n := c.Compat.enabledReverseTargetCount(); n > 0 {
		parts = append(parts, fmt.Sprintf("compat_reverse=%d", n))
	}
	if c.Telegram.Token != "" && (c.Role == RoleControl || c.Role == RoleStandalone) {
		parts = append(parts, "telegram=enabled")
	}
	if c.SubStore.BaseURL != "" {
		parts = append(parts, "substore="+c.SubStore.Target)
	}
	return strings.Join(parts, " ")
}

// buildTargets converts deployment target configuration into engine targets.
// The engine purpose type is unexported, so each accepted name is assigned
// from an untyped constant, mirroring the accepted purpose list.
func (c Config) buildTargets(in []Target) ([]engine.Target, error) {
	if len(in) == 0 {
		return nil, nil
	}
	out := make([]engine.Target, 0, len(in))
	for i, raw := range in {
		var target engine.Target
		switch strings.ToLower(strings.TrimSpace(raw.Purpose)) {
		case "latency":
			target.Purpose = "latency"
		case "download":
			target.Purpose = "download"
		case "upload":
			target.Purpose = "upload"
		case "entry_echo":
			target.Purpose = "entry_echo"
		case "exit_echo_v4":
			target.Purpose = "exit_echo_v4"
		case "exit_echo_v6":
			target.Purpose = "exit_echo_v6"
		case "exit_echo":
			target.Purpose = "exit_echo"
		case "udp_echo":
			target.Purpose = "udp_echo"
		case "dns":
			target.Purpose = "dns"
		case "ip_risk":
			target.Purpose = "ip_risk"
		case "speedtest":
			target.Purpose = "speedtest"
		case "ssh":
			target.Purpose = "ssh"
		case "service":
			target.Purpose = "service"
			if strings.TrimSpace(raw.Service) == "" && strings.TrimSpace(raw.ItemID) == "" {
				return nil, fmt.Errorf("targets[%d]: service target needs service or item_id", i)
			}
		default:
			return nil, fmt.Errorf("targets[%d]: unknown purpose %q", i, raw.Purpose)
		}
		target.URL = strings.TrimSpace(raw.URL)
		target.SizeBytes = raw.SizeBytes
		target.Match = raw.Match
		target.Service = strings.TrimSpace(raw.Service)
		target.ItemID = strings.TrimSpace(raw.ItemID)
		target.HTTPHeader = raw.HTTPHeader
		out = append(out, target)
	}
	for _, problem := range engine.ValidateTargets(out) {
		return nil, problem
	}
	return out, nil
}

// targetsOrDefault returns the backend's own targets when configured, else the
// top-level targets shared by the deployment.
func (c Config) targetsOrDefault(in []Target) ([]engine.Target, error) {
	if len(in) > 0 {
		return c.buildTargets(in)
	}
	return c.buildTargets(c.Targets)
}

// substoreConfig returns nil when no conversion service is configured, so the
// importer fetches subscription URLs directly and parses inline content
// natively.
func (c Config) substoreConfig() *importer.SubStoreConfig {
	if strings.TrimSpace(c.SubStore.BaseURL) == "" {
		return nil
	}
	return &importer.SubStoreConfig{
		BaseURL:          strings.TrimSpace(c.SubStore.BaseURL),
		Target:           c.SubStore.Target,
		SubscriptionName: c.SubStore.SubscriptionName,
		ConvertContent:   c.SubStore.ConvertContent != nil && *c.SubStore.ConvertContent,
		Timeout:          time.Duration(c.SubStore.TimeoutSeconds) * time.Second,
	}
}
