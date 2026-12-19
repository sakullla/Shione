import { getLang, getLocale, hasTranslation, t } from "../i18n/index.ts";

const BUILTIN_ITEM_LABELS: Record<string, string> = {
  "node.kernel": "内核版本",
  "latency.tcp": "TCP 延迟",
  "connectivity.http": "HTTP 时延",
  "latency.http": "HTTP 时延",
  "latency.loss": "RTT 丢包率",
  "bandwidth.download": "下载速度",
  "bandwidth.upload": "上传速度",
  "bandwidth.tls_verify": "测速 TLS 证书",
  "topology.entry_ip": "后端公网出口",
  "topology.node_entry": "节点入口解析",
  "topology.exit_ip": "出口 IP 与地区",
  "topology.exit_v4": "IPv4 出口",
  "topology.exit_v6": "IPv6 出口",
  "network.udp": "UDP 类型",
  "network.dns": "DNS 地区",
  "network.ip_risk": "IP 风险",
  "network.speed_hijack": "测速劫持",
  "network.ssh22": "SSH 22 端口",
  "service.youtube": "YouTube",
  "service.disney": "Disney+",
  "service.chatgpt": "ChatGPT",
  "service.openai": "OpenAI",
  "service.netflix": "Netflix",
  "service.tiktok": "TikTok",
  "service.wikipedia": "Wikipedia",
  "service.claude": "Claude",
  "service.bilibili": "Bilibili",
  "service.copilot": "Copilot",
  "service.spotify": "Spotify",
  "service.viu": "Viu",
};

export function extractUnavailableItems(
  data?: Record<string, unknown>
): string[] {
  const details = data?.details;
  const rawList: unknown[] = Array.isArray(details)
    ? details
    : details &&
        typeof details === "object" &&
        Array.isArray((details as Record<string, unknown>).unavailable)
      ? ((details as Record<string, unknown>).unavailable as unknown[])
      : [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const entry of rawList) {
    const id = String(entry || "").trim();
    if (id && !seen.has(id)) {
      seen.add(id);
      out.push(id);
    }
  }
  return out;
}

export function formatItemLabel(
  id: string,
  catalogLabels?: ReadonlyMap<string, string> | Record<string, string>
): string {
  const clean = String(id || "").trim();
  if (!clean) return "";
  if (catalogLabels) {
    const mapped =
      catalogLabels instanceof Map
        ? catalogLabels.get(clean)
        : (catalogLabels as Record<string, string>)[clean];
    if (mapped) return mapped;
  }
  const zhKey = BUILTIN_ITEM_LABELS[clean];
  if (zhKey) return t(zhKey);
  if (clean.startsWith("service.")) {
    const svc = clean.slice("service.".length);
    return svc ? svc.charAt(0).toUpperCase() + svc.slice(1) : clean;
  }
  if (clean.startsWith("custom.")) {
    return t("自定义探测「{0}」", clean.slice("custom.".length));
  }
  if (clean.startsWith("script.")) {
    return t("扩展脚本「{0}」", clean.slice("script.".length));
  }
  return clean;
}

export function formatUnavailableItemsMessage(
  itemIds: readonly string[],
  catalogLabels?: ReadonlyMap<string, string> | Record<string, string>
): string {
  if (!itemIds.length) {
    return t(
      "所选检测项在当前测速后端上均不可用，请调整检测项或切换测速后端后重试。"
    );
  }
  const sep = getLang() === "en" ? ", " : "、";
  const labels = itemIds
    .map((id) => formatItemLabel(id, catalogLabels))
    .join(sep);
  return t(
    "所选检测项在当前测速后端上不可用：{0}。请调整检测项或切换测速后端后重试。",
    labels
  );
}

export class ApiError extends Error {
  status: number;
  code?: string;
  data?: Record<string, unknown>;

  constructor(
    message: string,
    status: number,
    data?: Record<string, unknown>
  ) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = typeof data?.code === "string" ? data.code : undefined;
    this.data = data;
  }
}

let csrfToken = "";
let hasActiveAccount = false;

export function setApiSession(csrf: string, active: boolean): void {
  csrfToken = csrf;
  hasActiveAccount = active;
}

