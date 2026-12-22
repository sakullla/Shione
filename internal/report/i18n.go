package report

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/netinfo"
)

const (
	reportTimestampFormat = "2006-01-02 15:04 MST"

	defaultReportTitleZH  = "汐音测试报告"
	defaultReportTitleEN  = "Shione Test Report"
	unlockReportTitleZH   = "汐音 · 服务解锁测试"
	unlockReportTitleEN   = "Shione · Service Unlock"
	topologyReportTitleZH = "汐音 · 节点拓扑分析"
	topologyReportTitleEN = "Shione · Node Topology"
)

func normalizeLang(lang string) string {
	return model.NormalizeReportLang(lang)
}

func isEnglish(lang string) bool {
	return normalizeLang(lang) == model.ReportLangEN
}

type reportLocale struct {
	en bool

	defaultTitle      string
	unlockTitle       string
	topologyTitle     string
	topologySubTitle  string
	listSep           string
	emptyNotice       string
	entryTag          string
	colNode           string
	colProto          string
	colEntryMasked    string
	colEntryCIDR      string
	colMetric         string
	colResult         string
	colAvgDown        string
	colMaxDown        string
	colSeriesDown     string
	colAvgUp          string
	colMaxUp          string
	colSeriesUp       string
	groupBase         string
	groupConnectivity string
	groupBandwidth    string
	groupNetwork      string
	groupUnlock       string
	groupOther        string

	kpiHealthy     string
	kpiIssues      string
	kpiIssueItems  string
	kpiBestLatency string
	kpiPeakDown    string
	kpiPeakUp      string
	kpiFullUnlock  string
	kpiOriginals   string
	kpiNodes       string
	kpiEntries     string
	kpiExits       string

	rateAvail          string
	rateAvailPage      string
	rateSummary        string
	rateSummaryPage    string
	rateUnlock         string
	rateUnlockPage     string
	noSamples          string
	peakLabel          string
	avgLabel           string
	minLabel           string
	dataLabel          string
	jitterLabel        string
	entrySummaryTitle  string
	exitSummaryTitle   string
	flowTitle          string
	flowEntryHeader    string
	flowExitHeader     string
	multiEntryLabel    string
	unassignedEntry    string
	noEntryData        string
	noExitData         string
	topoDiagTitle      string
	unknownRegion      string
	unknownShort       string
	hiddenPlaceholder  string
	missingReason      string
	pendingReason      string
	canceledReason     string
	backendEndedReason string
	kpiPending         string
	kpiCanceled        string
	kpiCompleted       string
	noRate             string
	reportTooLarge     string
	boolTrue           string
	boolFalse          string

	metaVersion    string
	metaBackend    string
	metaTraffic    string
	metaThreads    string
	metaSort       string
	metaElapsed    string
	metaPing       string
	metaFilter     string
	metaTested     string
	pingUnitSuffix string
}

func localeFor(lang string) reportLocale {
	if isEnglish(lang) {
		return reportLocale{
			en: true,

			defaultTitle:      defaultReportTitleEN,
			unlockTitle:       unlockReportTitleEN,
			topologyTitle:     topologyReportTitleEN,
			topologySubTitle:  "Node Topology",
			listSep:           ", ",
			emptyNotice:       "No node measurements recorded",
			entryTag:          "Entry",
			colNode:           "Node",
			colProto:          "Protocol",
			colEntryMasked:    "Entry / ASN",
			colEntryCIDR:      "Entry / ASN / CIDR",
			colMetric:         "Metric",
			colResult:         "Result",
			colAvgDown:        "Avg Down",
			colMaxDown:        "Max Down",
			colSeriesDown:     "Down Series",
			colAvgUp:          "Avg Up",
			colMaxUp:          "Max Up",
			colSeriesUp:       "Up Series",
			groupBase:         "Node",
			groupConnectivity: "Connectivity",
			groupBandwidth:    "Bandwidth",
			groupNetwork:      "Network",
			groupUnlock:       "Unlock",
			groupOther:        "Other",

			kpiHealthy:     "Healthy",
			kpiIssues:      "Affected nodes",
			kpiIssueItems:  "Issues",
			kpiBestLatency: "Best Latency",
			kpiPeakDown:    "Peak Down",
			kpiPeakUp:      "Peak Up",
			kpiFullUnlock:  "Full Unlock",
			kpiOriginals:   "Originals",
			kpiNodes:       "Nodes",
			kpiEntries:     "Entries",
			kpiExits:       "Exits",

			rateAvail:          "Availability",
			rateAvailPage:      "Page Avail.",
			rateSummary:        "Summary",
			rateSummaryPage:    "Page Summary",
			rateUnlock:         "Unlock Rate",
			rateUnlockPage:     "Page Unlock",
			noSamples:          "No samples",
			peakLabel:          "Peak",
			avgLabel:           "AVG",
			minLabel:           "Min",
			dataLabel:          "Transfer",
			jitterLabel:        "Jitter",
			entrySummaryTitle:  "Entry Summary",
			exitSummaryTitle:   "Exit Analysis",
			flowTitle:          "Entry → Exit Flow",
			flowEntryHeader:    "ENTRY GATEWAYS",
			flowExitHeader:     "EXIT DESTINATIONS",
			multiEntryLabel:    "Multi-entry",
			unassignedEntry:    "Unassigned Entry",
			noEntryData:        "No entry data available",
			noExitData:         "No exit data available",
			topoDiagTitle:      "Probe Diagnostics",
			unknownRegion:      "Unknown Region",
			unknownShort:       "Unknown",
			hiddenPlaceholder:  "Hidden",
			missingReason:      "Missing: backend returned no measurement",
			pendingReason:      "Pending: the backend is still running",
			canceledReason:     "Canceled: the task was canceled before this check ran",
			backendEndedReason: "Missing: the backend ended without this result",
			kpiPending:         "Pending",
			kpiCanceled:        "Canceled",
			kpiCompleted:       "Completed",
			noRate:             "—",
			reportTooLarge:     "report too large; reduce node count or set page_size",
			boolTrue:           "Yes",
			boolFalse:          "No",

			metaVersion:    "Version",
			metaBackend:    "Backend",
			metaTraffic:    "Traffic",
			metaThreads:    "Threads",
			metaSort:       "Sort",
			metaElapsed:    "Elapsed",
			metaPing:       "Ping",
			metaFilter:     "Filter",
			metaTested:     "Tested",
			pingUnitSuffix: "",
		}
	}
	return reportLocale{
		en: false,

		defaultTitle:      defaultReportTitleZH,
		unlockTitle:       unlockReportTitleZH,
		topologyTitle:     topologyReportTitleZH,
		topologySubTitle:  "节点拓扑分析",
		listSep:           "、",
		emptyNotice:       "暂无节点观测记录",
		entryTag:          "入口候选",
		colNode:           "节点名称",
		colProto:          "协议",
		colEntryMasked:    "入口地区 / ASN",
		colEntryCIDR:      "入口地区 / ASN / CIDR",
		colMetric:         "检测项目",
		colResult:         "观测结果",
		colAvgDown:        "平均下载",
		colMaxDown:        "最大下载",
		colSeriesDown:     "每秒下载",
		colAvgUp:          "平均上传",
		colMaxUp:          "最大上传",
		colSeriesUp:       "每秒上传",
		groupBase:         "基础",
		groupConnectivity: "连通",
		groupBandwidth:    "带宽",
		groupNetwork:      "网络",
		groupUnlock:       "解锁",
		groupOther:        "扩展",

		kpiHealthy:     "正常",
		kpiIssues:      "异常节点",
		kpiIssueItems:  "异常项",
		kpiBestLatency: "最低延迟",
		kpiPeakDown:    "下载峰值",
		kpiPeakUp:      "上传峰值",
		kpiFullUnlock:  "完整解锁",
		kpiOriginals:   "仅自制",
		kpiNodes:       "节点",
		kpiEntries:     "入口",
		kpiExits:       "出口",

		rateAvail:          "可用率",
		rateAvailPage:      "本页可用率",
		rateSummary:        "汇总",
		rateSummaryPage:    "本页汇总",
		rateUnlock:         "解锁率",
		rateUnlockPage:     "本页解锁率",
		noSamples:          "未记录分段采样",
		peakLabel:          "峰值",
		avgLabel:           "均值",
		minLabel:           "最低",
		dataLabel:          "传输量",
		jitterLabel:        "波动",
		entrySummaryTitle:  "入口汇总",
		exitSummaryTitle:   "出口分析",
		flowTitle:          "入口 → 出口流向",
		flowEntryHeader:    "入口网关",
		flowExitHeader:     "出口分流",
		multiEntryLabel:    "多入口",
		unassignedEntry:    "未归组入口",
		noEntryData:        "未取得入口数据",
		noExitData:         "未取得出口分析数据",
		topoDiagTitle:      "探测异常",
		unknownRegion:      "地区未知",
		unknownShort:       "未知",
		hiddenPlaceholder:  "已隐藏",
		missingReason:      "无结果：后端未返回该项",
		pendingReason:      "等待中：后端仍在执行",
		canceledReason:     "已取消：任务在此项执行前被取消",
		backendEndedReason: "无结果：后端已结束但未返回该项",
		kpiPending:         "等待",
		kpiCanceled:        "已取消",
		kpiCompleted:       "已完成",
		noRate:             "—",
		reportTooLarge:     "报告过大，请减少节点数或指定分页大小",
		boolTrue:           "是",
		boolFalse:          "否",

		metaVersion:    "版本",
		metaBackend:    "后端",
		metaTraffic:    "消耗流量",
		metaThreads:    "线程",
		metaSort:       "排序",
		metaElapsed:    "耗时",
		metaPing:       "Ping",
		metaFilter:     "过滤器",
		metaTested:     "测试时间",
		pingUnitSuffix: "次",
	}
}

