package control

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/tideecho/tideecho/internal/compat"
	"github.com/tideecho/tideecho/internal/model"
)

const (
	KoipyModeForward = "forward"
	KoipyModeReverse = "reverse"

	KoipySourceWeb    = "web"
	KoipySourceConfig = "config"

	koipySlavesSettingKey  = "koipy_slaves"
	koipyReversePathPrefix = "/v1/compat/reverse/"
)

// KoipySlaveSpec is the API request/preview shape for Web-managed Koipy
// (MiaoSpeed) slave backends.
type KoipySlaveSpec struct {
	ID              string         `json:"id"`
	Name            string         `json:"name"`
	Mode            string         `json:"mode"`
	Address         string         `json:"address,omitempty"`
	Path            string         `json:"path,omitempty"`
	Token           string         `json:"token,omitempty"`
	ClearToken      bool           `json:"clear_token,omitempty"`
	BuildToken      string         `json:"build_token,omitempty"`
	ClearBuildToken bool           `json:"clear_build_token,omitempty"`
	TLS             bool           `json:"tls,omitempty"`
	SkipCertVerify  bool           `json:"skip_cert_verify,omitempty"`
	APIVersion      int            `json:"api_version"`
	Option          compat.Configs `json:"option"`
	Hidden          *bool          `json:"hidden,omitempty"`
	Source          string         `json:"source,omitempty"`
	CreateOnly      bool           `json:"create_only,omitempty"`
}

// KoipySlaveRecord is the persisted configuration of one Web-managed Koipy
// slave stored in system_settings["koipy_slaves"] (never returned with
// plaintext secrets to clients).
type KoipySlaveRecord struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Mode           string         `json:"mode"`
	Address        string         `json:"address,omitempty"`
	Path           string         `json:"path,omitempty"`
	Token          string         `json:"token,omitempty"`
	BuildToken     string         `json:"build_token,omitempty"`
	TLS            bool           `json:"tls,omitempty"`
	SkipCertVerify bool           `json:"skip_cert_verify,omitempty"`
	APIVersion     int            `json:"api_version"`
	Option         compat.Configs `json:"option"`
	Hidden         bool           `json:"hidden,omitempty"`
	Source         string         `json:"source,omitempty"`
}

// KoipySlaveView is the sanitized administrator view of a Koipy slave backend.
// Plaintext token and build_token are never included.
type KoipySlaveView struct {
	Mode           string         `json:"mode"`
	Source         string         `json:"source"`
	Address        string         `json:"address,omitempty"`
	Path           string         `json:"path,omitempty"`
	TLS            bool           `json:"tls,omitempty"`
	SkipCertVerify bool           `json:"skip_cert_verify,omitempty"`
	APIVersion     int            `json:"api_version"`
	Option         compat.Configs `json:"option"`
	HasToken       bool           `json:"has_token"`
	TokenHint      string         `json:"token_hint,omitempty"`
	HasBuildToken  bool           `json:"has_build_token"`
	BuildTokenHint string         `json:"build_token_hint,omitempty"`
	ReversePath    string         `json:"reverse_path,omitempty"`
	ReverseURL     string         `json:"reverse_url,omitempty"`
	Connected      bool           `json:"connected,omitempty"`
}

// KoipyParseRequest wraps a raw koipy YAML snippet for POST /v1/admin/backends/koipy/parse.
type KoipyParseRequest struct {
	YAML string `json:"yaml"`
}

// KoipyParseResult returns normalized slave specs parsed from a pasted YAML snippet.
type KoipyParseResult struct {
	Slaves []KoipySlaveSpec `json:"slaves"`
}

// KoipyReverseMountPath computes the shared control HTTP/WebSocket path for a
// Web-managed reverse Koipy slave.
func KoipyReverseMountPath(id, customPath string) string {
	id = strings.TrimSpace(id)
	sub := strings.Trim(strings.TrimSpace(customPath), "/")
	prefix := strings.TrimPrefix(koipyReversePathPrefix, "/") + id
	if sub == prefix {
		sub = ""
	} else if strings.HasPrefix(sub, prefix+"/") {
		sub = strings.TrimPrefix(sub, prefix+"/")
	}
	if sub == "" {
		return koipyReversePathPrefix + id
	}
	return koipyReversePathPrefix + id + "/" + sub
}

