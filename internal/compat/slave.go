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
)

// Slave reads only the execution settings from koipy's slaveConfig. Bot,
// licensing, callbacks and user databases belong to their original instance.
type Slave struct {
	ID          string  `yaml:"id"`
	Comment     string  `yaml:"comment"`
	Address     string  `yaml:"address"`
	Path        string  `yaml:"path"`
	Token       string  `yaml:"token"`
	BuildToken  string  `yaml:"buildtoken"`
	Hidden      bool    `yaml:"hidden"`
	TLS         bool    `yaml:"tls"`
	SkipVerify  bool    `yaml:"skipCertVerify"`
	MTLS        bool    `yaml:"mtls"`
	CA          string  `yaml:"caCertFile"`
	Cert        string  `yaml:"clientCertFile"`
	Key         string  `yaml:"clientKeyFile"`
	Reverse     bool    `yaml:"reverse"`
	Listen      string  `yaml:"reverseListen"`
	ReverseTLS  bool    `yaml:"reverseTLS"`
	ReverseCert string  `yaml:"reverseCertFile"`
	ReverseKey  string  `yaml:"reverseKeyFile"`
	Type        string  `yaml:"type"`
	Option      Configs `yaml:"option"`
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
		if s.ID == "" || seen[s.ID] || s.Token == "" || s.Option.ApiVersion < 0 || s.Option.ApiVersion > 3 {
			return nil, fmt.Errorf("invalid id, token or API version in koipy slave %d", i+1)
		}
		seen[s.ID] = true
		if s.MTLS && (s.Reverse || !s.TLS || s.Key == "" || s.Cert == "") {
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
	config        Slave
	invokerMu     sync.RWMutex
	invoker       string
	http          *http.Client
	reverseJobs   chan reverseJob
	clientCtx     context.Context
	clientCancel  context.CancelFunc
	closeOnce     sync.Once
	reverseActive atomic.Int32
	reverseHookMu sync.RWMutex
	reverseHook   func(connected bool)
	nonceMu       sync.Mutex
	nonces        map[string]int64
}

func NewSlaveClient(s Slave, invoker string) (*SlaveClient, error) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: s.SkipVerify}
	if !s.Reverse && s.CA != "" {
		pem, err := os.ReadFile(s.CA)
		if err != nil {
			return nil, err
		}
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, err
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid slave CA certificate")
		}
		t.TLSClientConfig.RootCAs = pool
	}
	if !s.Reverse && s.MTLS {
		cert, err := tls.LoadX509KeyPair(s.Cert, s.Key)
		if err != nil {
			return nil, err
		}
		t.TLSClientConfig.Certificates = []tls.Certificate{cert}
	}
	clientCtx, clientCancel := context.WithCancel(context.Background())
	return &SlaveClient{
		config:       s,
		invoker:      invoker,
		http:         &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		reverseJobs:  make(chan reverseJob),
		clientCtx:    clientCtx,
		clientCancel: clientCancel,
		nonces:       make(map[string]int64),
	}, nil
}

// Config returns a copy of the slave's static configuration.
func (c *SlaveClient) Config() Slave {
	if c == nil {
		return Slave{}
	}
	return c.config
}

// SetInvoker dynamically updates the bot invoker ID included in signed
// MiaoSpeed requests without recreating the client or dropping reverse sessions.
func (c *SlaveClient) SetInvoker(invoker string) {
	if c == nil {
		return
	}
	c.invokerMu.Lock()
	c.invoker = invoker
	c.invokerMu.Unlock()
}

func (c *SlaveClient) currentInvoker() string {
	c.invokerMu.RLock()
	invoker := c.invoker
	c.invokerMu.RUnlock()
	return invoker
}

// ReverseConnected reports whether at least one authenticated msr-v1 reverse
// session is currently connected.
func (c *SlaveClient) ReverseConnected() bool {
	if c == nil {
		return false
	}
	return c.reverseActive.Load() > 0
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

func (c *SlaveClient) request(task string, nodes []Node, matrices []MatrixEntry) Request {
	cfg := c.config.Option
	cfg.Scripts = []Script{}
	if cfg.DNSServers == nil {
		cfg.DNSServers = []string{}
	}
	r := Request{Basics: Basics{ID: task, Slave: c.config.ID, SlaveName: c.config.Comment, Invoker: c.currentInvoker(), Version: "Shione"}, Options: Options{Matrices: matrices}, Vendor: "Clash", Configs: cfg, Nodes: nodes, RandomSequence: newTaskID()}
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
	return r
}

func (c *SlaveClient) exchange(ctx context.Context, r Request) (*TaskResult, error) {
	if c.config.Reverse {
		return c.reverseExchange(ctx, r)
	}
	if c.clientCtx.Err() != nil {
		return nil, rejected("slave client closed")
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
			return nil, rejected("slave client closed")
		}
		return nil, rejected("slave WebSocket connection failed")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessageBytes)
	if err = wsjson.Write(reqCtx, conn, r); err != nil {
		if c.clientCtx.Err() != nil {
			return nil, rejected("slave client closed")
		}
		return nil, errors.New("could not send slave request")
	}
	for {
		var frame Response
		if err = wsjson.Read(reqCtx, conn, &frame); err != nil {
			if c.clientCtx.Err() != nil {
				return nil, rejected("slave client closed")
			}
			return nil, errors.New("slave disconnected before final result")
		}
		if frame.Error != "" {
			return nil, slaveError(frame.Error)
		}
		if frame.Result != nil {
			return frame.Result, nil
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
