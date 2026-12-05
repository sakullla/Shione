package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDefaultVersion(t *testing.T) {
	for build, want := range map[string]string{
		"":             "latest",
		"dev":          "latest",
		"v1.2.3":       "v1.2.3",
		"v1.2.3-rc.1":  "v1.2.3-rc.1",
		" v2.0.0 ":     "v2.0.0",
		"v1;rm -rf /":  "latest",
		"$(id)":        "latest",
		"-v1":          "latest",
		"v1.2.3'\n#":   "latest",
		"v1.0.0+build": "v1.0.0+build",
	} {
		if got := DefaultVersion(build); got != want {
			t.Errorf("DefaultVersion(%q) = %q, want %q", build, got, want)
		}
	}
}

func TestScriptSubstitution(t *testing.T) {
	for build, version := range map[string]string{"v1.4.0": "v1.4.0", "dev": "latest"} {
		s := string(Script(build))
		if strings.Contains(s, "@@SHIONE_") {
			t.Fatalf("placeholder left in script for %q", build)
		}
		if strings.Contains(s, "\r") {
			t.Fatal("script contains carriage returns")
		}
		if !strings.Contains(s, "DEFAULT_VERSION='"+version+"'") || !strings.Contains(s, "DEFAULT_REPO='"+DefaultRepo+"'") {
			t.Fatalf("defaults not substituted for %q", build)
		}
		if !strings.HasPrefix(s, "#!/bin/sh\n") {
			t.Fatal("script does not start with a POSIX shebang")
		}
	}
	// A CRLF checkout must still produce an LF script.
	saved := source
	defer func() { source = saved }()
	source = strings.ReplaceAll(saved, "\n", "\r\n")
	if bytes.Contains(Script("v1.0.0"), []byte("\r")) {
		t.Fatal("carriage returns were not stripped")
	}
}

func TestHandler(t *testing.T) {
	s := httptest.NewServer(Handler("v9.9.9"))
	defer s.Close()
	res, err := http.Get(s.URL + "/install/agent.sh")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(res.Body)
	if res.StatusCode != http.StatusOK || res.Header.Get("Content-Type") != "text/x-shellscript; charset=utf-8" {
		t.Fatalf("status %d type %q", res.StatusCode, res.Header.Get("Content-Type"))
	}
	if !bytes.Equal(body.Bytes(), Script("v9.9.9")) {
		t.Fatal("served body differs from Script")
	}
}

// TestScriptSyntax runs "sh -n" on the served script with every POSIX shell
// that is available (dash on Debian/Ubuntu is the strictest common one).
func TestScriptSyntax(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.sh")
	if err := os.WriteFile(path, Script("v1.0.0"), 0o600); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, shell := range []string{"sh", "dash", "busybox"} {
		exe, err := exec.LookPath(shell)
		if err != nil {
			continue
		}
		args := []string{"-n", path}
		if shell == "busybox" {
			args = append([]string{"sh"}, args...)
		}
		if out, err := exec.Command(exe, args...).CombinedOutput(); err != nil {
			t.Fatalf("%s -n: %v\n%s", shell, err, out)
		}
		ran++
	}
	if ran == 0 {
		t.Skip("no POSIX shell on PATH")
	}
}

// installerEnv runs the installer against a temporary root with stubbed
// system commands and a fake release server. It needs a Linux userland
// (coreutils, tar, awk), so it is skipped on other systems.
type installerEnv struct {
	t      *testing.T
	root   string
	stubs  string
	state  string
	script string
	server *httptest.Server
	sums   string
}

const fakeBinary = `#!/bin/sh
# Fake shione-agent used by the installer tests.
if [ "$1" = -version ]; then
	echo '{"version": "vtest", "build": "lite"}'
	exit 0
fi
echo "$*" >>"$STUB_STATE/agent.log"
[ "$1" = enroll ] || exit 2
shift
dir=
while [ "$#" -gt 0 ]; do
	case $1 in --data-dir) dir=$2; shift ;; esac
	shift
done
[ "$SHIONE_AGENT_CODE" = good-code ] || { echo "enrollment refused" >&2; exit 78; }
[ -n "$SHIONE_AGENT_SERVER" ] || exit 2
mkdir -p "$dir"
printf '{"server":"%s","backend_id":"agent-0000","credential":"secret"}\n' "$SHIONE_AGENT_SERVER" >"$dir/agent.json"
`

