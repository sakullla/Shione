# 需求：Shione 双向 MiaoSpeed 完整能力、生态沉淀与报错修复

日期：2026-12-17

## 一屏摘要

面向使用 MiaoSpeed 后端（正向/反向）的 Shione 实例管理员、Web/Mini App 与 Telegram 测速用户，以及希望以 Shione（含 NAT 后节点）作为测速后端的原版 `koipy` 使用者。对照 `koipy-org/koipy` 实现双向 MiaoSpeed 协议全量对齐，将 MiaoSpeed/koipy 核心脚本与测速调度能力沉淀为 Shione 全后端通用能力，并根治截图中的不可用检测项报错（`❌ 操作未完成，请重试 / topology.exit_ip、topology.node_entry`）。范围涵盖：MiaoSpeed 原生矩阵全量补齐（R1）；`TEST_SCRIPT` 全量桥接与 Shione 全后端通用 MiaoSpeed JS 引擎（R2）；报错根治与不可用项智能降级闭环（R3）；流式进度、取消恢复与主控侧完整 `msr-v1` 反向连接（R4）；运行时参数覆写、全后端测速调度增强与配置管理补齐（R5）；Shione 自身正向 WSS 增强与新增反向 `msr-v1` 客户端回连原版 `koipy`（R6）；单二进制离线交付与既有兼容保障（R7）。明确排除 `koipy` 外部 HTTP 回调钩子、BotFather 访客/行内模式、自动化订阅托管与非上游小众私有协议（R8）。假设：MiaoSpeed 任务级参数覆写服从实例/群安全上限（R5）；`shione-agent` 反连原版 `koipy` 与回连 Shione 控制端可按配置独立启用或并存（R6）。

## 完整需求

### R1 MiaoSpeed 原生检测矩阵全量补齐

行为：

- Shione 控制端调用外部 MiaoSpeed 后端（正向与反向）时，在既有 `latency.tcp`（`TEST_PING_RTT`）、`connectivity.http`（`TEST_PING_CONN`）、`bandwidth.download`（`SPEED_PER_SECOND`）、`bandwidth.upload`（`USPEED_PER_SECOND`）基础上，补齐以下原生 MiaoSpeed 矩阵映射与结果解析：
  - **入口与出口拓扑双栈**：支持 `GEOIP_INBOUND`（映射 `topology.node_entry`，解析节点入口 IP/地区/国家码/ASN/组织）与 `GEOIP_OUTBOUND`（映射 `topology.exit_ip`、`topology.exit_v4`、`topology.exit_v6`，解析 `MainStack`、`IPv4Stack`、`IPv6Stack` 的 IP、双栈类型、国家/地区码、ASN 与组织/ISP），填充完整结构化网络归属信息用于 Web、Telegram 卡片与拓扑图渲染；
  - **丢包与 UDP NAT**：支持 `TEST_PING_PACKET_LOSS`（映射 `latency.loss`）与 `UDP_TYPE`（映射 `network.udp`，当该 MiaoSpeed 后端配置了有效 `stunURL` 时标记为可用）；
  - **测速劫持检测**：支持 `TEST_HIJACK_DETECTION`（映射 `network.speed_hijack`，解析 `SpeedIP`/`RealIP` 及劫持判定）；
  - **延迟统计与 HTTP 状态码增强**：在请求延迟或连通项时按需附带并解析 `TEST_HTTP_CODE`、`TEST_PING_MAX_RTT`/`TEST_PING_SD_RTT`/`TEST_PING_TOTAL_RTT`、`TEST_PING_MAX_CONN`/`TEST_PING_SD_CONN`/`TEST_PING_TOTAL_CONN`，回填延迟样本、峰值、标准差与 HTTP 状态码。
- 对齐 `koipy` 请求构造的 `MatrixEntry.Params` 约定（如带宽与 `UDP_TYPE` 发送 `"0"`，`TEST_SCRIPT` 发送脚本名），确保与上游 MiaoSpeed 后端行为一致。

适用与失败边界：

- 适用于所有通过静态 `koipy_config` 或 Web 管理台接入的正向与反向 MiaoSpeed 后端。
- 当单节点某矩阵返回空值、畸形 JSON 或失败状态（如 `0`/`65535` 延迟、空 GeoIP、`N/A`）时，准确记为该节点该项失败/未知，不得污染其他节点或编造地区/IP/ASN；未配置 `stunURL` 时 `network.udp` 标为不可用；`apiVersion < 3` 或未配置 `uploadURL` 时 `bandwidth.upload` 标为不可用。

