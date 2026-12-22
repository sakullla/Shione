package engine

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/nodes"
)

// Version is the native detector version. It is stored on every measurement
// item and reported through the catalog.
const Version = "engine-1"

// R2 categories.
const (
	CategoryConnectivity = "connectivity"
	CategoryBandwidth    = "bandwidth"
	CategoryTopology     = "topology"
	CategoryService      = "service"
	CategoryScript       = "script"
)

// Native item identifiers. These are stable: Telegram, API and the compat
// layer all reference them.
const (
	ItemKernel         = "node.kernel"
	ItemTCPPing        = "latency.tcp"
	ItemHTTP           = "connectivity.http"
	ItemPacketLoss     = "latency.loss"
	ItemDownload       = "bandwidth.download"
	ItemUpload         = "bandwidth.upload"
	ItemEntryIP        = "topology.entry_ip"
	ItemNodeEntry      = "topology.node_entry"
	ItemExitV4         = "topology.exit_v4"
	ItemExitV6         = "topology.exit_v6"
	ItemExitIP         = "topology.exit_ip"
	ItemUDP            = "network.udp"
	ItemDNSRegion      = "network.dns"
	ItemIPRisk         = "network.ip_risk"
	ItemSpeedHijack    = "network.speed_hijack"
	ItemSSH22          = "network.ssh22"
	ItemSpeedTLSVerify = "bandwidth.tls_verify"
)

// Service probe identifiers.
const (
	ServiceYouTube  = "service.youtube"
	ServiceDisney   = "service.disney"
	ServiceChatGPT  = "service.chatgpt"
	ServiceOpenAI   = "service.openai"
	ServiceNetflix  = "service.netflix"
	ServiceTikTok   = "service.tiktok"
	ServiceWiki     = "service.wikipedia"
	ServiceClaude   = "service.claude"
	ServiceBilibili = "service.bilibili"
	ServiceCopilot  = "service.copilot"
	ServiceSpotify  = "service.spotify"
	ServiceViu      = "service.viu"
)

// ItemSpec is the static description of one selectable item. The catalog is
// the single source for R1/R5 selection and for the description shown to
// administrators ("逐项说明检测条件").
type ItemSpec struct {
	TestItem model.TestItem
}

// StoppingCondition returns the documented detection condition.
func (s ItemSpec) StoppingCondition() string { return s.TestItem.Description }

type targetPurpose string

// Target purposes.
const (
	PurposeLatency   targetPurpose = "latency"
	PurposeDownload  targetPurpose = "download"
	PurposeUpload    targetPurpose = "upload"
	PurposeEntryEcho targetPurpose = "entry_echo"
	PurposeExitV4    targetPurpose = "exit_echo_v4"
	PurposeExitV6    targetPurpose = "exit_echo_v6"
	PurposeExitEcho  targetPurpose = "exit_echo"
	PurposeUDPEcho   targetPurpose = "udp_echo"
	PurposeDNS       targetPurpose = "dns"
	PurposeIPRisk    targetPurpose = "ip_risk"
	PurposeSpeedtest targetPurpose = "speedtest"
	PurposeSSH       targetPurpose = "ssh"
	PurposeService   targetPurpose = "service"
)

// nativeItemMeta supplies optional English labels and service groups for the
// stable built-in catalog items without changing their IDs or Chinese labels.
var nativeItemMeta = map[string]struct {
	labelEN string
	group   string
}{
	ItemKernel:         {labelEN: "Kernel"},
	ItemTCPPing:        {labelEN: "TCP Latency"},
	ItemHTTP:           {labelEN: "HTTP Latency"},
	ItemPacketLoss:     {labelEN: "Packet Loss"},
	ItemDownload:       {labelEN: "Download"},
	ItemUpload:         {labelEN: "Upload"},
	ItemExitV4:         {labelEN: "IPv4 Exit"},
	ItemExitV6:         {labelEN: "IPv6 Exit"},
	ItemNodeEntry:      {labelEN: "Entry / ASN"},
	ItemEntryIP:        {labelEN: "Backend IP"},
	ItemExitIP:         {labelEN: "Exit IP"},
	ItemUDP:            {labelEN: "UDP Type"},
	ItemDNSRegion:      {labelEN: "DNS Region"},
	ItemIPRisk:         {labelEN: "IP Risk"},
	ItemSpeedHijack:    {labelEN: "Speed Hijack"},
	ItemSSH22:          {labelEN: "SSH Port 22"},
	ItemSpeedTLSVerify: {labelEN: "Speed TLS"},
	ServiceYouTube:     {labelEN: "YouTube", group: "global"},
	ServiceDisney:      {labelEN: "Disney+", group: "global"},
	ServiceChatGPT:     {labelEN: "ChatGPT", group: "ai"},
	ServiceOpenAI:      {labelEN: "OpenAI", group: "ai"},
	ServiceNetflix:     {labelEN: "Netflix", group: "global"},
	ServiceTikTok:      {labelEN: "TikTok", group: "global"},
	ServiceWiki:        {labelEN: "Wikipedia", group: "global"},
	ServiceClaude:      {labelEN: "Claude", group: "ai"},
	ServiceBilibili:    {labelEN: "Bilibili", group: "asia"},
	ServiceCopilot:     {labelEN: "Copilot", group: "ai"},
	ServiceSpotify:     {labelEN: "Spotify", group: "global"},
	ServiceViu:         {labelEN: "Viu", group: "asia"},
}

