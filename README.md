# 听潮 TideEcho

听潮是一套可自行部署的代理节点测试应用。用户通过 Telegram 或自定义 HTTP API
提交订阅、分享链接或原生节点配置，选择检测项与测试后端，得到逐节点 PNG 报告
与结构化 JSON 结果。节点协议由 MetaCubeX 上游 Mihomo 处理，订阅转换使用
自托管 Sub-Store；听潮自身实现机器人、任务服务、检测器、报告和 MiaoSpeed
兼容服务端（R7）。原版 koipy 可以通过正向 WSS 兼容入口直接使用听潮后端（R6）。

本仓库不导入、复制或打包 koipy、MiaoSpeed/AirportR 的实现或其内核分支。
`internal/compat` 按公开协议独立实现消息编解码与任务映射；`internal/nodes`
只使用 `github.com/metacubex/mihomo` 上游模块。

## 运行角色

一个可执行文件按配置中的 `role` 启动不同组件组合：

| role | 组件 | 用途 |
| --- | --- | --- |
| `control` | control HTTP JSON API、Telegram bot、PNG 报告、可选兼容入口 | 集中管理授权、规则、任务与结果 |
| `backend` | worker HTTP 执行器、可选正向 WSS 兼容入口 | 在各地执行真实节点检测 |
| `standalone` | control + 本机 local 后端（同进程）+ 可选兼容入口 | 单机部署 |

控制端通过 SQLite 持久化用户、授权、后端、脚本开关、规则和任务快照。
local 后端在控制进程内使用真实 Mihomo 内核执行；remote 后端通过 worker
HTTP 契约执行（`POST /run`、`GET /status`，可选 Bearer token）。

## 构建

要求 Go 1.27.3。默认构建不需要 cgo；SQLite 使用 `modernc.org/sqlite`。

```bash
go build -o tideecho ./cmd/tideecho
./tideecho -version
```

`-version` 输出 Go 版本、内核模块/版本、检测器版本、兼容协议参照版本以及
`CGO_ENABLED` 设置。可复现构建应记录该输出与 `go version -m ./tideecho`，
并写入 `deploy/versions.example.yaml` 的对应字段。

## 配置

样例位于 `deploy/`：

- `deploy/config.standalone.example.yaml`：单机部署。
- `deploy/config.control.example.yaml`：控制端 + 异地后端。
- `deploy/config.backend.example.yaml`：测试后端 + 正向 WSS 兼容入口。
- `deploy/versions.example.yaml`：Sub-Store / Mihomo / koipy 版本记录格式。

配置为 YAML，未知字段会被拒绝。先校验再启动：

```bash
./tideecho -config config.yaml -check-config
./tideecho -config config.yaml              # 使用文件中的 role
./tideecho -config config.yaml -role backend # 临时覆盖 role
```

### 关键字段

```yaml
role: standalone
data_dir: ./data

control:
  listen: 127.0.0.1:8080
  db_path: ./data/tideecho.db
  admins: ["123456789"]     # 启动即写入的管理员用户 ID
  auto_dispatch: true
  api_auth:
    mode: bearer             # bearer | header
    tokens: {"long-random-token": "api-user"}
  tls: {cert_file: "", key_file: ""}

targets:                    # 管理员提供的检测目标，绝不内置外部地址
  - {purpose: latency, url: "http://127.0.0.1:8081/ping"}
  - {purpose: download, url: "http://127.0.0.1:8081/file", size_bytes: 10485760}
  - {purpose: service, service: netflix, url: "http://127.0.0.1:8081"}
```

`api_auth.mode=bearer` 时，客户端发送 `Authorization: Bearer <token>`；token
映射到持久化用户 ID，授权仍以数据库记录为准。`header` 模式信任反向代理写入
的用户头，仅可在可信前端之后使用，否则任何调用方都能冒用用户。

`targets[].purpose` 可为 `latency`、`download`、`upload`、`entry_echo`、
`exit_echo`、`udp_echo`、`dns`、`ip_risk`、`speedtest`、`ssh`、`service`。
`service` 目标必须给出 `service`（如 `netflix`）或 `item_id`（如
`service.netflix`）。未配置目标的检测项会在选择页标记为不可用。

`backends[]` 把执行位置注册到控制端；remote 后端需要 `address`，可选
`token`。standalone 在未显式配置 local 后端时，自动用 `backend.id`
注册一个 local 后端，并共享顶层 `targets`。

## 使用 HTTP API

控制端启动后提供：