验收：

- 针对在线 MiaoSpeed 后端执行包含 `topology.node_entry`、`topology.exit_ip`、`topology.exit_v4`、`topology.exit_v6`、`latency.loss`、`network.udp`（已配 `stunURL`）与 `network.speed_hijack` 的任务，所有受支持项均成功发往 MiaoSpeed 并解析为结构化结果与报告展示。
- 针对未配置 `stunURL` 或 `apiVersion < 3` 的 MiaoSpeed 后端，对应门控项准确识别为不支持，且不会导致其他已选矩阵执行失败。

### R2 `TEST_SCRIPT` 全量桥接与 Shione 全后端通用 MiaoSpeed JS 引擎

行为：

- **Shione 主控 → MiaoSpeed 后端 `TEST_SCRIPT` 全量桥接**：
  - 将 Shione 内置流媒体/AI 与辅助网络检测项（`service.*`，以及可由脚本完成的 `network.ip_risk`/`network.ssh22`/`network.dns`）、Web 管理员定义的自定义 HTTP 探测（`custom.*`）以及用户脚本（`script.*`）统一转换为请求内 `Configs.Scripts` + `TEST_SCRIPT` 矩阵条目下发至 MiaoSpeed 后端执行；
  - 将 MiaoSpeed 返回的 `scriptResult`（`Key`、`Text`、`Color`、`Background`、`TimeElapsed`）准确映射为 Shione 测量结果（含状态识别、耗时、解锁地区/文本与展示颜色语义）。
- **MiaoSpeed/koipy JS 脚本能力沉淀为 Shione 全后端通用能力**：
  - 在 Shione 自研 GojaJS 脚本运行时（覆盖本机、`shione-agent`、Remote Worker 及 Compat 服务端）中原生兼容 **MiaoSpeed / koipy 脚本格式**（提供 `handler()` 入口、`fetch()` / 节点经代理 HTTP 请求、文本与 RGB/十六进制背景色返回约定），同时完整保持既有 Shione `Export() / __request()` 脚本格式向后兼容；
  - Web 脚本管理与 API 支持创建、编辑、导入（含粘贴/上传 `koipy` JS 脚本）与在任意后端类型（本机、`shione-agent`、Remote、MiaoSpeed）上复用同一份脚本；对 `custom.*` 自定义 HTTP 探测亦支持统一生成等价 MiaoSpeed JS 逻辑供 MiaoSpeed 后端执行。

适用与失败边界：

- 适用于 Shione 本机、`shione-agent`、Remote Worker、MiaoSpeed 后端及 Compat 服务端。
- 脚本运行受严格超时与输出截断保护，严禁绕过节点代理直连内网或泄露控制端敏感环境变量；单个脚本编译错误、运行异常或超时仅归因于该节点该脚本，不影响同任务其余检测项与节点；若某项内置检测在外部 MiaoSpeed GojaJS 沙箱缺乏底层网络原语（如裸 TCP/DNS 报文）无法桥接，则明确将其标记为该后端不支持并交由 R3 智能降级。

验收：

- 在 MiaoSpeed 后端上执行「全量解锁」预设（含 Netflix/YouTube/Disney+/OpenAI 等 `service.*`）与 Web 自定义 HTTP 探测（`custom.*`），任务端到端完成并返回准确解锁状态与文本。
- 导入一份标准 `koipy` / MiaoSpeed `handler()` 格式 JS 脚本后，分别在 Shione 本机/Agent 后端与外部 MiaoSpeed 后端运行同一脚本，均能正确执行并返回一致语义的文本与耗时。
- 既有 Shione `Export() / __request()` 编写的脚本在升级后无回归，且脚本超时或抛错时不导致进程崩溃或整任务卡死。

### R3 截图报错根治与不可用检测项智能降级闭环

行为：

- **彻底修复 `CodeItemDisabled` 报错与本地化体验**：
  - Telegram（含通用错误翻译 `localizeControlError`、私聊直达流、草稿确认、规则创建与群组快捷命令）、Web 前端与 HTTP API 全面支持 `CodeItemDisabled` 结构化错误：将所有不可用检测项 ID（如 `topology.exit_ip`、`topology.node_entry`、`bandwidth.upload`、`network.udp` 等）翻译为当前语言的可读名称与缺失原因，彻底消除「❌ 操作未完成，请重试」与暴露原始内部 ID 的问题；
  - 当任务因不可用项被拦截时，在 Telegram 卡片与 Web 提示中提供直接可操作的下一步入口（如切换后端、查看/调整检测项）。
