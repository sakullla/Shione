package compat

import (
	"crypto/sha512"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// DefaultBuildToken is the build token used by the published original client
// when the operator leaves slaveConfig.slaves[n].buildtoken empty. The
// reference backend appends every "|" separated segment of its embedded build
// token while signing; this value is the interoperability default, not a
// secret.
const DefaultBuildToken = "MIAOKO4|580JxAo049R|GEnERAl|1X571R930|T0kEN"

// canonicalConfigsV1, V2 and V3 are projections of Configs used for signature
// verification. They exist because the reference signing code serialises a
// different shape for each API revision; field order follows the reference
// struct layout exactly.
type canonicalConfigsV1 struct {
	STUNURL           string   `json:"STUNURL"`
	DownloadURL       string   `json:"DownloadURL"`
	DownloadDuration  int64    `json:"DownloadDuration"`
	DownloadThreading int      `json:"DownloadThreading"`
	PingAverageOver   int      `json:"PingAverageOver"`
	PingAddress       string   `json:"PingAddress"`
	TaskRetry         int      `json:"TaskRetry"`
	DNSServers        []string `json:"DNSServers"`
	TaskTimeout       int      `json:"TaskTimeout"`
	Scripts           []Script `json:"Scripts"`
}

type canonicalConfigsV2 struct {
	STUNURL           string   `json:"STUNURL"`
	DownloadURL       string   `json:"DownloadURL"`
	DownloadDuration  int64    `json:"DownloadDuration"`
	DownloadThreading int      `json:"DownloadThreading"`
	PingAverageOver   int      `json:"PingAverageOver"`
	PingAddress       string   `json:"PingAddress"`
	TaskRetry         int      `json:"TaskRetry"`
	DNSServers        []string `json:"DNSServers"`
	TaskTimeout       int      `json:"TaskTimeout"`
	Scripts           []Script `json:"Scripts"`
	ApiVersion        int      `json:"ApiVersion"`
}

type canonicalConfigsV3 struct {
	STUNURL           string   `json:"STUNURL"`
	DownloadURL       string   `json:"DownloadURL"`
	DownloadDuration  int64    `json:"DownloadDuration"`
	DownloadThreading int      `json:"DownloadThreading"`
	PingAverageOver   int      `json:"PingAverageOver"`
	PingAddress       string   `json:"PingAddress"`
	TaskRetry         int      `json:"TaskRetry"`
	DNSServers        []string `json:"DNSServers"`
	TaskTimeout       int      `json:"TaskTimeout"`
	Scripts           []Script `json:"Scripts"`
	ApiVersion        int      `json:"ApiVersion"`
	UploadURL         string   `json:"UploadURL"`
	UploadDuration    int64    `json:"UploadDuration"`
	UploadThreading   int      `json:"UploadThreading"`
}

type canonicalRequestV1 struct {
	Basics         Basics             `json:"Basics"`
	Options        Options            `json:"Options"`
	Configs        canonicalConfigsV1 `json:"Configs"`
	Vendor         string             `json:"Vendor"`
	Nodes          []Node             `json:"Nodes"`
	RandomSequence string             `json:"RandomSequence"`
	Challenge      string             `json:"Challenge"`
}

type canonicalRequestV2 struct {
	Basics         Basics             `json:"Basics"`
	Options        Options            `json:"Options"`
	Configs        canonicalConfigsV2 `json:"Configs"`
	Vendor         string             `json:"Vendor"`
	Nodes          []Node             `json:"Nodes"`
	RandomSequence string             `json:"RandomSequence"`
	Challenge      string             `json:"Challenge"`
}

type canonicalRequestV3 struct {
	Basics         Basics             `json:"Basics"`
	Options        Options            `json:"Options"`
	Configs        canonicalConfigsV3 `json:"Configs"`
	Vendor         string             `json:"Vendor"`
	Nodes          []Node             `json:"Nodes"`
	RandomSequence string             `json:"RandomSequence"`
	Challenge      string             `json:"Challenge"`
}

func (c Configs) v1() canonicalConfigsV1 {
	return canonicalConfigsV1{
		STUNURL: c.STUNURL, DownloadURL: c.DownloadURL,
		DownloadDuration: c.DownloadDuration, DownloadThreading: c.DownloadThreading,
		PingAverageOver: c.PingAverageOver, PingAddress: c.PingAddress,
		TaskRetry: c.TaskRetry, DNSServers: c.DNSServers,
		TaskTimeout: c.TaskTimeout, Scripts: c.Scripts,
	}
}

func (c Configs) v2() canonicalConfigsV2 {
	return canonicalConfigsV2{
		STUNURL: c.STUNURL, DownloadURL: c.DownloadURL,
		DownloadDuration: c.DownloadDuration, DownloadThreading: c.DownloadThreading,
		PingAverageOver: c.PingAverageOver, PingAddress: c.PingAddress,
		TaskRetry: c.TaskRetry, DNSServers: c.DNSServers,
		TaskTimeout: c.TaskTimeout, Scripts: c.Scripts, ApiVersion: c.ApiVersion,
	}
}

func (c Configs) v3() canonicalConfigsV3 {
	return canonicalConfigsV3{
		STUNURL: c.STUNURL, DownloadURL: c.DownloadURL,
		DownloadDuration: c.DownloadDuration, DownloadThreading: c.DownloadThreading,
		PingAverageOver: c.PingAverageOver, PingAddress: c.PingAddress,
		TaskRetry: c.TaskRetry, DNSServers: c.DNSServers,
		TaskTimeout: c.TaskTimeout, Scripts: c.Scripts, ApiVersion: c.ApiVersion,
		UploadURL: c.UploadURL, UploadDuration: c.UploadDuration,
		UploadThreading: c.UploadThreading,
	}
}

// signRequest computes the reference challenge for one canonical request
// body. The construction is SHA-512 over the JSON body, then for every token
// segment (shared token first, then the build-token segments) the current
// digest is mixed as H = SHA512(previous_state || segment || previous_digest).
// The URL-safe base64 digest is the challenge.
func signRequest(token, buildToken, body string) string {
	if strings.TrimSpace(buildToken) == "" {
		buildToken = DefaultBuildToken
	}
	segments := append([]string{token}, strings.Split(strings.TrimSpace(buildToken), "|")...)
	hasher := sha512.New()
	_, _ = hasher.Write([]byte(body))
	for _, segment := range segments {
		if segment == "" {
			segment = "SOME_TOKEN"
		}
		// Sum(t) appends the current digest to the segment without mutating
		// the running state; the Write below then absorbs segment||digest.
		_, _ = hasher.Write(hasher.Sum([]byte(segment)))
	}
	return base64.URLEncoding.EncodeToString(hasher.Sum(nil))
}

// canonicalBodies enumerates the request renderings used by the reference
// signing paths. A client has to match one of them; accepting more than one
// canonicalisation does not weaken token verification because every rendering
// is still derived from the shared secret.
func canonicalBodies(req Request) [][]byte {
	// Clear the challenge: it is always empty while signing.
	req.Challenge = ""
	bodies := make([][]byte, 0, 8)
	seen := map[string]bool{}
	add := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		key := string(b)
		if seen[key] {
			return
		}
		seen[key] = true
		bodies = append(bodies, b)
	}

	// V1 (ApiVersion 0/1): the reference signs a projection that drops Vendor
	// and, when RandomSequence is empty, also drops Nodes and Scripts.
	v1 := canonicalRequestV1{
		Basics: req.Basics, Options: req.Options, Configs: req.Configs.v1(),
		Vendor: "", Nodes: req.Nodes, RandomSequence: req.RandomSequence, Challenge: "",
	}
	if req.RandomSequence == "" {
		v1.Nodes = []Node{}
		v1.Configs.Scripts = []Script{}
	}
	add(v1)
	// Some clients always keep nodes/scripts in the signed body. Accept that
	// rendering too; it uses the same V1 config projection.
	v1Full := v1
	v1Full.Nodes = req.Nodes
	v1Full.Configs.Scripts = req.Configs.Scripts
	if v1Full.Nodes == nil {
		v1Full.Nodes = []Node{}
	}
	if v1Full.Configs.Scripts == nil {
		v1Full.Configs.Scripts = []Script{}
	}
	add(v1Full)
	// Same V1 body but with the vendor field as sent.
	v1Vendor := v1Full
	v1Vendor.Vendor = req.Vendor
	add(v1Vendor)

	// V2 (ApiVersion 2): full config projection without upload fields.
	v2 := canonicalRequestV2{
		Basics: req.Basics, Options: req.Options, Configs: req.Configs.v2(),
		Vendor: req.Vendor, Nodes: nonNilNodes(req.Nodes), RandomSequence: req.RandomSequence,
		Challenge: "",
	}
	v2.Configs.Scripts = nonNilScripts(v2.Configs.Scripts)
	add(v2)
	v2NoVendor := v2
	v2NoVendor.Vendor = ""
	add(v2NoVendor)

	// V3 (ApiVersion 3): the current shape, including upload parameters.
	v3 := canonicalRequestV3{
		Basics: req.Basics, Options: req.Options, Configs: req.Configs.v3(),
		Vendor: req.Vendor, Nodes: nonNilNodes(req.Nodes), RandomSequence: req.RandomSequence,
		Challenge: "",
	}
	v3.Configs.Scripts = nonNilScripts(v3.Configs.Scripts)
	add(v3)
	v3NoVendor := v3
	v3NoVendor.Vendor = ""
	add(v3NoVendor)
	return bodies
}

func nonNilNodes(in []Node) []Node {
	if in == nil {
		return []Node{}
	}
	return in
}

func nonNilScripts(in []Script) []Script {
	if in == nil {
		return []Script{}
	}
	return in
}

// verifyChallenge reports whether the request carries a valid signature for
// this server's token. Authentication is all-or-nothing: an unverifiable
// request is rejected before any node payload is executed.
func verifyChallenge(req Request, token, buildToken string) bool {
	if strings.TrimSpace(token) == "" || req.Challenge == "" {
		return false
	}
	got := []byte(req.Challenge)
	for _, body := range canonicalBodies(req) {
		want := signRequest(token, buildToken, string(body))
		if subtle.ConstantTimeCompare(got, []byte(want)) == 1 {
			return true
		}
	}
	return false
}
