package netinfo

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// ---- minimal MMDB writer for tests (IPv4 trees, 24-bit records) ----

type mmdbRange struct {
	prefix string
	value  any
}

type trieNode struct {
	kids [2]any // *trieNode, leafRef or nil
	id   int
}

type leafRef int

// buildMMDB encodes an IPv4 MaxMind DB whose ranges map to the given values.
func buildMMDB(t *testing.T, dbType string, buildEpoch uint64, ranges []mmdbRange) []byte {
	t.Helper()
	var data bytes.Buffer
	root := &trieNode{}
	for _, r := range ranges {
		p := netip.MustParsePrefix(r.prefix)
		if !p.Addr().Is4() || p.Bits() == 0 {
			t.Fatalf("test writer supports IPv4 prefixes only: %s", r.prefix)
		}
		offset := data.Len()
		data.Write(encodeValue(t, r.value))
		ip := p.Addr().As4()
		cur := root
		for i := 0; i < p.Bits(); i++ {
			bit := (ip[i/8] >> (7 - uint(i%8))) & 1
			if i == p.Bits()-1 {
				cur.kids[bit] = leafRef(offset)
				break
			}
			next, ok := cur.kids[bit].(*trieNode)
			if !ok {
				next = &trieNode{}
				cur.kids[bit] = next
			}
			cur = next
		}
	}
	// Number nodes breadth first; the root is node 0.
	var nodes []*trieNode
	queue := []*trieNode{root}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		n.id = len(nodes)
		nodes = append(nodes, n)
		for _, k := range n.kids {
			if child, ok := k.(*trieNode); ok {
				queue = append(queue, child)
			}
		}
	}
	count := len(nodes)
	var out bytes.Buffer
	for _, n := range nodes {
		for _, k := range n.kids {
			v := count // empty
			switch k := k.(type) {
			case *trieNode:
				v = k.id
			case leafRef:
				v = count + 16 + int(k)
			}
			out.Write([]byte{byte(v >> 16), byte(v >> 8), byte(v)})
		}
	}
	out.Write(make([]byte, 16))
	out.Write(data.Bytes())
	out.WriteString("\xAB\xCD\xEFMaxMind.com")
	out.Write(encodeValue(t, map[string]any{
		"node_count":                  uint32(count),
		"record_size":                 uint16(24),
		"ip_version":                  uint16(4),
		"database_type":               dbType,
		"languages":                   []any{"en"},
		"binary_format_major_version": uint16(2),
		"binary_format_minor_version": uint16(0),
		"build_epoch":                 buildEpoch,
		"description":                 map[string]any{"en": "test"},
	}))
	return out.Bytes()
}

func ctrl(typ, size int) []byte {
	var head []byte
	var ext []byte
	if typ > 7 {
		ext = []byte{byte(typ - 7)}
		typ = 0
	}
	switch {
	case size < 29:
		head = []byte{byte(typ<<5 | size)}
	case size < 285:
		head = []byte{byte(typ<<5 | 29), byte(size - 29)}
	default:
		s := size - 285
		head = []byte{byte(typ<<5 | 30), byte(s >> 8), byte(s)}
	}
	return append(head, ext...)
}

func uintBytes(v uint64) []byte {
	var buf [8]byte
	binary.BigEndian.PutUint64(buf[:], v)
	b := buf[:]
	for len(b) > 0 && b[0] == 0 {
		b = b[1:]
	}
	return b
}

func encodeValue(t *testing.T, v any) []byte {
	t.Helper()
	switch v := v.(type) {
	case string:
		return append(ctrl(2, len(v)), v...)
	case uint16:
		b := uintBytes(uint64(v))
		return append(ctrl(5, len(b)), b...)
	case uint32:
		b := uintBytes(uint64(v))
		return append(ctrl(6, len(b)), b...)
	case uint64:
		b := uintBytes(v)
		return append(ctrl(9, len(b)), b...)
	case []any:
		out := ctrl(11, len(v))
		for _, item := range v {
			out = append(out, encodeValue(t, item)...)
		}
		return out
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := ctrl(7, len(keys))
		for _, k := range keys {
			out = append(out, encodeValue(t, k)...)
			out = append(out, encodeValue(t, v[k])...)
		}
		return out
	}
	t.Fatalf("unsupported value %T", v)
	return nil
}