- **预设适配与部分不支持项智能降级**：
  - 快捷预设与场景命令（`/fast`、`/speed`、`/uspeed`、`/topo`、`/unlock` 及 Web 预设面板）在选中特定后端（含 MiaoSpeed 后端）时，按目标后端实际能力动态计算可用检测项子集；
  - 当单后端直接提交、预设启动或多后端混选（例如本机 + MiaoSpeed）包含**部分**当前后端不支持的检测项、但仍有至少一项可执行项时：自动放行并仅向各后端下发其支持的检测项子集，对被跳过项在对应后端结果中明确标注「该后端不支持」（`StatusUnsupported`）并在任务结果/提示区给出可读汇总提示，不再整单报错中断；
  - 仅当所选后端的**全部**已选检测项均不可用，或用户显式发起单一专属场景命令且其核心项不可用（如对未开启上传的 MiaoSpeed 后端执行 `/uspeed`）时，才前置拦截并返回本地化原因与修复操作。

适用与失败边界：

- 适用于 Telegram 私聊/群组、Web 工作台、Mini App、草稿预览确认、直接提交、复测（`/re`）及 HTTP API。
- 智能降级不得绕过任何权限隔离、群组后端白名单、月度配额或提交频率限流；被自动跳过的带宽项不计入该后端的流量预算扣减。

验收：

- 复现截图场景：仅选择 MiaoSpeed 后端执行默认检测、`/topo` 或 `/speed`，任务顺利执行并产出可读报告，不再出现「❌ 操作未完成，请重试」或裸露的 `topology.exit_ip、topology.node_entry`。
- 对 `apiVersion < 3` 的 MiaoSpeed 后端执行 `/speed`（含下载与上传）时，自动跳过不支持的上传项并完成下载与延迟/拓扑测速，结果清晰标明上传「该后端不支持」；对同一后端执行 `/uspeed` 时，前置拦截并输出可读中文/英文提示（指明该后端未开启上传测速及原因）与切换后端入口。
- 同时选择本机后端与 MiaoSpeed 后端执行含 `node.kernel`、`bandwidth.tls_verify` 及常规指标的任务时，两后端均成功完成各自支持的检测项，MiaoSpeed 侧对不支持项明确标示「不支持」而非整单失败。

### R4 MiaoSpeed 流式进度、取消恢复与主控侧完整 `msr-v1` 反向连接

行为：

- **逐节点流式 `Progress`、任务取消与断连恢复**：
  - Shione 控制端调用 MiaoSpeed（正向与反向）时实时消费每条 `Progress` 帧并即时写入/发布节点级增量结果，打通 Web SSE 实时刷新与 Telegram 动态进度卡（消除当前全程 0% 直至终帧才跳 100% 的问题）；
  - 实现任务取消联动：用户在运行中途取消任务时，立即中断对应 MiaoSpeed 会话与上下文，及时释放调度槽位与配额；
  - 增加无进展停滞看门狗（长时间既无进度增量也无终帧时按超时收尾而非无限挂起），并在已收齐全部节点合法进度但终帧丢失/连接提前断开时自动从进度聚合恢复最终结果（对标 `koipy` `ResultAccumulator`）。
- **主控侧 `msr-v1` 反向连接协议完整化**：
  - 完善 Shione 接收外部 MiaoSpeed 反向连接的 `msr-v1` 握手与会话管理：兼容 `hello.Role` 为 `""`、`"session"`、`"control"`，兼容数字与字符串格式的 `Timestamp`，返回包含 `Heartbeat`、`Pool`、`Control` 的完整 `ack`；
  - 支持反向多连接池与控制链按需扩缩容（`scale`）及定时心跳保活，支持按后端并发/多任务调度安全复用连接池并在断线后自动清理失效连接与同步在线状态。
- **探活与版本号采集增强**：
  - 正向与反向 MiaoSpeed 后端的手动探测、后台定期健康巡检与 `/checkslave` 均采集并持久化真实 `MiaoSpeedVersion` 与真实探活延迟（反向后端支持在在线会话上执行轻量探活获取版本与延迟，不再仅判布尔连通态），且探活报文兼容 `koipy` 与主流 MiaoSpeed 分支。