func native(itemID, label string, kind model.MetricKind, unit model.Unit, dir model.Direction, category, description string) ItemSpec {
	meta := nativeItemMeta[itemID]
	return ItemSpec{TestItem: model.TestItem{
		ID: itemID, Label: label, LabelEN: meta.labelEN, Kind: kind, Unit: unit, Direction: dir,
		Version: Version, Category: category, Group: meta.group, Description: description,
		Enabled: true,
	}}
}

// nativeSpecs returns the built-in R2 catalog in display order.
func nativeSpecs() []ItemSpec {
	specs := append([]ItemSpec{
		native(ItemKernel, "内核版本", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryConnectivity,
			"报告后端编译使用的 Mihomo 内核版本（模块名、内核版本号、模块版本）；本机信息，成功即测得"),
		native(ItemTCPPing, "TCP 延迟", model.MetricLatency, model.UnitMillisecond, model.DirectionRoundTrip, CategoryConnectivity,
			"经节点对延迟目标新建连接并完成真实线上握手往返（https 目标执行 TLS 握手，http 目标发送最小 HEAD 并读取首字节响应），以单调时钟计时并报告有效样本中位数（P50）；单次超过超时记丢包。成功：至少一次握手完成；失败：节点拨号/握手失败或全部超时"),
		native(ItemHTTP, "HTTP 时延", model.MetricHTTP, model.UnitMillisecond, model.DirectionRoundTrip, CategoryConnectivity,
			"经节点请求延迟目标的 HTTP 地址，逐次记录请求耗时，文本记录最后一次状态码与协议。2xx/3xx 成功；4xx/5xx 记目标限制；请求超时逐次记丢包"),
		native(ItemPacketLoss, "RTT 丢包率", model.MetricPacketLoss, model.UnitPercent, model.DirectionRoundTrip, CategoryConnectivity,
			"丢包率 = 超时次数 / 已尝试次数，分母含超时。复用本次 TCP 延迟或 HTTP 时延的样本；未选择任何延迟项时记未知"),
		native(ItemDownload, "下载速度", model.MetricDownload, model.UnitMegabit, model.DirectionDownload, CategoryBandwidth,
			"经节点下载受控目标，直到总字节上限或时长上限；由单调时钟逐秒采样，报告平均（累计字节/累计时长）、峰值与标准差，单位 Mbps 方向下载"),
		native(ItemUpload, "上传速度", model.MetricUpload, model.UnitMegabit, model.DirectionUpload, CategoryBandwidth,
			"经节点向上传目标发送数据，直到总字节上限或时长上限；逐秒采样，报告平均、峰值与标准差，单位 Mbps 方向上传"),
		native(ItemExitV4, "IPv4 出口", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology, "经节点请求 IPv4 专用回显，并校验返回地址族"),
		native(ItemExitV6, "IPv6 出口", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology, "经节点请求 IPv6 专用回显，并校验返回地址族"),
		native(ItemNodeEntry, "节点入口解析", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology, "从提交的服务器地址或执行后端的 A/AAAA 解析获得候选入口，按本地数据库查询归属"),
		native(ItemEntryIP, "后端公网出口", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology,
			"后端本机直连入口回显服务（不经节点），得到后端所在网络的入口 IP，文本附地区；失败归属检测本身"),
		native(ItemExitIP, "出口 IP 与地区", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology,
			"经节点访问出口回显服务得到出口 IP，文本附地区；IP 在回显地址名单内标记为回显服务地址段（受限）；回显未给出可判定地区时记未知"),
		native(ItemUDP, "UDP 类型", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology,
			"经节点向 STUN 或 UDP 回显目标发起 UDP 探测：STUN 目标按 RFC 5780/3489 判定 NAT 类型（Full Cone / Restricted / Port Restricted / Symmetric / UDP Blocked / 未知）；传统回显目标按署名规则判定；节点不支持 UDP 记不支持"),
		native(ItemDNSRegion, "DNS 地区", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology,
			"经节点以 DNS over UDP 查询 DNS 回显服务器，返回地址按配置表映射地区，以地区文本报告；无映射或解析失败记未知；UDP 不支持时改走 TCP"),
		native(ItemIPRisk, "IP 风险", model.MetricTopology, model.UnitPercent, model.DirectionNone, CategoryTopology,
			"经节点访问 IP 质量/风险查询接口，解析结构化 JSON 多维属性或 0–100 纯数值风险分；接口明确拒绝记受限；响应无法解析记未知"),
		native(ItemSpeedHijack, "测速劫持", model.MetricTopology, model.UnitBoolean, model.DirectionNone, CategoryTopology,
			"经节点与后端直连分别下载同一测速文件的前若干字节并比较：状态码相同而内容不同判劫持（1），相同判 0；后端直连不可用或状态码不同记未知"),
		native(ItemSSH22, "SSH 22 端口", model.MetricTopology, model.UnitBoolean, model.DirectionNone, CategoryTopology,
			"经节点连接 SSH 目标端口并发送 SSH-2.0 标识，收到 KEXINIT 判定可用（1）；连接成功但不是 SSH 服务判 0；经代理的连接失败无法区分节点故障与目标端口拒绝，归节点或目标失败但不判 0；超时记超时"),
		native(ItemSpeedTLSVerify, "测速 TLS 证书", model.MetricTopology, model.UnitText, model.DirectionNone, CategoryTopology,
			"经节点对测速目标 TLS 握手并校验证书链与主机名；标准校验通过记可用；校验或握手失败且该目标为 http 端点时记可用（不经 TLS 传输），否则记受限"),
	}, serviceSpecs()...)
	return specs
}

