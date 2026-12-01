# 汐音 Shione · UI/UX 改版与测试报告

日期：2026-12-02　范围：Web 工作台（`internal/web`）、Telegram 机器人（`internal/telegram`）、PNG 报告图（`internal/report`）

截图目录：`before/`（改版前）、`after/`（改版后）。Telegram 细节见 [telegram-redesign.md](telegram-redesign.md)。

---

## 1. 发现的问题

| # | 问题 | 影响 |
|---|---|---|
| 1 | 单一深青配色，大块灰白卡片，无层次与强调色 | 视觉单调、"丑"，重点不突出 |
| 2 | 大量说明性段落、术语与中英混杂（如 `task_failed`、`10/10 TCP dials…`） | 阅读负担重，非技术用户看不懂 |
| 3 | 页面切换整页空白，没有骨架/加载态；错误页只有一行文字 | 感觉卡顿，出错后无路可走 |
| 4 | 新建测试向导选项平铺、无分组无配色，主按钮淹没在长表单底部 | 操作路径长，容易漏看 |
| 5 | 报告页指标挤在一张宽表，移动端横向溢出 | 手机上几乎不可读 |
| 6 | 无深色模式，无国际化，Telegram Mini App 不跟随主题 | 夜间刺眼；英文用户无法使用 |
| 7 | Telegram 每次点按钮都发新消息刷屏，文案冗长，状态无颜色区分 | 群聊被淹没，一眼看不出成败 |
| 8 | PNG 报告纯色块、吉祥物带方形底色、失败只给错误码 | 分享出去观感差，信息难读 |

## 2. 改动概览

### 2.1 设计系统（`assets/workspace.css` 重写）
- **主题色**：靛蓝 → 紫 → 青渐变（`#6366f1 → #8b5cf6 → #06b6d4`），夜色 `#11132a`；成功/警告/失败语义色独立。
- **多配色**：`data-color="blue|violet|teal|cyan|orange|pink|green|slate|red"`，每个导航项、统计卡、检测类别各有专属色块图标（`.chip-icon`），避免单调。
- **组件**：玻璃质感侧栏/顶栏、统计卡色斑、状态徽章（带呼吸点）、额度进度条、骨架屏、带图标可关闭的 Toast、折叠卡、拖拽上传区、分段选择器、步骤条、吸底操作栏。
- **深色模式**：`html[data-theme=dark]`，跟随 系统 / Telegram / 手动切换（顶栏月亮按钮，记忆在 localStorage）。
- **移动端**：底部导航 + "更多"弹出菜单；表格自动变为卡片；尊重 `prefers-reduced-motion`。

### 2.2 交互与流程（`app.js / ui.js / wizard.js / reports.js / settings.js`）
- 页面切换显示骨架屏；错误页给出"重试 / 返回"。
- 登录：密码显隐切换、提交中状态、出错自动选中密码。
- 向导：三步步骤条；检测项按类别分组上色；后端用选项卡片显示在线状态；主按钮吸底，Telegram 内由原生 MainButton 承担。
- 报告：顶部 4 张统计卡、测速大数字 + 分段柱、失败原因翻译为可读中文（"10/10 次经节点 TCP 连接失败（目标拒绝连接）"），原文可展开；PNG/JSON 一键下载；与历史任务对比。
- 首页：进行中任务实时轮询、额度与后端一览；历史页筛选带计数、"显示更多"、清空筛选空状态。
- 删除大段说明文字，只保留必要的一行提示。
- 可访问名称保持不变（图标均 `aria-hidden`），原有浏览器测试无需改断言。

### 2.3 国际化
- 新增 `assets/i18n.js`（中文为键、英文词典 427 条）与 `assets/theme.js`（首帧前确定语言与主题，避免闪烁）。
- 语言优先级：手动选择 → Telegram 用户语言 → 浏览器语言；顶栏 `EN / 中文` 一键切换。
- `api()` 发送 `Accept-Language`；服务器错误信息有译文时自动翻译。
- `testdata/i18n-check.cjs`：扫描所有 `t("…")` 调用，缺译文即失败（当前 **0 / 427 缺失**）。
- Telegram 机器人同样按用户 `language_code` 中英切换，并注册英文命令菜单（见 telegram-redesign.md）。

### 2.4 Telegram Mini App 适配
- 跟随 `colorScheme` 与 `themeChanged`，同步 header / background / bottom bar 颜色。
- 页面中带 `data-main` 的主按钮映射为 Telegram MainButton（MutationObserver 同步文字、禁用、加载态），网页内按钮自动隐藏。
- 触觉反馈 `HapticFeedback`。

### 2.5 Telegram 机器人（重做）
- **单张活卡片**：按钮回调原地编辑被点的消息，编辑失败回落为新消息；进度卡不被覆盖。
- **文案精简**：纯文本、"键　值"对齐、每行最多一个 emoji，删除冗长说明。
- **彩色语义标记**：后端 🟢在线 / 🟡受限 / 🔴离线；结果 ✅ / ⚠️ / ❌ / ⏹；类别 🔵连通性 / 🩵带宽 / 🟣拓扑 / 🟠服务 / 🟤脚本。
- 进度卡带进度条；群内摘要不暴露节点名与任务 ID；保留"📱 在工作台继续"Mini App 按钮。
- 中英双语，`TestEnglishCatalogCoversSources` 保证新增文案必有英文。