// KoipyReverseWSURL converts an HTTP(S) control origin and reverse mount path
// into a ws:// or wss:// WebSocket URL for MiaoSpeed reverse configuration.
func KoipyReverseWSURL(origin, mountPath string) string {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" || mountPath == "" {
		return ""
	}
	wsOrigin := strings.Replace(strings.Replace(origin, "https://", "wss://", 1), "http://", "ws://", 1)
	if !strings.HasPrefix(mountPath, "/") {
		mountPath = "/" + mountPath
	}
	return wsOrigin + mountPath
}

// KoipySlaveRecordFromCompat converts a compat.Slave (such as a static
// koipy_config entry) into a KoipySlaveRecord for metadata display.
func KoipySlaveRecordFromCompat(id string, s compat.Slave, source string) KoipySlaveRecord {
	mode := KoipyModeForward
	if s.Reverse {
		mode = KoipyModeReverse
	}
	name := strings.TrimSpace(s.Comment)
	if name == "" {
		name = id
	}
	p := s.Path
	if p == "" {
		p = "/"
	}
	opt := s.Option
	opt.Scripts = nil
	addr := s.Address
	if s.Reverse {
		addr = s.Listen
	}
	return KoipySlaveRecord{
		ID:             id,
		Name:           name,
		Mode:           mode,
		Address:        addr,
		Path:           p,
		Token:          s.Token,
		BuildToken:     s.BuildToken,
		TLS:            s.TLS,
		SkipCertVerify: s.SkipVerify,
		APIVersion:     opt.ApiVersion,
		Option:         opt,
		Hidden:         s.Hidden,
		Source:         source,
	}
}

// ToCompatSlave converts a Web-managed KoipySlaveRecord into a compat.Slave
// ready for compat.NewSlaveClient. For reverse Web slaves, Path is set to the
// mounted shared-port HTTP path (/v1/compat/reverse/{id}[/{subpath}]).
func (r KoipySlaveRecord) ToCompatSlave() compat.Slave {
	opt := r.Option
	opt.ApiVersion = r.APIVersion
	opt.Scripts = nil
	s := compat.Slave{
		ID:         r.ID,
		Comment:    r.Name,
		Address:    r.Address,
		Path:       r.Path,
		Token:      r.Token,
		BuildToken: r.BuildToken,
		Hidden:     r.Hidden,
		TLS:        r.TLS,
		SkipVerify: r.SkipCertVerify,
		Reverse:    r.Mode == KoipyModeReverse,
		Type:       "miaospeed",
		Option:     opt,
	}
	if s.Reverse {
		s.Address = ""
		if r.Source == KoipySourceWeb || r.Source == "" {
			s.Path = KoipyReverseMountPath(r.ID, r.Path)
		}
	} else {
		if s.Path == "" {
			s.Path = "/"
		}
		if !strings.HasPrefix(s.Path, "/") {
			s.Path = "/" + s.Path
		}
	}
	return s
}

// View returns the sanitized administrator view without plaintext secrets.
func (r KoipySlaveRecord) View(origin string, connected bool) KoipySlaveView {
	source := r.Source
	if source == "" {
		source = KoipySourceWeb
	}
	opt := r.Option
	opt.ApiVersion = r.APIVersion
	opt.Scripts = nil
	v := KoipySlaveView{
		Mode:           r.Mode,
		Source:         source,
		Address:        r.Address,
		Path:           r.Path,
		TLS:            r.TLS,
		SkipCertVerify: r.SkipCertVerify,
		APIVersion:     r.APIVersion,
		Option:         opt,
		HasToken:       strings.TrimSpace(r.Token) != "",
		TokenHint:      maskSecret(r.Token),
		HasBuildToken:  strings.TrimSpace(r.BuildToken) != "",
		BuildTokenHint: maskSecret(r.BuildToken),
		Connected:      connected,
	}
	if r.Mode == KoipyModeReverse && source == KoipySourceWeb {
		v.ReversePath = KoipyReverseMountPath(r.ID, r.Path)
		v.ReverseURL = KoipyReverseWSURL(origin, v.ReversePath)
	}
	return v
}