func countryDB(t *testing.T, iso string) []byte {
	// Image databases are 20 days old, so they are not yet due for refresh.
	return buildMMDB(t, "GeoLite2-Country", uint64(time.Now().AddDate(0, 0, -20).Unix()), []mmdbRange{
		{"1.1.1.0/24", map[string]any{"country": map[string]any{"iso_code": iso}}},
		{"8.8.8.0/24", map[string]any{"country": map[string]any{"iso_code": iso}}},
	})
}

func asnDB(t *testing.T, number uint32, org string) []byte {
	return buildMMDB(t, "GeoLite2-ASN", uint64(time.Now().AddDate(0, 0, -20).Unix()), []mmdbRange{
		{"1.1.1.0/24", map[string]any{"autonomous_system_number": number, "autonomous_system_organization": org}},
	})
}

func writeFile(t *testing.T, path string, data []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

var probe = netip.MustParseAddr("1.1.1.1")

func quietConfig(t *testing.T) GeoConfig {
	return GeoConfig{Logf: t.Logf}
}

func sourceOf(m *Manager, kind string) SourceStatus {
	for _, st := range m.Status() {
		if st.Kind == kind {
			return st
		}
	}
	return SourceStatus{}
}

// ---- tests ----

func TestManagerLoadPriority(t *testing.T) {
	dir := t.TempDir()
	builtin := filepath.Join(dir, "image")
	data := filepath.Join(dir, "data", "geo")
	writeFile(t, filepath.Join(builtin, CountryFile), countryDB(t, "DE"))
	writeFile(t, filepath.Join(builtin, ASNFile), asnDB(t, 3320, "Builtin ASN"))
	writeFile(t, filepath.Join(data, CountryFile), countryDB(t, "US"))
	env := writeFile(t, filepath.Join(dir, "own", "country.mmdb"), countryDB(t, "JP"))

	cfg := quietConfig(t)
	cfg.BuiltinDir, cfg.DataDir, cfg.CountryPath = builtin, data, env
	m := NewManager(cfg)
	n := m.Describe(probe, "")
	if n.Country != "JP" || n.ASN != 3320 || n.Organization != "Builtin ASN" {
		t.Fatalf("env database must win and ASN falls back to the image: %+v", n)
	}
	if st := sourceOf(m, KindCountry); st.Source != SourceEnv || st.Path != env || st.DatabaseType != "GeoLite2-Country" {
		t.Fatalf("country status: %+v", st)
	}
	if st := sourceOf(m, KindASN); st.Source != SourceBuiltin {
		t.Fatalf("asn status: %+v", st)
	}

	cfg.CountryPath = ""
	if n := NewManager(cfg).Describe(probe, ""); n.Country != "US" {
		t.Fatalf("data directory must win over the image: %+v", n)
	}
	cfg.DataDir = ""
	if n := NewManager(cfg).Describe(probe, ""); n.Country != "DE" {
		t.Fatalf("image database: %+v", n)
	}

	// A broken operator file is reported and the next source is used.
	cfg.DataDir = data
	cfg.CountryPath = writeFile(t, filepath.Join(dir, "own", "broken.mmdb"), []byte("not a database"))
	m = NewManager(cfg)
	if n := m.Describe(probe, ""); n.Country != "US" {
		t.Fatalf("fallback after a broken env file: %+v", n)
	}
	if st := sourceOf(m, KindCountry); st.Source != SourceData || !strings.Contains(st.LoadError, "broken.mmdb") {
		t.Fatalf("broken env status: %+v", st)
	}

	// No database at all is not an error; lookups only lack the details.
	empty := NewManager(GeoConfig{Logf: t.Logf, DataDir: filepath.Join(dir, "none"), BuiltinDir: filepath.Join(dir, "none2")})
	if n := empty.Describe(probe, ""); n.Country != "" || n.ASN != 0 || n.CIDR != "1.1.1.0/24" {
		t.Fatalf("empty manager: %+v", n)
	}
	if st := sourceOf(empty, KindCountry); st.Source != "" || st.LoadError != "" {
		t.Fatalf("empty status: %+v", st)
	}
}

type fakeRelease struct {
	country, asn atomic.Value // []byte
	hits         atomic.Int32
	status       atomic.Int32
}

func newFakeRelease(t *testing.T) (*fakeRelease, *httptest.Server) {
	f := &fakeRelease{}
	f.status.Store(http.StatusOK)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.hits.Add(1)
		if code := int(f.status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		var body any
		switch r.URL.Path {
		case "/country.mmdb":
			body = f.country.Load()
		case "/asn.mmdb":
			body = f.asn.Load()
		}
		b, _ := body.([]byte)
		_, _ = w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return f, srv
}

func leftovers(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			names = append(names, e.Name())
		}
	}
	return names
}

