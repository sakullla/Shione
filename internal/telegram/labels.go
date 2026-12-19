package telegram

import (
	"context"
	"time"
)

// Button and title vocabulary shared by every Telegram card. Chinese is the
// source text; English lives in i18n_en.go. One purpose has exactly one name,
// so cards never refer to the same action with different wording.
//
// Keyboard layout rules (see primaryRow/navRow):
//   - the primary action owns the first row;
//   - secondary actions use at most two buttons per row;
//   - a Mini App row sits right above the navigation row;
//   - the navigation row (← back / 🏠 home) is always the last row.
const (
	lblHome          = "🏠 主页"
	lblSettings      = "⚙️ 偏好与设置"
	lblAccount       = "📊 账号与用量"
	lblHelp          = "❓ 使用帮助"
	lblTasks         = "📋 任务与报告"
	lblLaunch        = "🚀 立即开测"
	lblAdjust        = "🛠 调整"
	lblBackConfirm   = "← 返回确认"
	lblBack          = "← 返回"
	lblItems               = "🧪 检测项目"
	lblDefaultItems        = "🧪 默认测试项"
	lblDefaultPlan         = "🧪 默认测试方案"
	lblBackends            = "🖥 执行后端"
	lblDefaultBackends     = "🖥 默认后端"
	lblManualBackend       = "🔄 每次手动选择"
	lblMultiSelectBackend  = "☑️ 多选对比"
	lblSingleSelectBackend = "⚡ 单点直测"
	lblSwitchBackend       = "🖥 切换后端"
	lblChangeBackend       = "🖥 换后端"
	lblChangePreset        = "⚡ 换方案"
	lblParams          = "⏱ 执行参数"
	lblFilter          = "🔍 筛选节点"
	lblPresets         = "⚡ 快捷方案"
	lblRules           = "📚 常用规则"
	lblSavedPresets    = "📚 常用预设"
	lblSaveRule        = "💾 存为规则"
	lblStyle         = "🎨 报告样式"
	lblConfig        = "⚙️ 测试配置"
	lblLanguage      = "🌐 界面语言"
	lblReport        = "📥 获取报告"
	lblRetest        = "🔁 复测"
	lblRetestBackend = "🔄 换后端重测"
	lblRetestPreset  = "⚡ 换方案重测"
	lblNewTest       = "➕ 新测试"
	lblStop          = "⏹ 中止"
	lblRefresh       = "🔄 刷新"
	lblRefreshState  = "🔄 刷新状态"
	lblLiveReport    = "📊 实时报告"
	lblPickPages     = "📄 选页"
	lblAllPages      = "📥 发送全部页"
	lblTaskList      = "← 任务列表"
	lblDraft         = "📝 继续草稿"
	lblReview        = "📝 核对并调整"
	lblBackConfig    = "← 测试配置"
	lblBackSettings  = "← 偏好与设置"
	lblLight         = "🪶 轻量检查"
	lblCapabilities  = "📡 后端能力"
	lblPrevGroup     = "⬅️ 上一组"
	lblNextGroup     = "➡️ 下一组"
	lblPrevPage      = "⬅️ 上一页"
	lblNextPage      = "➡️ 下一页"
	lblPrevBackend   = "⏮ 上个后端"
	lblNextBackend   = "⏭ 下个后端"

	// Fix actions on blocked confirmation and /test failure cards.
	lblClearFilter     = "🧹 清除筛选"
	lblDropUnavailable = "✂️ 剔除不可用项并开测"
	lblLightRun        = "🪶 轻量检查并开测"
	lblResetParamsRun  = "♻️ 恢复默认参数并开测"

	// Item, filter, parameter, style and rule sub-cards.
	lblDone           = "✅ 完成"
	lblSelectAll      = "☑️ 全选"
	lblSelectNone     = "⬜ 清空"
	lblCategoryOn     = "☑️ 整类开"
	lblCategoryOff    = "⬜ 整类关"
	lblCategoryAll    = "☑️ 整类全选"
	lblCategoryNone   = "⬜ 整类清空"
	lblBackCategories = "← 返回分类"
	lblInclude        = "➕ 包含"
	lblExclude        = "➖ 排除"
	lblIncludeRegex   = "✳️ 包含正则"
	lblExcludeRegex   = "✴️ 排除正则"
	lblFilterProto    = "📶 按协议筛选"
	lblAllProtocols   = "📶 全部协议"
	lblConcurrency         = "🔀 并发"
	lblTimeout             = "⏳ 超时"
	lblNodeLimit           = "📦 单节点流量"
	lblBackendModeParallel = "⚡ 多后端：并发联测"
	lblBackendModePipeline = "⏩ 多后端：流水线"
	lblBackendModeSerial   = "🔗 多后端：串行依次"
	lblUnlimited           = "♾️ 不限"
	lblResetDefault   = "♻️ 恢复默认"
	lblBackParams     = "← 返回参数"
	lblHideColumns    = "🙈 隐藏列"
	lblPageSize       = "📑 每页节点"
	lblStyleSort      = "↕️ 排序方式"
	lblStyleText      = "✍️ 标题与文案"
	lblStyleTitle     = "🏷 标题"
	lblStyleBrand     = "🔖 品牌"
	lblStyleFooter    = "🔻 页脚"
	lblShowAll        = "👁 全部显示"
	lblBackStyle      = "← 返回样式"
	lblClearValue     = "🧽 清除当前值"
	lblSetDefault     = "⭐ 设为默认"
	lblUnsetDefault   = "☆ 取消默认"
	lblDeleteRule     = "🗑 删除规则"
	lblConfirmLink    = "🔗 确认关联"
	lblShare          = "📤 分享到原话题"

	// Group and invitation cards.
	lblMyQuota              = "👤 我的额度"
	lblGroupQuota           = "🏢 本群额度"
	lblCancel               = "✖ 取消"
	lblDiscardDraft         = "✖ 放弃草稿"
	lblLiveReportDM         = "📊 私聊看实时"
	lblReportDM             = "🖼 私聊看原图"
	lblReportGroupDoc       = "🖼 群内发原图"
	lblPublishGroupDoc      = "📤 公开到本群"
	lblPickItems            = "☑️ 自选检测项"
	lblCustomItems          = "🧪 自选检测项"
	lblDMAdjust             = "💬 私聊调整"
	lblDMConfirm            = "💬 私聊确认"
	lblDMConfirmInvite      = "✅ 前往私聊确认"
	lblDMSubmit             = "💬 私聊提交"
	lblDMFill               = "💬 私聊填写"
	lblDMOpen               = "💬 前往私聊"
	lblBackInvite           = "← 返回邀请卡"
	lblBackAdjust           = "← 返回调整"
	lblBackGroup            = "💬 返回群聊"
	lblReissueInvite        = "🔁 重新发起"
	lblToggleOpenInvite     = "👥 切换为开放邀请"
	lblToggleSelfInvite     = "👤 切回仅本人提交"
	lblSwitchPersonalQuota  = "💳 切到个人额度"
	lblSwitchGroupQuota     = "💳 切回本群额度"
	lblAllowInviteePickOff  = "☐ 允许受邀人自选"
	lblAllowInviteePickOn   = "✓ 允许受邀人自选"
	lblRequireConfirmOff    = "☐ 需我确认后再测"
	lblRequireConfirmOn     = "✓ 需我确认后再测"
	lblConfirmRun           = "✅ 开始测试"
	lblSubmitSponsorConfirm = "📤 提交给发起人确认"
	lblKeywordFilter        = "🔍 关键词筛选"
	lblResend               = "🔁 重新发送"
	lblKeepInvite           = "✍️ 继续提交"
	lblLeaveInvite          = "❌ 放弃邀请并执行"
	lblAbandonInvite        = "❌ 放弃邀请"
	lblBackTask             = "← 返回任务"
	lblDiagnostic           = "🔬 高级诊断"
	lblStartDiagnostic      = "🚀 开始诊断"
	lblDiagChangeMode       = "← 换模式"
	lblDiagBackReport       = "← 返回原报告"
	lblDiagPickNode         = "🎯 选择节点"
	lblDiagAllNodes         = "🌐 全部节点"
	lblDiagTraceToggle      = "⚡ 切为快速快照"
	lblDiagMTRToggle        = "📡 切为多轮 MTR"

	// Mini App buttons: exactly four names.
	lblAppOpen     = "🌐 打开工作台"  // no context: home, onboarding, group cards
	lblAppContinue = "🌐 在工作台继续" // a launch draft, confirmation or pending decision
	lblAppView     = "🌐 在工作台查看" // a task or invitation task detail and report
	lblAppSubmit   = "🌐 网页提交"   // the invitee submission page
)