// StaticSpecs returns every native spec without applying target
// availability. It is the stable catalog used for documentation and for
// target-less submissions (control validates against the full set).
func StaticSpecs() []ItemSpec { return nativeSpecs() }

// matchesSpec reports whether a spec can be executed with the configured
// targets and probes.
func matchesSpec(cfg Config, spec ItemSpec) (bool, string) {
	id := spec.TestItem.ID
	switch id {
	case ItemKernel:
		return true, ""
	case ItemPacketLoss:
		return true, "" // decided by whichever latency item ran
	case ServiceChatGPT, ServiceYouTube, ServiceDisney, ServiceOpenAI, ServiceNetflix, ServiceTikTok,
		ServiceWiki, ServiceClaude, ServiceBilibili, ServiceCopilot, ServiceSpotify, ServiceViu:
		if findServiceTarget(cfg.Targets, id) != nil {
			return true, ""
		}
		return false, "未配置该服务的经节点探测地址"
	}
	prefix := ""
	switch id {
	case ItemDownload:
		prefix = string(PurposeDownload)
	case ItemUpload:
		prefix = string(PurposeUpload)
	case ItemEntryIP:
		prefix = string(PurposeEntryEcho)
	case ItemNodeEntry:
		for _, t := range cfg.Targets {
			if t.Purpose == PurposeExitEcho || t.Purpose == PurposeExitV4 || t.Purpose == PurposeExitV6 {
				return true, ""
			}
		}
		return false, "未配置拓扑检测"
	case ItemExitV4:
		prefix = string(PurposeExitV4)
	case ItemExitV6:
		prefix = string(PurposeExitV6)
	case ItemExitIP:
		prefix = string(PurposeExitEcho)
	case ItemUDP:
		prefix = string(PurposeUDPEcho)
	case ItemDNSRegion:
		prefix = string(PurposeDNS)
	case ItemIPRisk:
		prefix = string(PurposeIPRisk)
	case ItemSpeedHijack, ItemSpeedTLSVerify:
		prefix = string(PurposeSpeedtest)
	case ItemSSH22:
		prefix = string(PurposeSSH)
	case ItemTCPPing, ItemHTTP:
		prefix = string(PurposeLatency)
	}
	if prefix == "" {
		return false, ""
	}
	for _, target := range cfg.Targets {
		if string(target.Purpose) == prefix && target.ValidURL() {
			return true, ""
		}
	}
	return false, "未配置 " + prefix + " 目标"
}

