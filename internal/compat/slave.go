package compat

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"go.yaml.in/yaml/v3"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/worker"
)

const (
	minStallTimeout = 30 * time.Second
	maxStallTimeout = 180 * time.Second
	minReversePool  = 1
	maxReversePool  = 16
)

// Slave reads only the execution settings from koipy's slaveConfig. Bot,
// licensing, callbacks and user databases belong to their original instance.
type Slave struct {
	ID          string   `yaml:"id"`
	Comment     string   `yaml:"comment"`
	Address     string   `yaml:"address"`
	Path        string   `yaml:"path"`
	Token       string   `yaml:"token"`
	BuildToken  string   `yaml:"buildtoken"`
	Invoker     string   `yaml:"invoker,omitempty"`
	Proxy       string   `yaml:"proxy,omitempty"`
	SpeedFiles  []string `yaml:"speedFiles,omitempty"`
	PoolSize    int      `yaml:"poolSize,omitempty"`
	Hidden      bool     `yaml:"hidden"`
	TLS         bool     `yaml:"tls"`
	SkipVerify  bool     `yaml:"skipCertVerify"`
	MTLS        bool     `yaml:"mtls"`
	CA          string   `yaml:"caCertFile"`
	Cert        string   `yaml:"clientCertFile"`
	Key         string   `yaml:"clientKeyFile"`
	CAPEM       string   `yaml:"-"`
	CertPEM     string   `yaml:"-"`
	KeyPEM      string   `yaml:"-"`
	Reverse     bool     `yaml:"reverse"`
	Listen      string   `yaml:"reverseListen"`
	ReverseTLS  bool     `yaml:"reverseTLS"`
	ReverseCert string   `yaml:"reverseCertFile"`
	ReverseKey  string   `yaml:"reverseKeyFile"`
	Type        string   `yaml:"type"`
	Option      Configs  `yaml:"option"`
}

// ValidateProxyURL validates an optional forward HTTP/HTTPS proxy URL without
// echoing credentials in returned errors.
func ValidateProxyURL(raw string) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, errors.New("invalid slave proxy URL")
	}
	scheme := strings.ToLower(strings.TrimSpace(u.Scheme))
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("slave proxy URL must use http or https scheme")
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return nil, errors.New("slave proxy URL must include a host")
	}
	return u, nil
}

// MaskProxyURL returns a credential-free display hint for a proxy URL.
func MaskProxyURL(raw string) string {
	u, err := ValidateProxyURL(raw)
	if err != nil || u == nil {
		return ""
	}
	clean := url.URL{
		Scheme: strings.ToLower(u.Scheme),
		Host:   u.Host,
	}
	if u.User != nil {
		return clean.Scheme + "://***@" + clean.Host
	}
	return clean.String()
}

func clampPoolSize(n int) int {
	if n < minReversePool {
		return minReversePool
	}
	if n > maxReversePool {
		return maxReversePool
	}
	return n
}