func (loc reportLocale) nodeCount(n int) string {
	if loc.en {
		if n == 1 {
			return "1 node"
		}
		return fmt.Sprintf("%d nodes", n)
	}
	return fmt.Sprintf("%d 个节点", n)
}

func (loc reportLocale) totalNodesFooter(n int) string {
	if loc.en {
		if n == 1 {
			return "1 node"
		}
		return fmt.Sprintf("%d nodes", n)
	}
	return fmt.Sprintf("共 %d 节点", n)
}

func (loc reportLocale) backendLabel(names []string) string {
	if len(names) == 0 {
		return ""
	}
	joined := strings.Join(names, loc.listSep)
	if loc.en {
		return "Backend " + joined
	}
	return "后端 " + joined
}

func (loc reportLocale) pageOf(idx, total int) string {
	if loc.en {
		return fmt.Sprintf("Page %d/%d", idx, total)
	}
	return fmt.Sprintf("第 %d/%d 页", idx, total)
}

func (loc reportLocale) samplesCount(n int) string {
	if loc.en {
		if n == 1 {
			return "1 sample"
		}
		return fmt.Sprintf("%d samples", n)
	}
	return fmt.Sprintf("%d 段采样", n)
}

func (loc reportLocale) samplesDuration(sec float64, n int) string {
	if loc.en {
		return fmt.Sprintf("%.2f s · %s", sec, loc.samplesCount(n))
	}
	return fmt.Sprintf("%.2f s · %d 段采样", sec, n)
}

func (loc reportLocale) groupCountTag(n int) string {
	if loc.en {
		if n == 1 {
			return "1 group"
		}
		return fmt.Sprintf("%d groups", n)
	}
	return fmt.Sprintf("%d 组", n)
}

func (loc reportLocale) rowCountTag(n int) string {
	if loc.en {
		if n == 1 {
			return "1 row"
		}
		return fmt.Sprintf("%d rows", n)
	}
	return fmt.Sprintf("%d 条记录", n)
}

func (loc reportLocale) sectionSummaryCount(nodes, exits int) string {
	if loc.en {
		nLbl := fmt.Sprintf("%d nodes", nodes)
		if nodes == 1 {
			nLbl = "1 node"
		}
		eLbl := fmt.Sprintf("%d exits", exits)
		if exits == 1 {
			eLbl = "1 exit"
		}
		return nLbl + " · " + eLbl
	}
	return fmt.Sprintf("%d 节点 · %d 出口", nodes, exits)
}

func (loc reportLocale) flowSummaryTag(entries, exits int) string {
	if loc.en {
		inLbl := fmt.Sprintf("%d entries", entries)
		if entries == 1 {
			inLbl = "1 entry"
		}
		outLbl := fmt.Sprintf("%d exits", exits)
		if exits == 1 {
			outLbl = "1 exit"
		}
		return inLbl + " · " + outLbl
	}
	return fmt.Sprintf("%d 入口 · %d 出口", entries, exits)
}

func (loc reportLocale) flowNodeBadge(nodes int) string {
	if loc.en {
		if nodes == 1 {
			return "1 node"
		}
		return fmt.Sprintf("%d nodes", nodes)
	}
	return fmt.Sprintf("%d 节点", nodes)
}

