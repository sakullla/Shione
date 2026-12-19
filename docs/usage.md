# 汐音使用指南

第一次使用建议在一台机器上启动 Web 工作台。单机模式自带本地测试后端，浏览器登录即可提交节点并下载报告。你需要准备一个自己可用的节点或订阅，以及一个能从该节点出口访问的检测目标。

## 下载安装

在 [GitHub Releases](https://github.com/sakullla/Shione/releases) 选择版本，下载与你的系统和处理器匹配的包，以及同一版本的 `SHA256SUMS`。Intel 和 AMD 的 64 位处理器选 `amd64`，Apple 芯片和其他 64 位 ARM 设备选 `arm64`。macOS 的包名使用 `darwin`。

Linux x86-64 示例。先核对摘要，显示 `OK` 后解压。

```sh
grep '  tideecho-linux-amd64.tar.gz$' SHA256SUMS | sha256sum -c -
tar -xzf tideecho-linux-amd64.tar.gz
cd tideecho-linux-amd64
./tideecho -version
cp deploy/config.web.example.yaml config.yaml
```

在 macOS 上将文件名和目录换成对应的 `darwin` 包，使用 `shasum -a 256 -c -` 校验。Windows x64 可用 PowerShell，确认以下两条命令显示的 SHA-256 相同后再解压。

```powershell
Get-FileHash .\tideecho-windows-amd64.zip -Algorithm SHA256
Select-String '  tideecho-windows-amd64.zip$' .\SHA256SUMS
Expand-Archive .\tideecho-windows-amd64.zip .
cd tideecho-windows-amd64
.\tideecho.exe -version
Copy-Item .\deploy\config.web.example.yaml .\config.yaml
```

也可以从源码构建，Go 版本见仓库的 `go.mod`。在仓库根目录运行 `go build -o tideecho ./cmd/tideecho`，Windows 将输出文件名设为 `tideecho.exe`，然后复制同一份 Web 配置样例。

## 启动 Web 工作台

### Docker Compose（开箱即用）

在安装了 Docker Compose 的机器上，无需提前准备 `config.yaml`，直接下载 `compose.yaml` 并启动即可：

```sh
mkdir shione && cd shione
curl -fLO "https://raw.githubusercontent.com/sakullla/Shione/main/compose.yaml"
docker compose up -d
```

或使用 `docker run` 单命令直接启动：

```sh
docker run -d --name shione -p 127.0.0.1:8080:8080 -v shione-data:/var/lib/shione ghcr.io/sakullla/shione:latest
```

随后在浏览器打开 `http://127.0.0.1:8080/`，跟随首次引导创建管理员账号、按需一键启用推荐检测目标与测试记录留存策略（默认保留 7 天，也支持零存留或自定义天数），即可直接开始测速。

`SHIONE_PORT` 设置宿主机端口，`SHIONE_BIND` 设置绑定地址（默认 `127.0.0.1`），`SHIONE_RETENTION_DAYS` 设置默认保留天数（`0` 为零存留、`-1` 为永久保留）。如需使用自定义 YAML 配置，可将文件挂载至 `/etc/shione/config.yaml` 并设置 `SHIONE_CONFIG=/etc/shione/config.yaml`。容器以 UID 10001 运行，数据保存在 `shione-data` 卷。

#### 时区

报告时间、日志与 Telegram 消息按 `TZ` 环境变量显示，镜像默认 `TZ=UTC`。在 `compose.yaml` 的 `environment` 中加入 `TZ: "Asia/Shanghai"`（或 `docker run -e TZ=Asia/Shanghai`）即可改为北京时间，报告时间会带上时区缩写（如 `CST`）。时区数据已内置在程序中，不依赖系统的 `/usr/share/zoneinfo`；Windows 上直接运行发行包时同样生效。`TZ` 不是有效的时区名时，程序会在日志中给出警告并按 UTC 运行，不会启动失败。月度额度始终按 UTC 自然月统计。

#### 地区与 ASN 数据库

报告中入口与出口的国家/地区、ASN 和组织由控制端查询本地 MMDB 数据库得到。镜像内置 [MetaCubeX/meta-rules-dat](https://github.com/MetaCubeX/meta-rules-dat) 发布的 `country.mmdb`（国家库）与 `GeoLite2-ASN.mmdb`（ASN 库），位于 `/usr/share/shione/geo/`。控制端按以下优先级加载，每种库各自选择第一个可用的来源：

1. 环境变量 `SHIONE_COUNTRY_MMDB`、`SHIONE_ASN_MMDB` 指定的自备库（MaxMind 格式；国家库也接受 meta-rules-dat 的 `geoip.metadb`）。自备库不会被自动更新覆盖。
2. 数据目录下 `geo/` 中自动更新得到的库（Docker 部署即 `shione-data` 卷中的 `geo/country.mmdb` 与 `geo/asn.mmdb`）。
3. 镜像内置库（目录可用 `SHIONE_GEO_DIR` 修改）。

控制端每 30 天检查一次更新：新文件先下载到临时文件，确认能作为对应类型的数据库打开后才原子替换并立即生效；下载失败或文件损坏时保留当前库，记录日志并在 12 小时后重试。相关环境变量：

| 变量 | 作用 |
| --- | --- |
| `SHIONE_GEO_AUTO_UPDATE` | 设为 `false` 关闭自动更新 |
| `SHIONE_GEO_COUNTRY_URL`、`SHIONE_GEO_ASN_URL` | 更换下载源，例如 jsDelivr 镜像 `https://cdn.jsdelivr.net/gh/MetaCubeX/meta-rules-dat@release/country.mmdb` |
| `SHIONE_GEO_DIR` | 内置库目录，默认 `/usr/share/shione/geo` |

直接运行发行包时没有内置库，控制端会在首次启动约 30 秒后把库下载到数据目录的 `geo/`；无法访问 GitHub 时请设置镜像地址或自备库。执行 `shione -check-geo <目录>` 可以检查目录中的 `country.mmdb` 与 `asn.mmdb` 能否正常使用。没有可用国家库时，报告会说明「未配置地区库」。自行构建镜像时可用 `--build-arg GEO_COUNTRY_URL=… --build-arg GEO_ASN_URL=…` 改用镜像源。

数据来源：国家库来自 MetaCubeX/meta-rules-dat，基于 MaxMind GeoLite2 数据并按其规则定制（部分 CDN、私有网段以列表名代替国家码，这些地址的国家/地区显示为未知）；ASN 库为 MaxMind GeoLite2 ASN。This product includes GeoLite2 data created by MaxMind, available from https://www.maxmind.com，使用须遵守 [GeoLite2 最终用户许可协议](https://www.maxmind.com/en/geolite2/eula)。

升级前停服务并备份数据卷和配置。将 `.env` 中的 `SHIONE_TAG` 改为目标标签，在新的 shell 中运行 `docker compose pull` 和 `docker compose up -d`。将标签设为 `latest` 会在下次拉取时使用最新稳定版。自行构建时，在源码目录运行 `docker build -t ghcr.io/sakullla/shione:local .`，再用 `SHIONE_TAG=local docker compose up -d --pull never` 启动。

### 沿用 koipy 的测速后端

在 Shione 的 `config.yaml` 顶层加入 `koipy_config: /etc/shione/koipy.yaml`。将旧配置作为第二个只读文件挂载，例如在同目录创建 `compose.override.yaml`：

```yaml
services:
  shione:
    volumes:
      - ./koipy.yaml:/etc/shione/koipy.yaml:ro
```

将旧配置的副本放在 `./koipy.yaml`，或把挂载左侧替换为原文件的绝对路径。也可以仅保留其中的 `slaveConfig.slaves`。私有 CA 和客户端证书按配置的相对目录挂载。需要 Telegram 时，在 Shione 配置中填写自己的 `telegram.token` 和管理员；远端启用了 Bot 白名单时须允许该 Bot ID。只运行旧后端可使用 `role: control`。

执行 `docker compose run --rm shione -config /etc/shione/config.yaml -check-slaves` 可以发送签名探针检查正向后端。反向后端需要从远端主动回连。将旧配置的 `reverseListen` 端口发布到宿主机，把远端服务的回连地址指向该监听器。对公网开放时配置 `reverseTLS`、证书和私钥。调整配置后执行 `docker compose up -d --force-recreate`。

Web「新建测试」和 Telegram 常规测试的后端选择器使用旧配置的 `comment` 显示名称，ID 为 `koipy-<原 ID>`。支持下载、TCP/HTTP 延迟，以及配置了上传目标的 API 3 后端的上传。旧协议不返回精确字节账单；有硬字节额度或单节点流量上限时需要能精确计量的 Shione worker。

### Telegram 私聊与群话题

私聊发送 `/start` 查看权限和常用操作。已有测试权限且默认设置可用时，直接发送订阅链接、节点分享链接、配置文本或文件就会开测。用 `#方案 订阅链接` 临时切换方案，或回复节点消息发送 `/test`。私聊 `/invite` 可查看邀请用法。要单独测速下载可发送 `/speed 订阅链接`。要先查看筛选结果和流量预算，用 `/preview 订阅链接`，调整后再确认。

需要选择后端时，单选会立即启动直测。多选可翻页勾选，核对已选数量与上限后再开始。若所选后端离线或上限变化，请在原卡重新核对。遇到筛选为空、参数超限或检测项不可用时，按提示调整仍有效的输入。选择继续草稿可保留输入，`/cancel` 会放弃当前草稿。

#### 可选查询和命令别名

- 私聊发送 `/bgp AS13335` 或 `/bgp 13335`，群话题使用 `/bgp@机器人用户名 13335`。登录后的任务详情中，如果入口或出口有 ASN，可点编号展开查询。只向 [RIPEstat](https://stat.ripe.net/docs/data-api/api-endpoints/routing-status) 发送 AS 编号。查询不创建测速任务，也不扣测速额度。部分字段缺失时保留已取得的值。
- `/testurl` 与 `/test` 共用权限及解析规则。例如 `/testurl?rule=常用&sort=ras 订阅链接` 使用已有的「常用」规则。多后端串行可用 `speedScheduling=sequential`。排序不完全对应时，机器人会提示替代的排序方式。

#### 高级测试

1. 在机器人私聊发送 `/preview 订阅链接`。后端启用诊断后，点「调整 → 高级测试」。也可以在本人已完成且仍保留节点快照的报告卡上进入，按原报告序号选择单个节点或全部节点。零存留任务需重新提供输入。
2. 核对后端、起点、目标、预计开销和额度归属。私聊显示可用的预设目标别名，群卡隐藏内部标识。每次选择一种模式。多后端任务需所有后端都支持所选模式。超过节点上限时，在报告卡选择单个节点或先筛选输入。
3. 点「开始诊断」提交。查看、切换模式和返回原报告都不扣任务次数。报告续测沿用原任务的额度归属、后端与流量上限，另计一次任务。重新诊断须再次确认。配置变化、权限被撤销或按钮过期时，请返回原报告或重新预览。
4. 原任务卡提供脱敏摘要。多节点或多后端会标明摘要对应的序号，按原有权限使用「获取报告」或群卡的私聊入口查看完整逐跳图。可按页取图，补取报告无需重新测试。

| 想排查的问题 | 选择与解读 |
| --- | --- |
| 到入口的线路表现 | 「入口线路」由所选后端对已授权的节点入口执行多轮 MTR。候选入口可能与实际业务连接不同。 |
| 出口侧到目标的线路表现 | 「出口线路」需要已绑定且在线的出口侧探针。探针只观测其所在网络到预设目标的路径。缺探针时可单独测入口或应用请求。 |
| 两侧是否都收到回复 | 「两段对照」分别列出每段终点的回复数、未响应比例和平均 RTT。两段耗时和跳数不能相加。某个中间跳缺回复可能是限速，终点未响应也不能单独证明应用不可用。 |
| 路径是否变化 | 选择入口、出口或双段快照，单轮结果只描述当次路径。对比时核对起点、目标、地址族和协议。 |
| 延迟是否稳定 | 「延迟稳定性」显示有效握手数、超时、中位数、P95 和相邻有效 RTT 绝对差的均值。超时两侧的样本不相连。 |
| 传输期间是否变慢 | 先选下载或上传，再选「负载延迟」。分别比较空闲与传输中的中位数。传输窗口太短或缺少基线时无法计算增量。 |
| 请求慢在哪里 | 「请求时序」展示经节点的首个受控请求。总首字节时间已包含前面的阶段。复用连接或远端解析会使部分阶段不可见。 |

受邀用户仅在发起人允许自选时可用高级测试。私聊先点「自选检测项 → 高级测试」选模式，再发送订阅或文件，核对预览。需要发起人确认时点「提交给发起人确认」，待发起人审核后才开测。Mini App 与私聊可继续同一份有效邀请草稿。

Web 和 Mini App 中，普通测速直接点「开始测试」。需要诊断时展开「筛选与高级参数 → 高级测试」，受邀时展开「自选检测项」。切回「普通测试」会清除先前的诊断预览。

管理员可按[高级网络诊断部署说明](design/高级网络诊断.md)设置授权入口、出口探针、预设别名、协议与上限。普通测速和经代理的应用测试无需 MTR。逐跳工具只安装在对应执行端，控制台无需额外发包权限。旧版或兼容后端按实际声明的能力开放。请勿在群聊提交订阅、探针地址或凭据。

#### 群测试与邀请

| 在目标话题操作 | 接下来会发生什么 |
| --- | --- |
| 单独发送 `/test@机器人用户名`、`@机器人用户名` 或 `/invite@机器人用户名` | 创建给自己的邀请。核对额度、方案、后端和发图范围，再从卡片进入私聊或已配置的 Mini App 提交节点。 |
| 回复成员的普通消息发送 `/invite@机器人用户名` | 定向邀请这位成员，其他人无法代交。 |
| 发送 `/invite@机器人用户名 open` | 开放邀请供一名成员领取。领取者主动放弃后，有效名额可再次领取。 |
| 发送 `/test@机器人用户名 订阅链接`，附带配置文件，或回复含配置的消息 | 尝试直接开测。需要选后端或调整输入时，在当前卡片继续。`@机器人用户名` 带有效输入时同样处理，跟其他文字仅显示用法。 |

邀请有效期为 15 分钟。只有发起人可以调整或取消邀请。私聊提交有效输入后，按邀请模式直接开测或等待发起人确认。出现预览时，调整后点「提交给发起人确认」或「开始测试」。私聊与 Mini App 沿用有效草稿，群邀请的进度回到发起话题。过期后请由发起人重新邀请。填写期间收到其他命令时，可继续提交或放弃邀请后执行命令。

群测试优先使用本群额度。群内没有可用后端但发起人有可用个人后端，或明确指定了仅个人空间有的方案时，可能使用发起人的个人额度。请核对卡片上的归属。群和个人都没有可用后端时，按提示联系实例管理员分配后端、请群管理员启用后端或等待离线后端恢复。

请优先私聊提交敏感配置。机器人会尝试删除明确发给它的含配置消息，权限不足时会私聊提醒发送人清理。在群里只发 `/test` 或用它回复其他成员时，机器人不会开测或删除原消息，已开通的群每 10 分钟最多收到一次用法提示。请自行清理误发内容。回复本机器人的消息时可以省略用户名。

#### 报告会发到哪里

白名单决定谁可以使用群测试。单独启用白名单不改变发图范围。群额度任务和群邀请会在原话题更新进度与摘要。下表描述群内启动的任务完成后，哪些报告会自动发到群里。

| 群设置 | 本群额度 | 个人额度 |
| --- | --- | --- |
| 启用私密详情，优先于直出设置 | 私聊查看 | 私聊查看 |
| 开启直出 | 自动发到原话题 | 自动发到原话题 |
| 关闭直出 | 群内按需发原图 | 私聊查看 |
| 继承默认 | 跟随实例设置。关闭自动发图后可在群内按需获取 | 私聊查看 |

「私聊看原图」发给当前有权查看的人。「群内发原图」会将无损 PNG 发到本话题。「公开到本群」仅允许发起人主动公开给群成员，操作前请核对受众。获取报告时会重新核权。

超出照片限制时改发 PNG 文件。分页配文中的「全报告」涵盖所有页。最高均速和采样峰值可能来自不同节点。更换速度单位不会改变用量或时长。

任务完成后如原图未送达，可从原卡或 `/tasks` 获取已有报告，私聊可选择缺少的页。限流时机器人稍后重试，已送达的页会跳过。缺少发图或发文件权限时，请在恢复权限后手动补发。送达不确定时请先核对聊天记录再获取。补发不会重新测试或新增测速用量。

#### 邀请筛选

邀请支持按节点名称筛选。群里发 `/invite@机器人用户名 香港 过期` 会选中名称匹配“香港”且不匹配“过期”的节点。条件支持不区分大小写的正则表达式，仅需排除时可写 `* 过期`。如果发起人未指定筛选，受邀人也可以在私聊发送 `https://example.org/sub 香港|HK 过期`，或在配置文件的说明中写 `/filter 香港|HK 过期`。

### 直接运行发行包

1. 编辑解压目录中的 `config.yaml`。保留 `role: standalone`、`control.api_auth.mode: session` 和后端 ID `local-1`。将 `targets` 中 `purpose: latency` 的 URL 改为节点出口能访问的实际 HTTP(S) 服务。示例中的 `127.0.0.1:8081/ping` 是占位地址，通过远端节点访问时指向对方的回环地址。
2. 在解压目录执行以下命令，校验配置并创建首个管理员。按终端提示设置密码，输入时字符不会回显。Windows 将 `./tideecho` 换成 `.\tideecho.exe`。

   ```sh
   ./tideecho -config config.yaml -check-config
   ./tideecho -config config.yaml -init-admin admin
   ./tideecho -config config.yaml
   ```

3. 保持进程运行，在本机浏览器打开 `http://127.0.0.1:8080/`，使用刚创建的账号登录。可在「管理」中创建其他用户并授予测试权限。再次启动只需运行最后一条命令。需要对外提供工作台时，为控制端配置 HTTPS，或通过提供 HTTPS 的反向代理访问。

## 完成第一次测试

1. 在「新建测试」粘贴订阅地址、节点分享链接，或上传包含 `proxies` 列表的 Mihomo/ClashMeta YAML 文件。
2. 预览导入结果，核对有效节点数量。首次可只保留一个节点，选自定义检测中的「TCP 延迟」，后端选 `local-1`。该项测量经节点连接到配置目标所需的时间。
3. 核对归属、检测项和预计用量，确认提交。在「任务历史」查看进度，完成后打开报告，按节点查看延迟和失败原因，或下载 PNG 图片与 JSON 结果。
4. 要测上下行带宽，在执行后端增加 `purpose: download` 或 `purpose: upload` 的目标并重启。下载 URL 应返回测试内容，上传 URL 应接受 HTTP POST。用 `size_bytes` 设置该方向的字节上限，在任务预览中再次核对预算。

| 遇到的情况 | 可以检查的地方 |
| --- | --- |
| 能登录，无法提交测试 | 请管理员核对账号的测试授权、可用后端和剩余额度。 |
| 节点导入后为空 | 检查订阅能否从控制端获取、原生 YAML 是否包含 `proxies`、筛选条件是否排除了全部节点。 |
| 检测项显示不可用 | 检查所选执行后端的检测目标和能力。异地后端从自己的配置读取目标。 |
| 后端在线，但延迟测试失败 | 在报告中查看该项的具体原因，分别核对节点凭据和出口到目标的连通性。 |

## 其他入口和部署方式

- **异地测试**。在执行机器复制 `deploy/config.backend.example.yaml`，配置后端 ID、监听地址、token 和检测目标。仅使用 worker HTTP 服务时，将样例的 `compat.enabled` 设为 `false`。在控制机器复制 `deploy/config.control.example.yaml`，将 `backends` 中的 ID、地址和 token 与执行机器对齐，替换样例凭据。两端分别用自己的配置校验并启动。通过公网连接时使用 HTTPS。
- **Telegram**。在控制端配置 `telegram.token` 并重启。在机器人私聊发送 `/start` 查看用法。直接粘贴订阅即可开测，用 `/preview` 可先核对预算。测试权限由实例管理员授予。
- **HTTP API**。需要自动化提交时，可使用 bearer 配置，将 token 映射到有测试权限的用户。预览、创建任务和取回结果的请求示例见 [README 的 HTTP API 章节](../README.md#使用-http-api)。

## 一键接入反向后端

反向后端由执行机器主动连接控制端，执行机器不需要公网地址，也不监听任何端口。控制端的 Web 入口需要能从执行机器访问。

1. 管理员在「管理 → 执行后端」点「添加反向后端」，填写名称、注册码有效期（1 小时、24 小时或 7 天，默认 24 小时）和控制端地址。控制端地址默认取当前浏览器地址，执行机器访问控制端的地址不同时请改成那个地址。
2. 生成后页面给出 Docker 与 Shell 两条命令，任选其一在执行机器上运行。两条命令都使用轻量 agent（`shione-agent`）：只包含执行检测所需的部分，不含控制端、Web、报告渲染、Chromium、字体和地区库。注册码只显示一次，用过一次即失效。离开或刷新页面、切换管理页分类后，命令会被清除且无法再次查看，请先复制再离开。丢失时撤销该注册码并重新生成即可。未使用的注册码可在同一页撤销。
3. 执行机器注册成功后，后端列表出现带「反向」标签的新后端，连接期间自动显示在线。为它配置检测目标后即可在新建测试中选择。

反向后端的在线状态只由它的连接决定：连接建立即在线，断开即离线，列表约每 10 秒刷新一次。控制端重启后，反向后端先显示离线，执行机器重连后恢复在线。「探测」和管理员手动设置状态都不会改变它。连接仍在时探测失败（例如执行机器繁忙导致超时）只显示错误，不会把后端标为离线。

控制端地址使用 `http://` 时，注册码和凭据以明文传输，只建议在可信内网中使用。

### Docker

需要已安装 Docker，支持 amd64 与 arm64。命令先用一次性容器注册，成功后才创建常驻容器，不发布任何端口：

```sh
docker run --rm -v shione-agent:/var/lib/shione ghcr.io/sakullla/shione-agent:<版本> enroll --server 'https://控制端地址' --code '<注册码>' && docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione ghcr.io/sakullla/shione-agent:<版本>
```

轻量镜像 `ghcr.io/sakullla/shione-agent` 基于 Alpine，只有 `shione-agent` 一个程序，默认执行 `run`；`docker run --rm ghcr.io/sakullla/shione-agent:<版本> -version` 可查看版本。凭据保存在 `shione-agent` 卷的 `agent.json` 中，重建容器时只要挂载同一个卷，就不需要新的注册码。升级时先 `docker pull` 新镜像，再执行 `docker rm -f shione-agent`，然后重新运行上面 `&&` 之后的 `docker run -d …` 部分。可用 `-e TZ=Asia/Shanghai` 让日志使用本地时间。

**从主程序镜像迁移**：早期版本的命令使用主程序镜像 `ghcr.io/sakullla/shione:<版本> agent run`，这种方式仍可运行，但会打印弃用提示，管理页也会提示迁移。轻量镜像使用同一个数据目录（`/var/lib/shione`）和同一个用户 ID（10001），迁移不需要新的注册码：

```sh
docker pull ghcr.io/sakullla/shione-agent:<版本>
docker rm -f shione-agent
docker run -d --name shione-agent --init --restart unless-stopped -v shione-agent:/var/lib/shione ghcr.io/sakullla/shione-agent:<版本>
```

卸载时先执行 `docker rm -f shione-agent`；确定不再使用这台机器时再执行 `docker volume rm shione-agent`，这会删除凭据和执行记录。

### Shell（systemd）

适用于使用 systemd 的 Linux（amd64 或 arm64），需要 root 权限、`curl` 或 `wget`，以及 `sha256sum`：

```sh
curl -fsSL 'https://控制端地址/install/agent.sh' | sudo sh -s -- --server 'https://控制端地址' --code '<注册码>'
```

安装脚本由控制端在 `/install/agent.sh` 提供，可以先下载下来审阅。每个 GitHub Release 也附带同版本的 `agent.sh`，并列在 `SHA256SUMS` 中。脚本按以下顺序执行：

1. 检查系统、处理器架构、systemd 和 root 权限，不满足时给出原因并退出。
2. 从 GitHub Releases 下载轻量 agent 包 `shione-agent-linux-<arch>.tar.gz` 与 `SHA256SUMS` 并校验。默认下载与控制端相同的版本，控制端是开发构建时下载最新稳定版。校验和不符时立即停止，系统不会有任何改动。
3. 安装程序到 `/opt/shione-agent/bin/shione-agent`，创建系统用户 `shione-agent`，数据目录为 `/var/lib/shione-agent`。
4. 用注册码向控制端注册。注册失败时回滚本次安装的文件和用户，不写入服务。
5. 写入 `/etc/systemd/system/shione-agent.service` 并启动服务。服务异常退出 5 秒后自动重启，开机自启。

已安装的机器再次执行同一条命令，只更新程序并重启服务，不会重复注册，注册码也不会被消耗。可选参数：`--version v1.2.3` 指定版本，`--download-base URL` 改用镜像（该地址下需有 `shione-agent-linux-<arch>.tar.gz` 和 `SHA256SUMS`）。

早期版本的脚本把主程序安装为 `/opt/shione-agent/bin/tideecho` 并以 `tideecho agent run` 运行。对这样的机器再次执行安装命令（不需要 `--code`）会原地迁移到轻量 agent：服务改为运行 `shione-agent run`，凭据与数据目录不变，迁移成功后删除旧程序；迁移失败时恢复原来的程序和服务文件。

运行状态用 `systemctl status shione-agent` 查看，日志用 `journalctl -u shione-agent -f` 查看。

卸载：

```sh
curl -fsSL 'https://控制端地址/install/agent.sh' | sudo sh -s -- uninstall
```

卸载会删除服务和程序，保留 `/var/lib/shione-agent`（含凭据），以后重装时不需要新的注册码。加 `--purge` 会同时删除数据目录和系统用户。

### 删除与重新接入

在 Web 删除反向后端会吊销它的凭据并断开连接。执行机器随后清除本地凭据，以退出码 78 结束。systemd 服务遇到 78 不再重启；Docker 容器重启后不会再连接，只在日志中说明原因。要重新接入，在 Web 生成新的命令并重新运行。

删除正在执行任务的反向后端时，任务不会立即结束。控制端会等到该次执行的截止时间之后再过一段宽限期（默认 2 分钟），然后以「执行中断」的明确失败结束它，不会重跑。执行机器离线后没有在这段时间内重连并回报结果时，也按同样方式结束。已回报的用量保留，不会重复计入。

### 经反向代理访问控制端

执行机器通过 `GET /v1/agent/connect` 建立 WebSocket 长连接，它与 Web 工作台使用同一个端口。控制端在反向代理之后时，代理必须转发 WebSocket 升级请求（`Upgrade` 和 `Connection` 头），否则后端无法上线。Caddy 默认支持。nginx 示例：

```nginx
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

server {
    # listen、server_name 与 TLS 配置略
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $connection_upgrade;
        proxy_read_timeout 300s;
    }
}
```

使用 Cloudflare 等 CDN 时，需要在其设置中开启 WebSockets。

## 额度与测速时长

### 月度额度

额度按 UTC 自然月统计任务数、下载流量和上传流量，`-1` 表示不限，`0` 表示没有额度。提交测试时会同时检查三层额度，任何一层不足都会拒绝提交：

- **空间额度**：个人空间或群共享空间的总额度。
- **后端总量**：一个执行后端在所有空间上的合计上限，用来保护单台执行机器的流量。
- **空间在后端上的额度**：某个个人或群空间在某个后端上的上限。

一个任务选了几个后端，就在每个所选后端上各计 1 个任务。流量按各后端实际回报的用量计入；未完成的任务按确认时的估算预留额度。

查看和修改：

- 「资源用量」页显示当前空间的额度卡片，以及「按后端」表格中每个后端的已用、预留、上限和可用。可用值已同时考虑空间额度与后端总量。普通成员只能查看，看不到后端总量。
- 实例管理员在同一页点「编辑额度」修改当前空间的总额度，或在后端行点「编辑」修改本空间在该后端上的额度和该后端的总量。表单会预填当前值，保存后卡片和表格立即更新。群空间的总额度就是群分配额度。
- 「管理 → 账号与群组」中，账号的「替换月度额度」和群的「修改分配」打开时也会回填现有值。
- 修改群分配额度时（「编辑额度」与「修改分配」规则相同），每一项单独处理：群管理员没有收紧的项跟随新的分配值，调高和调低都立即生效；群管理员设置了更严格限制的项会保留，但不会超过新的分配值。分配改为不限时，更严格的限制仍然保留。新增授权的后端默认在群内启用，群管理员可在「群空间管理」中关闭；关闭的后端不会因实例管理员再次保存同一分配而被重新启用，从分配中移除的后端同时从群内移除。

确认测试前，确认页列出各所选后端的剩余额度。提交被拒时，Web 与 Telegram 会指明是哪个后端、哪一项额度不足（例如「后端「东京」的下载流量总额度不足」）。任一适用的流量上限为有限值时，所选后端必须能精确计量流量（见上文 koipy 后端说明）。

### 测速时长

下载和上传测速的时长有两级默认值与上限：

- **全局**：「管理 → 测速参数」设置默认下载/上传时长和最大时长。留空表示未设置，此时默认 10 秒、不设上限。
- **单个后端**：在「执行后端」的后端表单中可覆盖这四个值，留空沿用全局设置。koipy 从端（miaospeed）后端的时长由 koipy 配置决定，不受这里影响。

默认值不能大于上限。新建测试不填时长时，各后端使用自己的生效默认值；填写的时长超过任一所选后端的上限时拒绝提交，并指明后端与上限。Web 向导的时长输入框以占位符显示默认值，Telegram `/params` 显示生效的默认值与上限。选了多个后端时，这里显示的默认值是各所选后端中最小的默认值，上限也是最小的上限，保证同一个值对每个后端都有效。不填时长提交时，各后端实际冻结的仍是自己的默认值，可能大于显示值。任务确认时冻结各后端的时长，之后修改设置不影响已创建的任务。

koipy 正向兼容入口（`compat`）在控制端或单机进程中启用时，使用 `compat.backend_id` 对应后端的生效设置：请求不带时长时使用其默认值，超过上限时按上限截断执行，不会拒绝。在 `role: backend` 的独立执行进程中启用时，该进程读不到控制端的设置，按 koipy 请求的时长执行，不截断。

## 升级和恢复

停止进程后，备份 `config.yaml`、整个 `data_dir`，以及放在自定义路径上的 `control.db_path` 数据库。异地后端也要保留它自己的 `data_dir/worker-state/`。这些文件包含凭据或任务数据，应限制访问。

包含反向后端的版本把控制端数据库升级到 schema v6。升级后旧版本程序无法再打开该数据库，务必先停服务并备份数据目录（Docker 部署备份 `shione-data` 卷），需要回退时用该备份恢复。反向后端的凭据保存在执行机器的 `agent.json`（Docker 卷 `shione-agent` 或 `/var/lib/shione-agent`），重装执行机器时保留它即可免去重新注册。

在原工作目录中替换程序，使用原配置运行 `-check-config` 后启动。相对数据路径会受到启动目录影响。登录后，从「任务历史」打开一份旧报告核对。需要回退时，停止新版，恢复同一备份时间点的程序、配置和数据。

## 维护者发布版本

在 GitHub Actions 的 **Release** 工作流选择 **Run workflow**，可先对选定分支执行全量 Go 测试并试打六个平台包，在运行页面下载 artifacts。正式发布时，将形如 `v1.2.3` 的标签推送到包含该工作流的提交。测试和所有打包任务成功后，工作流创建 GitHub Release，上传主程序的六个压缩包（`tideecho-<os>-<arch>`）、轻量 agent 的六个压缩包（`shione-agent-<os>-<arch>`）、反向后端安装脚本 `agent.sh`（默认版本为该标签）及 `SHA256SUMS`。同时推送多架构镜像 `ghcr.io/<仓库>:<标签>`（主程序，构建时下载并校验地区库）与 `ghcr.io/<仓库>-agent:<标签>`（轻量 agent，冒烟检查 `-version` 且确认不含 Chromium 与地区库）；正式版本还会更新 `latest` 标签。形如 `v1.2.3-rc.1` 的标签会标记为预发布。
