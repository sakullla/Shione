# Sub-Store live verification

Date: 2026-11-28. Docker 29.9.3 (Docker Desktop). Image:

```
xream/sub-store:latest
sha256:52b0b6a01510cc9b99db88856a4d84311a6d46d74608dd8eaf767bfe67ab8365
```

Container start:

```
docker run -d --name substore-test -p 13000:3000 -p 13001:3001 xream/sub-store:latest
```

Actual version reported by `/api/utils/env`: **Sub-Store v2.44.31**, backend
`Node` (node v22.23.5). Backend listens on container port 3000, frontend 3001.

## Real conversion checks

`TestLiveSubStore` is skipped unless `TIDECHO_SUBSTORE_URL` is set. It first
reads `/api/utils/env`, then:

1. **Content input interface** (`POST /api/preview/sub?target=ClashMeta`,
   `source=local`): vmess share link + trojan share link -> 2 valid nodes.
2. **URL encoded parameter, download mode**
   (`GET /download/<name>?target=ClashMeta&url=<encoded>`): a named subscription
   `tideecho-live` was created through `POST /api/subs`, and the test passed
   `http://host.docker.internal:18080/sub-live.yaml` as the encoded `url`
   parameter -> 3 valid nodes.
3. **URL preview mode** (`POST /api/preview/sub?target=ClashMeta`,
   `source=remote`) -> 3 valid nodes.

Command:

```
$env:TIDECHO_SUBSTORE_URL='http://127.0.0.1:13000'
$env:TIDECHO_SUBSTORE_SUB_URL='http://host.docker.internal:18080/sub-live.yaml'
$env:TIDECHO_SUBSTORE_NAME='tideecho-live'
go test -count=1 -run TestLiveSubStore -v ./internal/importer
```

Output:

```
=== RUN   TestLiveSubStore
    live_test.go:44: live Sub-Store 2.44.31 backend=Node at http://127.0.0.1:13000
    live_test.go:78: content conversion: status=200 mode=preview valid=2
    live_test.go:99: url conversion: mode=download status=200 valid=3 source=http://host.docker.internal:18080
--- PASS: TestLiveSubStore
```

Without `TIDECHO_SUBSTORE_NAME`, URL mode used the stateless preview endpoint
and also returned 3 valid nodes (`mode=preview status=200 valid=3`).

The subscription file was served by a local Python HTTP server bound to
`0.0.0.0:18080`; Sub-Store in Docker reached it through
`host.docker.internal`. No public network was used for conversion.

## Failure paths covered by automated tests

- HTTP 502 from Sub-Store -> `substore_bad_response`
- Sub-Store unreachable -> `substore_unreachable`
- Non-proxy HTML output -> `output_format_mismatch`
- Empty processed list -> `empty_node_set`
- Subscription HTTP failure / closed endpoint -> `subscription_fetch_failed`
- Unknown protocol -> `protocol_unsupported`
- Filter removes all valid nodes -> `filtered_empty`

## Re-verification entry

Run the container with the same image digest, then execute
`TestLiveSubStore` with the three environment variables above. If a different
Sub-Store version is deployed, record its `/api/utils/env` version and re-run.
The `download` mode requires the named subscription to exist (created through
Sub-Store's own UI/API); the stateless preview mode does not.