// vocabulary lists every fixed button name; tests use it to check that cards
// only use the shared names.
var vocabulary = []string{
	lblHome, lblSettings, lblAccount, lblHelp, lblTasks, lblLaunch, lblAdjust,
	lblBackConfirm, lblBack, lblItems, lblDefaultItems, lblDefaultPlan, lblBackends, lblDefaultBackends, lblManualBackend, lblMultiSelectBackend, lblSingleSelectBackend, lblSwitchBackend, lblChangeBackend, lblChangePreset, lblParams,
	lblFilter, lblPresets, lblRules, lblSavedPresets, lblSaveRule, lblStyle, lblConfig, lblLanguage,
	lblReport, lblRetest, lblRetestBackend, lblRetestPreset, lblNewTest, lblStop, lblRefresh, lblRefreshState,
	lblLiveReport, lblPickPages, lblAllPages, lblTaskList, lblDraft, lblLight,
	lblCapabilities, lblReview, lblBackConfig, lblBackSettings, lblPrevGroup, lblNextGroup, lblPrevPage, lblNextPage,
	lblPrevBackend, lblNextBackend,
	lblClearFilter, lblDropUnavailable, lblLightRun, lblResetParamsRun,
	lblDone, lblSelectAll, lblSelectNone, lblCategoryOn, lblCategoryOff, lblCategoryAll, lblCategoryNone,
	lblBackCategories, lblInclude, lblExclude, lblIncludeRegex, lblExcludeRegex, lblFilterProto, lblAllProtocols,
	lblConcurrency, lblTimeout, lblNodeLimit, lblBackendModeParallel, lblBackendModePipeline, lblBackendModeSerial, lblUnlimited, lblResetDefault, lblBackParams, lblHideColumns,
	lblPageSize, lblStyleSort, lblStyleText, lblStyleTitle, lblStyleBrand, lblStyleFooter, lblShowAll, lblBackStyle, lblClearValue,
	lblSetDefault, lblUnsetDefault, lblDeleteRule, lblConfirmLink, lblShare,
	lblMyQuota, lblGroupQuota, lblCancel, lblDiscardDraft, lblLiveReportDM, lblReportDM, lblReportGroupDoc, lblPublishGroupDoc, lblPickItems, lblCustomItems, lblBackInvite, lblBackAdjust, lblBackGroup,
	lblDMAdjust, lblDMConfirm, lblDMConfirmInvite, lblDMSubmit, lblDMFill, lblDMOpen,
	lblReissueInvite, lblToggleOpenInvite, lblToggleSelfInvite, lblSwitchPersonalQuota, lblSwitchGroupQuota,
	lblAllowInviteePickOff, lblAllowInviteePickOn, lblRequireConfirmOff, lblRequireConfirmOn,
	lblConfirmRun, lblSubmitSponsorConfirm, lblKeywordFilter, lblResend,
	lblKeepInvite, lblLeaveInvite, lblAbandonInvite, lblBackTask,
	lblDiagnostic, lblStartDiagnostic, lblDiagChangeMode, lblDiagBackReport, lblDiagPickNode, lblDiagAllNodes, lblDiagTraceToggle, lblDiagMTRToggle,
	lblAppOpen, lblAppContinue, lblAppView, lblAppSubmit,
}

