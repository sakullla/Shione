package compat

import "testing"

const fixtureToken = "secret-token"

// The two challenges below were produced with the reference algorithm from
// the canonical request bodies (the fixed reference exchange, not this
// package's code), so they catch accidental field-order or projection changes.
const (
	fixtureV1Challenge = "ppPG4-rDbm1J2ILxxmCzjTgc0enwXoNpEYj7AasbWHIUBr1E5Fq0171FJbAL33Rpato9v6beomK5fswMaa-gQg=="
	fixtureV3Challenge = "NZAZiBvJkW47sOyRyIcfAu16YnMMyzuDMo0HJ4gvJZCnJzCbHkSRt2NFb0xC9bRMU0lNABZSWlUceTiKtX1PtQ=="
)

func fixtureV1Request() Request {
	return Request{
		Basics: Basics{ID: "114514", Slave: "local", SlaveName: "local", Invoker: "114514", Version: "1.0"},
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixRTTPing, Params: ""},
		}},
		Configs: Configs{
			STUNURL: "udp://stun:3478", DownloadURL: "https://example.com/file",
			DownloadDuration: 8, DownloadThreading: 4, PingAverageOver: 3,
			PingAddress: "https://cp.cloudflare.com/generate_204", TaskRetry: 3,
			DNSServers: []string{}, TaskTimeout: 2500, Scripts: []Script{},
		},
		Vendor: "Clash",
		Nodes: []Node{{
			Name: "0", Payload: "name: n0\ntype: ss\nserver: 127.0.0.1\nport: 1080\n",
		}},
		RandomSequence: "",
		Challenge:      fixtureV1Challenge,
	}
}

func fixtureV3Request() Request {
	return Request{
		Basics: Basics{ID: "114514", Slave: "local", SlaveName: "local", Invoker: "114514", Version: "1.0"},
		Options: Options{Matrices: []MatrixEntry{
			{Type: MatrixAverageSpeed, Params: "0"},
			{Type: MatrixAverageUpload, Params: "0"},
		}},
		Configs: Configs{
			STUNURL: "udp://stun:3478", DownloadURL: "https://example.com/file",
			DownloadDuration: 8, DownloadThreading: 4, PingAverageOver: 3,
			PingAddress: "https://cp.cloudflare.com/generate_204", TaskRetry: 3,
			DNSServers: []string{}, TaskTimeout: 2500, Scripts: []Script{},
			ApiVersion: 3, UploadURL: "https://example.com/up",
			UploadDuration: 8, UploadThreading: 4,
		},
		Vendor: "Clash",
		Nodes: []Node{{
			Name: "0", Payload: "name: n0\ntype: ss\nserver: 127.0.0.1\nport: 1080\n",
		}},
		RandomSequence: "abc",
		Challenge:      fixtureV3Challenge,
	}
}

func TestVerifyChallengeReferenceFixtures(t *testing.T) {
	cases := map[string]Request{
		"v1 public client shape": fixtureV1Request(),
		"v3 upload shape":        fixtureV3Request(),
	}
	for name, req := range cases {
		t.Run(name, func(t *testing.T) {
			if !verifyChallenge(req, fixtureToken, DefaultBuildToken) {
				t.Fatalf("reference fixture challenge was rejected")
			}
		})
	}
}

func TestVerifyChallengeRejectsWrongCredentials(t *testing.T) {
	req := fixtureV1Request()
	if verifyChallenge(req, "wrong-token", DefaultBuildToken) {
		t.Fatal("wrong shared token was accepted")
	}
	if verifyChallenge(req, fixtureToken, "WRONG|BUILD|TOKEN") {
		t.Fatal("wrong build token was accepted")
	}
	empty := req
	empty.Challenge = ""
	if verifyChallenge(empty, fixtureToken, DefaultBuildToken) {
		t.Fatal("empty challenge was accepted")
	}
}

func TestVerifyChallengeRejectsTampering(t *testing.T) {
	req := fixtureV1Request()
	req.Configs.DownloadDuration = 9
	if verifyChallenge(req, fixtureToken, DefaultBuildToken) {
		t.Fatal("tampered request was accepted")
	}
}

func TestCanonicalBodiesCoverAPIVersions(t *testing.T) {
	req := fixtureV3Request()
	bodies := canonicalBodies(req)
	if len(bodies) < 4 {
		t.Fatalf("expected several canonical renderings, got %d", len(bodies))
	}
	for _, body := range bodies {
		if len(body) == 0 {
			t.Fatal("empty canonical body")
		}
	}
}