func validateKoipySlaveID(id string) error {
	if id == "" {
		return requestError(CodeInvalid, "koipy backend id is required")
	}
	if len(id) > 64 {
		return requestError(CodeInvalid, "koipy backend id must be at most 64 characters")
	}
	if strings.Contains(id, "..") {
		return requestError(CodeInvalid, "koipy backend id contains invalid sequence")
	}
	for i, ch := range id {
		ok := (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') ||
			(i > 0 && (ch == '-' || ch == '_' || ch == '.'))
		if !ok {
			return requestError(CodeInvalid, "koipy backend id must start with an alphanumeric character and use only letters, digits, '.', '_' or '-'")
		}
	}
	return nil
}

func normalizeKoipyPath(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "/", nil
	}
	if strings.ContainsAny(raw, "?#\\ \t\r\n") {
		return "", requestError(CodeInvalid, "koipy path must not contain query, fragment, backslash, or whitespace")
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", requestError(CodeInvalid, "koipy path must not contain '..'")
		}
	}
	cleaned := path.Clean("/" + strings.TrimLeft(raw, "/"))
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	return cleaned, nil
}

func validateKoipyForwardAddress(addr, p string) error {
	if addr == "" {
		return requestError(CodeInvalid, "forward koipy slave requires an address (host:port)")
	}
	if strings.ContainsAny(addr, "/@?#\\ \t\r\n") {
		return requestError(CodeInvalid, "invalid forward address %q (use host:port without scheme or path)", addr)
	}
	u := url.URL{Scheme: "ws", Host: addr, Path: p}
	parsed, err := url.Parse(u.String())
	if err != nil || parsed.Host == "" {
		return requestError(CodeInvalid, "invalid forward address %q", addr)
	}
	return nil
}

// LoadStoredKoipySlaves returns all persisted Web-managed Koipy slaves keyed by backend ID.
func (c *Controller) LoadStoredKoipySlaves(ctx context.Context) (map[string]KoipySlaveRecord, error) {
	out := map[string]KoipySlaveRecord{}
	_, err := c.loadSettingJSON(ctx, koipySlavesSettingKey, &out)
	if err != nil {
		return nil, err
	}
	for id, rec := range out {
		rec.ID = id
		if rec.Source == "" {
			rec.Source = KoipySourceWeb
		}
		out[id] = rec
	}
	return out, nil
}

// SetDynamicSlaveSupports replaces the live capability lookup map for
// dynamically managed Koipy slaves without requiring a restart.
func (c *Controller) SetDynamicSlaveSupports(supports map[string]func(itemID string) bool) {
	cp := make(map[string]func(itemID string) bool, len(supports))
	for k, v := range supports {
		if v != nil {
			cp[k] = v
		}
	}
	c.slaveMu.Lock()
	c.dynamicSlaveSupports = cp
	c.slaveMu.Unlock()
	c.store.bumpCatalogVersion()
}

func (c *Controller) setDynamicSlaveSupportsFromRecords(slaves map[string]KoipySlaveRecord) {
	supports := make(map[string]func(string) bool, len(slaves))
	for id, rec := range slaves {
		opt := rec.Option
		opt.ApiVersion = rec.APIVersion
		supports[id] = func(itemID string) bool {
			return compat.SlaveOptionSupports(opt, itemID)
		}
	}
	c.SetDynamicSlaveSupports(supports)
}

func (c *Controller) loadDynamicSlaveSupports(ctx context.Context) {
	slaves, err := c.LoadStoredKoipySlaves(ctx)
	if err != nil || len(slaves) == 0 {
		return
	}
	c.setDynamicSlaveSupportsFromRecords(slaves)
	// No reverse WebSocket survives a process restart: mark previously online
	// reverse Koipy slaves offline until they reconnect.
	for id, rec := range slaves {
		if rec.Mode != KoipyModeReverse {
			continue
		}
		_ = c.updateBackend(ctx, id, func(b *Backend) {
			if b.Kind == model.BackendMiaoSpeed && b.State == model.BackendOnline {
				b.State = model.BackendOffline
			}
		})
	}
}

func (c *Controller) slaveSupportsFor(id string) func(itemID string) bool {
	c.slaveMu.RLock()
	fn := c.dynamicSlaveSupports[id]
	c.slaveMu.RUnlock()
	if fn != nil {
		return fn
	}
	return c.cfg.SlaveSupports[id]
}