func TestManagerUpdateRejectsBrokenDownloads(t *testing.T) {
	dir := t.TempDir()
	builtin := filepath.Join(dir, "image")
	data := filepath.Join(dir, "data", "geo")
	writeFile(t, filepath.Join(builtin, CountryFile), countryDB(t, "DE"))
	writeFile(t, filepath.Join(data, CountryFile), countryDB(t, "US"))
	rel, srv := newFakeRelease(t)
	cfg := quietConfig(t)
	cfg.BuiltinDir, cfg.DataDir = builtin, data
	cfg.CountryURL, cfg.ASNURL = srv.URL+"/country.mmdb", ""
	m := NewManager(cfg)
	before, _ := os.ReadFile(filepath.Join(data, CountryFile))

	for name, body := range map[string][]byte{
		"empty":      {},
		"garbage":    []byte("<html>rate limited</html>"),
		"truncated":  countryDB(t, "FR")[:40],
		"wrong kind": asnDB(t, 13335, "Cloudflare"),
	} {
		rel.country.Store(body)
		err := m.Update(context.Background(), true)
		if err == nil {
			t.Fatalf("%s download accepted", name)
		}
		if n := m.Describe(probe, ""); n.Country != "US" {
			t.Fatalf("%s: current database replaced: %+v", name, n)
		}
		if after, _ := os.ReadFile(filepath.Join(data, CountryFile)); !bytes.Equal(before, after) {
			t.Fatalf("%s: data file overwritten", name)
		}
		if tmp := leftovers(t, data); len(tmp) > 0 {
			t.Fatalf("%s: temporary files left: %v", name, tmp)
		}
		if st := sourceOf(m, KindCountry); st.UpdateError == "" || st.LastUpdate.IsZero() || st.Source != SourceData {
			t.Fatalf("%s: status %+v", name, st)
		}
	}
	rel.status.Store(http.StatusNotFound)
	if err := m.Update(context.Background(), true); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("HTTP error: %v", err)
	}
	if n := m.Describe(probe, ""); n.Country != "US" {
		t.Fatalf("HTTP error replaced the database: %+v", n)
	}
}

