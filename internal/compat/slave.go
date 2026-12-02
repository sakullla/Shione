package compat

import (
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
	var doc struct {
		SlaveConfig struct {
			Slaves []Slave `yaml:"slaves"`
		} `yaml:"slaveConfig"`
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, errors.New("invalid koipy YAML or slave options")
	}
	var out []Slave
	seen := map[string]bool{}
	for i, s := range doc.SlaveConfig.Slaves {
		if s.Hidden || s.Type != "miaospeed" {
			continue
		}
		if s.ID == "" || seen[s.ID] || s.Token == "" || s.Option.ApiVersion < 0 || s.Option.ApiVersion > 3 {
			return nil, fmt.Errorf("invalid id, token or API version in koipy slave %d", i+1)
		}
		seen[s.ID] = true
		if s.MTLS && (s.Reverse || !s.TLS || s.Key == "" || s.Cert == "") {
			return nil, fmt.Errorf("slave %d requires forward TLS and a client certificate/key for mTLS", i+1)
		}
		s.Path = "/" + strings.TrimLeft(s.Path, "/")
		if s.Reverse && (s.Listen == "" || s.ReverseTLS && (s.ReverseCert == "" || s.ReverseKey == "")) {
			return nil, fmt.Errorf("missing reverse listener settings for slave %d", i+1)
		}
		if !s.Reverse && (s.Address == "" || strings.ContainsAny(s.Address, "/@?#")) {
			return nil, fmt.Errorf("invalid forward address for slave %d", i+1)
		}
		for _, f := range []*string{&s.CA, &s.Cert, &s.Key, &s.ReverseCert, &s.ReverseKey} {
			if *f != "" && !filepath.IsAbs(*f) {
				*f = filepath.Join(filepath.Dir(path), *f)
			}
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("no visible miaospeed slaves in koipy configuration")
	}
	return out, nil
}

type SlaveClient struct {
	config      Slave
	invoker     string
	http        *http.Client
	reverseJobs chan reverseJob
	nonceMu     sync.Mutex
	nonces      map[string]int64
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
	return &SlaveClient{config: s, invoker: invoker, http: &http.Client{Transport: t, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, reverseJobs: make(chan reverseJob), nonces: make(map[string]int64)}, nil
}

func (c *SlaveClient) request(task string, nodes []Node, matrices []MatrixEntry) Request {
	cfg := c.config.Option
	cfg.Scripts = []Script{}
	if cfg.DNSServers == nil {
		cfg.DNSServers = []string{}
	}
	r := Request{Basics: Basics{ID: task, Slave: c.config.ID, SlaveName: c.config.Comment, Invoker: c.invoker, Version: "Shione"}, Options: Options{Matrices: matrices}, Vendor: "Clash", Configs: cfg, Nodes: nodes, RandomSequence: newTaskID()}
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
	scheme := "ws"
	if c.config.TLS {
		scheme = "wss"
	}
	u := url.URL{Scheme: scheme, Host: c.config.Address, Path: c.config.Path}
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	conn, _, err := websocket.Dial(dialCtx, u.String(), &websocket.DialOptions{HTTPClient: c.http})
	cancel()
	if err != nil {
		return nil, rejected("slave WebSocket connection failed")
	}
	defer conn.CloseNow()
	conn.SetReadLimit(maxMessageBytes)
	if err = wsjson.Write(ctx, conn, r); err != nil {
		return nil, errors.New("could not send slave request")
	}
	for {
		var frame Response
		if err = wsjson.Read(ctx, conn, &frame); err != nil {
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