func (loc reportLocale) topoMeta(nodes, entries, exits int, showCIDR bool) string {
	if loc.en {
		if showCIDR {
			return fmt.Sprintf("%s · %d entry prefixes · %d exit prefixes", loc.nodeCount(nodes), entries, exits)
		}
		return fmt.Sprintf("%s · %d entry groups · %d exit groups", loc.nodeCount(nodes), entries, exits)
	}
	if showCIDR {
		return fmt.Sprintf("%d 个节点 · %d 个入口网段 · %d 个出口网段", nodes, entries, exits)
	}
	return fmt.Sprintf("%d 个节点 · %d 个入口分组 · %d 个出口分组", nodes, entries, exits)
}

func (loc reportLocale) topoSubMeta(entries, exits int, showCIDR bool) string {
	if loc.en {
		if showCIDR {
			return fmt.Sprintf("%d entry prefixes · %d exit prefixes", entries, exits)
		}
		return fmt.Sprintf("%d entry groups · %d exit groups", entries, exits)
	}
	if showCIDR {
		return fmt.Sprintf("%d 个入口网段 · %d 个出口网段", entries, exits)
	}
	return fmt.Sprintf("%d 个入口分组 · %d 个出口分组", entries, exits)
}

func (loc reportLocale) missingStack(family string) string {
	if loc.en {
		return family + " N/A"
	}
	return family + " 未取得"
}

func (loc reportLocale) moreDiag(n int) string {
	if loc.en {
		return fmt.Sprintf("+%d more issues · See node details", n)
	}
	return fmt.Sprintf("另有 %d 条异常未展开 · 查看节点明细", n)
}

// A stable ordinal distinguishes duplicate names and survives truncation.
func reportBackendName(v model.ReportView, id string, backends []string, lang string) string {
	loc := localeFor(lang)
	name := strings.TrimSpace(loc.localizeBackendName(v.BackendNames[id]))
	idx := max(0, slices.Index(backends, id))
	if name == "" {
		return loc.backendFallback(id, idx)
	}
	if len(backends) > 1 {
		return fmt.Sprintf("%d · %s", idx+1, name)
	}
	return name
}

func (loc reportLocale) backendFallback(id string, index int) string {
	if id == "local" {
		if loc.en {
			return "Local"
		}
		return "本机"
	}
	if loc.en {
		return fmt.Sprintf("Backend %d", index+1)
	}
	return fmt.Sprintf("执行位置 %d", index+1)
}

func (loc reportLocale) nodeFallback(num int) string {
	if loc.en {
		return fmt.Sprintf("Node %d", num)
	}
	return fmt.Sprintf("节点 %d", num)
}

func (loc reportLocale) localizeBackendName(name string) string {
	if !loc.en {
		return name
	}
	switch strings.TrimSpace(name) {
	case "本机":
		return "Local"
	case "本机执行点":
		return "Local Runner"
	default:
		return name
	}
}

func (loc reportLocale) isDefaultTitle(title string) bool {
	t := strings.TrimSpace(title)
	switch t {
	case "", defaultReportTitleZH, defaultReportTitleEN,
		unlockReportTitleZH, unlockReportTitleEN,
		topologyReportTitleZH, topologyReportTitleEN:
		return true
	}
	return false
}

// localizeFlagRegionEN rewrites a leading flag + Chinese region string such as
// "🇭🇰 香港" into "🇭🇰 Hong Kong" when rendering English reports without a
// structured netinfo.Network record.
func (loc reportLocale) localizeFlagRegionEN(s string) string {
	if !loc.en || s == "" {
		return s
	}
	trimmed := strings.TrimSpace(s)
	switch trimmed {
	case "地区未知":
		return loc.unknownRegion
	case "未知":
		return loc.unknownShort
	}
	token, rest, _, isFlag := nextTextToken(trimmed)
	if !isFlag || !containsCJK(rest) {
		return s
	}
	var indicators []rune
	for _, r := range token {
		if isRegionalIndicator(r) {
			indicators = append(indicators, r)
		}
	}
	if len(indicators) != 2 {
		return s
	}
	code := string([]byte{byte('A' + (indicators[0] - 0x1f1e6)), byte('A' + (indicators[1] - 0x1f1e6))})
	return loc.region(code)
}

// localizeNetworkTextEN translates Chinese region tokens inside formatted
// network display strings (e.g. "🇭🇰 香港 · AS4515 · 203.0.113.0/24 / 地区未知")
// while preserving ASNs, CIDRs, and multi-entry " / " structure.
func (loc reportLocale) localizeNetworkTextEN(s string) string {
	if !loc.en || s == "" {
		return s
	}
	segments := entrySeparatorRe.Split(s, -1)
	outSegs := make([]string, 0, len(segments))
	for _, seg := range segments {
		parts := strings.Split(seg, "·")
		outParts := make([]string, 0, len(parts))
		for _, p := range parts {
			p = strings.TrimSpace(p)
			if p == "" {
				continue
			}
			outParts = append(outParts, loc.localizeFlagRegionEN(p))
		}
		if len(outParts) > 0 {
			outSegs = append(outSegs, strings.Join(outParts, " · "))
		}
	}
	if len(outSegs) == 0 {
		return s
	}
	return loc.maskBrackets(strings.Join(outSegs, " / "))
}

func (loc reportLocale) region(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return loc.unknownShort
	}
	if !loc.en {
		return netinfo.Region(code)
	}
	return netinfo.RegionEN(code)
}

func (loc reportLocale) formatNetwork(n netinfo.Network, maskIP bool) string {
	var parts []string
	if n.Country != "" {
		parts = append(parts, loc.region(n.Country))
	} else {
		parts = append(parts, loc.unknownRegion)
	}
	if n.ASN > 0 {
		parts = append(parts, fmt.Sprintf("AS%d", n.ASN))
	}
	if !maskIP && n.CIDR != "" {
		parts = append(parts, n.CIDR)
	}
	return strings.Join(parts, " · ")
}

func (loc reportLocale) maskBrackets(s string) string {
	if !loc.en {
		return s
	}
	s = strings.ReplaceAll(s, "〔IPv4〕", "[IPv4]")
	s = strings.ReplaceAll(s, "〔IPv6〕", "[IPv6]")
	return s
}

func (loc reportLocale) entryHeaders(showCIDR, hasDetail bool) []string {
	if loc.en {
		switch {
		case showCIDR && hasDetail:
			return []string{"Entry", "Region", "ASN", "Organization", "Family", "Entry CIDR", "Location", "Nodes", "Exits"}
		case showCIDR:
			return []string{"Entry", "Region", "ASN", "Organization", "Family", "Entry CIDR", "Nodes", "Exits"}
		case hasDetail:
			return []string{"Entry", "Region", "ASN", "Organization", "Family", "Location", "Nodes", "Exits"}
		default:
			return []string{"Entry", "Region", "ASN", "Organization", "Family", "Nodes", "Exits"}
		}
	}
	switch {
	case showCIDR && hasDetail:
		return []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "详细地区", "节点数", "出口数"}
	case showCIDR:
		return []string{"入口", "地区", "ASN", "组织", "地址族", "入口网段 CIDR", "节点数", "出口网段数"}
	case hasDetail:
		return []string{"入口", "地区", "ASN", "组织", "地址族", "详细地区", "节点数", "出口数"}
	default:
		return []string{"入口", "地区", "ASN", "组织", "地址族", "节点数", "出口数"}
	}
}