func TestManagerUpdateReplacesAndReloads(t *testing.T) {
	dir := t.TempDir()
	builtin := filepath.Join(dir, "image")
	data := filepath.Join(dir, "data", "geo")
	writeFile(t, filepath.Join(builtin, CountryFile), countryDB(t, "DE"))
	rel, srv := newFakeRelease(t)
	rel.country.Store(countryDB(t, "SG"))
	rel.asn.Store(asnDB(t, 13335, "Cloudflare, Inc."))
	now := time.Now()
	cfg := quietConfig(t)
	cfg.BuiltinDir, cfg.DataDir = builtin, data
	cfg.CountryURL, cfg.ASNURL = srv.URL+"/country.mmdb", srv.URL+"/asn.mmdb"
	cfg.Now = func() time.Time { return now }
	m := NewManager(cfg)
	held := m.Databases() // a snapshot taken before the update keeps working
	if n := m.Describe(probe, ""); n.Country != "DE" || n.ASN != 0 {
		t.Fatalf("before update: %+v", n)
	}

	// The image database was built 20 days ago, so it is not yet due; the
	// ASN database is missing and therefore due at once.
	if err := m.Update(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if got := rel.hits.Load(); got != 1 {
		t.Fatalf("downloads: %d", got)
	}
	n := m.Describe(probe, "")
	if n.Country != "DE" || n.ASN != 13335 || n.Organization != "Cloudflare, Inc." {
		t.Fatalf("after ASN update: %+v", n)
	}

	now = now.AddDate(0, 0, 31)
	if err := m.Update(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if n := m.Describe(probe, ""); n.Country != "SG" {
		t.Fatalf("country not hot reloaded: %+v", n)
	}
	if st := sourceOf(m, KindCountry); st.Source != SourceData || st.Path != filepath.Join(data, CountryFile) || st.UpdateError != "" {
		t.Fatalf("status after update: %+v", st)
	}
	if n := held.Describe(probe, ""); n.Country != "DE" {
		t.Fatalf("old snapshot changed: %+v", n)
	}
	if tmp := leftovers(t, data); len(tmp) > 0 {
		t.Fatalf("temporary files left: %v", tmp)
	}

	// A fresh process loads the downloaded copy without downloading again.
	now = time.Now()
	hits := rel.hits.Load()
	m2 := NewManager(cfg)
	if n := m2.Describe(probe, ""); n.Country != "SG" || n.ASN != 13335 {
		t.Fatalf("restart: %+v", n)
	}
	if err := m2.Update(context.Background(), false); err != nil || rel.hits.Load() != hits {
		t.Fatalf("fresh files must not be downloaded again: %v (%d)", err, rel.hits.Load()-hits)
	}

	// An operator-supplied database is never replaced.
	cfg.CountryPath = writeFile(t, filepath.Join(dir, "own.mmdb"), countryDB(t, "JP"))
	m3 := NewManager(cfg)
	if err := m3.Update(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if rel.hits.Load() != hits+1 { // only the ASN database
		t.Fatalf("operator database was downloaded: %d", rel.hits.Load()-hits)
	}
	if n := m3.Describe(probe, ""); n.Country != "JP" {
		t.Fatalf("operator database replaced: %+v", n)
	}
}

func TestManagerRun(t *testing.T) {
	dir := t.TempDir()
	rel, srv := newFakeRelease(t)
	rel.country.Store(countryDB(t, "KR"))
	cfg := quietConfig(t)
	cfg.DataDir = filepath.Join(dir, "geo")
	cfg.CountryURL = srv.URL + "/country.mmdb"

	// Disabled: Run returns at once without downloading.
	cfg.AutoUpdate = false
	m := NewManager(cfg)
	done := make(chan struct{})
	go func() { m.Run(context.Background()); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return with automatic updates disabled")
	}
	if rel.hits.Load() != 0 {
		t.Fatal("disabled updater downloaded")
	}

	cfg.AutoUpdate = true
	cfg.InitialDelay = time.Millisecond
	m = NewManager(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done = make(chan struct{})
	go func() { m.Run(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for m.Describe(probe, "").Country != "KR" {
		if time.Now().After(deadline) {
			t.Fatal("Run did not download the missing database")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestConfigFromEnv(t *testing.T) {
	t.Setenv("SHIONE_COUNTRY_MMDB", " /own/country.mmdb ")
	t.Setenv("SHIONE_ASN_MMDB", "")
	t.Setenv("SHIONE_GEO_DIR", "")
	t.Setenv("SHIONE_GEO_AUTO_UPDATE", "")
	t.Setenv("SHIONE_GEO_COUNTRY_URL", "https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/country.mmdb")
	t.Setenv("SHIONE_GEO_ASN_URL", "")
	cfg := ConfigFromEnv("/var/lib/shione")
	if cfg.CountryPath != "/own/country.mmdb" || cfg.ASNPath != "" || !cfg.AutoUpdate {
		t.Fatalf("config: %+v", cfg)
	}
	if cfg.DataDir != filepath.Join("/var/lib/shione", "geo") || cfg.BuiltinDir != DefaultBuiltinDir {
		t.Fatalf("dirs: %+v", cfg)
	}
	if !strings.Contains(cfg.CountryURL, "jsdelivr") || cfg.ASNURL != DefaultASNURL {
		t.Fatalf("urls: %+v", cfg)
	}
	for _, off := range []string{"false", "0", "OFF", "no"} {
		t.Setenv("SHIONE_GEO_AUTO_UPDATE", off)
		if ConfigFromEnv("").AutoUpdate {
			t.Fatalf("SHIONE_GEO_AUTO_UPDATE=%s did not disable updates", off)
		}
	}
	if cfg := ConfigFromEnv(""); cfg.DataDir != "" {
		t.Fatalf("no data dir: %+v", cfg)
	}
}

func TestOpenValidatesKind(t *testing.T) {
	dir := t.TempDir()
	country := writeFile(t, filepath.Join(dir, "c.mmdb"), countryDB(t, "JP"))
	asn := writeFile(t, filepath.Join(dir, "a.mmdb"), asnDB(t, 2914, "NTT"))
	if _, err := Open(asn, ""); err == nil {
		t.Fatal("ASN database accepted as country database")
	}
	if _, err := Open("", country); err == nil {
		t.Fatal("country database accepted as ASN database")
	}
	d, err := Open(country, asn)
	if err != nil || !d.HasCountry() || !d.HasASN() {
		t.Fatalf("open: %v", err)
	}
	if n := d.Describe(probe, ""); n.Country != "JP" || n.ASN != 2914 || n.Organization != "NTT" {
		t.Fatal(fmt.Sprintf("%+v", n))
	}
}
