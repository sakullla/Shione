package netinfo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mmdb "github.com/oschwald/maxminddb-golang"
)

// Geo database files and defaults. The country database follows
// MetaCubeX/meta-rules-dat (MaxMind layout with country.iso_code, or the
// meta-geoip0 layout of geoip.metadb); the ASN database is GeoLite2-ASN.
const (
	CountryFile = "country.mmdb"
	ASNFile     = "asn.mmdb"

	DefaultCountryURL     = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/country.mmdb"
	DefaultASNURL         = "https://github.com/MetaCubeX/meta-rules-dat/releases/download/latest/GeoLite2-ASN.mmdb"
	DefaultBuiltinDir     = "/usr/share/shione/geo"
	DefaultUpdateInterval = 30 * 24 * time.Hour
	DefaultRetryAfter     = 12 * time.Hour

	// maxDatabaseBytes bounds one download; real databases are tens of MB.
	maxDatabaseBytes = 256 << 20
)

// Database kinds reported by Status.
const (
	KindCountry = "country"
	KindASN     = "asn"
)

// Sources in load priority order.
const (
	SourceEnv     = "env"
	SourceData    = "data"
	SourceBuiltin = "builtin"
)

// GeoConfig selects where geo databases come from and how they are refreshed.
type GeoConfig struct {
	// CountryPath and ASNPath are operator supplied databases
	// (SHIONE_COUNTRY_MMDB, SHIONE_ASN_MMDB). They win over every other
	// source and are never overwritten by the updater.
	CountryPath string
	ASNPath     string
	// DataDir receives downloaded databases (normally <data dir>/geo).
	DataDir string
	// BuiltinDir holds the databases shipped in the container image.
	BuiltinDir string
	// CountryURL and ASNURL are the download sources; empty disables
	// updating that database.
	CountryURL string
	ASNURL     string
	// AutoUpdate enables Run. Interval is the refresh period (30 days),
	// RetryAfter the delay after a failed attempt and InitialDelay the wait
	// before the first check after start.
	AutoUpdate   bool
	Interval     time.Duration
	RetryAfter   time.Duration
	InitialDelay time.Duration
	Client       *http.Client
	Logf         func(format string, args ...any)
	Now          func() time.Time
}