func cleanSpeedFiles(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := make(map[string]struct{}, len(in))
	for _, raw := range in {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func ReadSlaves(path string) ([]Slave, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseSlavesYAML(data, filepath.Dir(path))
}

// ParseSlavesYAML parses MiaoSpeed slaves from a koipy YAML document in memory.
// It accepts:
//   - full koipy config with slaveConfig.slaves
//   - a top-level slaves list
//   - a bare YAML sequence of slave objects
//   - a single slave YAML mapping
//
// When baseDir is non-empty (file-based koipy_config loading), hidden entries
// are skipped, reverse slaves require reverseListen (and reverse TLS cert/key
// when reverseTLS is set), and relative certificate paths are resolved against
// baseDir. When baseDir is empty (in-memory/Web YAML snippet parsing), reverse
// slaves may omit reverseListen because they share the control server port.
func ParseSlavesYAML(data []byte, baseDir string) ([]Slave, error) {
	raw := bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if strings.TrimSpace(string(raw)) == "" {
		return nil, errors.New("empty koipy YAML")
	}
	var root yaml.Node
	if err := yaml.Unmarshal(raw, &root); err != nil {
		if baseDir != "" {
			return nil, errors.New("invalid koipy YAML or slave options")
		}
		repaired, ok := repairPastedYAMLIndent(raw)
		if !ok || yaml.Unmarshal(repaired, &root) != nil {
			return nil, errors.New("invalid koipy YAML or slave options")
		}
	}
	node := &root
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil, errors.New("empty koipy YAML")
		}
		node = node.Content[0]
	}

	rawSlaves, isSingle, err := extractSlaveNodes(node)
	if err != nil {
		return nil, err
	}

	var out []Slave
	seen := map[string]bool{}
	for i, s := range rawSlaves {
		s.ID = strings.TrimSpace(s.ID)
		s.Comment = strings.TrimSpace(s.Comment)
		s.Address = strings.TrimSpace(s.Address)
		s.Path = strings.TrimSpace(s.Path)
		s.Token = strings.TrimSpace(s.Token)
		s.BuildToken = strings.TrimSpace(s.BuildToken)
		s.Invoker = strings.TrimSpace(s.Invoker)
		s.Proxy = strings.TrimSpace(s.Proxy)
		s.SpeedFiles = cleanSpeedFiles(s.SpeedFiles)
		s.Listen = strings.TrimSpace(s.Listen)
		s.Type = strings.TrimSpace(s.Type)

		if baseDir != "" {
			if s.Hidden || !strings.EqualFold(s.Type, "miaospeed") {
				continue
			}
			s.Type = "miaospeed"
		} else {
			if s.Type != "" && !strings.EqualFold(s.Type, "miaospeed") {
				continue
			}
			if !isSingle && s.Type == "" && s.Token == "" && s.Address == "" && !s.Reverse {
				continue
			}
			if s.Hidden && !isSingle && s.Token == "" && s.Address == "" && !s.Reverse {
				continue
			}
			s.Type = "miaospeed"
		}
		// Koipy 3 uses the comment as the transport key for unnamed reverse slaves.
		if s.Reverse && s.ID == "" && s.Comment != "" {
			s.ID = s.Comment
			if !registrationName.MatchString(s.ID) || strings.Contains(s.ID, "..") {
				s.ID = registrationID("reverse/" + s.Comment)
			}
		}
		if s.ID == "" || seen[s.ID] || s.Token == "" || s.Option.ApiVersion < 0 || s.Option.ApiVersion > 3 {
			return nil, fmt.Errorf("invalid id, token or API version in koipy slave %d", i+1)
		}
		seen[s.ID] = true
		if s.Proxy != "" {
			if _, perr := ValidateProxyURL(s.Proxy); perr != nil {
				return nil, fmt.Errorf("slave %d: %w", i+1, perr)
			}
		}
		hasClientCert := strings.TrimSpace(s.Cert) != "" || strings.TrimSpace(s.CertPEM) != ""
		hasClientKey := strings.TrimSpace(s.Key) != "" || strings.TrimSpace(s.KeyPEM) != ""
		if s.MTLS && (s.Reverse || !s.TLS || !hasClientCert || !hasClientKey) {
			return nil, fmt.Errorf("slave %d requires forward TLS and a client certificate/key for mTLS", i+1)
		}
		s.Path = "/" + strings.TrimLeft(s.Path, "/")
		if s.Reverse && baseDir != "" && (s.Listen == "" || s.ReverseTLS && (s.ReverseCert == "" || s.ReverseKey == "")) {
			return nil, fmt.Errorf("missing reverse listener settings for slave %d", i+1)
		}
		if !s.Reverse && (s.Address == "" || strings.ContainsAny(s.Address, "/@?# \t\r\n")) {
			return nil, fmt.Errorf("invalid forward address for slave %d", i+1)
		}
		if baseDir != "" {
			for _, f := range []*string{&s.CA, &s.Cert, &s.Key, &s.ReverseCert, &s.ReverseKey} {
				if *f != "" && !filepath.IsAbs(*f) {
					*f = filepath.Join(baseDir, *f)
				}
			}
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("no visible miaospeed slaves in koipy configuration")
	}
	return out, nil
}

func extractSlaveNodes(node *yaml.Node) ([]Slave, bool, error) {
	switch node.Kind {
	case yaml.SequenceNode:
		var list []Slave
		if err := node.Decode(&list); err != nil {
			return nil, false, errors.New("invalid koipy YAML or slave options")
		}
		return list, false, nil
	case yaml.MappingNode:
		if sc := yamlMappingField(node, "slaveConfig"); sc != nil {
			if sc.Kind != yaml.MappingNode {
				return nil, false, errors.New("invalid koipy YAML or slave options")
			}
			slavesNode := yamlMappingField(sc, "slaves")
			if slavesNode == nil {
				return nil, false, errors.New("no visible miaospeed slaves in koipy configuration")
			}
			if slavesNode.Kind != yaml.SequenceNode {
				return nil, false, errors.New("invalid koipy YAML or slave options")
			}
			var list []Slave
			if err := slavesNode.Decode(&list); err != nil {
				return nil, false, errors.New("invalid koipy YAML or slave options")
			}
			return list, false, nil
		}
		if slavesNode := yamlMappingField(node, "slaves"); slavesNode != nil {
			if slavesNode.Kind != yaml.SequenceNode {
				return nil, false, errors.New("invalid koipy YAML or slave options")
			}
			var list []Slave
			if err := slavesNode.Decode(&list); err != nil {
				return nil, false, errors.New("invalid koipy YAML or slave options")
			}
			return list, false, nil
		}
		// Single slave YAML object.
		var single Slave
		if err := node.Decode(&single); err != nil {
			return nil, false, errors.New("invalid koipy YAML or slave options")
		}
		if single.ID == "" && single.Address == "" && single.Token == "" && single.Comment == "" && !single.Reverse && single.Type == "" {
			return nil, false, errors.New("no visible miaospeed slaves in koipy configuration")
		}
		return []Slave{single}, true, nil
	default:
		return nil, false, errors.New("invalid koipy YAML or slave options")
	}
}

func yamlMappingField(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

// repairPastedYAMLIndent restores missing leading spaces on the first content
// line of a pasted YAML snippet (for example, copying from "- address:" out of
// an indented Koipy slaveConfig.slaves block so line 1 starts at column 0 while
// subsequent fields stay indented).
func repairPastedYAMLIndent(data []byte) ([]byte, bool) {
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	lines := strings.Split(normalized, "\n")

	firstIdx := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		firstIdx = i
		break
	}
	if firstIdx < 0 {
		return nil, false
	}

	firstLine := lines[firstIdx]
	firstIndent := countLeadingSpaces(firstLine)
	firstRest := firstLine[firstIndent:]

	isSeqItem := false
	dashPrefixLen := 0
	if strings.TrimRight(firstRest, " \t") == "-" {
		isSeqItem = true
	} else if strings.HasPrefix(firstRest, "- ") {
		isSeqItem = true
		dashPrefixLen = 1 + countLeadingSpaces(firstRest[1:])
	}

	foundSub := false
	minSubIndent := 0
	minSubIsSeq := false
	for i := firstIdx + 1; i < len(lines); i++ {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		ind := countLeadingSpaces(lines[i])
		rest := lines[i][ind:]
		lineIsSeq := strings.TrimRight(rest, " \t") == "-" || strings.HasPrefix(rest, "- ")
		if !foundSub || ind < minSubIndent {
			foundSub = true
			minSubIndent = ind
			minSubIsSeq = lineIsSeq
		} else if ind == minSubIndent && lineIsSeq {
			minSubIsSeq = true
		}
	}
	if !foundSub {
		return nil, false
	}

	var targetIndent int
	switch {
	case isSeqItem && minSubIsSeq:
		targetIndent = minSubIndent
	case isSeqItem && dashPrefixLen > 0:
		targetIndent = minSubIndent - dashPrefixLen
	case !isSeqItem:
		targetIndent = minSubIndent
	default:
		return nil, false
	}
	if targetIndent <= firstIndent {
		return nil, false
	}

	lines[firstIdx] = strings.Repeat(" ", targetIndent-firstIndent) + firstLine
	return []byte(strings.Join(lines, "\n")), true
}

func countLeadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

type SlaveClient struct {
	config          Slave
	invokerMu       sync.RWMutex
	invoker         string
	versionMu       sync.RWMutex
	lastVersion     string
	speedMu         sync.RWMutex
	fallbackURLs    []string
	speedURLSeq     atomic.Uint64
	http            *http.Client
	reverseJobs     chan reverseJob
	clientCtx       context.Context
	clientCancel    context.CancelFunc
	closeOnce       sync.Once
	reverseActive   atomic.Int32
	controlActive   atomic.Int32
	reverseNotifyMu sync.Mutex
	reverseOnline   bool
	reverseHookMu   sync.RWMutex
	reverseHook     func(connected bool)
	nonceMu         sync.Mutex
	nonces          map[string]int64
	controlMu       sync.Mutex
	controlPeers    map[uint64]chan int
	controlSeq      atomic.Uint64
	desiredPool     atomic.Int32
	runsMu          sync.Mutex
	runs            map[slaveRunKey]*slaveRun

	// Test-only timing overrides (zero means production default).
	stallTimeoutOverride     time.Duration
	reverseHeartbeatOverride time.Duration
}

func NewSlaveClient(s Slave, invoker string) (*SlaveClient, error) {
	s.Invoker = strings.TrimSpace(s.Invoker)
	s.Proxy = strings.TrimSpace(s.Proxy)
	s.SpeedFiles = cleanSpeedFiles(s.SpeedFiles)
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: s.SkipVerify}

	if !s.Reverse && s.Proxy != "" {
		proxyURL, err := ValidateProxyURL(s.Proxy)
		if err != nil {
			return nil, err
		}
		t.Proxy = http.ProxyURL(proxyURL)
	}
	if !s.Reverse {
		var caBytes []byte
		switch {
		case strings.TrimSpace(s.CAPEM) != "":
			caBytes = []byte(s.CAPEM)
		case strings.TrimSpace(s.CA) != "":
			var err error
			caBytes, err = os.ReadFile(s.CA)
			if err != nil {
				return nil, err
			}
		}
		if len(caBytes) > 0 {
			pool, err := x509.SystemCertPool()
			if err != nil || pool == nil {
				pool = x509.NewCertPool()
			}
			if !pool.AppendCertsFromPEM(caBytes) {
				return nil, errors.New("invalid slave CA certificate")
			}
			t.TLSClientConfig.RootCAs = pool
		}
	}
	if !s.Reverse && s.MTLS {
		var (
			cert tls.Certificate
			err  error
		)
		hasCertPEM := strings.TrimSpace(s.CertPEM) != ""
		hasKeyPEM := strings.TrimSpace(s.KeyPEM) != ""
		switch {
		case hasCertPEM || hasKeyPEM:
			if !hasCertPEM || !hasKeyPEM {
				return nil, errors.New("incomplete mTLS client certificate or key PEM")
			}
			cert, err = tls.X509KeyPair([]byte(s.CertPEM), []byte(s.KeyPEM))
		case strings.TrimSpace(s.Cert) != "" && strings.TrimSpace(s.Key) != "":
			cert, err = tls.LoadX509KeyPair(s.Cert, s.Key)
		default:
			return nil, errors.New("incomplete mTLS client certificate or key")
		}
		if err != nil {
			return nil, fmt.Errorf("invalid slave mTLS certificate: %w", err)
		}
		t.TLSClientConfig.Certificates = []tls.Certificate{cert}
	}
	effInvoker := s.Invoker
	if effInvoker == "" {
		effInvoker = strings.TrimSpace(invoker)
	}
	clientCtx, clientCancel := context.WithCancel(context.Background())
	c := &SlaveClient{
		config:       s,
		invoker:      effInvoker,
		http:         &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		reverseJobs:  make(chan reverseJob),
		clientCtx:    clientCtx,
		clientCancel: clientCancel,
		nonces:       make(map[string]int64),
		controlPeers: make(map[uint64]chan int),
		runs:         make(map[slaveRunKey]*slaveRun),
	}
	c.desiredPool.Store(int32(clampPoolSize(s.PoolSize)))
	return c, nil
}

