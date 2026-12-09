package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const configSample = `role: standalone
data_dir: ./data
control:
  listen: 127.0.0.1:18080
  admins: ["1001"]
  auto_dispatch: true
  api_auth:
    mode: bearer
    tokens:
      alice-secret: alice
users:
  - id: alice
    grant: true
targets:
  - purpose: latency
    url: http://127.0.0.1:8081
  - purpose: download
    url: http://127.0.0.1:8081/file
    size_bytes: 1048576
  - purpose: service
    service: netflix
    url: http://127.0.0.1:8081
backends:
  - id: local-1
    kind: local
    state: online
`

func writeTempConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	return path
}

func TestLoadConfigNormalizesDeploymentSettings(t *testing.T) {
	cfg, err := LoadConfig(writeTempConfig(t, configSample))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Role != RoleStandalone {
		t.Fatalf("role = %q", cfg.Role)
	}
	if cfg.Control.DBPath != filepath.Join("data", "tideecho.db") {
		t.Fatalf("db path = %q", cfg.Control.DBPath)
	}
	if cfg.Control.AutoDispatch == nil || !*cfg.Control.AutoDispatch {
		t.Fatal("auto dispatch default was not applied")
	}
	if cfg.SubStore.Target != "ClashMeta" || cfg.SubStore.ConvertContent == nil || *cfg.SubStore.ConvertContent {
		t.Fatalf("substore defaults = %+v", cfg.SubStore)
	}
	if len(cfg.Targets) != 3 {
		t.Fatalf("targets = %d", len(cfg.Targets))
	}
	if cfg.Backends[0].Name != "local-1" {
		t.Fatalf("backend name default = %q", cfg.Backends[0].Name)
	}
	if !strings.Contains(cfg.Summary(), "role=standalone") {
		t.Fatalf("summary = %q", cfg.Summary())
	}
	targets, err := cfg.buildTargets(cfg.Targets)
	if err != nil {
		t.Fatalf("build targets: %v", err)
	}
	if len(targets) != 3 {
		t.Fatalf("built targets = %d", len(targets))
	}
	if !strings.HasPrefix(cfg.Control.APIAuth.Mode, "bearer") {
		t.Fatalf("api auth mode = %q", cfg.Control.APIAuth.Mode)
	}
}

func TestConfigValidationRejectsUnsafeSettings(t *testing.T) {
	base, err := LoadConfig(writeTempConfig(t, configSample))
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	unknownPurpose := base
	unknownPurpose.Targets = []Target{{Purpose: "bogus", URL: "http://127.0.0.1:1"}}
	if err := unknownPurpose.Validate(); err == nil {
		t.Fatal("unknown target purpose was accepted")
	}

	serviceWithoutName := base
	serviceWithoutName.Targets = []Target{{Purpose: "service", URL: "http://127.0.0.1:1"}}
	if err := serviceWithoutName.Validate(); err == nil {
		t.Fatal("service target without service/item_id was accepted")
	}

	duplicateBackends := base
	duplicateBackends.Backends = []Backend{
		{ID: "a", Kind: "local"},
		{ID: "a", Kind: "local"},
	}
	if err := duplicateBackends.Validate(); err == nil {
		t.Fatal("duplicate backend id was accepted")
	}

	remoteWithoutAddress := base
	remoteWithoutAddress.Backends = []Backend{{ID: "r", Kind: "remote"}}
	if err := remoteWithoutAddress.Validate(); err == nil {
		t.Fatal("remote backend without address was accepted")
	}

	unknownRole := base
	unknownRole.Role = "cluster"
	if err := unknownRole.Normalize(); err == nil {
		t.Fatal("unknown role was accepted")
	}

	badTLS := base
	badTLS.Compat.TLS = TLS{CertFile: "cert.pem"}
	if err := badTLS.Validate(); err == nil {
		t.Fatal("half-configured TLS was accepted")
	}
}

func TestLoadConfigRejectsUnknownFields(t *testing.T) {
	body := strings.Replace(configSample, "role: standalone", "role: standalone\nsurprise: true", 1)
	if _, err := LoadConfig(writeTempConfig(t, body)); err == nil {
		t.Fatal("unknown configuration field was accepted")
	}
}

func TestDeployExampleConfigsLoadAndEnableAutoPaging(t *testing.T) {
	examples := []struct {
		file            string
		checkAutoPaging bool
	}{
		{file: "config.standalone.example.yaml", checkAutoPaging: true},
		{file: "config.control.example.yaml", checkAutoPaging: true},
		{file: "config.backend.example.yaml"},
		{file: "config.docker.example.yaml"},
		{file: "config.web.example.yaml"},
	}
	for _, tc := range examples {
		path := filepath.Join("..", "..", "deploy", tc.file)
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig(%s): %v", tc.file, err)
		}
		if tc.checkAutoPaging && cfg.Telegram.PageSize != 0 {
			t.Fatalf("%s: telegram.page_size = %d, want 0 (auto paging)", tc.file, cfg.Telegram.PageSize)
		}
	}
}
