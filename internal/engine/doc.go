// Package engine implements TideEcho's own detection engine (R2, R5, R7):
// latency, bandwidth, topology and network checks, eleven service probes and
// a restricted script host.
//
// Path control. Every detector obtains its network path from a NodePath. The
// production nodePath (NewNodePath) is exactly the core per-node dialer:
// nodes.Node.DialTCP and nodes.Node.DialUDP (Mihomo outbound adapters). HTTP
// requests are built on top of node.DialTCP. Nothing in this package ever
// falls back to net.Dial for detection traffic; when the node fails, the
// measurement is attributed to model.OwnerNode and no other connection is
// attempted.
//
// Testability. The Engine only consumes interfaces: NodePath (inject a fake
// dialer), Prober (inject fake service/echo responses) and a deterministic
// Clock. The concrete nodePath is exercised by tests against a local SOCKS5
// server in front of httptest targets, so no external network is needed.
//
// Known boundaries. The DNS region item uses the configured DNS echo server's
// answer table (DNS over UDP through the node) as its evidence; a resolver
// hostname encoding path is not configured by default, so deployments must
// supply a DNS target with a "region=XX:1.1.1.1" table. goja does not expose a
// heap cap, so script isolation covers time, network path, output size and
// panics but not a hard memory quota.
//
// Results. Every item produces exactly one model.Measurement stamped with
// node, backend, item, kind, unit and, on failure, a FailureOwner. A failure
// is classified as node (OwnerNode), target/service restriction (OwnerTarget or
// OwnerService) or the check itself not finishing (OwnerBackend). Items run
// independently: a panic or error in one item becomes its own measurement and
// never blocks the others.
package engine