// Config returns a copy of the slave's static configuration.
func (c *SlaveClient) Config() Slave {
	if c == nil {
		return Slave{}
	}
	return c.config
}

// Version returns the last observed MiaoSpeedVersion reported by this slave.
func (c *SlaveClient) Version() string {
	if c == nil {
		return ""
	}
	c.versionMu.RLock()
	v := c.lastVersion
	c.versionMu.RUnlock()
	return v
}

func (c *SlaveClient) recordVersion(v string) {
	v = strings.TrimSpace(v)
	if c == nil || v == "" {
		return
	}
	c.versionMu.Lock()
	c.lastVersion = v
	c.versionMu.Unlock()
}

// SetFallbackSpeedURLs configures Shione-wide fallback download URLs used when
// a slave's DownloadURL is set to DYNAMIC:ALL and the slave has no per-slave
// SpeedFiles list.
func (c *SlaveClient) SetFallbackSpeedURLs(urls []string) {
	if c == nil {
		return
	}
	cleaned := cleanSpeedFiles(urls)
	c.speedMu.Lock()
	c.fallbackURLs = cleaned
	c.speedMu.Unlock()
}

func (c *SlaveClient) resolveDownloadURL(raw string, required bool) (string, error) {
	if !engine.IsDynamicSpeedURL(raw) {
		return raw, nil
	}
	pool := c.config.SpeedFiles
	if len(pool) == 0 {
		c.speedMu.RLock()
		pool = c.fallbackURLs
		c.speedMu.RUnlock()
	}
	valid := make([]string, 0, len(pool))
	for _, u := range pool {
		parsed, err := url.Parse(strings.TrimSpace(u))
		if err != nil || parsed.Host == "" {
			continue
		}
		if parsed.Scheme == "http" || parsed.Scheme == "https" {
			valid = append(valid, strings.TrimSpace(u))
		}
	}
	if len(valid) == 0 {
		if required {
			return "", rejected("DYNAMIC:ALL download URL pool is empty")
		}
		return raw, nil
	}
	if !required {
		return valid[0], nil
	}
	idx := c.speedURLSeq.Add(1) - 1
	return valid[idx%uint64(len(valid))], nil
}