func (c *Controller) staticKoipySlaves() map[string]KoipySlaveRecord {
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	if applier == nil {
		return nil
	}
	return applier.StaticKoipySlaves()
}

func (c *Controller) isStaticKoipySlave(id string) bool {
	static := c.staticKoipySlaves()
	if len(static) == 0 {
		return false
	}
	_, ok := static[id]
	return ok
}

func (c *Controller) koipyReverseHandler(id string) http.Handler {
	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()
	if applier == nil {
		return nil
	}
	return applier.KoipyReverseHandler(id)
}

// SetKoipyReverseState updates the persisted connectivity state of a reverse
// Koipy backend when an msr-v1 session connects or disconnects.
func (c *Controller) SetKoipyReverseState(ctx context.Context, id string, state model.BackendState) {
	if !validBackendState(state) {
		return
	}
	_ = c.updateBackend(ctx, id, func(b *Backend) {
		if b.Kind != model.BackendMiaoSpeed {
			return
		}
		b.State = state
		if state == model.BackendOnline {
			b.LastSeen = c.now()
			b.Failure = nil
		}
	})
}

// ParseKoipySlavesYAML parses a pasted koipy YAML snippet in memory (admin only)
// without modifying stored state or writing secrets to audit logs.
func (c *Controller) ParseKoipySlavesYAML(ctx context.Context, actor, rawYAML string) ([]KoipySlaveSpec, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return nil, err
	}
	if strings.TrimSpace(rawYAML) == "" {
		return nil, requestError(CodeInvalid, "koipy YAML content is required")
	}
	slaves, err := compat.ParseSlavesYAML([]byte(rawYAML), "")
	if err != nil {
		return nil, requestError(CodeInvalid, "%s", err.Error())
	}
	out := make([]KoipySlaveSpec, 0, len(slaves))
	for _, s := range slaves {
		mode := KoipyModeForward
		addr := s.Address
		if s.Reverse {
			mode = KoipyModeReverse
			addr = ""
		}
		name := strings.TrimSpace(s.Comment)
		if name == "" {
			name = s.ID
		}
		opt := s.Option
		opt.Scripts = nil
		hidden := s.Hidden
		out = append(out, KoipySlaveSpec{
			ID:             s.ID,
			Name:           name,
			Mode:           mode,
			Address:        addr,
			Path:           s.Path,
			Token:          s.Token,
			BuildToken:     s.BuildToken,
			TLS:            s.TLS,
			SkipCertVerify: s.SkipVerify,
			APIVersion:     opt.ApiVersion,
			Option:         opt,
			Hidden:         &hidden,
			Source:         KoipySourceWeb,
		})
	}
	return out, nil
}

// SaveKoipySlave validates, persists, and hot-reloads a Web-managed Koipy
// (MiaoSpeed) slave backend (admin only).
func (c *Controller) SaveKoipySlave(ctx context.Context, actor string, in KoipySlaveSpec) (AdminBackendDetail, error) {
	return c.saveKoipySlave(ctx, actor, in, "", false)
}