func (loc reportLocale) exitHeaders(showCIDR bool) []string {
	if loc.en {
		if showCIDR {
			return []string{"Exit Region", "ASN", "Organization", "Family", "Exit CIDR", "Nodes"}
		}
		return []string{"Exit Region", "ASN", "Organization", "Family", "Nodes"}
	}
	if showCIDR {
		return []string{"出口地区", "ASN", "组织", "地址族", "出口网段 CIDR", "节点名称"}
	}
	return []string{"出口地区", "ASN", "组织", "地址族", "节点名称"}
}

var itemLabelsEN = map[string]string{
	"node.kernel":          "Kernel",
	"latency.tcp":          "TCP Latency",
	"latency.http":         "HTTP Latency",
	"connectivity.http":    "HTTP Latency",
	"latency.loss":         "Packet Loss",
	"bandwidth.download":   "Download",
	"bandwidth.upload":     "Upload",
	"topology.exit_v4":     "IPv4 Exit",
	"topology.exit_v6":     "IPv6 Exit",
	"topology.node_entry":  "Entry / ASN",
	"topology.entry_ip":    "Backend IP",
	"topology.exit_ip":     "Exit IP",
	"network.udp":          "UDP Type",
	"network.dns":          "DNS Region",
	"network.ip_risk":      "IP Risk",
	"network.speed_hijack": "Speed Hijack",
	"network.ssh22":        "SSH Port 22",
	"bandwidth.tls_verify": "Speed TLS",
	"service.netflix":      "Netflix",
	"service.youtube":      "YouTube",
	"service.disney":       "Disney+",
	"service.chatgpt":      "ChatGPT",
	"service.openai":       "OpenAI",
	"service.tiktok":       "TikTok",
	"service.wikipedia":    "Wikipedia",
	"service.claude":       "Claude",
	"service.bilibili":     "Bilibili",
	"service.copilot":      "Copilot",
	"service.spotify":      "Spotify",
	"service.viu":          "Viu",

	// Built-in custom probe preset packs (zero CJK in English reports).
	// Global
	"service.custom.prime_video":    "Amazon Prime Video",
	"service.custom.hbo_max":        "Max (HBO Max)",
	"service.custom.dazn":           "DAZN",
	"service.custom.hotstar":        "Hotstar",
	"service.custom.iqiyi_intl":     "iQIYI Intl",
	"service.custom.tvb_anywhere":   "TVBAnywhere+",
	"service.custom.steam_currency": "Steam Store Currency",
	"service.custom.wikipedia_edit": "Wikipedia Edit",
	// AI
	"service.custom.sora":            "OpenAI Sora",
	"service.custom.google_gemini":   "Google Gemini",
	"service.custom.perplexity":      "Perplexity AI",
	"service.custom.google_location": "Google Location",
	"service.custom.claude_web":      "Claude Web",
	"service.custom.copilot_chat":    "Copilot Chat",
	// Hong Kong
	"service.custom.mytvsuper":       "MyTVSuper",
	"service.custom.nowe":            "Now E",
	"service.custom.viutv":           "ViuTV",
	"service.custom.hoytv":           "HOY TV",
	"service.custom.bilibili_hkmctw": "Bilibili HK/MO/TW",
	// Taiwan
	"service.custom.bahamut_anime": "Bahamut Anime",
	"service.custom.kktv":          "KKTV",
	"service.custom.litv":          "LiTV",
	"service.custom.linetv_tw":     "LineTV TW",
	"service.custom.hami_video":    "Hami Video",
	"service.custom.catchplay":     "CatchPlay+",
	"service.custom.myvideo_tw":    "MyVideo TW",
	"service.custom.friday_video":  "Friday Video",
	"service.custom.ofiii":         "ofiii",
	"service.custom.bilibili_tw":   "Bilibili TW",
	// Japan
	"service.custom.abema_tv": "AbemaTV",
	"service.custom.dmm_tv":   "DMM TV",
	"service.custom.niconico": "Niconico",
	"service.custom.unext":    "U-NEXT",
	"service.custom.hulu_jp":  "Hulu Japan",
	"service.custom.tver":     "TVer",
	"service.custom.wowow":    "WOWOW",
	"service.custom.fod_jp":   "FOD (JP)",
	"service.custom.radiko":   "Radiko",
	"service.custom.uma_jp":   "Uma Musume (JP)",
	"service.custom.pcr_jp":   "Princess Connect (JP)",
	// South Korea
	"service.custom.wavve":        "Wavve",
	"service.custom.tving":        "Tving",
	"service.custom.coupang_play": "Coupang Play",
	"service.custom.afreecatv":    "AfreecaTV",
	// North America
	"service.custom.hulu_us":        "Hulu US",
	"service.custom.paramount_plus": "Paramount+",
	"service.custom.peacock_tv":     "Peacock TV",
	"service.custom.crunchyroll":    "Crunchyroll (US)",
	"service.custom.tubi_tv":        "Tubi TV",
	"service.custom.pluto_tv":       "Pluto TV",
	"service.custom.fox_us":         "FOX",
	"service.custom.starz":          "Starz",
	"service.custom.nfl_plus":       "NFL+",
	"service.custom.cbc_gem":        "CBC Gem (CA)",
	"service.custom.crave_ca":       "Crave (CA)",
	"service.custom.encoretvb":      "encoreTVB",
	// Europe
	"service.custom.bbc_iplayer":   "BBC iPlayer",
	"service.custom.channel4_uk":   "Channel 4 (UK)",
	"service.custom.itv_hub":       "ITV Hub (UK)",
	"service.custom.britbox":       "BritBox",
	"service.custom.canal_plus":    "Canal+ (FR)",
	"service.custom.france_tv":     "France.tv (FR)",
	"service.custom.zdf_de":        "ZDF (DE)",
	"service.custom.raiplay_it":    "RaiPlay (IT)",
	"service.custom.rakuten_tv_eu": "Rakuten TV (EU)",
	"service.custom.skyshowtime":   "SkyShowtime (EU)",
	// Southeast Asia
	"service.custom.bglobal_sea": "B-Global SEA",
	"service.custom.bglobal_th":  "B-Global TH",
	"service.custom.bglobal_id":  "B-Global ID",
	"service.custom.bglobal_vn":  "B-Global VN",
	"service.custom.mewatch_sg":  "meWATCH (SG)",
	"service.custom.ais_play_th": "AIS Play (TH)",
	"service.custom.vidio_id":    "Vidio (ID)",
	"service.custom.trueid_th":   "TrueID (TH)",
	// Oceania
	"service.custom.stan_au":       "Stan (AU)",
	"service.custom.binge_au":      "Binge (AU)",
	"service.custom.seven_plus_au": "7plus (AU)",
	"service.custom.optus_sports":  "Optus Sports (AU)",
	"service.custom.kayo_sports":   "Kayo Sports (AU)",
	// South America
	"service.custom.directv_go": "DirecTV GO",
	// Africa
	"service.custom.dstv":    "DStv",
	"service.custom.showmax": "Showmax",
	// Sports
	"service.custom.espn_plus":    "ESPN+",
	"service.custom.nba_tv":       "NBA TV",
	"service.custom.fubo_tv":      "Fubo TV",
	"service.custom.bein_connect": "beIN Sports Connect",
	"service.custom.eurosport":    "Eurosport",
}