```text
GET  /healthz
POST /v1/preview
POST /v1/tasks
GET  /v1/tasks
GET  /v1/tasks/{id}
GET  /v1/tasks/{id}/result
GET  /v1/tasks/{id}/report.png?page=1&page_size=20
POST /v1/tasks/{id}/retest
POST /v1/rules
GET  /v1/rules
POST /v1/rules/{id}/submit
GET  /v1/backends
POST /v1/admin/users
POST /v1/admin/users/{id}/grant
POST /v1/admin/users/{id}/revoke
POST /v1/admin/backends
POST /v1/admin/backends/{id}/heartbeat
GET  /v1/admin/scripts
POST /v1/admin/scripts
POST /v1/admin/scripts/{id}/enable
POST /v1/admin/scripts/{id}/disable
```

PNG 报告由 `internal/integration` 在同一 handler 中追加，和 JSON 结果读取同一
`control.Result` 记录，因此数值、单位、零值、未选检测项与失败原因不会分叉。

最小流程：

```bash
TOKEN='long-random-token'
BASE='http://127.0.0.1:8080'

curl -s -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"input":{"kind":"native_yaml","value":"proxies: [...]"},"items":["latency.tcp"]}' \
  "$BASE/v1/preview"

curl -s -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' \
  -d '{"input":{"kind":"native_yaml","value":"proxies: [...]"},"items":["latency.tcp"],"backends":["local-1"]}' \
  "$BASE/v1/tasks"

curl -s -H "Authorization: Bearer $TOKEN" "$BASE/v1/tasks/<task_id>/result"
curl -s -H "Authorization: Bearer $TOKEN" -o report.png "$BASE/v1/tasks/<task_id>/report.png"
```

## Sub-Store

控制端自行调用管理员配置的 Sub-Store，目标为 `ClashMeta`：

- 订阅链接：默认 `POST /api/preview/sub?target=ClashMeta`（无状态）；
  设置 `subscription_name` 后改用 `GET /download/<name>?target=ClashMeta&url=<encoded>`。
- 分享链接、逐行 URI、Base64 文件：`convert_content: true` 时提交给同一个
  Sub-Store 内容接口；否则由本地导入器解析。
- 原生 Mihomo/ClashMeta YAML 直接读取 `proxies` 列表，保留嵌套传输字段，再交给
  后端内核解析和拨号。

`base_url` 留空表示不经过 Sub-Store，直接下载订阅并本地解析。订阅获取失败、
转换服务不可达、转换输出不是代理文档、结果为空、协议不受支持、内核拒绝、
筛选后为空都会分别记录原因；同批有效节点仍会保留。

版本记录方式：把实际 Sub-Store 版本、来源、目标格式、成功转换的输入样例
（脱敏）和观察到的失败类型写入 `deploy/versions.yaml`（复制
`deploy/versions.example.yaml`）。Mihomo 版本以 `tideecho -version`、
`go version -m ./tideecho` 与后端 `kernel` 字段三者核对。

## Telegram

在 `telegram.token` 填入 @BotFather 发放的 token 后，`control`/`standalone`
会启动长轮询。管理员 ID 必须在 `control.admins` 中，其他用户先由管理员
`/grant` 授权。用户可直接发送订阅链接、分享链接、原生 YAML 或 Base64 文件，
再用 `/filter`、`/items`、`/backends`、`/run` 发起任务；任务结束后自动发送
逐节点 PNG，也可 `/report <任务ID>` 手动获取。完整命令列表见机器人 `/help`。

真实机器人复验需要：一个 Bot token、至少一个管理员 Telegram 用户 ID、一个
可用测试节点和一个失效节点，以及管理员配置的检测目标。

## 原版 koipy 兼容（正向 WSS）

`compat.enabled: true` 时，`backend`/`standalone`/`control` 进程会额外启动
一个 MiaoSpeed 正向 WSS 服务端。原版 koipy 的 `slaveConfig` 示意：

```yaml
slaves:
  - name: tideecho
    type: miaospeed
    address: wss://your-host:9443/ws
    token: replace-with-the-koipy-shared-token
    tls: true
    option:
      apiVersion: 3
      downloadURL: http://your-target/download.bin
      downloadDuration: 10
      uploadURL: http://your-target/upload
      uploadDuration: 10
      taskTimeout: 5000
      pingAverageOver: 5
```

要点：

- `address` 的 path 必须与 `compat.path` 一致（样例为 `/ws`）。
- `token` 与 `compat.token` 一致；签名不匹配会被拒绝且不执行任何节点。
- `upload_enabled: true` 才能执行 `/uspeed`；未启用时服务端明确拒绝上传矩阵。
- 直接对公网提供 `wss://` 时配置 `compat.tls.cert_file/key_file`；也可置于
  反向代理之后，由代理终止 TLS。