// SetInvoker dynamically updates the bot invoker ID included in signed
// MiaoSpeed requests without recreating the client or dropping reverse sessions.
func (c *SlaveClient) SetInvoker(invoker string) {
	if c == nil {
		return
	}
	c.invokerMu.Lock()
	c.invoker = strings.TrimSpace(invoker)
	c.invokerMu.Unlock()
}

func (c *SlaveClient) currentInvoker() string {
	c.invokerMu.RLock()
	invoker := c.invoker
	c.invokerMu.RUnlock()
	return invoker
}

// ActiveSessions returns the number of currently connected msr-v1 reverse
// session WebSockets.
func (c *SlaveClient) ActiveSessions() int {
	if c == nil {
		return 0
	}
	return int(c.reverseActive.Load())
}

// ControlConnected reports whether at least one msr-v1 control WebSocket is
// connected.
func (c *SlaveClient) ControlConnected() bool {
	if c == nil {
		return false
	}
	return c.controlActive.Load() > 0
}

// ReverseConnected reports whether this reverse slave is currently online via
// either an active msr-v1 control channel or at least one authenticated session
// WebSocket. Keeping online state tied to the control channel prevents a
// PoolSize=1 slave from flapping offline while its sole session replenishes
// after completing a probe or task.
func (c *SlaveClient) ReverseConnected() bool {
	if c == nil {
		return false
	}
	return c.reverseActive.Load() > 0 || c.controlActive.Load() > 0
}