适用与失败边界：

- 适用于正向与反向 MiaoSpeed 后端的 Web、Mini App、Telegram 与 HTTP API 任务及健康巡检。
- 重放 `Nonce`、超时钟偏差或签名不匹配的反向握手必须立即拒绝；单条异常或重复的 `Progress` 帧不得导致节点顺序错乱或重复计入已完成数；连接关闭后不得泄漏 goroutine 或残留未清理会话。

验收：

- 使用 MiaoSpeed 后端测试多节点订阅时，Web 任务详情页（SSE）与 Telegram 进度卡按节点完成顺序持续递增进度与实时行数据，中途点击取消可在秒级终止执行并标记已取消。
- 模拟外部 MiaoSpeed 反向客户端以 `role: "control"` + `role: "session"`（含多连接池与心跳）接入 Shione，握手成功、状态转为在线，多任务调度正常执行且断连后自动转为离线。
- 执行 `/checkslave` 与查看 Web 后端列表时，正向与反向在线 MiaoSpeed 后端均准确展示真实 `MiaoSpeedVersion` 与延迟毫秒数。

### R5 运行时参数覆写、全后端测速调度增强与配置管理补齐

行为：

- **Shione 全后端通用测速与调度增强（作为 Shione 自身能力）**：
  - **动态测速文件池（`DYNAMIC:ALL` / 多测速 URL）**：在全局/后端测速配置中支持配置多个下载测速地址池，并支持使用 `DYNAMIC:ALL`（或自动轮换/随机选取）在任务运行时挑选测速地址，适用于 Shione 本机、`shione-agent`、Remote 及 MiaoSpeed 后端；
  - **多后端流水线调度模式（`pipeline`）**：在既有「并发（`parallel`）」与「串行（`serial`）」多后端调度模式基础上，新增对标 `koipy` 的「流水线（`pipeline`）」模式——前一个后端完成首个节点并开始产出进度后即启动下一个后端，兼顾多后端总耗时与出口带宽错峰，在 Web 高级选项、Telegram 参数（`?mode=pipeline`）与 API 统一暴露；
  - **订阅 DNS 配置贯通**：任务解析到订阅携带的 `dns` / `hosts` 配置时，Shione 本机/Agent/Remote 沿用既有订阅 DNS 解析，MiaoSpeed 后端则按 `koipy` 约定编码为 `mihomo://base64...` 令牌并前置注入 `Configs.DNSServers`（在安全长度限制内）。
- **MiaoSpeed 任务级运行时覆写**：
  - 解除 `BackendMiaoSpeed` 不可覆写测速参数的硬编码限制：任务指定的下载/上传时长、下载/上传线程数、延迟采样次数、延迟测速地址等参数按需覆写发往 MiaoSpeed 的请求 `Configs`（未指定时回落该后端默认配置），且仍严格受控于 Shione 管理员配置的实例/群最大时长与最大线程上限。
- **MiaoSpeed YAML 与 Web 管理台配置补齐**：
  - `compat.Slave` YAML 解析器与 Web 后端管理表单同步补齐每后端独立 `invoker`、正向连接 HTTP `proxy`（支持鉴权 URL）、`dnsServer` 列表、`stunURL`、以及 Web 端正向 TLS 自定义 CA 与 mTLS 客户端证书/私钥配置；
  - 继续严格执行敏感信息脱敏（`token`、`build_token`、`proxy` 密码、mTLS 私钥绝不明文回传前端或写入审计/运行日志）与静态 `koipy_config` 只读保护。

适用与失败边界：

- 适用于 `standalone`、`control`、Web 管理台、Telegram 参数覆盖与静态 `koipy_config`。
- 假设：MiaoSpeed 任务级参数覆写遵循实例/群最大时长与线程上限（超过上限时沿用既有超限拦截或截断规则）；老版 MiaoSpeed（< 4.6.5）不识别 `mihomo://` DNS 令牌时由其回退常规 DNS 服务器而不阻断任务；非法 `proxy` URL、不完整的 mTLS 证书对或超限 DNS 令牌在保存或构造阶段明确报错拒绝。

验收：