- 非 WebSocket 的 `GET`/`HEAD` 健康检查返回协议名、版本与上传能力。
- 兼容层使用与听潮任务相同的真实执行器，节点按请求顺序逐条返回进度，最后
  返回终态结果。

## 单机与多地部署

单机：复制 `deploy/config.standalone.example.yaml`，配置 Telegram、Sub-Store
和目标后直接运行。控制端与 local 后端在同一进程，任务不出机器。

多地：每个执行位置运行 `role: backend`（`deploy/config.backend.example.yaml`），
监听 worker HTTP（建议 TLS + token），并在控制端的 `backends` 中登记
`kind: remote`、`address` 和 `token`。控制端只派发冻结的任务快照；后端离线时
其他后端已完成的结果仍会保留。多后端同名节点按后端分别展示。

## 验证

本机开发验证（不需要外网、真实机器人或激活凭据）：

```bash
go build ./...
go vet ./...
gofmt -l cmd internal/integration
go test -count=1 ./...
go test -count=1 -v ./internal/integration
```

`internal/integration` 的集成测试使用受控 SOCKS5 节点、httptest 目标、
SQLite 临时库和假 Telegram/远端服务，覆盖：

- 干净启动 -> API 导入/预览 -> 创建任务 -> 真实引擎经节点检测 -> 进度/结果
  -> JSON 与 PNG 同源一致（零值、未选、失败可区分）。
- Telegram 命令流：输入 -> 预览 -> 选择检测项 -> `/run` -> `/report` 图片。
- backend 角色 worker HTTP 契约与 token 拒绝、控制端 remote 派发。
- 兼容入口：健康检查、签名握手、逐节点进度顺序、终态结果、无效 token 拒绝。

这些测试证明协议与会话路径，不替代原版 koipy 实测。R6 需要真实发行版、
激活环境和已知出口节点，见下节。

## R6 原版命令复验清单（当前未验证）

以下项目均需要真实原版 koipy 环境；协议级测试不得冒充验收。复验入口统一为：
按上文启动带正向 WSS 的听潮后端，在真实 koipy `slaveConfig` 中加入
`type: miaospeed` 条目（地址、path、token、TLS 匹配），再从真实机器人执行对应命令。

| 项目 | 命令 | 所需环境 | 复验判定 |
| --- | --- | --- | --- |
| 后端在线 | `/checkslave` | 有激活的原版 koipy；`type: miaospeed`、`tls: true`、path 与 token 匹配 | 后端显示在线并返回延迟 |
| 服务检测 | `/test` | 一份含可用节点与失效节点的订阅 | 可用节点显示服务结论，失效节点归属为节点失败而非目标限制 |
| 下行测速 | `/speed` | 可用出口节点；`option.downloadURL` 可达 | 平均/峰值/逐秒值与后端观测一致 |
| 上行测速 | `/uspeed` | 后端 `upload_enabled: true`；`apiVersion: 3`、`uploadURL`/`uploadDuration`/`uploadThreading` 已设置；支持上传的原版版本 | `USPEED_*` 矩阵有值 |
| 拓扑 | `/topo` | 已配置入口/出口回显目标 | 可用节点给出出口 IP/地区；失效节点明确未知/失败 |
| 错误凭据 | `/checkslave` 或 `/test` | slaveConfig token 与服务端不同 | 原版显示拒绝，且不执行任何节点 |
| 后端不可达 | 任意命令 | 停止听潮后端或破坏 path/TLS | 原版识别连接失败，不挂起 |
| TLS/mTLS | 连接建立 | 服务端证书被原版信任；mTLS 时提供客户端证书 | TLS 握手成功；mTLS 由部署证书配置决定 |
| 发行物登记 | 不适用 | 选定原版 koipy 发行版与部署配置 | 在兼容验收记录中登记版本、摘要、脱敏 slaveConfig 与逐命令结果 |

当前仓库不具备上述真实 koipy 发行版、激活凭据和已知出口节点，因此这些项目
保持未验证；听潮自身的构建、启动、协议级兼容与端到端路径已由集成测试覆盖。

## 依赖来源

- `github.com/metacubex/mihomo v1.19.34`：MetaCubeX 上游内核（节点协议与拨号）。
- `modernc.org/sqlite v1.56.0`：纯 Go SQLite，不要求 cgo。
- `github.com/dop251/goja`：受限检测脚本宿主。
- `go.yaml.in/yaml/v3`：配置与节点 YAML 解析。
- `github.com/coder/websocket`：兼容服务端 WebSocket 传输。

核对命令：

```bash
go mod verify
go list -m all | grep -E 'mihomo|sqlite|goja'
go version -m ./tideecho
```

上述依赖中不包含 koipy、MiaoSpeed/AirportR、AirportR 内核分支或激活组件。