func (c *SlaveClient) updateReverseState() {
	if c == nil {
		return
	}
	c.reverseNotifyMu.Lock()
	defer c.reverseNotifyMu.Unlock()
	connected := c.reverseActive.Load() > 0 || c.controlActive.Load() > 0
	if c.reverseOnline == connected {
		return
	}
	c.reverseOnline = connected
	c.notifyReverseState(connected)
}

// SetReverseStateHook registers a callback invoked when reverse connectivity
// transitions between disconnected (0 active sessions) and connected (>=1).
func (c *SlaveClient) SetReverseStateHook(fn func(connected bool)) {
	if c == nil {
		return
	}
	c.reverseHookMu.Lock()
	c.reverseHook = fn
	c.reverseHookMu.Unlock()
}

func (c *SlaveClient) notifyReverseState(connected bool) {
	c.reverseHookMu.RLock()
	fn := c.reverseHook
	c.reverseHookMu.RUnlock()
	if fn != nil {
		fn(connected)
	}
}

// Close shuts down active reverse sessions and idle forward HTTP connections.
// It is safe to call multiple times.
func (c *SlaveClient) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		if c.clientCancel != nil {
			c.clientCancel()
		}
		if c.http != nil {
			c.http.CloseIdleConnections()
		}
	})
	return nil
}