func formatCustomProbeFallbackEN(probeID string) string {
	parts := strings.FieldsFunc(strings.TrimSpace(probeID), func(r rune) bool {
		return r == '_' || r == '-'
	})
	if len(parts) == 0 {
		return probeID
	}
	for i, part := range parts {
		if len(part) == 0 {
			continue
		}
		if len(part) <= 2 {
			parts[i] = strings.ToUpper(part)
		} else {
			parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
		}
	}
	return strings.Join(parts, " ")
}

func localizeItemLabel(itemID, rawLabel, lang string, maskIP bool) string {
	return localizeItemLabelWithEN(itemID, rawLabel, "", lang, maskIP)
}

func localizeItemLabelWithEN(itemID, rawLabel, labelEN, lang string, maskIP bool) string {
	if itemID == "topology.node_entry" {
		return entryColTitleLang(maskIP, lang)
	}
	if !isEnglish(lang) {
		if rawLabel != "" {
			return rawLabel
		}
		switch itemID {
		case "bandwidth.download":
			return "下载速度"
		case "bandwidth.upload":
			return "上传速度"
		case "latency.tcp":
			return "TCP 延迟"
		case "latency.http":
			return "HTTP 时延"
		case "topology.exit_v4":
			return "IPv4 出口"
		case "topology.exit_v6":
			return "IPv6 出口"
		}
		return itemID
	}
	if en := strings.TrimSpace(labelEN); en != "" && !containsCJK(en) {
		return en
	}
	if enLabel, ok := itemLabelsEN[itemID]; ok {
		return enLabel
	}
	if rawLabel != "" && !containsCJK(rawLabel) {
		return rawLabel
	}
	if probeID, ok := model.CustomProbeID(itemID); ok {
		return formatCustomProbeFallbackEN(probeID)
	}
	if rawLabel != "" {
		return rawLabel
	}
	return itemID
}

// StatusLabelLang returns the localized measurement status label ("zh" or "en").
func StatusLabelLang(status model.MeasurementStatus, lang string) string {
	if !isEnglish(lang) {
		return StatusLabel(status)
	}
	switch status {
	case model.StatusSuccess:
		return "OK"
	case model.StatusFailed:
		return "Failed"
	case model.StatusTimeout:
		return "Timeout"
	case model.StatusRestricted:
		return "Restricted"
	case model.StatusUnsupported:
		return "Unsupported"
	case model.StatusSkipped:
		return "Skipped"
	case model.StatusUnknown:
		return "Unknown"
	case model.StatusPartial:
		return "Partial"
	case StatusUnselected:
		return "Unselected"
	case StatusMissing:
		return "Missing"
	case StatusPending:
		return "Pending"
	case StatusCanceled:
		return "Canceled"
	}
	return string(status)
}

// TaskStateLabelLang returns the localized task state label ("zh" or "en").
func TaskStateLabelLang(state model.TaskState, lang string) string {
	if !isEnglish(lang) {
		return TaskStateLabel(state)
	}
	switch state {
	case model.TaskPending:
		return "Pending"
	case model.TaskRunning:
		return "Running"
	case model.TaskPartial:
		return "Partial"
	case model.TaskCompleted:
		return "Completed"
	case model.TaskFailed:
		return "Failed"
	case model.TaskCanceled:
		return "Canceled"
	}
	return string(state)
}

func sortByLabelLang(sortBy, lang string) string {
	if !isEnglish(lang) {
		return sortByLabel(sortBy)
	}
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case model.SortName:
		return "Sorted: Name"
	case model.SortLatencyAsc:
		return "Sorted: Latency"
	case model.SortDownloadDesc:
		return "Sorted: Download"
	case model.SortUploadDesc:
		return "Sorted: Upload"
	case model.SortUnlocksDesc:
		return "Sorted: Unlocks"
	default:
		return ""
	}
}

// sortByFooterLabelLang returns a concise sort name for the structured metadata
// footer (including original subscription order).
func sortByFooterLabelLang(sortBy, lang string) string {
	en := isEnglish(lang)
	switch strings.ToLower(strings.TrimSpace(sortBy)) {
	case model.SortName:
		if en {
			return "Name"
		}
		return "按名称"
	case model.SortLatencyAsc:
		if en {
			return "Latency"
		}
		return "按延迟"
	case model.SortDownloadDesc:
		if en {
			return "Download"
		}
		return "按下载"
	case model.SortUploadDesc:
		if en {
			return "Upload"
		}
		return "按上传"
	case model.SortUnlocksDesc:
		if en {
			return "Unlocks"
		}
		return "按解锁"
	case model.SortOriginal, "":
		if en {
			return "Original"
		}
		return "订阅原序"
	default:
		return ""
	}
}

func entryColTitleLang(maskIP bool, lang string) string {
	loc := localeFor(lang)
	if maskIP {
		return loc.colEntryMasked
	}
	return loc.colEntryCIDR
}