// ConfigFromEnv returns the default configuration for a process whose data
// directory is dataDir. Environment variables:
//
//	SHIONE_COUNTRY_MMDB, SHIONE_ASN_MMDB  operator supplied databases
//	SHIONE_GEO_DIR                         directory of the image databases
//	SHIONE_GEO_AUTO_UPDATE                 false/0/no/off disables updates
//	SHIONE_GEO_COUNTRY_URL, SHIONE_GEO_ASN_URL  download mirrors
func ConfigFromEnv(dataDir string) GeoConfig {
	cfg := GeoConfig{
		CountryPath:  strings.TrimSpace(os.Getenv("SHIONE_COUNTRY_MMDB")),
		ASNPath:      strings.TrimSpace(os.Getenv("SHIONE_ASN_MMDB")),
		BuiltinDir:   envOr("SHIONE_GEO_DIR", DefaultBuiltinDir),
		CountryURL:   envOr("SHIONE_GEO_COUNTRY_URL", DefaultCountryURL),
		ASNURL:       envOr("SHIONE_GEO_ASN_URL", DefaultASNURL),
		AutoUpdate:   true,
		InitialDelay: 30 * time.Second,
	}
	if dataDir = strings.TrimSpace(dataDir); dataDir != "" {
		cfg.DataDir = filepath.Join(dataDir, "geo")
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SHIONE_GEO_AUTO_UPDATE"))) {
	case "false", "0", "no", "off":
		cfg.AutoUpdate = false
	}
	return cfg
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func (c *GeoConfig) defaults() {
	if c.Interval <= 0 {
		c.Interval = DefaultUpdateInterval
	}
	if c.RetryAfter <= 0 {
		c.RetryAfter = DefaultRetryAfter
	}
	if c.Client == nil {
		c.Client = &http.Client{Timeout: 10 * time.Minute}
	}
	if c.Logf == nil {
		c.Logf = log.Printf
	}
	if c.Now == nil {
		c.Now = time.Now
	}
}

// SourceStatus describes the database currently serving one kind.
type SourceStatus struct {
	Kind string `json:"kind"`
	// Source is env, data or builtin; empty means no database is loaded.
	Source       string    `json:"source,omitempty"`
	Path         string    `json:"path,omitempty"`
	DatabaseType string    `json:"database_type,omitempty"`
	BuiltAt      time.Time `json:"built_at,omitempty"`
	// LoadError is the last failure to open a configured file.
	LoadError string `json:"load_error,omitempty"`
	// LastUpdate and UpdateError describe the latest download attempt.
	LastUpdate  time.Time `json:"last_update,omitempty"`
	UpdateError string    `json:"update_error,omitempty"`
}

type geoState struct {
	db     Databases
	status [2]SourceStatus
}

// Manager serves the current geo databases and replaces them atomically when
// a refreshed copy has been downloaded and validated. It is safe for
// concurrent use; Describe always sees one consistent pair of databases.
type Manager struct {
	cfg      GeoConfig
	updating sync.Mutex
	cur      atomic.Pointer[geoState]
	// update results survive reloads.
	results [2]struct {
		at  time.Time
		err string
	}
	resultMu sync.Mutex
}

// NewManager loads the databases synchronously. Missing databases are not an
// error: lookups then report no country or ASN and Status explains why.
func NewManager(cfg GeoConfig) *Manager {
	cfg.defaults()
	m := &Manager{cfg: cfg}
	m.Reload()
	return m
}

type kindSpec struct {
	kind, explicit, file, url string
}

func (m *Manager) kinds() [2]kindSpec {
	return [2]kindSpec{
		{KindCountry, m.cfg.CountryPath, CountryFile, m.cfg.CountryURL},
		{KindASN, m.cfg.ASNPath, ASNFile, m.cfg.ASNURL},
	}
}

func (m *Manager) candidates(k kindSpec) [][2]string {
	var list [][2]string
	if k.explicit != "" {
		list = append(list, [2]string{SourceEnv, k.explicit})
	}
	if m.cfg.DataDir != "" {
		list = append(list, [2]string{SourceData, filepath.Join(m.cfg.DataDir, k.file)})
	}
	if m.cfg.BuiltinDir != "" {
		list = append(list, [2]string{SourceBuiltin, filepath.Join(m.cfg.BuiltinDir, k.file)})
	}
	return list
}

// Reload reopens every database from its highest-priority usable source.
func (m *Manager) Reload() {
	next := &geoState{}
	for i, k := range m.kinds() {
		st := SourceStatus{Kind: k.kind}
		var loadErrs []string
		for _, c := range m.candidates(k) {
			source, path := c[0], c[1]
			if _, err := os.Stat(path); err != nil && source != SourceEnv && errors.Is(err, os.ErrNotExist) {
				continue
			}
			reader, err := openDatabase(path, k.kind)
			if err != nil {
				loadErrs = append(loadErrs, fmt.Sprintf("%s %s: %v", source, path, err))
				m.cfg.Logf("geo: cannot use %s database %s: %v", k.kind, path, err)
				continue
			}
			st.Source, st.Path = source, path
			st.DatabaseType = reader.Metadata.DatabaseType
			if reader.Metadata.BuildEpoch > 0 {
				st.BuiltAt = time.Unix(int64(reader.Metadata.BuildEpoch), 0).UTC()
			}
			if k.kind == KindCountry {
				next.db.country = reader
			} else {
				next.db.asn = reader
			}
			break
		}
		st.LoadError = strings.Join(loadErrs, "; ")
		next.status[i] = st
	}
	m.cur.Store(next)
}

// Databases returns the current snapshot.
func (m *Manager) Databases() Databases { return m.cur.Load().db }

// Describe looks the address up in the current databases.
func (m *Manager) Describe(ip netip.Addr, country string) Network {
	return m.Databases().Describe(ip, country)
}

// Status reports the source of each database and the latest update attempt.
func (m *Manager) Status() []SourceStatus {
	st := m.cur.Load().status
	m.resultMu.Lock()
	defer m.resultMu.Unlock()
	out := make([]SourceStatus, len(st))
	for i := range st {
		out[i] = st[i]
		out[i].LastUpdate = m.results[i].at
		out[i].UpdateError = m.results[i].err
	}
	return out
}

// managed reports whether the updater owns this kind: an operator supplied
// path pins the database, and an empty URL or data directory disables it.
func (m *Manager) managed(k kindSpec) bool {
	return k.explicit == "" && k.url != "" && m.cfg.DataDir != ""
}

// nextDue returns when kind i should be refreshed. A downloaded copy ages by
// its file time; an image database ages by its build epoch. A downloaded
// copy that could not be loaded is replaced at once.
func (m *Manager) nextDue(i int, k kindSpec) time.Time {
	st := m.cur.Load().status[i]
	if info, err := os.Stat(filepath.Join(m.cfg.DataDir, k.file)); err == nil {
		if st.Source != SourceData {
			return time.Time{}
		}
		return info.ModTime().Add(m.cfg.Interval)
	}
	if st.Source == SourceBuiltin && !st.BuiltAt.IsZero() {
		return st.BuiltAt.Add(m.cfg.Interval)
	}
	return time.Time{}
}

// Update downloads every managed database. With force false only databases
// whose refresh is due are fetched. A failed download leaves the current
// database in place. The returned error joins the per-database failures.
func (m *Manager) Update(ctx context.Context, force bool) error {
	_, err := m.update(ctx, force)
	return err
}

// update returns the wait until the next scheduled check.
func (m *Manager) update(ctx context.Context, force bool) (time.Duration, error) {
	m.updating.Lock()
	defer m.updating.Unlock()
	now := m.cfg.Now()
	wait := time.Duration(-1)
	var errs []error
	changed := false
	for i, k := range m.kinds() {
		if !m.managed(k) {
			continue
		}
		next := m.cfg.Interval
		if due := m.nextDue(i, k); force || !now.Before(due) {
			err := m.download(ctx, k)
			m.resultMu.Lock()
			m.results[i].at = now
			m.results[i].err = ""
			if err != nil {
				m.results[i].err = err.Error()
			}
			m.resultMu.Unlock()
			if err != nil {
				m.cfg.Logf("geo: update %s database failed, keeping the current one: %v", k.kind, err)
				errs = append(errs, fmt.Errorf("%s: %w", k.kind, err))
				next = m.cfg.RetryAfter
			} else {
				m.cfg.Logf("geo: %s database updated from %s", k.kind, k.url)
				changed = true
			}
		} else {
			next = due.Sub(now)
		}
		if wait < 0 || next < wait {
			wait = next
		}
	}
	if changed {
		m.Reload()
	}
	return wait, errors.Join(errs...)
}

// download fetches one database into a temporary file in the data directory,
// verifies that the written file opens as the expected database and only
// then renames it over the previous copy.
func (m *Manager) download(ctx context.Context, k kindSpec) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return err
	}
	resp, err := m.cfg.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP %d", k.url, resp.StatusCode)
	}
	if err := os.MkdirAll(m.cfg.DataDir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.cfg.DataDir, "."+k.file+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxDatabaseBytes+1))
	if err == nil && n > maxDatabaseBytes {
		err = fmt.Errorf("download %s: larger than %d bytes", k.url, maxDatabaseBytes)
	}
	if err == nil && n == 0 {
		err = fmt.Errorf("download %s: empty file", k.url)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if _, err := openDatabase(tmpName, k.kind); err != nil {
		return fmt.Errorf("downloaded file rejected: %w", err)
	}
	if err := os.Rename(tmpName, filepath.Join(m.cfg.DataDir, k.file)); err != nil {
		return err
	}
	committed = true
	return nil
}

