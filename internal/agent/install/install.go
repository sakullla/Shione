// Package install embeds the POSIX shell installer for reverse-connected
// agents. The control service serves it at GET /install/agent.sh and the
// release workflow attaches the same file to each GitHub Release.
package install

import (
	_ "embed"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

//go:embed agent.sh
var source string

// DefaultRepo is the GitHub repository the installer downloads releases from.
const DefaultRepo = "sakullla/Shione"

// Placeholders substituted in agent.sh by Script and by the release workflow.
const (
	VersionPlaceholder = "@@SHIONE_DEFAULT_VERSION@@"
	RepoPlaceholder    = "@@SHIONE_DEFAULT_REPO@@"
)

var versionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)

// DefaultVersion maps the control service build version to the release the
// installer downloads by default: development or unrecognised builds use the
// latest stable release.
func DefaultVersion(build string) string {
	v := strings.TrimSpace(build)
	if v == "" || v == "dev" || !versionPattern.MatchString(v) {
		return "latest"
	}
	return v
}

// Script returns the installer with the default version derived from build and
// the default repository filled in. Carriage returns are stripped so a CRLF
// checkout still embeds a script that POSIX shells accept.
func Script(build string) []byte {
	s := strings.ReplaceAll(source, "\r", "")
	s = strings.ReplaceAll(s, VersionPlaceholder, DefaultVersion(build))
	s = strings.ReplaceAll(s, RepoPlaceholder, DefaultRepo)
	return []byte(s)
}

// Handler serves the installer without authentication.
func Handler(build string) http.Handler {
	body := Script(build)
	length := strconv.Itoa(len(body))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Content-Length", length)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Disposition", `inline; filename="agent.sh"`)
		if r.Method == http.MethodHead {
			return
		}
		_, _ = w.Write(body)
	})
}