var stubs = map[string]string{
	"uname": `#!/bin/sh
case $1 in -s) echo Linux ;; -m) echo "${FAKE_ARCH:-x86_64}" ;; *) echo Linux ;; esac
`,
	"id": `#!/bin/sh
if [ "$1" = -u ] && [ "$#" -eq 1 ]; then echo "${FAKE_UID:-0}"; exit 0; fi
[ -f "$STUB_STATE/user" ]
`,
	"useradd": `#!/bin/sh
echo "useradd $*" >>"$STUB_STATE/calls"
touch "$STUB_STATE/user"
`,
	"userdel": `#!/bin/sh
echo "userdel $*" >>"$STUB_STATE/calls"
rm -f "$STUB_STATE/user"
`,
	"chown": `#!/bin/sh
echo "chown $*" >>"$STUB_STATE/calls"
`,
	"systemctl": `#!/bin/sh
echo "systemctl $*" >>"$STUB_STATE/calls"
[ "$1" = restart ] && [ -n "${FAKE_RESTART_FAIL:-}" ] && exit 1
exit 0
`,
}

func newInstallerEnv(t *testing.T) *installerEnv {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("installer run tests need a Linux userland; skipped on " + runtime.GOOS)
	}
	for _, tool := range []string{"sh", "tar", "sha256sum", "awk", "install", "mktemp"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not available: %v", tool, err)
		}
	}
	if _, err := exec.LookPath("curl"); err != nil {
		if _, err := exec.LookPath("wget"); err != nil {
			t.Skip("neither curl nor wget is available")
		}
	}
	dir := t.TempDir()
	e := &installerEnv{t: t, root: filepath.Join(dir, "root"), stubs: filepath.Join(dir, "stubs"), state: filepath.Join(dir, "state")}
	for _, d := range []string{e.root, e.stubs, e.state, filepath.Join(e.root, "run/systemd/system")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(e.stubs, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.script = filepath.Join(dir, "agent.sh")
	if err := os.WriteFile(e.script, Script("v1.0.0"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := releaseArchive(t, "amd64")
	sum := sha256.Sum256(archive)
	e.sums = hex.EncodeToString(sum[:]) + "  shione-agent-linux-amd64.tar.gz\n"
	e.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rel/shione-agent-linux-amd64.tar.gz":
			_, _ = w.Write(archive)
		case "/rel/SHA256SUMS":
			_, _ = w.Write([]byte(e.sums))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(e.server.Close)
	return e
}

func releaseArchive(t *testing.T, arch string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	name := "shione-agent-linux-" + arch + "/shione-agent"
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(fakeBinary)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(fakeBinary)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func (e *installerEnv) run(env []string, args ...string) (string, error) {
	e.t.Helper()
	cmd := exec.Command("sh", append([]string{e.script}, args...)...)
	cmd.Env = append(os.Environ(),
		"PATH="+e.stubs+string(os.PathListSeparator)+os.Getenv("PATH"),
		"SHIONE_INSTALL_ROOT="+e.root,
		"STUB_STATE="+e.state,
		"TMPDIR="+e.t.TempDir(),
	)
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (e *installerEnv) install(env []string, code string) (string, error) {
	args := []string{"--server", "https://control.example", "--download-base", e.server.URL + "/rel"}
	if code != "" {
		args = append(args, "--code", code)
	}
	return e.run(env, args...)
}

func (e *installerEnv) path(p string) string { return filepath.Join(e.root, filepath.FromSlash(p)) }

func (e *installerEnv) exists(p string) bool {
	_, err := os.Stat(e.path(p))
	return err == nil
}

func (e *installerEnv) read(p string) string {
	e.t.Helper()
	raw, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		e.t.Fatal(err)
	}
	return string(raw)
}

func (e *installerEnv) assertUntouched(out string) {
	e.t.Helper()
	for _, p := range []string{"etc/systemd/system/shione-agent.service", "opt/shione-agent", "var/lib/shione-agent"} {
		if e.exists(p) {
			e.t.Fatalf("%s exists after a failed install\n%s", p, out)
		}
	}
}

func TestInstallerRejectsBadChecksum(t *testing.T) {
	e := newInstallerEnv(t)
	e.sums = strings.Repeat("0", 64) + "  shione-agent-linux-amd64.tar.gz\n"
	out, err := e.install(nil, "good-code")
	if err == nil {
		t.Fatalf("install succeeded with a wrong checksum\n%s", out)
	}
	if !strings.Contains(out, "校验和不符") {
		t.Fatalf("missing checksum error\n%s", out)
	}
	e.assertUntouched(out)
	if calls := e.read(filepath.Join(e.state, "calls")); calls != "" {
		t.Fatalf("system commands ran after a checksum failure: %s", calls)
	}
}

func TestInstallerPreflightErrors(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		env        []string
		noSystemd  bool
	}{
		{name: "arch", env: []string{"FAKE_ARCH=mips64"}, want: "不支持的处理器架构：mips64"},
		{name: "systemd", noSystemd: true, want: "未检测到正在运行的 systemd"},
		{name: "root", env: []string{"FAKE_UID=1000"}, want: "需要 root 权限"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newInstallerEnv(t)
			if tc.noSystemd {
				if err := os.RemoveAll(e.path("run/systemd")); err != nil {
					t.Fatal(err)
				}
			}
			out, err := e.install(tc.env, "good-code")
			if err == nil || !strings.Contains(out, tc.want) {
				t.Fatalf("want failure %q, got err=%v\n%s", tc.want, err, out)
			}
			e.assertUntouched(out)
		})
	}
}

func TestInstallerEnrollmentFailureRollsBack(t *testing.T) {
	e := newInstallerEnv(t)
	out, err := e.install(nil, "used-code")
	if err == nil {
		t.Fatalf("install succeeded with a refused code\n%s", out)
	}
	if !strings.Contains(out, "拒绝了注册码") || strings.Contains(out, "used-code") {
		t.Fatalf("unexpected output\n%s", out)
	}
	e.assertUntouched(out)
	calls := e.read(filepath.Join(e.state, "calls"))
	if !strings.Contains(calls, "userdel shione-agent") || strings.Contains(calls, "systemctl") {
		t.Fatalf("rollback calls: %s", calls)
	}
}

func TestInstallerInstallUpdateUninstall(t *testing.T) {
	e := newInstallerEnv(t)
	out, err := e.install(nil, "good-code")
	if err != nil {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if strings.Contains(out, "good-code") {
		t.Fatalf("installer printed the enrollment code\n%s", out)
	}
	if strings.Contains(strings.ToLower(out), "chromium") {
		t.Fatalf("installer printed obsolete chromium warning\n%s", out)
	}
	unit := e.read(e.path("etc/systemd/system/shione-agent.service"))
	for _, line := range []string{
		"Restart=always", "RestartSec=5", "RestartPreventExitStatus=78",
		"ExecStart=/opt/shione-agent/bin/shione-agent run",
		"Environment=SHIONE_DATA_DIR=/var/lib/shione-agent",
		"User=shione-agent",
	} {
		if !strings.Contains(unit, line+"\n") {
			t.Fatalf("unit lacks %q:\n%s", line, unit)
		}
	}
	if !e.exists("opt/shione-agent/bin/shione-agent") || !strings.Contains(e.read(e.path("var/lib/shione-agent/agent.json")), `"credential"`) {
		t.Fatal("binary or agent.json missing after install")
	}
	enrolls := strings.Count(e.read(filepath.Join(e.state, "agent.log")), "enroll")
	if enrolls != 1 {
		t.Fatalf("enroll ran %d times", enrolls)
	}
	calls := e.read(filepath.Join(e.state, "calls"))
	for _, want := range []string{"useradd --system", "systemctl daemon-reload", "systemctl enable shione-agent.service", "systemctl restart shione-agent.service"} {
		if !strings.Contains(calls, want) {
			t.Fatalf("missing %q in calls:\n%s", want, calls)
		}
	}

	// Running again only updates: no second enrollment, same single unit.
	out, err = e.install(nil, "another-code")
	if err != nil {
		t.Fatalf("update: %v\n%s", err, out)
	}
	if n := strings.Count(e.read(filepath.Join(e.state, "agent.log")), "enroll"); n != 1 {
		t.Fatalf("enroll ran %d times after update\n%s", n, out)
	}
	if !strings.Contains(out, "跳过注册") || !strings.Contains(out, "已更新程序") {
		t.Fatalf("update output:\n%s", out)
	}
	units, _ := filepath.Glob(e.path("etc/systemd/system/*"))
	if len(units) != 1 {
		t.Fatalf("unit files after update: %v", units)
	}
	if strings.Count(e.read(filepath.Join(e.state, "calls")), "useradd") != 1 {
		t.Fatal("service user created twice")
	}
	if e.exists("opt/shione-agent/bin/shione-agent.bak") || e.exists("etc/systemd/system/shione-agent.service.bak") {
		t.Fatal("backup binary left behind")
	}

	// A failed update restores the previous binary and keeps the service.
	before := e.read(e.path("opt/shione-agent/bin/shione-agent"))
	out, err = e.install([]string{"FAKE_RESTART_FAIL=1"}, "")
	if err == nil {
		t.Fatalf("update succeeded although restart failed\n%s", out)
	}
	if !e.exists("etc/systemd/system/shione-agent.service") || e.read(e.path("opt/shione-agent/bin/shione-agent")) != before {
		t.Fatalf("failed update did not keep the previous install\n%s", out)
	}

	out, err = e.run(nil, "uninstall")
	if err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	if e.exists("etc/systemd/system/shione-agent.service") || e.exists("opt/shione-agent") {
		t.Fatalf("uninstall left files\n%s", out)
	}
	if !e.exists("var/lib/shione-agent/agent.json") {
		t.Fatal("uninstall without --purge removed the credential")
	}
	if out, err = e.run(nil, "uninstall", "--purge"); err != nil || e.exists("var/lib/shione-agent") {
		t.Fatalf("purge: %v\n%s", err, out)
	}
}

func TestInstallerRequiresCodeOnFirstInstall(t *testing.T) {
	e := newInstallerEnv(t)
	out, err := e.run(nil, "--server", "https://control.example", "--download-base", e.server.URL+"/rel")
	if err == nil || !strings.Contains(out, "--code") {
		t.Fatalf("want missing code error, got %v\n%s", err, out)
	}
	e.assertUntouched(out)
}

// The script downloads the lightweight agent package and runs it directly.
func TestScriptInstallsLightweightAgent(t *testing.T) {
	s := string(Script("v1.0.0"))
	for _, want := range []string{
		`asset="shione-agent-linux-$ARCH.tar.gz"`,
		`ExecStart=$INSTALL_DIR_REAL/bin/shione-agent run`,
		`"$BIN" enroll --data-dir`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("script lacks %q", want)
		}
	}
	for _, old := range []string{"tideecho-linux-", "tideecho agent run", "agent enroll --data-dir"} {
		if strings.Contains(s, old) {
			t.Fatalf("script still uses the main program: %q", old)
		}
	}
}

// legacyUnit is the unit written by installers that ran the main program.
const legacyUnit = `[Unit]
Description=Shione reverse agent

[Service]
ExecStart=/opt/shione-agent/bin/tideecho agent run
`

func (e *installerEnv) legacyInstall() {
	e.t.Helper()
	files := map[string]string{
		"opt/shione-agent/bin/tideecho":           "#!/bin/sh\necho legacy\n",
		"etc/systemd/system/shione-agent.service": legacyUnit,
		"var/lib/shione-agent/agent.json":         `{"server":"https://control.example","backend_id":"agent-0000","credential":"secret"}`,
	}
	for p, body := range files {
		if err := os.MkdirAll(filepath.Dir(e.path(p)), 0o755); err != nil {
			e.t.Fatal(err)
		}
		if err := os.WriteFile(e.path(p), []byte(body), 0o755); err != nil {
			e.t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(e.state, "user"), nil, 0o644); err != nil {
		e.t.Fatal(err)
	}
}

func TestInstallerMigratesLegacyInstall(t *testing.T) {
	// A failed migration keeps the legacy binary and unit.
	e := newInstallerEnv(t)
	e.legacyInstall()
	out, err := e.install([]string{"FAKE_RESTART_FAIL=1"}, "")
	if err == nil {
		t.Fatalf("migration succeeded although restart failed\n%s", out)
	}
	if e.read(e.path("etc/systemd/system/shione-agent.service")) != legacyUnit || !e.exists("opt/shione-agent/bin/tideecho") ||
		e.exists("opt/shione-agent/bin/shione-agent") || e.exists("etc/systemd/system/shione-agent.service.bak") {
		t.Fatalf("failed migration did not restore the legacy install\n%s", out)
	}

	out, err = e.install(nil, "")
	if err != nil {
		t.Fatalf("migration: %v\n%s", err, out)
	}
	if !strings.Contains(out, "已更新程序") || !strings.Contains(out, "迁移到轻量 agent") {
		t.Fatalf("migration output:\n%s", out)
	}
	if strings.Contains(e.read(filepath.Join(e.state, "agent.log")), "enroll") {
		t.Fatal("migration enrolled again")
	}
	unit := e.read(e.path("etc/systemd/system/shione-agent.service"))
	if !strings.Contains(unit, "ExecStart=/opt/shione-agent/bin/shione-agent run\n") {
		t.Fatalf("unit after migration:\n%s", unit)
	}
	if e.exists("opt/shione-agent/bin/tideecho") || !e.exists("opt/shione-agent/bin/shione-agent") {
		t.Fatalf("binaries after migration\n%s", out)
	}
	if !strings.Contains(e.read(e.path("var/lib/shione-agent/agent.json")), `"credential":"secret"`) {
		t.Fatal("credential changed by migration")
	}
}