func (c *Controller) saveKoipySlave(ctx context.Context, actor string, in KoipySlaveSpec, origin string, updateOnly bool) (AdminBackendDetail, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return AdminBackendDetail{}, err
	}

	id := strings.TrimSpace(in.ID)
	if err := validateKoipySlaveID(id); err != nil {
		return AdminBackendDetail{}, err
	}
	if c.isStaticKoipySlave(id) {
		return AdminBackendDetail{}, requestError(CodeConflict, "koipy backend %q is configured via koipy_config and is read-only", id)
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = id
	}
	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	if mode == "" {
		mode = KoipyModeForward
	}
	if mode != KoipyModeForward && mode != KoipyModeReverse {
		return AdminBackendDetail{}, requestError(CodeInvalid, "koipy mode must be %q or %q", KoipyModeForward, KoipyModeReverse)
	}

	if in.APIVersion < 0 || in.APIVersion > 3 || in.Option.ApiVersion < 0 || in.Option.ApiVersion > 3 {
		return AdminBackendDetail{}, requestError(CodeInvalid, "api_version must be between 0 and 3")
	}
	opt := in.Option
	opt.Scripts = nil
	opt.DownloadURL = strings.TrimSpace(opt.DownloadURL)
	opt.UploadURL = strings.TrimSpace(opt.UploadURL)
	opt.PingAddress = strings.TrimSpace(opt.PingAddress)
	opt.STUNURL = strings.TrimSpace(opt.STUNURL)
	if opt.DownloadDuration < 0 || opt.UploadDuration < 0 || opt.DownloadThreading < 0 ||
		opt.UploadThreading < 0 || opt.PingAverageOver < 0 || opt.TaskRetry < 0 || opt.TaskTimeout < 0 {
		return AdminBackendDetail{}, requestError(CodeInvalid, "koipy option durations, threading, retries, and timeout must be non-negative")
	}
	apiVersion := in.APIVersion
	if apiVersion != 0 {
		opt.ApiVersion = apiVersion
	} else {
		apiVersion = opt.ApiVersion
	}

	cleanPath, err := normalizeKoipyPath(in.Path)
	if err != nil {
		return AdminBackendDetail{}, err
	}
	address := strings.TrimSpace(in.Address)
	if mode == KoipyModeForward {
		if err := validateKoipyForwardAddress(address, cleanPath); err != nil {
			return AdminBackendDetail{}, err
		}
	} else {
		address = ""
	}

	c.configMu.Lock()
	defer c.configMu.Unlock()

	slaves, err := c.LoadStoredKoipySlaves(ctx)
	if err != nil {
		return AdminBackendDetail{}, err
	}
	existingRec, existedWeb := slaves[id]
	existingBackend, backendErr := c.store.loadBackend(id)
	backendExists := backendErr == nil
	if backendErr != nil && !IsCode(backendErr, CodeNotFound) {
		return AdminBackendDetail{}, backendErr
	}
	if backendExists && existingBackend.Kind != model.BackendMiaoSpeed {
		return AdminBackendDetail{}, requestError(CodeConflict, "backend id %q already belongs to a %s backend", id, existingBackend.Kind)
	}
	if updateOnly && !existedWeb {
		return AdminBackendDetail{}, notFound("koipy backend " + id)
	}
	if in.CreateOnly && (existedWeb || backendExists) {
		return AdminBackendDetail{}, requestError(CodeConflict, "backend id %q already exists", id)
	}

	token := strings.TrimSpace(in.Token)
	if in.ClearToken {
		return AdminBackendDetail{}, requestError(CodeInvalid, "token is required for koipy slave")
	}
	if token == "" {
		if existedWeb {
			token = existingRec.Token
		}
	}
	if token == "" {
		return AdminBackendDetail{}, requestError(CodeInvalid, "token is required for koipy slave")
	}

	buildToken := strings.TrimSpace(in.BuildToken)
	if in.ClearBuildToken {
		buildToken = ""
	} else if buildToken == "" && existedWeb {
		buildToken = existingRec.BuildToken
	}

	hidden := false
	if backendExists {
		hidden = existingBackend.Hidden
	} else if existedWeb {
		hidden = existingRec.Hidden
	}
	if in.Hidden != nil {
		hidden = *in.Hidden
	}

	// Verify reverse mount path does not conflict with any other reverse slave.
	if mode == KoipyModeReverse {
		mountPath := KoipyReverseMountPath(id, cleanPath)
		for otherID, other := range slaves {
			if otherID == id || other.Mode != KoipyModeReverse {
				continue
			}
			if strings.EqualFold(KoipyReverseMountPath(otherID, other.Path), mountPath) {
				return AdminBackendDetail{}, requestError(CodeConflict, "reverse path %q conflicts with backend %q", mountPath, otherID)
			}
		}
	}

	rec := KoipySlaveRecord{
		ID:             id,
		Name:           name,
		Mode:           mode,
		Address:        address,
		Path:           cleanPath,
		Token:          token,
		BuildToken:     buildToken,
		TLS:            in.TLS && mode == KoipyModeForward,
		SkipCertVerify: in.SkipCertVerify && mode == KoipyModeForward,
		APIVersion:     apiVersion,
		Option:         opt,
		Hidden:         hidden,
		Source:         KoipySourceWeb,
	}

	// Dry-run compat.NewSlaveClient before persisting to ensure config is constructible.
	probeClient, err := compat.NewSlaveClient(rec.ToCompatSlave(), "")
	if err != nil {
		return AdminBackendDetail{}, requestError(CodeInvalid, "invalid koipy slave configuration: %s", err.Error())
	}
	_ = probeClient.Close()

	updatedSlaves := make(map[string]KoipySlaveRecord, len(slaves)+1)
	for k, v := range slaves {
		updatedSlaves[k] = v
	}
	updatedSlaves[id] = rec

	c.settingsMu.RLock()
	applier := c.applier
	c.settingsMu.RUnlock()

	if applier != nil {
		if err := applier.ApplyKoipySlaves(updatedSlaves); err != nil {
			return AdminBackendDetail{}, requestError(CodeInvalid, "apply koipy slave failed: %s", err.Error())
		}
	}

	now := c.now()
	backendAddr := rec.Address
	if rec.Mode == KoipyModeReverse {
		backendAddr = KoipyReverseMountPath(rec.ID, rec.Path)
	}
	state := model.BackendUnknown
	registered, lastSeen := now, now
	var failure *model.Failure
	if backendExists {
		if !existingBackend.Registered.IsZero() {
			registered = existingBackend.Registered
		}
		sameEndpoint := existedWeb && existingRec.Mode == rec.Mode &&
			existingRec.Address == rec.Address && existingRec.Path == rec.Path &&
			existingRec.TLS == rec.TLS && existingRec.Token == rec.Token &&
			existingRec.BuildToken == rec.BuildToken
		if sameEndpoint {
			state = existingBackend.State
			if !existingBackend.LastSeen.IsZero() {
				lastSeen = existingBackend.LastSeen
			}
			failure = existingBackend.Failure
		}
	}
	if rec.Mode == KoipyModeReverse && applier != nil && applier.KoipyReverseConnected(id) {
		state = model.BackendOnline
		lastSeen = now
		failure = nil
	}

	backend := Backend{
		Backend: model.Backend{
			ID:         id,
			Name:       name,
			Kind:       model.BackendMiaoSpeed,
			Address:    backendAddr,
			State:      state,
			Registered: registered,
			LastSeen:   lastSeen,
			Failure:    failure,
		},
		MaxConcurrentNodes: 1,
		Hidden:             hidden,
	}

	if err := c.saveKoipySlavesSetting(ctx, actor, id, updatedSlaves); err != nil {
		if applier != nil {
			_ = applier.ApplyKoipySlaves(slaves)
		}
		return AdminBackendDetail{}, err
	}
	if err := c.store.putBackend(backend, now, actor); err != nil {
		_ = c.saveKoipySlavesSetting(ctx, "", "", slaves)
		if applier != nil {
			_ = applier.ApplyKoipySlaves(slaves)
		}
		return AdminBackendDetail{}, err
	}
	c.setDynamicSlaveSupportsFromRecords(updatedSlaves)
	c.retireExecutor(id)

	connected := false
	if applier != nil && rec.Mode == KoipyModeReverse {
		connected = applier.KoipyReverseConnected(id)
	}
	kv := rec.View(origin, connected)
	return AdminBackendDetail{
		BackendView:        backendView(backend),
		Address:            backend.Address,
		MaxConcurrentNodes: max(1, backend.MaxConcurrentNodes),
		Targets:            []TargetSpec{},
		HasToken:           kv.HasToken,
		TokenHint:          kv.TokenHint,
		HasBuildToken:      kv.HasBuildToken,
		BuildTokenHint:     kv.BuildTokenHint,
		SpeedConfigurable:  speedConfigurable(backend.Kind),
		Koipy:              &kv,
	}, nil
}

func (c *Controller) saveKoipySlavesSetting(ctx context.Context, actor, subjectID string, slaves map[string]KoipySlaveRecord) error {
	raw, err := json.Marshal(slaves)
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
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		koipySlavesSettingKey, string(raw), now); err != nil {
		return err
	}
	if actor != "" && subjectID != "" {
		// Audit only the backend ID; never record token/build_token values.
		if err = auditIdentity(tx, now, actor, "", "backend.koipy.save", subjectID); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	c.store.bumpCatalogVersion()
	return nil
}
