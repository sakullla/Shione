# Kernel and dialing verification

Environment: Windows, Go 1.27.3 (`go version go1.27.3 windows/amd64`).

Upstream dependency pinned in `go.mod`:

```
github.com/metacubex/mihomo v1.19.34
```

`nodes.Version()` reports `name=mihomo core=1.10.0 module=v1.19.34 go=go1.27.3`
(`core` is `constant.Version` from the upstream package; `module` is read from
Go build information).

Commands:

```
go test -count=1 -v ./internal/nodes
go build ./...
go test -count=1 ./...
```

Observed results:

| Test | Evidence |
| --- | --- |
| `TestKernelVersion` | kernel name `mihomo`, core `1.10.0`, module `v1.19.34` |
| `TestBuildPreservesNestedTransport` | raw map keeps `ws-opts.path`, `ws-opts.headers.Host`, `max-early-data`, `smux`, `reality-opts`, `plugin-opts` and an extension field after kernel construction |
| `TestTCPThroughSOCKS5` | TCP echo bytes returned through the node; local SOCKS5 server recorded exactly 1 CONNECT to the target, including a `localhost` domain target |
| `TestUDPThroughSOCKS5` | UDP echo bytes returned through the node; local SOCKS5 UDP ASSOCIATE relay recorded exactly 1 datagram to the target |
| `TestUDPUnsupportedNoFallback` | `http` node returns `ErrUDPUnsupported`; UDP target saw 0 packets |
| `TestDeadNodeDoesNotFallBackToDirect` | dead SOCKS5 endpoint dial fails; direct TCP target saw 0 connections |
| `TestConcurrentNodes` | two independent SOCKS5 servers each recorded 1 CONNECT during `DialTCPAll` |
| `TestClosedNode` | closed node returns `ErrorClosed` |
| `TestKernelValidateRejectsInvalid` | unknown protocol is classified as `protocol_unsupported` |

The SOCKS5 test server implements RFC 1928 CONNECT and UDP ASSOCIATE with a
local UDP relay; no public network is used.