func (c *SlaveClient) stallTimeoutFor(r Request) time.Duration {
	if c.stallTimeoutOverride > 0 {
		return c.stallTimeoutOverride
	}
	d := 60 * time.Second
	taskTimeoutMS := r.Configs.TaskTimeout
	if taskTimeoutMS <= 0 {
		taskTimeoutMS = c.config.Option.TaskTimeout
	}
	if taskTimeoutMS > 0 {
		// Derive from per-attempt TaskTimeout (ms), bounded 30s-180s.
		d = time.Duration(taskTimeoutMS) * time.Millisecond * 12
	}
	// Account for active download and/or upload matrices on the wire (including
	// task-level Params overrides and sequential download+upload on one node).
	var hasDownload, hasUpload bool
	for _, m := range r.Options.Matrices {
		switch m.Type {
		case MatrixAverageSpeed, MatrixMaxSpeed, MatrixPerSecondSpeed:
			hasDownload = true
		case MatrixAverageUpload, MatrixMaxUpload, MatrixPerSecondUpload:
			hasUpload = true
		}
	}
	var speedSec int64
	if hasDownload {
		dl := r.Configs.DownloadDuration
		if dl <= 0 {
			dl = c.config.Option.DownloadDuration
		}
		if dl <= 0 {
			dl = engine.DefaultDownloadSeconds
		}
		speedSec += dl
	}
	if hasUpload {
		ul := r.Configs.UploadDuration
		if ul <= 0 {
			ul = c.config.Option.UploadDuration
		}
		if ul <= 0 {
			ul = engine.DefaultUploadSeconds
		}
		speedSec += ul
	}
	if speedSec > 0 {
		need := time.Duration(speedSec+25) * time.Second
		if need > d {
			d = need
		}
	}
	if d < minStallTimeout {
		d = minStallTimeout
	}
	if d > maxStallTimeout {
		d = maxStallTimeout
	}
	return d
}

func (c *SlaveClient) request(task string, nodes []Node, matrices []MatrixEntry) Request {
	r, _ := c.buildRequest(task, nodes, matrices, nil, nil, nil)
	return r
}

func (c *SlaveClient) buildRequest(
	task string,
	nodes []Node,
	matrices []MatrixEntry,
	scripts []Script,
	params *worker.Params,
	resolver *model.ResolverProfile,
) (Request, error) {
	cfg := c.config.Option
	if len(cfg.DNSServers) > 0 {
		dnsCopy := make([]string, len(cfg.DNSServers))
		copy(dnsCopy, cfg.DNSServers)
		cfg.DNSServers = dnsCopy
	} else {
		cfg.DNSServers = []string{}
	}

	downloadNeeded := false
	for _, m := range matrices {
		switch m.Type {
		case MatrixAverageSpeed, MatrixMaxSpeed, MatrixPerSecondSpeed, MatrixHijack:
			downloadNeeded = true
		}
	}
	resolvedDL, err := c.resolveDownloadURL(cfg.DownloadURL, downloadNeeded)
	if err != nil {
		return Request{}, err
	}
	cfg.DownloadURL = resolvedDL

	if params != nil {
		if params.DownloadSeconds > 0 {
			cfg.DownloadDuration = int64(params.DownloadSeconds)
		}
		if params.DownloadThreads > 0 {
			cfg.DownloadThreading = min(params.DownloadThreads, engine.MaxSpeedThreads)
		}
		if params.UploadSeconds > 0 {
			cfg.UploadDuration = int64(params.UploadSeconds)
		}
		if params.UploadThreads > 0 {
			cfg.UploadThreading = min(params.UploadThreads, engine.MaxSpeedThreads)
		}
		if params.LatencySamples > 0 {
			cfg.PingAverageOver = params.LatencySamples
		}
		if cfg.TaskTimeout <= 0 && params.SingleTimeoutSeconds > 0 {
			cfg.TaskTimeout = params.SingleTimeoutSeconds * 1000
		}
	}

	if resolver != nil && resolver.Active() {
		token, err := engine.EncodeMihomoDNSToken(resolver)
		if err != nil {
			return Request{}, rejected(err.Error())
		}
		if token != "" {
			hasToken := false
			for _, existing := range cfg.DNSServers {
				if existing == token {
					hasToken = true
					break
				}
			}
			if !hasToken {
				cfg.DNSServers = append([]string{token}, cfg.DNSServers...)
			}
		}
	}

	cfg.Scripts = nonNilScripts(scripts)
	nodes = nonNilNodes(nodes)
	if matrices == nil {
		matrices = []MatrixEntry{}
	}

	r := Request{
		Basics: Basics{
			ID:        task,
			Slave:     c.config.ID,
			SlaveName: c.config.Comment,
			Invoker:   c.currentInvoker(),
			Version:   "Shione",
		},
		Options:        Options{Matrices: matrices},
		Vendor:         "Clash",
		Configs:        cfg,
		Nodes:          nodes,
		RandomSequence: newTaskID(),
	}
	var body any
	switch cfg.ApiVersion {
	case 0, 1:
		body = canonicalRequestV1{r.Basics, r.Options, cfg.v1(), "", nodes, r.RandomSequence, ""}
	case 2:
		body = canonicalRequestV2{r.Basics, r.Options, cfg.v2(), "", nodes, r.RandomSequence, ""}
	default:
		body = canonicalRequestV3{r.Basics, r.Options, cfg.v3(), "", nodes, r.RandomSequence, ""}
	}
	raw, _ := json.Marshal(body)
	r.Challenge = signRequest(c.config.Token, c.config.BuildToken, string(raw))
	return r, nil
}

