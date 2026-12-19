# 汐音 Shione

Docker 镜像支持 Linux amd64 和 arm64，可直接运行 `docker pull ghcr.io/sakullla/shione:latest` 拉取。首次部署、固定版本和升级步骤见 [Docker Compose 使用指南](docs/usage.md#docker-compose)。

首次部署可从[中文使用指南](docs/usage.md)开始，按步骤下载发行包、创建管理员，并从 Web 工作台完成第一次节点测试。

汐音是一套可自行部署的代理节点测试应用。用户可通过独立 Web 工作台、Telegram 私聊、群话题或 HTTP API
提交订阅、分享链接或原生节点配置，选择检测项与测试后端，得到逐节点 PNG 报告
与结构化 JSON 结果。节点协议由 MetaCubeX 上游 Mihomo 处理，订阅转换使用
自托管 Sub-Store；汐音自身实现机器人、任务服务、检测器、报告和 MiaoSpeed
兼容服务端（R7）。原版 koipy 可以通过正向 WSS 兼容入口直接使用汐音后端（R6）。

本仓库不导入、复制或打包 koipy、MiaoSpeed/AirportR 的实现或其内核分支。
`internal/compat` 按公开协议独立实现消息编解码与任务映射；`internal/nodes`
只使用 `github.com/metacubex/mihomo` 上游模块。

节点报告的字段、旗帜、CIDR、服务验证与自部署探测目标见[服务检测与网络归属](docs/design/服务检测与网络归属.md)。

## 运行角色

一个可执行文件按配置中的 `role` 启动不同组件组合：

| role | 组件 | 用途 |
| --- | --- | --- |
| `control` | 独立 Web、HTTP API、可选 Telegram bot、PNG 报告与兼容入口 | 集中管理授权、规则、任务与结果 |
| `backend` | worker HTTP 执行器、可选正向 WSS 兼容入口 | 在各地执行真实节点检测 |
| `standalone` | control + 本机 local 后端（同进程）+ 可选兼容入口 | 单机部署 |

控制端通过 SQLite 持久化用户、授权、后端、脚本开关、规则和任务快照。
local 后端在控制进程内使用真实 Mihomo 内核执行；remote 后端通过 worker
HTTP 契约执行。新版可查询能力与持久执行记录，支持取消及按回执结算。旧版 `POST /run` 和 `GET /status` 入口保留。

## 构建

要求 Go 1.27.3；如需修改 `web/` 前端代码，另需 Node.js 22+（仓库已提交构建好的 `internal/web/dist`，直接编译 Go 二进制或使用 `Dockerfile` 时无需手动安装前端依赖）：

```bash
# 修改 web/ 后重新构建嵌入式前端产物
npm --prefix web ci
npm --prefix web run typecheck && npm --prefix web run build

# 构建主程序（默认不需要 cgo；SQLite 使用 modernc.org/sqlite）
go build -o tideecho ./cmd/tideecho
./tideecho -version
```

轻量反向 agent 是单独的程序，只链接执行检测所需的包（不含控制端、Web、报告、
Telegram 与兼容入口）：

```bash
go build -o shione-agent ./cmd/shione-agent
./shione-agent -version
docker build -f Dockerfile.agent -t ghcr.io/sakullla/shione-agent:local .
```

`-version` 输出 Go 版本、内核模块/版本、检测器版本、兼容协议参照版本以及
`CGO_ENABLED` 设置。可复现构建应记录该输出与 `go version -m ./tideecho`，
并写入 `deploy/versions.example.yaml` 的对应字段。

## 配置

样例位于 `deploy/`：

- `deploy/config.web.example.yaml`：独立浏览器工作台。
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
  admins: ["123456789"]     # 首次引导使用的管理员 ID
  auto_dispatch: true
  api_auth:
    mode: bearer             # session | bearer | header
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

出口地区来自经节点访问的 `exit_echo` 回显。纯 IP 接口只能得到地址；可将该目标配置为 `https://www.cloudflare.com/cdn-cgi/trace`，或返回 `ip` 和 `country_code` 的自有 HTTPS 接口。Cloudflare 响应读取 `ip` 和 `loc`，`colo` 表示处理请求的机房。
`service` 目标必须给出 `service`（如 `netflix`）或 `item_id`（如
`service.netflix`）。未配置目标的检测项会在选择页标记为不可用。

`backends[]` 把执行位置注册到控制端；remote 后端需要 `address`，可选
`token`。standalone 在未显式配置 local 后端时，自动用 `backend.id`
注册一个 local 后端，并共享顶层 `targets`。

## 独立 Web 工作台（开箱即用）

无需预先编写 YAML 或执行命令行初始化，直接运行可执行文件或 Docker 即可开箱启动：

```sh
# 方式一：直接运行二进制（默认 standalone，监听 127.0.0.1:8080，数据保存在 ./data）
./tideecho

# 方式二：Docker Compose 一键启动（无需提前准备 config.yaml）
docker compose up -d

# 方式三：Docker 单命令启动
docker run -d --name shione -p 8080:8080 -v shione-data:/var/lib/shione ghcr.io/sakullla/shione:latest
```

浏览器打开 `http://127.0.0.1:8080/`，首次访问将自动进入「首次使用引导」：

1. 创建首位实例管理员账号（完成后初始化入口自动锁定）；
2. 按需一键启用推荐检测目标预设、选择测试记录留存策略（默认保留 **7 天**，支持配置 **零存留**、自定义保留天数或永久保留），以及可选填入 Telegram 机器人或 Sub-Store 地址。

进入工作台后，管理员可在「管理」页面一站式可视化管理检测目标、测试记录留存与清理、执行后端（支持在线探活/编辑/删除）、Telegram 机器人、Sub-Store 转换、Koipy/MiaoSpeed 兼容入口、账号权限与群组资源，所有修改持久化至数据目录并即时热生效，无需重启服务。

仍完全兼容传统 YAML 配置文件部署与环境变量覆盖（`SHIONE_LISTEN`、`SHIONE_DATA_DIR`、`SHIONE_ROLE`、`SHIONE_RETENTION_DAYS`、`SHIONE_ADMIN_USER`、`SHIONE_ADMIN_PASS`、`SHIONE_CONFIG`）。其他常用环境变量：

| 变量 | 作用 |
| --- | --- |
| `TZ` | 报告时间与日志的时区，例如 `Asia/Shanghai`；镜像默认 `UTC`，时区数据已内置，无效值会告警并回退 UTC |
| `SHIONE_COUNTRY_MMDB`、`SHIONE_ASN_MMDB` | 自备的国家库与 ASN 库（MaxMind 格式），优先于自动更新库与镜像内置库 |
| `SHIONE_GEO_AUTO_UPDATE` | 设为 `false` 关闭地区库每 30 天的自动更新 |
| `SHIONE_GEO_COUNTRY_URL`、`SHIONE_GEO_ASN_URL` | 地区库下载源（默认 MetaCubeX/meta-rules-dat 发布页） |
| `SHIONE_GEO_DIR` | 内置地区库目录，镜像中为 `/usr/share/shione/geo` |

镜像内置 MetaCubeX/meta-rules-dat 的 `country.mmdb` 与 `GeoLite2-ASN.mmdb`，用于为入口与出口补全国家/地区、ASN 与组织；`shione -check-geo <目录>` 可校验库文件。详见[使用指南](docs/usage.md#地区与-asn-数据库)。

```sh
docker run -d --name shione -p 8080:8080 -e TZ=Asia/Shanghai -v shione-data:/var/lib/shione ghcr.io/sakullla/shione:latest
```

传统配置文件启动：

```sh
./tideecho -config config.yaml -init-admin admin
./tideecho -config config.yaml
```

`control.api_auth.mode: session` 只启用浏览器会话；现有 bearer token 或受信反向代理仍可分别使用 `bearer`、`header` 模式。外部访问请给实例配置 HTTPS 或在反向代理终止 TLS。浏览器通过同源 Cookie 登录，修改操作需带登录会话的 CSRF 值。

### 群组与话题

1. 在 BotFather 配置机器人并加入目标群。保留群隐私模式。启用 Mini App 时，将其 HTTPS URL 指向 `/mini-app`，把短名称填入 `telegram.mini_app_name`；`telegram.username` 可选。未配置 Mini App 时成员可从群卡片转入私聊填写。
2. 实例管理员在 Web 中为群分配后端与额度。群管理员在实例给出的范围内设置成员使用条件、群模板和报告可见性。机器人通过 Telegram 核对当前成员，平台仅在机器人具有群管理员身份时保证查询其他成员成功。[Telegram Bot API](https://core.telegram.org/bots/api#getchatmember)
3. 在目标话题发送 `/test@机器人用户名`，核对卡片上的额度与发图范围，再通过私聊或工作台提交节点。回复成员发送 `/invite@机器人用户名` 可邀请对方，添加 `open` 可开放领取。带订阅的 `/test@机器人用户名` 会尝试直接开测，需要选择后端时在原卡操作。
4. 群额度任务和群邀请在原话题更新进度。白名单控制使用资格。私密详情优先禁止自动群发。其他情况下，开启直出会把两种额度的报告发到群里，关闭则按需获取。继承设置时，群额度跟随实例默认，个人额度默认私聊看图。[发图策略与补发](docs/usage.md#报告会发到哪里)
5. 已有独立账号的用户可在「账号设置」发起绑定，在指定 Telegram 身份的私聊确认，再回 Web 完成。账号冲突和管理角色不兼容会提示重新核对。解绑会使绑定会话失效，独立账号仍可登录。

### 用量、恢复与升级

任务按个人或群唯一归属结算。用量页分别展示按 UTC 自然月统计的任务数、实际下载及上传有效载荷，以及执行中的预留。速度可按 Mbps 或 MB/s 显示，用量以字节结算。取消排队任务释放预留；执行中停止保留已完成测量。后端不可达时在同一受理记录上核对，无法证明的部分保持待核对。报告投递失败与测速失败分别展示，可从历史取回结果。

升级前停止旧实例并备份受限数据目录。数据库迁移保留旧 ID、规则、逐项数据和权限；旧账目缺少可靠字节数时会标注历史用量未知。若需回退，在停止新版后恢复同一时间点的受限数据目录和匹配版本的程序。worker 的持久执行日志位于 `data_dir/worker-state/`，请随该后端数据一起保留；后端日志的身份参与恢复判断。 同一份日志及从它恢复的副本只能有一个活动写入端。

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

在 `telegram.token` 中填写 BotFather 发放的 token，控制端会启动长轮询。私聊发送 `/start` 查看入口。已有测试权限且默认设置可用时，直接发送订阅链接、分享链接、配置文本或文件即可开测。也可发送 `/test 订阅链接`、回复节点消息发送 `/test`，或用 `#方案 订阅链接` 临时选方案。未固定后端且有多个在线后端时，点选一个立即开测，或进入多选，核对后统一开始。

希望先核对节点、检测项与预算时，使用 `/preview 订阅链接`。有效草稿可以继续，`/cancel` 会放弃当前草稿。原卡更新任务进度，`/tasks` 可找回报告。发图失败后可直接获取报告，送达不确定时请先核对聊天记录。设置 `telegram.disable_auto_report` 可关闭实例默认自动发图，群组可单独设置直出。

后端支持诊断时，可从预览卡的「调整 → 高级测试」或原报告的「高级测试」选择线路。快照、稳定性、负载延迟和 HTTP 时序在「更多诊断」中。Web 和 Mini App 的入口在「筛选与高级参数」内。普通测速沿用原方案。

私聊发送 `/bgp 13335` 或 `/bgp AS13335` 可查公开路由信息。管理员可在执行后端页粘贴 Koipy YAML 或 `miaospeed://` 注册链接。详见[兼容范围与数据来源](docs/design/兼容范围与数据来源.md)。

机器人启动后自动注册私聊和群组命令，并设置私聊菜单按钮。群话题内单独发送 `/invite@机器人用户名` 邀请自己，回复成员消息可定向邀请，追加 `open` 可开放领取。邀请有效期为 15 分钟。受邀者在私聊或 Mini App 填写，能否自选和是否需发起人确认以邀请为准。群内进度回到原话题，报告遵循群设置。详见[使用说明](docs/usage.md#telegram-私聊与群话题)。

### 可选网络诊断

普通测速无需安装 MTR。管理员按后端授权入口和资源上限。入口段由执行后端发起，出口段由已绑定且在线的出口侧探针发往预设目标，逐跳观测要求各自的执行环境具备支持 JSON 的系统 MTR。没有可用探针时仍可选择具备条件的入口或应用测试。部署步骤、权限和结果口径见[高级网络诊断](docs/design/高级网络诊断.md)。

### 查看报告

单节点、单后端报告将平均下载、平均上传及实测采样图置顶。多节点或多后端使用节点对照表。手机工作台可查看分段峰值，也可打开原图或导出 PNG。测速目标拒绝连接、会话失败或没有有效采样时，报告保留对应状态。

如果 Windows 测试机同时启用了 TUN 与物理网卡，先用同一条线路检查 HTTP 连通性。若系统把节点域名解析到了 TUN 的 Fake IP，且经该地址无法建立会话，可在本机测试用的 Mihomo 原生 YAML 中将该节点的 `server` 设为其域名当前的真实地址，`interface-name` 设为物理网卡名。保留订阅中的 SNI、证书指纹和认证参数。域名地址可能变化，应在复测时核对。下载和上传应分别使用接受对应请求的测速目标，YouTube 静态资源探测只表明该资源可达。

真实客户端复验需要已配置的机器人、可用 HTTPS 工作台、两个群成员和一个启用话题的超级群。在两个话题分别发起个人及群任务，分别通过私聊或 Mini App 确认，核对原卡片、个人和群用量。退群后重新打开旧报告，检查详情及图片访问被拒。使用已知出口的可用节点和失效节点，核对网页、机器人和 PNG/JSON 中的观测。

## 原版 koipy 兼容（正向 WSS）

`compat.enabled: true` 时，`backend`/`standalone`/`control` 进程会额外启动
一个 MiaoSpeed 正向 WSS 服务端。原版 koipy 的 `slaveConfig` 示意：

```yaml
slaveConfig:
  slaves:
    - id: tideecho
      type: miaospeed
      address: "your-host:9443"
      path: "/ws"
      token: "replace-with-the-koipy-shared-token"
      tls: true
      skipCertVerify: false
      reverse: false
      option:
        apiVersion: 3
        downloadURL: http://your-target/download.bin
        downloadDuration: 10
        uploadURL: http://your-target/upload
        uploadDuration: 10
        uploadThreading: 4
        taskTimeout: 5000
        pingAverageOver: 5
```

要点：

- `address` 填主机和端口，`path` 单独填写并与汐音的 `compat.path` 一致。示例组合为 `wss://your-host:9443/ws`。使用私有 CA 时，可在该后端的 `caCertFile` 中指定 CA 证书。
- `token` 与 `compat.token` 一致；签名不匹配会被拒绝且不执行任何节点。
- `upload_enabled: true` 才能执行 `/uspeed`；未启用时服务端明确拒绝上传矩阵。
- 直接对公网提供 `wss://` 时配置 `compat.tls.cert_file/key_file`；也可置于
  反向代理之后，由代理终止 TLS。
- 非 WebSocket 的 `GET`/`HEAD` 健康检查返回协议名、版本与上传能力。
- 兼容层使用与汐音任务相同的真实执行器，节点按请求顺序逐条返回进度，最后
  返回终态结果。

## 单机与多地部署

单机：复制 `deploy/config.standalone.example.yaml`，配置 Telegram、Sub-Store
和目标后直接运行。控制端与 local 后端在同一进程，任务不出机器。

多地：每个执行位置运行 `role: backend`（`deploy/config.backend.example.yaml`），
监听 worker HTTP（建议 TLS + token），并在控制端的 `backends` 中登记
`kind: remote`、`address` 和 `token`。控制端只派发冻结的任务快照；后端离线时
其他后端已完成的结果仍会保留。多后端同名节点按后端分别展示。

反向接入：执行机器没有公网地址时，管理员在 Web「管理 → 执行后端」生成一次性
注册码，在执行机器上运行页面给出的 Docker 命令（轻量镜像
`ghcr.io/sakullla/shione-agent`）或
`curl -fsSL '<控制端>/install/agent.sh' | sudo sh -s -- --server '<控制端>' --code '<注册码>'`
（安装轻量 agent 包 `shione-agent-linux-<arch>`）。轻量 agent 不含 Chromium、字体与
地区库；主程序的 `shione agent` 子命令仍可用但已弃用，沿用同一数据目录即可迁移。
后端经控制端主端口的 WebSocket（`/v1/agent/connect`）主动回连，不监听端口；
控制端在反向代理之后时需允许 WebSocket 升级。该版本把数据库升级到 schema v6，
升级前请备份数据目录。详见[使用指南](docs/usage.md#一键接入反向后端)。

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

### 实测互通记录

使用 koipy Linux/amd64 发行包（机器人报告版本 2.1.2-dev，ZIP 的 SHA-256 为 `57c77af70e87af79d73656efdab1604efa9e618f4319820cd8e359b3913db68c`）在隔离 Docker 网络验证。原版机器人通过受信任的私有 CA 连接 Shione WSS，Telegram 私聊收到 `/checkslave`、`/speed`、`/uspeed`、`/test`（RTT）和 `/topo` 的报告。拓扑使用测试回显，下载与上传使用受控节点和本地 HTTP 目标。结果只反映这套测试环境。

反方向使用官方 MiaoSpeed 4.8.0 Linux/amd64，在 Shione 选择正向 WS 和反向 msr-v1 两个后端，通过同一个 SOCKS5 节点执行下载和 HTTP 延迟测试并获取 PNG。对旧部署配置的三个正向 WSS 后端使用签名探针，分别观测到正常回包、握手失败和新 Bot ID 被白名单拒绝。旧配置的反向监听已加载，原远端需切换回连地址才能联机。

部署命令、挂载路径和后端选择步骤见[使用指南](docs/usage.md#沿用-koipy-的测速后端)。

## 依赖来源

- `github.com/metacubex/mihomo v1.19.34`：MetaCubeX 上游内核（节点协议与拨号）。
- `modernc.org/sqlite v1.56.0`：纯 Go SQLite，不要求 cgo。
- `github.com/dop251/goja`：受限检测脚本宿主。
- `go.yaml.in/yaml/v3`：配置与节点 YAML 解析。
- `github.com/coder/websocket`：兼容服务端 WebSocket 传输。
- `github.com/oschwald/maxminddb-golang`：读取地区与 ASN 数据库。

地区数据：镜像内置并自动更新的 `country.mmdb` 与 `GeoLite2-ASN.mmdb` 来自
[MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat)，基于 MaxMind
GeoLite2 数据。This product includes GeoLite2 data created by MaxMind, available from
https://www.maxmind.com（[GeoLite2 EULA](https://www.maxmind.com/en/geolite2/eula)）。

核对命令：

```bash
go mod verify
go list -m all | grep -E 'mihomo|sqlite|goja'
go version -m ./tideecho
```

上述依赖中不包含 koipy、MiaoSpeed/AirportR、AirportR 内核分支或激活组件。