// BuildSelection returns the specs enabled on this backend and the offered
// ItemSelection snapshot for a task. requested lists the user's selection;
// nil means "all enabled". Items that are not available are still recorded in
// the snapshot as disabled with the reason in Description, so reports can
// distinguish "not selected" from "not available".
func (e *Engine) BuildSelection(requested []string) model.ItemSelection {
	selection := model.ItemSelection{}
	found := map[string]bool{}
	add := func(spec ItemSpec, available bool, reason string) {
		item := spec.TestItem
		item.Enabled = item.Enabled && available
		if !available {
			item.Description = item.Description + "（" + reason + "）"
		}
		selection.Offered = append(selection.Offered, item)
		found[item.ID] = true
	}
	for _, spec := range nativeSpecs() {
		ok, reason := matchesSpec(e.Config, spec)
		add(spec, ok, reason)
	}
	for _, probe := range e.Config.CustomProbes {
		if !probe.Enabled || probe.ItemID() == "" {
			continue
		}
		if found[probe.ItemID()] {
			continue
		}
		add(customProbeSpec(probe), true, "")
	}
	for _, script := range e.Scripts {
		if !script.Enabled || script.ItemID == "" {
			continue
		}
		if _, ok := e.registry[script.ID]; !ok {
			continue
		}
		add(scriptSpec(script), true, "")
	}
	// Explicitly requested items that are not part of this backend catalog
	// (e.g. a disabled script or custom probe) are reported as unavailable,
	// never silently dropped; control can then mark them disabled for this task.
	for _, id := range requested {
		if id == "" || found[id] {
			continue
		}
		cat := CategoryScript
		if strings.HasPrefix(id, model.CustomProbeItemPrefix) {
			cat = CategoryService
		}
		item := model.TestItem{ID: id, Label: id, Enabled: false, Category: cat,
			Description: "本后端未注册或未启用该项"}
		selection.Offered = append(selection.Offered, item)
		found[id] = true
	}
	if requested == nil {
		for _, item := range selection.Offered {
			if item.Enabled {
				selection.Selected = append(selection.Selected, item.ID)
			}
		}
		return selection
	}
	// Deduplicate the requested list: a repeated item would otherwise run
	// twice on the same run and share one latencyRecord, corrupting samples.
	seen := map[string]bool{}
	for _, id := range requested {
		if seen[id] {
			continue
		}
		seen[id] = true
		if item, ok := selection.Item(id); ok && item.Enabled {
			selection.Selected = append(selection.Selected, id)
		}
	}
	return selection
}

// Catalog returns the catalog with availability resolved for this backend
// configuration, including enabled scripts.
func (e *Engine) Catalog() []model.TestItem {
	selection := e.BuildSelection(nil)
	items := make([]model.TestItem, len(selection.Offered))
	copy(items, selection.Offered)
	return items
}

// scriptSpec converts an enabled administrator script descriptor into an
// item spec.
func scriptSpec(script model.Script) ItemSpec {
	return ItemSpec{TestItem: model.TestItem{
		ID:          script.ItemID,
		Label:       script.Name,
		Description: script.Description,
		Kind:        model.MetricScript,
		Unit:        model.UnitText,
		Version:     script.Version,
		Category:    CategoryScript,
		ScriptID:    script.ID,
		Enabled:     script.Enabled,
	}}
}

// ValidateTargets checks configured targets and returns the problems found
// without dropping valid targets. Control services call it when an
// administrator saves backend targets and before a task starts.
func ValidateTargets(targets []Target) []error {
	var problems []error
	for _, target := range targets {
		if !target.ValidURL() {
			problems = append(problems, fmt.Errorf("target %q: url is required", target.Purpose))
			continue
		}
		if _, err := url.Parse(target.URL); err != nil {
			problems = append(problems, fmt.Errorf("target %q: %w", target.Purpose, err))
		}
		if err := ValidateTargetHTTPHeader(target.HTTPHeader); err != nil {
			problems = append(problems, fmt.Errorf("target %q: %w", target.Purpose, err))
		}
		if target.Purpose == PurposeDownload || target.Purpose == PurposeUpload {
			if target.SizeBytes < 0 {
				problems = append(problems, fmt.Errorf("target %q: negative size", target.Purpose))
			}
		}
	}
	return problems
}

// ValidateTargetHTTPHeader validates '\n'-delimited "Name: Value" request header
// lines. Carriage returns ('\r') are always rejected to prevent CRLF injection;
// empty/whitespace-only lines are ignored; each non-empty line must use a valid
// HTTP header token name followed by ':' and a control-character-free value.
func ValidateTargetHTTPHeader(raw string) error {
	if raw == "" {
		return nil
	}
	if strings.ContainsRune(raw, '\r') {
		return fmt.Errorf("header contains carriage return")
	}
	for i, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		name, value, ok := strings.Cut(trimmed, ":")
		if !ok {
			return fmt.Errorf("header line %d must be in 'Name: Value' format", i+1)
		}
		if !isValidHeaderName(name) {
			return fmt.Errorf("header line %d has invalid name %q", i+1, name)
		}
		if !isValidHeaderValue(strings.TrimSpace(value)) {
			return fmt.Errorf("header line %d has invalid value", i+1)
		}
	}
	return nil
}

func isValidHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			continue
		}
		switch c {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}

func isValidHeaderValue(val string) bool {
	for i := 0; i < len(val); i++ {
		c := val[i]
		if (c < 0x20 && c != '\t') || c == 0x7f {
			return false
		}
	}
	return true
}

// KernelVersion returns the compiled-in kernel identity for status
// reporting.
func KernelVersion() model.KernelVersion { return nodes.Version() }