### 2.6 PNG 报告图（`internal/report`）
- 页眉改为与 Web 一致的夜色渐变 + 品牌色条，任务状态以彩色胶囊显示。
- 吉祥物/图标去除方形底色（边缘连通区域抠图，保留内部描边）。
- 圆角卡片、指标前加状态色点；延迟按 <200 ms 绿 / <500 ms 黄 / 其余橙着色。
- 矩阵单元格改为柔和圆角色块，失败单元格红字；成功率按 ≥80% 绿 / ≥50% 黄 / 其余红。
- 拓扑页改为浅色分节标题 + 渐变分隔线。
- 失败说明只显示可读信息，不再前置错误码 `task_failed`。
- 新增 `TestRenderSamples`（`TIDEECHO_REPORT_SAMPLES=<dir>` 时生成样例图）。

## 3. 改版前后对比

| 场景 | 改版前 | 改版后 |
|---|---|---|
| 登录 | ![](before/01-login.png) | ![](after/01-login.png) |
| 登录失败 | ![](before/01b-login-error.png) | ![](after/01b-login-error.png) |
| 首页（空） | ![](before/02-home-empty.png) | ![](after/02-home-empty.png) |
| 导入节点 | ![](before/03-new-import.png) | ![](after/03-new-import.png) |
| 检测条件 | ![](before/04-new-options.png) | ![](after/04-new-options.png) |
| 提交确认 | ![](before/05-new-confirm.png) | ![](after/05-new-confirm.png) |
| 任务进度 | ![](before/06-task-progress.png) | ![](after/06-task-progress.png) |
| 单节点报告 | ![](before/07-report-single.png) | ![](after/07-report-single.png) |
| 多节点报告 | ![](before/08-report-multi.png) | ![](after/08-report-multi.png) |
| 首页 | ![](before/09-home.png) | ![](after/09-home.png) |
| 任务历史 | ![](before/10-history.png) | ![](after/10-history.png) |
| 常用规则（空） | ![](before/11-rules-empty.png) | ![](after/11-rules-empty.png) |
| 资源用量 | ![](before/12-usage.png) | ![](after/12-usage.png) |
| 账号设置 | ![](before/13-account.png) | ![](after/13-account.png) |
| 实例管理 | ![](before/14-admin.png) | ![](after/14-admin.png) |
| 错误页 | ![](before/15-error.png) | ![](after/15-error.png) |
| 移动·登录 | ![](before/m01-login.png) | ![](after/m01-login.png) |
| 移动·首页 | ![](before/m02-home.png) | ![](after/m02-home.png) |
| 移动·导入 | ![](before/m03-new-import.png) | ![](after/m03-new-import.png) |
| 移动·条件 | ![](before/m04-new-options.png) | ![](after/m04-new-options.png) |
| 移动·多节点报告 | ![](before/m05-report.png) | ![](after/m05-report.png) |
| 移动·单节点报告 | ![](before/m06-report-single.png) | ![](after/m06-report-single.png) |
| 移动·历史 | ![](before/m07-history.png) | ![](after/m07-history.png) |
| 移动·更多菜单 | ![](before/m08-more-menu.png) | ![](after/m08-more-menu.png) |
| PNG·单节点测速 | ![](before/png-single-speed.png) | ![](after/png-single-speed.png) |
| PNG·单节点失败 | ![](before/png-single-fail.png) | ![](after/png-single-fail.png) |
| PNG·延迟矩阵 | ![](before/png-matrix-latency.png) | ![](after/png-matrix-latency.png) |
| PNG·解锁矩阵 | ![](before/png-matrix-unlock.png) | ![](after/png-matrix-unlock.png) |
| PNG·拓扑 | ![](before/png-topology.png) | ![](after/png-topology.png) |

新增（改版前不存在）：
- 深色模式：`after/dark-*.png`、`after/m09-home-dark.png`、`after/m10-report-dark.png`
- 英文界面：`after/en-*.png`
- 真实任务 PNG：`after/png-single-node.png`、`after/png-multi-node.png`

## 4. 测试

| 命令 | 结果 |
|---|---|
| `go build ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test ./... -count=1` | 全部通过（compat、control、engine、importer、integration、model、netinfo、nodes、report、telegram、web、worker） |
| `TIDEECHO_PLAYWRIGHT_CORE=… go test ./internal/web/ -run TestWorkspaceInBrowser` | 通过（真实 Chromium 端到端：登录、导入、测试、报告、历史、移动端，含 `zh-CN` locale） |
| `TIDEECHO_PLAYWRIGHT_CORE=… TIDEECHO_SCREENSHOT_DIR=docs/ui-review/after go test ./internal/web/ -run TestWorkspaceScreens` | 通过，生成浅色/深色/英文/移动端截图 |
| `TIDEECHO_REPORT_SAMPLES=docs/ui-review/after go test ./internal/report/ -run TestRenderSamples` | 通过，生成 PNG 样例 |
| `node --check internal/web/assets/*.js` | 通过 |
| `node internal/web/testdata/i18n-check.cjs` | 缺失 0 / 427 |

测试调整说明：
- `internal/integration/integration_test.go`：3 处断言改为新的 Telegram 文案（"测试预览"、"节点　1 个"、进度卡状态），校验内容不变。
- `internal/telegram/*_test.go`：断言同步新文案；新增原地编辑、返回按钮、编辑失败回落、进度卡不被覆盖、英文卡片等测试。
- `internal/report/report_test.go` 未改，像素断言均通过（`sea` 色同步调整）。
- 改版前 PNG 样例由 HEAD 的临时 `git worktree` 渲染，未改动工作区。

## 5. 已知限制
- 后端生成的部分文本（导入警告、限制原因、任务标题、后端名称）仍为中文；英文模式下已能翻译的服务器消息会自动翻译，其余保留原文。
- PNG 报告仍为中文（报告图会在群内共享，暂不随单个用户语言切换）。
- 截图中的测速数值来自本地回环测试环境，仅作展示。