// Run refreshes due databases until ctx ends. It returns immediately when
// automatic updates are disabled.
func (m *Manager) Run(ctx context.Context) {
	if !m.cfg.AutoUpdate {
		return
	}
	wait := m.cfg.InitialDelay
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		next, _ := m.update(ctx, false)
		if next < 0 {
			return // nothing is managed by the updater
		}
		if next < time.Minute {
			next = time.Minute
		}
		wait = next
	}
}

// openDatabase reads and validates one database file.
func openDatabase(path, kind string) (*mmdb.Reader, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return openBytes(buf, kind)
}

// probeAddrs exercise the search tree and data section of a candidate file.
var probeAddrs = []net.IP{net.IPv4(1, 1, 1, 1), net.IPv4(8, 8, 8, 8), net.IPv4(223, 5, 5, 5)}

func openBytes(buf []byte, kind string) (*mmdb.Reader, error) {
	if len(buf) == 0 {
		return nil, errors.New("empty database file")
	}
	reader, err := mmdb.FromBytes(buf)
	if err != nil {
		return nil, err
	}
	md := reader.Metadata
	if md.NodeCount == 0 || (md.IPVersion != 4 && md.IPVersion != 6) {
		return nil, errors.New("database metadata is incomplete")
	}
	dbType := strings.ToLower(md.DatabaseType)
	if kind == KindASN && strings.Contains(dbType, "country") {
		return nil, fmt.Errorf("database type %q is not an ASN database", md.DatabaseType)
	}
	if kind == KindCountry && strings.Contains(dbType, "asn") {
		return nil, fmt.Errorf("database type %q is not a country database", md.DatabaseType)
	}
	for _, ip := range probeAddrs {
		var value any
		if err := reader.Lookup(ip, &value); err != nil {
			return nil, fmt.Errorf("database lookup failed: %w", err)
		}
	}
	return reader, nil
}