func localizeServiceSummary(m model.MetricView, lang string) string {
	if !isEnglish(lang) {
		if m.Summary != "" {
			return m.Summary
		}
		if m.HasText && m.Text != "" {
			return m.Text
		}
		if m.Status == model.StatusPartial {
			return "仅自制"
		}
		return StatusLabel(m.Status)
	}
	if m.Status == StatusPending || m.Status == StatusCanceled || m.Status == StatusMissing {
		return StatusLabelLang(m.Status, lang)
	}
	// English translation: derive from structured UnlockLevel/Status/ServiceRegion
	// or translate known Chinese prefixes when a ReportView was built directly.
	regionSuffix := ""
	if m.ServiceRegion != "" {
		if code := netinfo.CanonicalCountry(m.ServiceRegion); code != "" {
			if flag := netinfo.Flag(code); flag != "" {
				regionSuffix = " " + flag + " " + code
			} else {
				regionSuffix = " " + code
			}
		} else if badge := netinfo.CurrencyBadge(m.ServiceRegion); badge != "" {
			regionSuffix = " " + badge
		} else {
			regionSuffix = " " + m.ServiceRegion
		}
	}
	// If Summary already looks English (no Chinese prefix), keep it.
	if m.Summary != "" {
		if translated, ok := translateChineseUnlockText(m.Summary); ok {
			return translated
		}
		if !containsCJK(m.Summary) {
			return m.Summary
		}
	}
	if m.UnlockLevel != "" {
		switch strings.ToLower(m.UnlockLevel) {
		case model.UnlockFull:
			if m.Evidence == "article_extract" {
				return "Readable" + regionSuffix
			}
			return "Unlocked" + regionSuffix
		case model.UnlockPartial:
			return "Originals" + regionSuffix
		case model.UnlockRestricted:
			return "Restricted" + regionSuffix
		case model.UnlockRateLimited:
			return "Rate Ltd" + regionSuffix
		case model.UnlockChallenge:
			return "Challenge" + regionSuffix
		case model.UnlockTimeout:
			return "Timeout" + regionSuffix
		case model.UnlockFailed:
			return "Failed" + regionSuffix
		case model.UnlockUnsupported:
			return "N/A"
		default:
			return "Unknown" + regionSuffix
		}
	}
	if m.HasText && m.Text != "" {
		if translated, ok := translateChineseUnlockText(m.Text); ok {
			return translated
		}
		if !containsCJK(m.Text) {
			return m.Text
		}
	}
	switch m.Status {
	case model.StatusSuccess:
		return "Unlocked" + regionSuffix
	case model.StatusPartial:
		return "Originals" + regionSuffix
	case model.StatusRestricted:
		return "Restricted" + regionSuffix
	case model.StatusTimeout:
		return "Timeout"
	case model.StatusFailed:
		return "Failed"
	case model.StatusUnsupported, model.StatusSkipped:
		return "N/A"
	default:
		return "Unknown" + regionSuffix
	}
}

func translateChineseUnlockText(s string) (string, bool) {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, " · 跨区/DNS?", " · DNS?")
	s = strings.ReplaceAll(s, " · 跨区", " · DNS?")
	replacements := []struct{ zh, en string }{
		{"完整解锁", "Unlocked"},
		{"地区可用", "Unlocked"},
		{"已生成回复", "Unlocked"},
		{"已读取文章", "Readable"},
		{"仅自制剧", "Originals"},
		{"仅自制", "Originals"},
		{"仅预告片", "Trailers"},
		{"仅预告", "Trailers"},
		{"仅网页可用", "Web Only"},
		{"仅网页", "Web Only"},
		{"仅大陆", "Mainland"},
		{"仅海外内容", "Overseas"},
		{"仅海外", "Overseas"},
		{"仅限台湾", "TW Only"},
		{"仅台湾", "TW Only"},
		{"仅限日本", "JP Only"},
		{"仅日本", "JP Only"},
		{"仅限港澳台", "HK/MO/TW"},
		{"内容地区受限", "Restricted"},
		{"ISP 受限", "ISP Restricted"},
		{"地区受限", "Restricted"},
		{"部分解锁", "Partial"},
		{"部分可用", "Partial"},
		{"服务限流风控", "Rate Ltd"},
		{"服务限流", "Rate Ltd"},
		{"解锁", "Unlocked"},
		{"可读", "Readable"},
		{"可用", "Unlocked"},
		{"限流", "Rate Ltd"},
		{"需验证", "Challenge"},
		{"需登录", "Login Req"},
		{"需密钥", "Key Req"},
		{"超时", "Timeout"},
		{"失败", "Failed"},
		{"未知", "Unknown"},
	}
	for _, pair := range replacements {
		if s == pair.zh {
			return pair.en, true
		}
		if strings.HasPrefix(s, pair.zh+" ") {
			rest := strings.TrimSpace(strings.TrimPrefix(s, pair.zh))
			if !containsCJK(rest) {
				return pair.en + " " + rest, true
			}
		}
		if strings.HasPrefix(s, pair.zh+" · ") {
			rest := strings.TrimSpace(strings.TrimPrefix(s, pair.zh+" · "))
			if !containsCJK(rest) {
				return pair.en + " " + rest, true
			}
		}
	}
	return "", false
}

func containsCJK(s string) bool {
	for _, r := range s {
		if (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) || (r >= 0x3000 && r <= 0x303F) || (r >= 0xFF00 && r <= 0xFFEF) {
			return true
		}
	}
	return false
}