export function friendlyMessage(
  rawMessage: string,
  data?: Record<string, unknown>
): string {
  const message = String(rawMessage || "").trim();
  const code = typeof data?.code === "string" ? data.code : "";
  const details = (
    data?.details && typeof data.details === "object" && !Array.isArray(data.details)
      ? data.details
      : {}
  ) as Record<string, unknown>;

  if (code === "bgp_unavailable") return t("暂时无法获取 BGP 数据，请稍后重试。");
  if (message === "invalid miaospeed registration link") return t("链接无效，请检查地址、端口和令牌。");
  if (code === "item_not_available") {
    return formatUnavailableItemsMessage(extractUnavailableItems(data));
  }

  if (code === "rate_limited") {
    const retry = Math.max(
      0,
      Math.ceil(Number(details.retry_after_seconds || 0))
    );
    const scope = String(details.scope || "");
    if (scope === "group") {
      return retry > 0
        ? t("本群提交过于频繁，请 {0} 秒后重试。", retry)
        : t("本群提交过于频繁，请稍后重试。");
    }
    return retry > 0
      ? t("提交过于频繁，请 {0} 秒后重试。", retry)
      : t("提交过于频繁，请稍后重试。");
  }

  if (code === "quota_exceeded" && details) {
    const resMap: Record<string, string> = {
      tasks: t("月任务数"),
      download: t("月下载流量"),
      upload: t("月上传流量"),
    };
    const resLabel = resMap[String(details.resource || "")] || t("配额");
    if (details.backend_name) {
      return t(
        "测速后端「{0}」的{1}额度不足，请调整测试范围或联系管理员。",
        String(details.backend_name),
        resLabel
      );
    }
    return t("当前空间的{0}额度不足，请调整测试范围或联系管理员。", resLabel);
  }

  if (details && typeof details.max_concurrency === "number") {
    if (details.backend_name) {
      return t(
        "并发数 {0} 超过测速后端「{1}」的上限 {2}。",
        Number(details.requested || 0),
        String(details.backend_name),
        details.max_concurrency
      );
    }
    return t(
      "并发数 {0} 超过当前策略上限 {1}。",
      Number(details.requested || 0),
      details.max_concurrency
    );
  }

  if (details && (details.kind === "threads" || typeof details.max_threads === "number")) {
    const reqThreads = Number(
      details.requested_threads ?? details.requested ?? 0
    );
    const dir =
      details.direction === "upload" ? t("上传测速") : t("下载测速");
    return t(
      "{0}线程数 {1} 超过测速后端「{2}」的上限 {3}。",
      dir,
      reqThreads,
      String(details.backend_name || ""),
      Number(details.max_threads || 0)
    );
  }

  if (details && typeof details.max_seconds === "number") {
    const reqSec = Number(
      details.requested_seconds ?? details.requested ?? 0
    );
    const dir =
      details.direction === "upload" ? t("上传测速") : t("下载测速");
    return t(
      "{0}时长 {1} 秒超过测速后端「{2}」的上限 {3} 秒。",
      dir,
      reqSec,
      String(details.backend_name || ""),
      details.max_seconds
    );
  }

  if (details && typeof details.max_backends === "number") {
    return t(
      "单次测试最多同时选择 {0} 个测速后端。",
      details.max_backends
    );
  }

  if (/select at least one .*backend|backend selection required/i.test(message)) {
    return t("请先选择至少 1 个在线测速后端。");
  }

  if (/content_unparsable/i.test(message)) {
    return t("无法识别此订阅或节点内容，请确认格式正确后重试。");
  }
  if (/no (?:valid|usable) nodes/i.test(message)) {
    return t("未解析出可用节点，请检查输入内容或筛选条件。");
  }
  if (message === "account already bound to Telegram") {
    return t("当前账号已绑定 Telegram，请先解绑后再操作。");
  }
  if (message === "telegram identity already bound to another account") {
    return t("该 Telegram 身份已绑定到其他账号。");
  }
  if (message === "account roles conflict") {
    return t("账号角色与该 Telegram 身份冲突，无法绑定。");
  }
  if (message === "binding challenge expired or belongs to another user") {
    return t("绑定码已过期或不属于当前账号，请重新生成绑定码。");
  }
  if (message === "binding requires both confirmations") {
    return t("请先在 Telegram 机器人中发送绑定码完成确认。");
  }
  if (message === "invalid Telegram user") {
    return t("请输入有效的数字 Telegram ID。");
  }
  if (message === "no removable binding") {
    return t("当前没有可解绑的 Telegram 绑定。");
  }
  if (message === "review diagnostic settings in node details before retesting") {
    return t("请在节点详情中核对当前分段、目标和开销，再开始诊断。");
  }
  if (message === "no authorized entry") {
    return t(
      "当前测速后端尚未配置授权入口 IP 白名单，无法执行路由诊断（MTR / Traceroute）。请联系管理员在测速后端设置中添加允许的入口 IP。"
    );
  }
  if (message === "entry not authorized for diagnostics") {
    return t(
      "所选节点的入口地址未在当前测速后端的授权入口 IP 白名单中，无法执行路由诊断。请筛选已授权节点，或联系管理员在测速后端设置中添加对应入口 IP。"
    );
  }
  if (message === "entry could not be confirmed") {
    return t(
      "无法确认所选节点的入口 IP（域名解析失败或无法校验），无法执行路由诊断。请检查节点地址后重试。"
    );
  }
  if (message === "diagnostic unavailable or node limit exceeded") {
    return t(
      "当前诊断不可用，或所选节点数超过了后端允许的诊断上限。请减少节点数量后重试。"
    );
  }
  if (message === "diagnostics unavailable on selected backend") {
    return t("所选测速后端未开启或不支持高级诊断，请切换后端或先在管理后台开启。");
  }
  if (message === "select download or upload for loaded latency") {
    return t("负载延迟测试需要同时包含下载测速或上传测速项目，请勾选后重试。");
  }
  if (message === "required diagnostic item unavailable") {
    return t("所选诊断所需的底层检测项在当前测速后端上不可用，请切换后端或诊断模式。");
  }
  if (message === "exit probe unavailable") {
    return t("当前测速后端未配置可用的出口探针或出口目标，无法执行出口段诊断。");
  }
  if (message === "entry MTR unavailable") {
    return t("当前测速后端的入口段 MTR 不可用，请检查后端运行环境或探测协议设置。");
  }
  if (message === "diagnostic settings changed; refresh and confirm again") {
    return t("后端诊断配置已变更，请刷新后重新预览并确认。");
  }
  if (message === "diagnostic needs a retained node snapshot") {
    return t("该任务未留存节点快照（零存留或已过期），无法直接发起诊断复测。");
  }
  if (message === "choose diagnostics explicitly for each task") {
    return t("高级诊断不支持保存为默认规则，请在每次测试时单独选择。");
  }
  if (message === "diagnostic entry must be a canonical authorized public address of the selected family") {
    return t("授权入口 IP 必须是与所选地址族一致的标准公网 IP 地址。");
  }
  if (message === "invalid diagnostic address family, protocol or port") {
    return t("诊断地址族、协议或端口无效（TCP/UDP 协议需填写 1–65535 端口）。");
  }
  if (message === "diagnostic limits out of range") {
    return t("诊断参数超出允许范围，请检查轮数、跳数、超时、节点上限与并发设置。");
  }
  if (message === "too many diagnostic entries") {
    return t("授权入口 IP 数量不能超过 256 个。");
  }
  if (message === "invalid probe or target alias") {
    return t("探针或目标别名格式无效，需以字母开头，仅含字母、数字、下划线或连字符。");
  }
  if (message === "select an exit probe backend for the exit destination") {
    return t("请先选择一个出口探测后端（Agent）。");
  }
  if (message === "exit destination must be a canonical public address of the selected family") {
    return t("出口探测目标必须是与当前地址族一致的标准公网 IP 地址。");
  }
  if (message === "selected exit probe backend does not exist") {
    return t("所选出口探测后端不存在，请刷新后重新选择。");
  }
  if (message === "selected exit probe backend does not support diagnostics") {
    return t("所选后端不支持原生高级诊断，请选择 Shione 原生后端或 Agent。");
  }
  if (message === "no failed nodes to retest") {
    return t("本次任务没有可复测的失败节点。");
  }
  if (message === "task snapshot is not retained and cannot be retested") {
    return t("该任务节点快照未留存（零存留或已清理），无法复测。");
  }
  if (message === "task node snapshots are not available for retest") {
    return t("该任务缺少可复测的节点快照，请发起新测试。");
  }
  if (message === "only the initiator can reuse this private input") {
    return t("只有原任务发起人才能复测此任务。");
  }
  if (message === "only the task initiator can export node configurations") {
    return t("仅任务发起人本人可导出原始节点配置。");
  }
  if (message === "zero-retention task does not retain node snapshots for export") {
    return t("零存留任务未留存原始节点快照，无法导出配置。");
  }
  if (message === "task node snapshots are not available for export") {
    return t("该任务的原始节点快照已清理或不可用，无法导出配置。");
  }
  if (message === "no nodes match the current export filters") {
    return t("当前筛选条件下没有匹配的节点，请放宽条件后重试。");
  }
  if (message === "built-in scripts cannot be deleted; disable it instead") {
    return t("内置脚本无法删除，如需停用请关闭启用开关。");
  }
  if (/retention days must be/i.test(message)) {
    return t("留存天数需为 -1（永久）、0（零存留）或 1–3650 之间的整数。");
  }
  if (message === "current password is incorrect") {
    return t("当前密码不正确，请核对后重试。");
  }
  if (message === "cannot demote the last instance administrator") {
    return t("至少需要保留一位实例管理员。");
  }
  if (message === "active task cannot be deleted; cancel it first") {
    return t("进行中的任务无法直接删除，请先取消任务。");
  }
  if (message === "instance is already initialized") {
    return t("实例已完成初始化，请直接登录。");
  }
  if (message === "login name already in use") {
    return t("该登录名已被使用，请更换。");
  }
  if (/password must be between/i.test(message)) {
    return t("密码长度需至少 8 位。");
  }
  if (/invalid Sub-Store URL/i.test(message)) {
    return t("Sub-Store 地址格式无效，需以 http:// 或 https:// 开头。");
  }
  if (/compat listen address is required/i.test(message)) {
    return t("启用兼容入口时请填写监听地址（如 0.0.0.0:9443）。");
  }
  if (/compat token is required/i.test(message)) {
    return t("启用兼容入口时请设置共享 Token。");
  }
  if (/koipy backend id is required/i.test(message)) {
    return t("请填写 Koipy 节点 ID。");
  }
  if (/token is required for koipy slave/i.test(message)) {
    return t("请填写 Koipy 节点连接 Token。");
  }
  if (/forward koipy slave requires an address/i.test(message)) {
    return t("正向直连 Koipy 节点需要填写地址（host:port）。");
  }
  if (/configured via koipy_config and is read-only/i.test(message)) {
    return t("该 Koipy 节点来自静态配置文件，为只读状态。");
  }
  if (/api_version must be between/i.test(message)) {
    return t("API 版本需在 0 至 3 之间。");
  }
  if (/reverse path .* conflicts/i.test(message)) {
    return t("反向回连路径与其他节点冲突，请更换路径或节点 ID。");
  }
  if (/slave proxy URL|invalid proxy URL/i.test(message)) {
    return t("代理地址格式无效，需使用 http:// 或 https:// 协议并包含主机名。");
  }
  if (/mTLS requires forward TLS/i.test(message)) {
    return t("启用 mTLS 需要同时开启正向 TLS 并提供客户端证书与私钥 PEM。");
  }
  if (/invalid speed_files URL/i.test(message)) {
    return t("测速文件池 URL 格式无效，需以 http:// 或 https:// 开头。");
  }
  if (/pool_size must be between/i.test(message)) {
    return t("反向连接池大小需在 0 至 16 之间。");
  }
  if (/^speed_unit:/i.test(message)) {
    return t("速度单位仅支持 MB/s 或 Mbps。");
  }
  if (/^style:/i.test(message)) {
    return t("报告风格仅支持现代热力、经典饱满或克制极简。");
  }
  if (/^single_node_view:/i.test(message)) {
    return t("单节点视图仅支持详单卡片或紧凑表格。");
  }
  if (/^latency_color:/i.test(message)) {
    return t("延迟单一色谱参数无效。");
  }
  if (/^speed_color:/i.test(message)) {
    return t("速度单一色谱参数无效。");
  }
  if (/^scale_tiers:/i.test(message)) {
    return t("色阶档位仅支持 7 档标准或 9 档精细。");
  }
  if (/compat reverse target.*requires a token/i.test(message)) {
    return t("启用反向回连目标时请填写连接 Token。");
  }
  if (/compat reverse target.*invalid CA certificate PEM/i.test(message)) {
    return t("反向回连目标的 CA 证书 PEM 格式无效。");
  }
  if (/duplicate compat reverse target id/i.test(message)) {
    return t("反向回连目标 ID 重复，请使用唯一 ID。");
  }
  if (/reverse target URL/i.test(message)) {
    return t("反向回连目标地址无效，需以 ws:// 或 wss:// 开头并包含主机名。");
  }
  if (/backend id .* already exists/i.test(message)) {
    return t("该测速后端 ID 已存在，请更换其他 ID。");
  }
  if (/already belongs to a .* backend/i.test(message)) {
    return t("该 ID 已被其他类型的测速后端占用，请更换其他 ID。");
  }
  if (message === "zero-retention tasks cannot be shared") {
    return t("零存留任务不支持创建公开分享链接。");
  }
  if (message === "public sharing is disabled for this group") {
    return t("本群尚未开启公开分享开关，请联系群管理员在群空间管理中启用。");
  }
  if (
    message ===
    "only the task initiator or an administrator can manage share links"
  ) {
    return t("仅任务发起人或实例管理员可管理分享链接。");
  }
  if (message === "maximum number of active API tokens reached") {
    return t("有效 API Token 数量已达上限，请先吊销不再使用的 Token。");
  }
  if (message === "token name is required") {
    return t("请填写 API Token 名称。");
  }
  if (
    /^(?:probe\[\d+\][^:]*:|id:|name:|url:|method:|headers:|timeout_seconds:|single_timeout_seconds:|script_timeout_seconds:|concurrency:|(?:restricted|full|partial)(?:\.[a-z_]+|_url_regex)?:|partial_label:|region_regex:|region_source:|match:|scale:|theme:|sort_by:|page_size:|title:|brand:|footer:|watermark_text:|watermark_opacity:|color_preset:|latency_color:|speed_color:|scale_tiers:|latency_thresholds|speed_thresholds|invalid (?:report defaults|report preferences|group report preferences|report query):)/i.test(
      message
    )
  ) {
    return message;
  }
  return "";
}