- 配置多测速 URL 池并在本机/Agent 与 MiaoSpeed 后端分别启用动态选取，测速均正常完成且可观测到有效地址生效；多后端任务选择 `pipeline` 模式后，次后端在前后端产出首个节点进度后启动，不等待前后端全量结束也不与前后端完全同时抢占首秒带宽。
- 通过 Web 或 Telegram（`?d=5&t=2`）向 MiaoSpeed 后端发起测速时，发送给 MiaoSpeed 的请求 `Configs` 准确携带覆写后的时长与线程（且不超过实例/群上限），未覆写字段保持该后端默认值。
- 管理员可在 Web 管理台或粘贴 `koipy` YAML 导入含 `invoker`、`proxy`、`dnsServer`、`stunURL` 与 mTLS 配置的 MiaoSpeed 后端，保存刷新后脱敏展示正常且运行时生效。

### R6 Shione 自身完整 MiaoSpeed 后端能力（正向 WSS 增强 + 反向 `msr-v1` 回连原版 koipy）

行为：

- **正向 WSS 兼容服务端修复与增强（`internal/compat`）**：
  - **并发节点执行**：修复 `Server.runTask` 单节点串行循环，按后端配置的 `MaxConcurrentNodes` 并发执行节点，逐节点实时推送 `Progress` 并在终帧 `Result.Results` 中严格按原始请求节点顺序返回；
  - **GeoIP 映射修复与双栈补齐**：修正 `GEOIP_INBOUND` 映射为节点入口解析（`topology.node_entry`）而非后端自身公网 IP；`GEOIP_INBOUND` 与 `GEOIP_OUTBOUND` 响应完整填充结构化 `ASN`、`Organization`/`ISP`、`CountryCode`、`IPv4Stack` 与 `IPv6Stack`（双栈可用时同时输出 v4 与 v6 栈信息）；
  - **兼容 `mihomo://` DNS 注入与 MiaoSpeed `TEST_SCRIPT`**：支持解析原版 `koipy` 请求 `Configs.DNSServers` 中的 `mihomo://base64...` DNS 配置并在该任务解析节点域名时生效；请求携带的 `TEST_SCRIPT` 通过 R2 统一的 GojaJS 运行时原生执行 `handler()/fetch()` 脚本并返回标准 `Key`/`Text`/`Color`/`Background`/`TimeElapsed`。
- **新增反向 `msr-v1` 客户端模式（Shione 主动回连原版 `koipy`）**：
  - 支持在 `standalone`/`backend` 配置文件、Web 兼容服务端设置页以及轻量 `shione-agent`（命令行参数/环境变量）中配置一个或多个反向 `msr-v1` 回连目标（目标 `ws://`/`wss://` URL、`Token`、`BuildToken`、TLS 证书校验选项、是否启用上传、并发与重连策略）；
  - 实现完整的 `msr-v1` 反向客户端协议：按 `koipy` 约定发起控制链（`role: "control"`）与会话连接池（`role: "session"`）握手（签名 `reverse-hello|<nonce>|<timestamp>` 并校验服务端 `ack` 签名）、响应服务端 `scale` 扩缩容指令、维持心跳保活、单会话服务单任务后自动补充连接池、断线按指数退避自动重连；
  - 在 Web 兼容入口设置与状态接口中可视化展示当前反向回连连接状态（已连接会话数、最近错误原因），不泄露连接密钥。

适用与失败边界：

- 适用于 `standalone`、`backend` 与 `shione-agent` 形态。
- 假设：`shione-agent` 反连原版 `koipy` 与回连 Shione 控制端可按配置独立启用或并存，保持轻量二进制无浏览器/无字体依赖特性。
- 反连鉴权失败、签名校验不通过、路径不匹配或 TLS 证书不受信任时记录清晰脱敏错误并按退避周期重试，不陷入紧循环打爆对端；节点执行 panic 或单节点代理构建失败严格隔离至该节点，不得拖垮整条反连会话池。

验收：

- 原版 `koipy`（或协议级对端测试）通过正向 WSS 接入 Shione 并发起多节点 `/topo`、`/speed`、`/uspeed` 与 `TEST_SCRIPT` 任务：节点按并发上限并行执行，终帧顺序与请求一致，`GEOIP_INBOUND`/`GEOIP_OUTBOUND` 包含正确节点入口与双栈 ASN/Org/CountryCode，`handler()` 脚本返回准确文本与颜色。
- 配置 Shione（`standalone`/`backend` 及 `shione-agent`）启用反向 `msr-v1` 回连至模拟/真实 `koipy` 反向服务端后，控制链与会话池握手成功、响应 `scale` 扩容并端到端完成测速/拓扑/脚本任务，服务端重启后自动重连恢复。