var reasonLabels = map[string]string{
	"握手超时：经节点建立连接未在时限内完成": "Handshake timed out: connecting through the node did not finish in time",
	"触发限流 (HTTP 429)":     "Rate limited (HTTP 429)",
	"经节点建立连接失败":           "Connecting through the node failed",
	"原因未知":                "Unknown cause",
	"出口回显请求超时":            "Exit echo request timed out",
	"测速目标拒绝请求（HTTP 403）":  "Target rejected request (HTTP 403)",
	"建立节点会话时连接关闭":         "Node session closed (EOF)",
	"远端拒绝目标地址":            "Remote rejected target address",
	"经节点 TCP 连接失败":        "TCP connection via node failed",
	"节点地址解析失败":            "Node address could not be resolved",
	"网络不可达":               "Network unreachable",
	"连接被拒绝":               "Connection refused",
	"连接被对端关闭":             "Connection closed by peer",
	"握手超时":                "Handshake timed out",
	"TLS 证书校验失败":          "TLS certificate rejected",
	"认证失败":                "Authentication failed",
	"后端跳过：后端离线":           "Backend skipped: backend offline",
	"后端跳过：检测目标配置无效":       "Backend skipped: invalid detection targets",
	"该后端不支持此检测项":          "This backend does not support the item",
	"本次检测没有成功项，可在节点观测中查看原因。": "No test items succeeded; check node diagnostics for details.",
	"本次检测没有成功项":              "No test items succeeded",
	"没有可用的节点":                "No available nodes",
	"无结果：后端未返回该项":            "Missing: backend returned no measurement",
	"等待中：后端仍在执行":             "Pending: the backend is still running",
	"已取消：任务在此项执行前被取消":        "Canceled: the task was canceled before this check ran",
	"无结果：后端已结束但未返回该项":        "Missing: the backend ended without this result",
	"未配置地区库":                 "No geo database configured",
	"地区库未收录该地址":              "Address not found in the geo database",
	"未配置 ASN 库":              "No ASN database configured",
	"ASN 库未收录该地址":            "Address not found in the ASN database",
	"入口为域名，未选择入口解析":          "Entry is a domain name; entry resolution was not selected",
	"入口解析无结果":                "Entry resolution returned no address",
	"成功但缺少结果值":               "Succeeded without a measurement value",
	"检测失败":                   "Probe failed",
	"检测超时":                   "Probe timed out",
	"目标明确限制访问":               "Access restricted by target",
	"该节点或检测项不受支持":            "Unsupported node or item",
	"无法判定":                   "Inconclusive",
	"已跳过":                    "Skipped",
	"请求超时":                   "Request timed out",
	"服务响应超时":                 "Service response timed out",
	"连接被重置":                  "Connection reset",
	"经节点连接服务失败":              "Failed to connect to service via node",
	"服务请求未完成":                "Service request did not complete",
	"后端未配置此服务":               "Service not configured on backend",
	"服务地址无效":                 "Invalid service endpoint URL",
	"未知服务项":                  "Unknown service item",
	"未识别服务":                  "Unrecognized service",
	"回显地址族与检测目标不符":           "Echo IP family mismatched target",
	"未记录入口主机":                "Entry host not recorded",
	"入口主机解析无结果":              "Entry host DNS lookup returned no records",
	"服务限流":                   "Rate limited",
	"服务限流风控":                 "Rate limited / risk control",
	"触发风控验证":                 "Risk control challenge",
	"触发风控或拒绝访问":              "Blocked by risk control or access denied",
	"需要人机验证":                 "CAPTCHA required",
	"需要授权":                   "Authorization required",
	"服务拒绝访问":                 "Service denied access",
	"地区受限":                   "Region restricted",
	"内容地区受限":                 "Content region restricted",
	"ISP 受限":                 "ISP restricted",
	"客户端接口探测未完成":             "Client API probe did not complete",
	"未验证生成":                  "Generation not verified",
	"未取得文章正文":                "Article content unavailable",
	"未识别到 Netflix 响应特征":      "Unrecognized Netflix response",
	"未识别到 YouTube 页面特征":      "Unrecognized YouTube page",
	"未识别到 Disney+ 状态特征":      "Unrecognized Disney+ response",
	"未识别到 ChatGPT 响应特征":      "Unrecognized ChatGPT response",
	"未识别到 OpenAI 响应特征":       "Unrecognized OpenAI response",
	"未识别到 Claude 响应特征":       "Unrecognized Claude response",
	"未识别到 Copilot 响应特征":      "Unrecognized Copilot response",
	"未识别到 Spotify 响应特征":      "Unrecognized Spotify response",
	"未识别到 TikTok 地区特征":       "Unrecognized TikTok region",
	"未识别到 Viu 响应特征":          "Unrecognized Viu response",
	"未识别到哔哩哔哩响应特征":           "Unrecognized Bilibili response",
	"历史记录缺少服务功能或地区限制证据":      "Missing service verification evidence",
	"功能未验证 · 地区未披露":          "Unverified · Region undisclosed",
	"UDP 可通（NAT 类型未知）":       "UDP OK (NAT Unknown)",
	"UDP 可通（NAT 未知）":         "UDP OK (NAT Unknown)",
	"UDP 可通 · 未知":            "UDP OK · Unknown",
}

// Resolve fixed labels through the same catalog that classifies measurements.
// Only these constant inputs can populate the lookup. Some FriendlyReason
// rules echo caller-supplied target names or DNS error details, so successful
// classification of arbitrary worker text alone does not make it printable.
type reasonPair struct{ zh, en string }

var publicReasonLabels = func() map[string]reasonPair {
	labels := map[string]reasonPair{}
	// Keep older report translations readable after model wording changes.
	for zh, en := range reasonLabels {
		pair := reasonPair{zh, en}
		labels[zh], labels[en] = pair, pair
	}
	add := func(input string) {
		zh, en, ok := model.FriendlyReason(input)
		if !ok {
			return
		}
		pair := reasonPair{zh, en}
		labels[zh], labels[en] = pair, pair
	}
	for _, input := range []string{
		"fake_ip", "未配置 dns 回显目标", "item is not implemented", "item is disabled",
		"script is disabled", "invalid backend targets", "backend is offline",
		"no selected items are executable", "authorization revoked", "metered worker upgrade required",
		"executor unavailable", "cannot verify backend capabilities", "worker journal is unavailable",
		"agent disconnected", "did not report this attempt", "stayed disconnected", "backend was deleted",
		"backend returned neither measurements", "canceled before execution", "legacy recovery attempts exhausted",
		"DNS 回显地址无效", "DNS 回显目标不可达", "DNS 回显请求超时", "DNS 查询超时",
		"DNS 回显无结果：响应中没有解析器地址", "DNS 回显无结果：应答地址不在", "DNS 回显未给出解析器地区",
		"节点不支持 UDP", "invalid dns tcp packet size", "prober cannot query dns", "udp not supported",
		"network blocks udp", "empty udp reply", "udp session through node failed", "udp destination resolve failed",
		"tcp dials through the node timed out", "tcp dials timed out after", "all tcp dials timed out",
		"failed to create session", "transfer failed after connecting", "download timed out waiting for response headers",
		"did not finish before its deadline", "node is not initialized", "kernel rejected proxy protocol",
		"kernel rejected proxy configuration", "exit echo through node timed out", "exit echo request timed out",
		"exit echo request failed", "exit echo response has no ip", "exit echo replied 429",
		"exit echo deliberately hides", "exit ip belongs to the echo provider", "entry echo query failed",
		"entry echo reply", "prober does not support backend-side", "tls handshake timed out",
		"tls handshake through node failed", "tls verification failed", "ssh dial timed out",
		"ssh handshake timed out", "ssh handshake failed", "target answered http 403", "remote: invalid target addr",
		"ip risk endpoint", "ip risk connection closed before http response", "ip risk request failed",
		"ip risk response could not be parsed", "hijack undecidable", "no latency samples",
		"target responded with an error status", "non-2xx/3xx", "detector panic", "script timed out",
		"script failed", "script reported failure", "context deadline exceeded", "no such host",
		"connection refused", "connection reset",
	} {
		add(input)
	}
	for _, cause := range []string{model.ResolveCauseTimeout, model.ResolveCauseNoAddress, model.ResolveCauseUnreachable,
		model.ResolveCauseConfig, model.ResolveCauseHostsLoop, model.ResolveCauseNoServer, model.ResolveCauseFakeIP} {
		add(model.SubscriptionDNSFailure(cause))
	}
	for _, target := range []string{"entry echo", "exit echo", "udp echo", "ip risk", "speedtest", "ssh", "dns", "latency", "download", "upload", "service"} {
		add("no " + target + " target configured")
	}
	for _, operation := range []string{"DNS 回显目标不可达（经节点连接失败）", "dns query through the node failed",
		"tcp dial through node failed", "exit echo unreachable through node", "ssh dial", "speedtest target"} {
		add(operation)
		for _, cause := range []string{"no such host", "connection refused", "connection reset", "EOF", "no route to host", "timeout", "certificate", "authentication"} {
			add(operation + ": " + cause)
		}
	}
	return labels
}()