export async function api<T = unknown>(
  path: string,
  opts: {
    method?: string;
    body?: unknown;
    signal?: AbortSignal;
  } = {}
): Promise<T> {
  const method = opts.method || "GET";
  const headers: Record<string, string> = {
    Accept: "application/json",
    "Accept-Language": getLocale(),
  };
  if (opts.body !== undefined) {
    headers["Content-Type"] = "application/json";
  }
  if (method !== "GET" && csrfToken) {
    headers["X-CSRF-Token"] = csrfToken;
  }

  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers,
      body: opts.body === undefined ? undefined : JSON.stringify(opts.body),
      credentials: "same-origin",
      cache: "no-store",
      signal: opts.signal,
    });
  } catch (err) {
    if (err instanceof DOMException && err.name === "AbortError") throw err;
    throw new ApiError(t("暂时无法连接工作台，请检查网络后重试。"), 0);
  }

  let data: Record<string, unknown> = {};
  try {
    data = (await res.json()) as Record<string, unknown>;
  } catch {
    // non-json response
  }

  if (!res.ok) {
    if (res.status === 429) {
      const retryHeader = Number(res.headers.get("Retry-After") || 0);
      if (typeof data.code !== "string") {
        data.code = "rate_limited";
      }
      if (retryHeader > 0) {
        const curDetails =
          data.details && typeof data.details === "object"
            ? (data.details as Record<string, unknown>)
            : {};
        if (!curDetails.retry_after_seconds) {
          data.details = {
            ...curDetails,
            retry_after_seconds: Math.ceil(retryHeader),
          };
        }
      }
    }
    const statusMsgs: Record<number, string> = {
      401: "会话已失效，请重新登录。",
      403: "当前账号没有此操作的权限。",
      404: "此记录不存在或已不可访问。",
      409: "内容已变更，请重新预览并确认。",
      429: "提交过于频繁，请稍后重试。",
    };
    const rawMsg = typeof data.error === "string" ? data.error : "";
    const friendly = friendlyMessage(rawMsg, data);
    const hasUsefulCN =
      /[\u3400-\u9fff]/.test(rawMsg) &&
      !/(?:task|draft|acct|rule)_[0-9a-f]{8}/i.test(rawMsg);

    let detail =
      friendly ||
      (statusMsgs[res.status] ? t(statusMsgs[res.status]) : "");
    if (!friendly && hasUsefulCN && res.status < 500) {
      detail = hasTranslation(rawMsg) ? t(rawMsg) : rawMsg;
    } else if (!detail) {
      detail =
        res.status >= 500
          ? t("工作台暂时没有响应，请稍后重试。")
          : rawMsg || t("未能完成操作，请检查填写的内容后重试。");
    }

    if (
      res.status === 401 &&
      hasActiveAccount &&
      path !== "/v1/auth/mini-app"
    ) {
      window.dispatchEvent(new Event("tide-expired"));
    }
    throw new ApiError(detail, res.status, data);
  }

  return data as T;
}

export const apiPost = <T = unknown>(path: string, body: unknown = {}) =>
  api<T>(path, { method: "POST", body });

export const apiPut = <T = unknown>(path: string, body: unknown) =>
  api<T>(path, { method: "PUT", body });

export const apiDel = <T = unknown>(path: string) =>
  api<T>(path, { method: "DELETE" });
