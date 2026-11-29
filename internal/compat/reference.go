package compat

// ReferenceMiaoSpeedVersion is the fixed protocol reference used to check the
// request/response field layout, matrix identifiers and payload shapes.
const ReferenceMiaoSpeedVersion = "4.8.0"

// ReferenceMiaoSpeedCommit is the upstream commit the 4.8.0 tag resolved to
// (github.com/AirportR/miaospeed, read from the public tag reference on
// 2026-11-30). The package was checked against the tag's message shapes, not
// against a downloaded release artifact.
const ReferenceMiaoSpeedCommit = "73799a562b4d6d8601ccd0e2023da5d54325e83a"

// ReferenceKoipyPublicVersion is the published koipy public source tree whose
// client exchange was used to check the challenge signature shape. The
// upstream repository (github.com/koipy-org/koipy) publishes no v1.0 tag or
// commit pin, so this is a tree snapshot source rather than a pinned release
// (the only tag observed on 2026-11-30 was 1.8.1). It is not the release used
// for R6 acceptance.
const ReferenceKoipyPublicVersion = "koipy-public v1.0 tree (snapshot, no tag/commit)"

// ReferenceItems records the exact original-client checks that remain
// unverified by this package. They require a released koipy deployment with a
// valid activation and known working/failing nodes; protocol tests must never
// be presented as these checks. The integration/delivery step should copy this
// list into the compatibility acceptance record.
//
// Re-check entry point for every item: start the integrated server with a
// forward WSS slaveConfig entry (type: miaospeed, token, address, path, tls)
// and run the named original command from a real koipy bot.
func ReferenceItems() []ReferenceItem {
	return []ReferenceItem{
		{
			ID: "checkslave", Command: "/checkslave",
			Requirement: "R6 valid credentials make the backend report online",
			Status:      "unverified",
			Environment: "released koipy bot with activation, slaveConfig type: miaospeed, tls: true, path matching the server, same token",
			Recheck:     "run /checkslave and confirm the backend is listed online with a latency result",
		},
		{
			ID: "test", Command: "/test",
			Requirement: "service detection and connectivity for a subscription with one working and one failing node",
			Status:      "unverified",
			Environment: "working egress node and a deliberately failing node, released koipy bot",
			Recheck:     "run /test, confirm working node values and that the failing node is attributed as a node failure rather than a target limit",
		},
		{
			ID: "speed", Command: "/speed",
			Requirement: "download speed report for the same subscription",
			Status:      "unverified",
			Environment: "working egress node plus a reachable download file configured in slaveConfig.option.downloadURL",
			Recheck:     "run /speed and compare average, max and per-second values with the backend observations",
		},
		{
			ID: "uspeed", Command: "/uspeed",
			Requirement: "upload speed report with the original upload capability enabled",
			Status:      "unverified",
			Environment: "backend started with upload enabled, slaveConfig.option.apiVersion: 3, uploadURL/uploadDuration/uploadThreading set, released koipy >= v1.12",
			Recheck:     "run /uspeed and confirm USPEED_AVERAGE/USPEED_MAX/USPEED_PER_SECOND are populated",
		},
		{
			ID: "topo", Command: "/topo",
			Requirement: "inbound/outbound topology report",
			Status:      "unverified",
			Environment: "backend entry and exit echo targets configured, released koipy bot",
			Recheck:     "run /topo and confirm the outbound IP/region for the working node and an explicitly unknown/dead result for the failing node",
		},
		{
			ID: "wrong-token", Command: "/checkslave or /test with a wrong token",
			Requirement: "wrong credentials are rejected (R6 failure boundary)",
			Status:      "unverified",
			Environment: "slaveConfig token deliberately different from the server token",
			Recheck:     "confirm the original client shows the rejection and no node is executed",
		},
		{
			ID: "unreachable", Command: "any command against a stopped backend",
			Requirement: "the original client identifies an unreachable backend (R6 failure boundary)",
			Status:      "unverified",
			Environment: "backend stopped or path/TLS made invalid",
			Recheck:     "confirm the original client reports a connection failure and does not hang",
		},
		{
			ID: "mtls", Command: "connection setup with slaveConfig.mtls: true",
			Requirement: "WSS certificate verification and optional mutual TLS",
			Status:      "unverified",
			Environment: "server certificate trusted by koipy (or caCertFile/skipCertVerify as configured) and a client certificate when mtls is enabled",
			Recheck:     "confirm the TLS handshake succeeds; mTLS support is expected from the deployment certificate configuration, not from this package",
		},
		{
			ID: "release-pin", Command: "n/a",
			Requirement: "record the exact koipy release, artifact digest and redacted slaveConfig for the acceptance",
			Status:      "unverified",
			Environment: "chosen original koipy release and deployment configuration",
			Recheck:     "fill the compatibility acceptance record with version, mode (forward WSS), config conditions and per-command results",
		},
	}
}

// ReferenceItem is one original-client verification item that needs a real
// koipy environment.
type ReferenceItem struct {
	ID          string
	Command     string
	Requirement string
	Status      string
	Environment string
	Recheck     string
}