// Never copy free-form worker errors, task codes, or dynamic suffixes into
// shareable diagnostics. Only labels from the bilingual catalog can leave here.
func publicReason(text, lang string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	pair, ok := publicReasonLabels[text]
	if !ok {
		zh := "原因未知"
		raw := strings.ToLower(text)
		switch {
		case strings.Contains(raw, "target answered http 403"):
			zh = "测速目标拒绝请求（HTTP 403）"
		case strings.Contains(raw, "failed to create session: eof"):
			zh = "建立节点会话时连接关闭"
		case strings.Contains(raw, "invalid target addr"):
			zh = "远端拒绝目标地址"
		case strings.Contains(raw, "no route to host"), strings.Contains(raw, "network is unreachable"):
			zh = "网络不可达"
		case strings.Contains(raw, "connection refused"), raw == "refused":
			zh = "连接被拒绝"
		case strings.Contains(raw, "connection reset"):
			zh = "连接被重置"
		case strings.Contains(raw, "remote closed"), strings.Contains(raw, "closed by peer"):
			zh = "连接被对端关闭"
		case strings.Contains(raw, "lookup "), strings.Contains(raw, "no such host"):
			zh = "节点地址解析失败"
		case strings.Contains(raw, "handshake timeout"):
			zh = "握手超时"
		case strings.Contains(raw, "deadline exceeded"), strings.Contains(raw, "timed out"), strings.Contains(raw, "timeout"), strings.Contains(raw, "超时"):
			zh = "请求超时"
		case strings.Contains(raw, "tcp dials through the node failed"):
			zh = "经节点 TCP 连接失败"
		}
		pair = publicReasonLabels[zh]
	}
	if isEnglish(lang) {
		return pair.en
	}
	return pair.zh
}

func reportReasonLang(m model.MetricView, lang string) string {
	return publicReason(m.Reason, lang)
}

func translateReasonEN(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if en, ok := reasonLabels[t]; ok {
		return en
	}
	prefixes := []struct{ zh, en string }{
		{"未命中规则 · HTTP ", "Rule unmatched · HTTP "},
		{"未识别状态 · HTTP ", "Unrecognized status · HTTP "},
		{"客户端接口异常 · HTTP ", "Client API error · HTTP "},
		{"未识别到 Netflix 响应特征 · HTTP ", "Unrecognized Netflix response · HTTP "},
	}
	for _, p := range prefixes {
		if strings.HasPrefix(t, p.zh) {
			return p.en + strings.TrimPrefix(t, p.zh)
		}
	}
	if strings.HasPrefix(t, "入口解析失败：") {
		return "Entry resolution failed: " + translateReasonEN(strings.TrimPrefix(t, "入口解析失败："))
	}
	switch {
	case strings.Contains(t, "超时"):
		return "Request timed out"
	case strings.Contains(t, "限流"):
		if strings.Contains(t, "429") {
			return "Rate limited (HTTP 429)"
		}
		return "Rate limited"
	case strings.Contains(t, "人机") || strings.Contains(t, "风控") || strings.Contains(t, "验证"):
		return "Challenge / verification required"
	case strings.Contains(t, "登录"):
		return "Login required"
	case strings.Contains(t, "密钥"):
		return "API key required"
	case strings.Contains(t, "连接被重置"):
		return "Connection reset"
	case strings.Contains(t, "拒绝连接"):
		return "Connection refused"
	case strings.Contains(t, "拒绝访问"):
		return "Access denied"
	}
	return t
}

func failureTextLang(f *model.Failure, lang string) string {
	if f == nil {
		return ""
	}
	if reason := publicReason(f.Message, lang); reason != "" {
		return reason
	}
	switch f.Code {
	case "empty_node_set":
		return publicReason("没有可用的节点", lang)
	case "task_failed":
		return publicReason("检测失败", lang)
	}
	return publicReason("原因未知", lang)
}

func ReasonLang(m model.Measurement, lang string) string {
	if !isEnglish(lang) {
		return Reason(m)
	}
	switch m.Status {
	case model.StatusSuccess:
		if !m.HasValue && !m.HasText {
			return "Succeeded without a measurement value"
		}
		return translateReasonEN(m.Message)
	case model.StatusPartial:
		return translateReasonEN(m.Message)
	case model.StatusFailed:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Probe failed"
	case model.StatusTimeout:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Probe timed out"
	case model.StatusRestricted:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Access restricted by target"
	case model.StatusUnsupported:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Unsupported node or item"
	case model.StatusUnknown:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Inconclusive"
	case model.StatusSkipped:
		if m.Message != "" {
			return translateReasonEN(m.Message)
		}
		return "Skipped"
	}
	return translateReasonEN(m.Message)
}

func translateRegionSourceEN(src string) string {
	switch strings.TrimSpace(src) {
	case "网页市场":
		return "Web Market"
	case "服务区域":
		return "Service Region"
	case "目录地区":
		return "Catalog Region"
	case "站点 Cookie":
		return "Site Cookie"
	case "注册市场":
		return "Signup Market"
	case "站点入口":
		return "Site Entry"
	case "站点市场":
		return "Site Market"
	case "自定义探测":
		return "Custom Probe"
	case "商店货币":
		return "Store Currency"
	default:
		return src
	}
}

func DisplayValueLang(m model.Measurement, lang string) string {
	if !isEnglish(lang) {
		return DisplayValue(m)
	}
	if m.HasText && m.Text != "" {
		if !m.HasValue {
			return m.Text
		}
		switch m.Unit {
		case model.UnitText, model.UnitIP, model.UnitDegree, model.UnitNone, model.UnitBoolean:
			return m.Text
		}
	}
	if !m.HasValue {
		return ""
	}
	if m.Unit == model.UnitBoolean {
		if m.Value != 0 {
			return "Yes"
		}
		return "No"
	}
	return DisplayValue(m)
}
