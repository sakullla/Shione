package control

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/workerhttp"
)

// AgentImage is the lightweight reverse agent image (cmd/shione-agent,
// Dockerfile.agent). It contains only the agent: no control service, Web,
// report renderer, Chromium, fonts or geo databases.
const AgentImage = "ghcr.io/sakullla/shione-agent"

// AgentCommands are the deployment commands and Compose YAML an administrator
// uses on an execution machine, for Docker Compose, Docker CLI and the
// installer script.
type AgentCommands struct {
	// Image is the agent image reference the Docker and Compose commands use.
	Image   string `json:"image"`
	Compose string `json:"compose"`
	Docker  string `json:"docker"`
	Shell   string `json:"shell"`
}

var releaseTagRe = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z][0-9A-Za-z.]*)?$`)
var describeRe = regexp.MustCompile(`(?i)-\d+-g[0-9a-f]{4,}$|dirty`)

// agentImageTag pins the agent image to the control build when it is a
// published release tag (vX.Y.Z or vX.Y.Z-pre). Development, git-describe
// and dirty builds have no published image and use latest.
func agentImageTag(version string) string {
	v := strings.TrimSpace(version)
	if len(v) <= 64 && releaseTagRe.MatchString(v) && !describeRe.MatchString(v) {
		return v
	}
	return "latest"
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// yamlQuote formats s as a double-quoted YAML scalar safe for Docker Compose
// environment values ($ is doubled so Compose does not interpolate it).
func yamlQuote(s string) string {
	return strconv.Quote(strings.ReplaceAll(s, "$", "$$"))
}

// agentServerPlaceholder stands for the control address when the request
// that produced the commands did not reveal it.
const agentServerPlaceholder = "<控制端地址>"

func agentRunCommand(image string) string {
	return "docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione " + image
}

func agentJoinCompose(image, server, code string) string {
	return "services:\n" +
		"  shione-agent:\n" +
		"    image: " + image + "\n" +
		"    init: true\n" +
		"    restart: unless-stopped\n" +
		"    environment:\n" +
		"      SHIONE_AGENT_SERVER: " + yamlQuote(server) + "\n" +
		"      SHIONE_AGENT_CODE: " + yamlQuote(code) + "\n" +
		"      SHIONE_DATA_DIR: \"/var/lib/shione\"\n" +
		"    volumes:\n" +
		"      - shione-agent:/var/lib/shione\n" +
		"\n" +
		"volumes:\n" +
		"  shione-agent:\n"
}

func agentMigrationCompose(image string) string {
	return "services:\n" +
		"  shione-agent:\n" +
		"    image: " + image + "\n" +
		"    init: true\n" +
		"    restart: unless-stopped\n" +
		"    environment:\n" +
		"      SHIONE_DATA_DIR: \"/var/lib/shione\"\n" +
		"    volumes:\n" +
		"      - shione-agent:/var/lib/shione\n" +
		"\n" +
		"volumes:\n" +
		"  shione-agent:\n" +
		"    external: true\n"
}

// AgentJoinCommands returns the one-time enrollment commands for a new
// execution machine. All use the lightweight agent: Compose and Docker use the
// agent image, and the shell command uses the installer that downloads the
// shione-agent release package.
func AgentJoinCommands(server, code, version string) AgentCommands {
	if server == "" {
		server = agentServerPlaceholder
	}
	image := AgentImage + ":" + agentImageTag(version)
	s, c := shellQuote(server), shellQuote(code)
	return AgentCommands{
		Image:   image,
		Compose: agentJoinCompose(image, server, code),
		Docker: "docker run --rm -v shione-agent:/var/lib/shione " + image + " enroll --server " + s + " --code " + c +
			" && " + agentRunCommand(image),
		Shell: "curl -fsSL " + shellQuote(server+"/install/agent.sh") + " | sudo sh -s -- --server " + s + " --code " + c,
	}
}

// AgentMigrationCommands moves an agent run by the main program ("shione
// agent run") to the lightweight agent. The data directory and credential
// are reused, so no enrollment code is needed.
func AgentMigrationCommands(server, version string) AgentCommands {
	if server == "" {
		server = agentServerPlaceholder
	}
	image := AgentImage + ":" + agentImageTag(version)
	return AgentCommands{
		Image:   image,
		Compose: agentMigrationCompose(image),
		Docker:  "docker pull " + image + " && docker rm -f shione-agent && " + agentRunCommand(image),
		Shell:   "curl -fsSL " + shellQuote(server+"/install/agent.sh") + " | sudo sh -s --",
	}
}

// legacyAgent reports whether an agent backend is run by the main program
// rather than the lightweight shione-agent build.
func legacyAgent(b Backend) bool {
	return b.Kind == model.BackendAgent && b.AgentBuild != workerhttp.AgentBuildLite
}

// requestOrigin returns the control address a browser used for r, honoring
// the usual reverse proxy headers. It is empty when unknown.
func requestOrigin(r *http.Request) string {
	if r == nil {
		return ""
	}
	host := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Host"), ",")[0])
	if host == "" {
		host = r.Host
	}
	if host == "" || strings.ContainsAny(host, "/'\" \\") {
		return ""
	}
	scheme := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]))
	if scheme != "http" && scheme != "https" {
		scheme = "http"
		if r.TLS != nil {
			scheme = "https"
		}
	}
	return scheme + "://" + host
}
