// Package compat implements MiaoSpeed WebSocket protocol compatibility so an
// unmodified koipy deployment can use TideEcho as a forward WSS test backend,
// and TideEcho can connect to forward or reverse (msr-v1) MiaoSpeed slaves.
//
// # Independent implementation
//
// The wire structures in this package were written from the protocol
// documentation and from the observable request/response exchange of the
// fixed reference versions listed below. No koipy, MiaoSpeed or AirportR
// source code is imported, copied or linked; the only shared dependency is the
// TideEcho execution engine (internal/engine). Forward WSS server/client mode
// and reverse (msr-v1) slave connection mode (slave_reverse.go) are both
// supported independently in Go.
//
// # Fixed references used for message-shape checks
//
//   - MiaoSpeed 4.8.0 (tag 4.8.0 of github.com/AirportR/miaospeed, commit
//     73799a562b4d6d8601ccd0e2023da5d54325e83a) for the request/response
//     field names and order, matrix identifiers and matrix payload shapes:
//     SlaveRequest/{Basics,Options,Configs,Vendor,Nodes,RandomSequence,
//     Challenge}, SlaveResponse/{ID,MiaoSpeedVersion,Error,Result,Progress},
//     SlaveEntrySlot/{Grouping,ProxyInfo,InvokeDuration,Matrices},
//     SlaveProgress/{Index,Record,Queuing}, MatrixResponse/{Type,Payload},
//     and the SPEED_*/USPEED_* byte-per-second values.
//   - The published koipy client exchange (koipy-public v1.0 source tree;
//     upstream publishes no v1.0 tag or commit pin, so this is a tree
//     snapshot source, not a pinned release) for the in-band challenge
//     signature: SHA-512 over the request JSON with the Challenge field
//     empty, mixed with the shared token plus the default build token
//     segment by segment, URL-safe base64 encoded.
//   - koipy documentation (doc.koipy.dev) for slaveConfig (address/path/token/
//     tls/skipCertVerify/mtls), the `-upload` + `option.apiVersion: 3`
//     precondition for /uspeed, and the MiaoSpeed build-token default.
//
// # Original command acceptance is NOT verified here
//
// This package and its tests are protocol-level. They do not run a real
// koipy release, and must never be presented as the R6 original-client
// acceptance. The exact unverified original-command items, the environment
// they need and the re-check entry points are recorded in ReferenceItems so
// the integration/delivery step can carry them forward verbatim.
package compat