// navRow builds the closing navigation row from non-empty choices.
func navRow(items ...choice) []choice {
	var row []choice
	for _, c := range items {
		if c.label != "" {
			row = append(row, c)
		}
	}
	return row
}

func homeChoice() choice { return choice{lblHome, "home", ""} }

// miniAppURL is the t.me direct link that opens the Mini App inside Telegram
// with an optional start parameter.
func miniAppURL(bot, app, start string) string {
	u := "https://t.me/" + bot + "/" + app
	if start != "" {
		u += "?startapp=" + start
	}
	return u
}

// appButton returns a Mini App button, or false when the Mini App is not
// configured or the bot name is unknown.
func (b *Bot) appButton(ctx context.Context, l lang, label, start string) (button, bool) {
	if b.cfg.MiniAppName == "" {
		return button{}, false
	}
	name, err := b.botName(ctx)
	if err != nil {
		return button{}, false
	}
	return button{Text: tr(l, label), URL: miniAppURL(name, b.cfg.MiniAppName, start)}, true
}

// insertBeforeNav places extra rows right above the last (navigation) row.
func insertBeforeNav(keys keyboard, extra ...[]button) keyboard {
	if len(extra) == 0 {
		return keys
	}
	if len(keys) == 0 {
		return append(keys, extra...)
	}
	last := keys[len(keys)-1]
	out := append(keyboard{}, keys[:len(keys)-1]...)
	out = append(out, extra...)
	return append(out, last)
}

// controlTaskTitles are the default task titles control derives from the
// selected categories; cards translate them like other catalog phrases.
var controlTaskTitles = []string{"综合节点检测", "节点测速", "拓扑与服务检测", "服务可用性检测", "网络拓扑检测", "连通性检测", "节点检测"}

// Callback toasts that explain why a tap did nothing.
const (
	toastExpired      = "⌛ 按钮已过期，请使用最新卡片"
	toastOwnerOnly    = "🚫 仅发起人可操作此卡片"
	toastGroupChanged = "🚫 群权限已变更"
	toastRetryLater   = "❌ 暂时无法完成，请稍后重试"
)

// transientNoticeLife is how long short group notices (usage hints, the bare
// /test hint, the not-enabled group card) stay before the bot deletes them.
const transientNoticeLife = 60 * time.Second

// groupNoticeQuiet is the window in which a group is told at most once that
// testing is not enabled there.
const groupNoticeQuiet = 10 * time.Minute