func (c *SlaveClient) exchange(ctx context.Context, r Request) (*TaskResult, error) {
	res, _, err := c.exchangeStream(ctx, r, nil)
	return res, err
}

func (c *SlaveClient) exchangeStream(ctx context.Context, r Request, onProgress func(Response)) (*TaskResult, string, error) {
	if c.config.Reverse {
		return c.reverseExchangeStream(ctx, r, onProgress)
	}
	if c.clientCtx.Err() != nil {
		return nil, "", rejected("slave client closed")
	}
	reqCtx, cancelReq := context.WithCancel(ctx)
	defer cancelReq()
	stopOnClose := context.AfterFunc(c.clientCtx, cancelReq)
	defer stopOnClose()

	scheme := "ws"
	if c.config.TLS {
		scheme = "wss"
	}
	u := url.URL{Scheme: scheme, Host: c.config.Address, Path: c.config.Path}
	dialCtx, cancelDial := context.WithTimeout(reqCtx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{HTTPClient: c.http})
	cancelDial()
	if err != nil {
		if c.clientCtx.Err() != nil {
			return nil, "", rejected("slave client closed")
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", rejected("slave WebSocket connection failed")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessageBytes)
	if err = wsjson.Write(reqCtx, conn, r); err != nil {
		if c.clientCtx.Err() != nil {
			return nil, "", rejected("slave client closed")
		}
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		return nil, "", errors.New("could not send slave request")
	}
	return c.readFrames(reqCtx, ctx, conn, r, onProgress)
}

var errSlaveStalled = errors.New("slave stalled: no progress before watchdog timeout")

func (c *SlaveClient) readFrames(reqCtx, callerCtx context.Context, conn *websocket.Conn, r Request, onProgress func(Response)) (*TaskResult, string, error) {
	stall := c.stallTimeoutFor(r)
	var observedVersion string
	for {
		frameCtx, cancelFrame := context.WithTimeout(reqCtx, stall)
		var frame Response
		err := wsjson.Read(frameCtx, conn, &frame)
		frameTimedOut := errors.Is(frameCtx.Err(), context.DeadlineExceeded) && reqCtx.Err() == nil
		cancelFrame()
		if err != nil {
			if c.clientCtx.Err() != nil {
				return nil, observedVersion, rejected("slave client closed")
			}
			if callerCtx.Err() != nil {
				return nil, observedVersion, callerCtx.Err()
			}
			if frameTimedOut {
				return nil, observedVersion, errSlaveStalled
			}
			return nil, observedVersion, errors.New("slave disconnected before final result")
		}
		if v := strings.TrimSpace(frame.MiaoSpeedVersion); v != "" {
			observedVersion = v
			c.recordVersion(v)
		}
		if frame.Error != "" {
			return nil, observedVersion, slaveError(frame.Error)
		}
		if frame.Progress != nil && onProgress != nil {
			onProgress(frame)
		}
		if frame.Result != nil {
			return frame.Result, observedVersion, nil
		}
	}
}

type rejected string

func (r rejected) Error() string { return string(r) }

func slaveError(message string) error {
	// Remote errors can contain echoed node credentials. Return known
	// protocol outcomes and keep unrecognised text out of public results.
	switch {
	case strings.Contains(message, "token"):
		return rejected("slave rejected the signed request")
	case strings.Contains(message, "whitelist"):
		return rejected("slave does not authorize this bot ID")
	case strings.Contains(message, "disabled"):
		return rejected("slave disabled the requested test")
	default:
		return rejected("slave rejected the task")
	}
}