### R7 离线单二进制交付与既有能力向后兼容保障

行为：

- Web 前端改动通过标准构建链编译至 `internal/web/dist` 并经 `go:embed` 嵌入单二进制，确保主程序、`shione-agent` 与 Docker 多架构镜像完全离线运行、零外部 CDN 请求；
- SQLite 数据库 schema 增量迁移幂等安全，完整保留既有用户、群组、后端、探测目标、自定义探测、脚本、预设与历史任务数据；
- 既有 HTTP API、Telegram 极速流、4 类后端接入（`local`/`remote`/`agent`/`miaospeed`）及 MiaoSpeed v1–v3 既有配置完全向后兼容。

适用与失败边界：

- 适用于 Linux amd64/arm64 单二进制、`shione-agent` 与 Docker 镜像交付；前端类型检查、前端单元测试、前端构建及 Go 全量单元测试与集成回归测试均须通过。

验收：

- 前端类型检查、单元测试、生产构建与 Go 全量测试全部通过。
- 从旧版 SQLite 数据目录与旧版配置文件（含静态 `koipy_config` 与既有 Web Koipy 后端）启动新版后，全部配置与历史记录正常读取，无破坏性迁移或回归。

## 不做事项

### R8 明确排除范围

- **不做 `koipy` 外部 HTTP 回调钩子系统**：不实现 `onMessage`/`onPreSend`/`onResult` 外部 HTTP 回调与外部积分改写管道。
- **不做 Telegram BotFather 访客模式与 Inline 行内模式**：继续依托 Shione 既有私聊极速流、群统一流与 Mini App。
- **不做自动化订阅托管与定时巡检生态**：不引入持久化订阅源定时拉取、定时测活推送与托管订阅生成。
- **不引入非上游小众私有代理协议或魔改内核**：继续坚守上游 MetaCubeX Mihomo 内核，不引入小众私有代理协议魔改。

## 来源

- 用户原始需求、报错截图（[cliora-paste-20261217-205529-960.png](file:///srv/project/Shione/.cliora/uploads/cliora-paste-20261217-205529-960.png)，支持 R1、R3）及 4 轮澄清与无人值守研发/发布授权（2026-12-17，支持 R1–R8）。
- 参考上游 `https://github.com/koipy-org/koipy`（`utils/src/miaospeed/{types.rs,signature.rs,reverse.rs,reverse_pool.rs}`、`bot/src/miaospeed/{request.rs,results.rs,health.rs,client.rs}`、`bot/src/backend/geo.rs`、`resources/config.example.yaml`，支持 R1、R2、R4、R5、R6）。
- Shione 当前源码基线（`v0.18.2` / HEAD `9e3ec17`：`internal/compat/{protocol.go,mapping.go,slave.go,slave_executor.go,slave_reverse.go,server.go,executor.go}`、`internal/control/{koipy_slaves.go,drafts.go,service.go,dispatch.go,health_probe.go,preferences.go,speed.go}`、`internal/engine/{catalog.go,script.go}`、`internal/telegram/{bot.go,koipy_commands.go}`、`cmd/shione-agent/main.go`，支持 R1–R7）。

## 非阻塞未知

- **个别内置网络检测在外部 MiaoSpeed GojaJS 沙箱的原语边界**：`network.ssh22`、`network.dns` 在外部 MiaoSpeed GojaJS 沙箱中是否具备裸 TCP/DNS 能力（或需通过 HTTP 接口替代）将在 01 调研与 02 技术方案阶段核实；若目标版 MiaoSpeed 沙箱无对应原语，则将对应项明确标为不支持并自动走 R3 降级逻辑，不阻塞 R1–R7 整体验收。
- **反连原版 `koipy` 的真实线上端到端回归**：开发与测试环境可通过严格对齐 `koipy-org/koipy` 协议的双向环回/集成测试验证正向 WSS 与反向 `msr-v1` 全流程（含控制链、会话池、`scale`、心跳、脚本与双栈拓扑），真实闭源/激活版 `koipy` 生产实例的最终核对在交付报告中按既定限制项如实记录。
