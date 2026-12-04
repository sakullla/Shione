package telegram

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// itemsPerCategoryPage is the number of item toggles on one page of a category detail card (2 columns x 6 rows).
const itemsPerCategoryPage = 12

var commonFilterProtocols = []string{
	"vmess", "vless", "trojan",
	"ss", "hysteria2", "tuic",
	"anytls", "socks5", "http",
}

func (b *Bot) action(ctx context.Context, q *CallbackQuery) error {
	if q.From == nil || q.From.IsBot || q.Message == nil {
		return nil
	}
	l := langFor(q.From.LanguageCode)
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	var a actionRecord
	err := b.db.QueryRowContext(ctx, `SELECT actor,tgid,chat,thread,slot,version,command,value FROM tg_actions WHERE id=? AND expires>?`, q.Data, b.now().Unix()).Scan(&a.Actor, &a.TGID, &a.Chat, &a.Thread, &a.Key, &a.Version, &a.Command, &a.Value)
	actor, resolveErr := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(q.From.ID, 10))
	if err != nil || resolveErr != nil || a.Actor != actor || q.From.ID != a.TGID || q.Message.Chat.ID != a.Chat || q.Message.ThreadID != a.Thread {
		return toast("⌛ 按钮已失效或不属于你")
	}
	if a.Chat < 0 {
		return b.groupAction(ctx, q, a, actor, l)
	}
	s, err := b.loadSession(ctx, actor, a.TGID, a.Key)
	if err != nil {
		return err
	}
	s.lang = l
	if a.Version != 0 && a.Version != s.Version {
		if a.Command == "confirm" && s.TaskID != "" && a.Value == draftVersion(s.DraftID, s.Revision) {
			if _, e := b.ctrl.Status(ctx, actor, s.TaskID); e == nil {
				return toast("✅ 任务已受理，进度见当前卡片")
			}
		}
		return toast("🔄 草稿已更新，请使用最新卡片")
	}
	// Cheap checks answer with a toast and leave the card untouched.
	if text := precheck(s, a); text != "" {
		return toast(text)
	}
	if s.GroupID != "" && a.Command != "fresh" {
		if _, err = b.ctrl.RequireGroup(ctx, actor, s.GroupID, false); err != nil {
			return toast("🚫 群权限不可用")
		}
	}
	if a.Command != "stop" {
		if err = b.answer(ctx, q.ID, ""); err != nil {
			return err
		}
	}
	s.replyTo = q.Message.MessageID
	// Navigation replaces the tapped card. Progress cards belong to delivery
	// and are kept; navigation from them opens a new card.
	if !b.isDeliveryCard(ctx, a.Chat, q.Message.MessageID) {
		s.editCard = q.Message.MessageID
	}
	s.Version++
	switch a.Command {
	case "include", "exclude", "include-regex", "exclude-regex", "save":
	default:
		s.Pending = ""
	}
	// Live task buttons use the task ID and always re-check access. Draft
	// buttons are tied to one actor, private slot and revision.
	switch a.Command {
	case "fresh":
		s = &session{Key: "personal", TGID: a.TGID, Actor: actor, ChatID: a.Chat, Version: s.Version + 1, editCard: s.editCard, lang: l}
		err = b.card(ctx, s, "新测试\n发送订阅链接、节点链接或配置文件立即开始测试。")
	case "home":
		err = b.home(ctx, s)
	case "history":
		err = b.tasksCard(ctx, s, atoi(a.Value))
	case "rules":
		err = b.rulesCard(ctx, s, atoi(a.Value))
	case "presets":
		err = b.presetCard(ctx, s)
	case "preset-quick":
		var cat control.CatalogView
		cat, err = b.ctrl.Catalog(ctx, s.Actor, s.GroupID, catalogBackends(s))
		if err == nil {
			for _, qp := range cat.QuickPresets {
				if qp.ID == a.Value {
					err = b.applyQuickPreset(ctx, s, qp)
					break
				}
			}
		}
		if err == nil {
			err = b.presetCard(ctx, s)
		}
	case "preset-rule":
		var cat control.CatalogView
		cat, err = b.ctrl.Catalog(ctx, s.Actor, s.GroupID, catalogBackends(s))
		if err == nil {
			for _, r := range cat.Rules {
				if r.ID == a.Value {
					err = b.applyDefaultRule(ctx, s, r)
					break
				}
			}
		}
		if err == nil {
			err = b.presetCard(ctx, s)
		}
	case "style":
		err = b.styleCard(ctx, s)
	case "style-theme":
		theme := a.Value
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.Theme = theme })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-scale":
		scale := atoi(a.Value)
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.Scale = scale })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-sort":
		sortBy := a.Value
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.SortBy = sortBy })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-mask":
		defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
		if dErr != nil {
			err = dErr
		} else {
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
				eff := effectiveReportPrefs(p.ReportPrefs, defaults)
				next := !(eff.MaskIP == nil || *eff.MaskIP)
				p.ReportPrefs.MaskIP = &next
			})
		}
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-reset":
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs = model.ReportPreferences{} })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "more":
		err = b.moreCard(ctx, s)
	case "current-preview":
		err = b.previewCard(ctx, s, s.LastPreview, "")
	case "preview":
		if s.Input == nil && hasActiveDraft(s) {
			err = b.previewCard(ctx, s, s.LastPreview, "")
		} else {
			err = b.previewAndReply(ctx, s)
		}
	case "items":
		if err = b.ensureOffered(ctx, s); err == nil {
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "items-cat":
		if err = b.ensureOffered(ctx, s); err == nil {
			catID, pageStr, _ := strings.Cut(a.Value, "|")
			err = b.itemsCategoryDetailCard(ctx, s, catID, atoi(pageStr))
		}
	case "items-cat-toggle":
		if err = b.ensureOffered(ctx, s); err == nil {
			toggleCategoryItems(s, a.Value)
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "items-cat-on":
		if err = b.ensureOffered(ctx, s); err == nil {
			setCategoryItems(s, a.Value, true)
			err = b.itemsCategoryDetailCard(ctx, s, a.Value, 0)
		}
	case "items-cat-off":
		if err = b.ensureOffered(ctx, s); err == nil {
			setCategoryItems(s, a.Value, false)
			err = b.itemsCategoryDetailCard(ctx, s, a.Value, 0)
		}
	case "items-all":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.Items, s.ItemsKnown, s.ItemsModified = nil, true, true
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "items-none":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.Items, s.ItemsKnown, s.ItemsModified = []string{}, true, true
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "draft-options":
		b.hydratePersonalPrefs(ctx, s)
		err = b.filterCard(ctx, s)
	case "filter-proto":
		b.hydratePersonalPrefs(ctx, s)
		err = b.protocolFilterCard(ctx, s)
	case "pick-proto":
		b.hydratePersonalPrefs(ctx, s)
		s.Filter.Protocols = toggled(s.Filter.Protocols, a.Value)
		if s.GroupID == "" {
			f := s.Filter
			_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.LastFilter = f })
		}
		err = b.protocolFilterCard(ctx, s)
	case "filter-proto-clear":
		b.hydratePersonalPrefs(ctx, s)
		s.Filter.Protocols = nil
		if s.GroupID == "" {
			f := s.Filter
			_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.LastFilter = f })
		}
		err = b.protocolFilterCard(ctx, s)
	case "backends":
		err = b.backendsCard(ctx, s)
	case "capabilities":
		index, page, _ := strings.Cut(a.Value, "/")
		err = b.capabilitiesCard(ctx, s, atoi(index), atoi(page))
	case "pick-item":
		idxStr, rest, hasCat := strings.Cut(a.Value, "|")
		index := atoi(idxStr)
		s.Items = toggled(effectiveItems(s), s.Offered[index].ID)
		s.ItemsKnown = true
		s.ItemsModified = true
		if hasCat {
			catID, pageStr, _ := strings.Cut(rest, "|")
			err = b.itemsCategoryDetailCard(ctx, s, catID, atoi(pageStr))
		} else {
			catID := categoryOf(s.Offered[index]).id
			err = b.itemsCategoryDetailCard(ctx, s, catID, 0)
		}
	case "pick-backend":
		s.Backends = toggled(s.Backends, a.Value)
		s.BackendsModified = true
		err = b.backendsCard(ctx, s)
	case "ready":
		if s.GroupID == "" {
			chosenItems := slices.Clone(s.Items)
			itemsModified := s.ItemsModified
			chosenBackends := slices.Clone(s.Backends)
			backendsModified := s.BackendsModified
			if itemsModified || backendsModified {
				_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					if itemsModified {
						p.DefaultRuleID = ""
						p.LastItems = chosenItems
					}
					if backendsModified {
						p.LastBackends = chosenBackends
					}
				})
			}
		}
		s.ItemsModified = false
		s.BackendsModified = false
		if s.Input != nil && s.TaskID == "" {
			err = b.previewAndReply(ctx, s)
		} else if hasActiveDraft(s) {
			err = b.previewCard(ctx, s, s.LastPreview, "")
		} else {
			err = b.presetCard(ctx, s)
		}
	case "light":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.Items = lightItems(s)
			s.ItemsKnown = true
			err = b.previewAndReply(ctx, s)
		}
	case "light-run":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.Items = lightItems(s)
			s.ItemsKnown = true
			err = b.directLaunchWithSession(ctx, s)
		}
	case "fix-drop-unavailable":
		var cat control.CatalogView
		cat, err = b.ctrl.Catalog(ctx, s.Actor, s.GroupID, s.Backends)
		if err == nil {
			s.Offered = append([]model.TestItem(nil), cat.Items...)
			filtered := intersectAvailable(effectiveItems(s), s.Offered)
			if len(filtered) == 0 {
				for _, it := range s.Offered {
					if it.Enabled {
						filtered = append(filtered, it.ID)
					}
				}
			}
			s.Items = filtered
			s.ItemsKnown = true
			if s.GroupID == "" {
				saved := slices.Clone(filtered)
				_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					p.DefaultRuleID = ""
					p.LastItems = saved
				})
			}
			err = b.directLaunchWithSession(ctx, s)
		}
	case "fix-reset-params":
		s.Params = control.Params{}
		if s.GroupID == "" {
			_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
				p.LastParams = control.Params{}
			})
		}
		err = b.directLaunchWithSession(ctx, s)
	case "include", "exclude", "include-regex", "exclude-regex", "save":
		s.Pending = a.Command
		prompt := map[string]string{
			"include":       "包含关键词\n发送要保留的节点关键词，多个用逗号分隔。",
			"exclude":       "排除关键词\n发送要排除的节点关键词，多个用逗号分隔。",
			"include-regex": "包含正则\n发送保留节点的正则表达式（发送 clear 清除）。",
			"exclude-regex": "排除正则\n发送排除节点的正则表达式（发送 clear 清除）。",
			"save":          "存为规则\n发送规则名称。",
		}[a.Command]
		backLabel, backCmd := backCommandFor(s)
		if a.Command != "save" {
			backLabel, backCmd = "返回", "draft-options"
			if hasActiveDraft(s) && (a.Command == "include" || a.Command == "exclude") {
				backLabel, backCmd = "返回", "current-preview"
			}
		}
		err = b.card(ctx, s, prompt, []choice{{backLabel, backCmd, ""}})
	case "filter-clear":
		err = b.handleFilter(ctx, s, "clear")
	case "confirm":
		s.confirmCard = q.Message.MessageID
		err = b.confirm(ctx, s, s.DraftID, s.Revision)
	case "status":
		err = b.taskCard(ctx, s, a.Value)
	case "pages":
		err = b.pagesCard(ctx, s, a.Value, 0)
	case "morepages":
		id, p, _ := strings.Cut(a.Value, "|")
		err = b.pagesCard(ctx, s, id, atoi(p))
	case "page":
		id, p, _ := strings.Cut(a.Value, "|")
		err = b.sendSinglePage(ctx, s, id, atoi(p))
	case "stop":
		if _, e := b.ctrl.Cancel(ctx, s.Actor, a.Value); e != nil {
			err = toast("❌ 未能中止，请刷新查看")
		} else if err = toast("⏹ 已请求中止"); err == nil && s.editCard > 0 {
			err = b.taskCard(ctx, s, a.Value)
		}
	case "retest":
		err = b.retestCard(ctx, s, a.Value)
	case "rule":
		err = b.ruleCard(ctx, s, a.Value)
	case "link":
		err = b.ctrl.ConfirmTelegramLink(ctx, strconv.FormatInt(a.TGID, 10), a.Value)
		if err == nil {
			err = b.card(ctx, s, "✅ 身份已确认\n请回到网页完成绑定。")
		}
	case "share":
		err = b.share(ctx, s, a.Value)
	default:
		err = b.reply(ctx, a.Chat, "⌛ 按钮已过期")
	}
	if err != nil {
		var re *control.RequestError
		if errors.As(err, &re) {
			err = b.replyControlError(ctx, a.Chat, err)
		}
	}
	return errors.Join(err, b.saveSession(ctx, s, true))
}

// groupAction handles buttons on group cards: scope choice, the next-test
// shortcut and the live task buttons.
func (b *Bot) groupAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, l lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	switch a.Command {
	case "group-new":
		if _, e := b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(a.Chat, 10), false); e != nil {
			return toast("🚫 群权限不可用")
		}
		if e := b.answer(ctx, q.ID, ""); e != nil {
			return e
		}
		s := &session{Actor: actor, TGID: a.TGID, ChatID: a.Chat, ThreadID: a.Thread, lang: l}
		return b.card(ctx, s, "新测试 · 选择额度", quotaChoices(""))
	case "group-report", "group-stop", "group-refresh", "group-retest":
		status, e := b.ctrl.Status(ctx, actor, a.Value)
		if e != nil || status.GroupID != strconv.FormatInt(a.Chat, 10) {
			return toast("🚫 群权限已变更")
		}
		if a.Command == "group-stop" {
			if _, e = b.ctrl.Cancel(ctx, actor, a.Value); e != nil {
				return toast("❌ 未能中止，请刷新查看")
			}
			return toast("⏹ 已请求中止")
		}
		if a.Command == "group-refresh" {
			summary, sumErr := b.ctrl.Summary(ctx, actor, a.Value)
			if sumErr != nil {
				return toast("❌ 暂时无法刷新")
			}
			d := delivery{Task: a.Value, Actor: actor, TG: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID, Kind: "group"}
			body := groupSummary(l, summary.State, summary.Nodes, summary.Successful, summary.Failed, summary.Progress, b.now())
			keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
			if keyErr == nil {
				b.deliveryMu.Lock()
				if b.edit(ctx, a.Chat, q.Message.MessageID, body, keys) == nil {
					_, _ = b.db.ExecContext(ctx, `UPDATE tg_delivery SET card=?,last_text=? WHERE task=? AND chat=? AND thread=? AND kind=? AND state='pending'`,
						q.Message.MessageID, body, d.Task, d.Chat, d.Thread, d.Kind)
				}
				b.deliveryMu.Unlock()
			}
			return toast("🔄 已刷新")
		}
		if a.Command == "group-retest" {
			groupID := strconv.FormatInt(a.Chat, 10)
			newLaunch := launch{ID: nonce(), Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, GroupID: groupID}
			if e = b.createLaunch(ctx, newLaunch); e != nil {
				return toast("❌ 暂时无法发起复测")
			}
			p, pErr := b.ctrl.RetestPreview(ctx, actor, a.Value, newLaunch.ID)
			if pErr != nil {
				return toast("❌ 无法复用原任务配置")
			}
			b.deliveryMu.Lock()
			st, subErr := b.ctrl.Submit(ctx, actor, control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if subErr == nil {
				d := delivery{Task: st.TaskID, Actor: actor, TG: a.TGID, Chat: a.Chat, Thread: a.Thread, Kind: "group"}
				if summary, sumErr := b.ctrl.Summary(ctx, actor, st.TaskID); sumErr == nil {
					body := groupSummary(l, summary.State, summary.Nodes, summary.Successful, summary.Failed, summary.Progress, b.now())
					keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
					if keyErr == nil {
						if msg, sendErr := b.client.sendCard(ctx, a.Chat, a.Thread, body, keys); sendErr == nil {
							_ = b.setCard(ctx, d, msg.MessageID, body)
						}
					}
				}
				b.deliveryMu.Unlock()
				return toast("🔁 已在本话题发起复测")
			}
			b.deliveryMu.Unlock()
			return toast("❌ 复测未启动，请私聊调整")
		}
		if err := toast("📬 已发送到你的私聊"); err != nil {
			return err
		}
		return b.sendSinglePage(ctx, &session{TGID: a.TGID, ChatID: a.TGID, Actor: actor, lang: l}, a.Value, 1)
	case "personal", "group":
		if err := b.answer(ctx, q.ID, ""); err != nil {
			return err
		}
		return b.chooseGroup(ctx, launch{ID: q.Data, Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID}, a.Command, a.Value, l)
	}
	return toast("请在私聊操作")
}

// precheck validates a draft button against the session without side
// effects. A non-empty result is shown as a toast.
func precheck(s *session, a actionRecord) string {
	switch a.Command {
	case "pick-item":
		idxStr, _, _ := strings.Cut(a.Value, "|")
		index := atoi(idxStr)
		if index < 0 || index >= len(s.Offered) {
			return "⌛ 选项已失效"
		}
		if !s.Offered[index].Enabled {
			return "⛔ 该项当前不可用"
		}
	case "ready":
		if len(effectiveItems(s)) == 0 {
			return "☑️ 请至少选择 1 个检测项"
		}
		if s.Input != nil && s.TaskID == "" && len(s.Backends) == 0 {
			return "🖥 请至少选择 1 个后端"
		}
	case "light", "light-run":
		if len(s.Offered) > 0 && len(lightItems(s)) == 0 {
			return "⚡ 当前后端没有轻量检测项"
		}
	case "confirm":
		if a.Value != draftVersion(s.DraftID, s.Revision) {
			return "🔄 草稿已更新，请重新预览"
		}
	case "rule":
		if s.Input == nil {
			return "📭 请先发送订阅，再套用规则"
		}
	}
	return ""
}

func lightItems(s *session) []string {
	var items []string
	for _, id := range []string{engine.ItemTCPPing, engine.ItemHTTP, engine.ItemPacketLoss} {
		if item, ok := offeredItem(s.Offered, id); ok && item.Enabled {
			items = append(items, id)
		}
	}
	return items
}

func (b *Bot) answer(ctx context.Context, id, text string) error {
	return b.client.call(ctx, "answerCallbackQuery", map[string]any{"callback_query_id": id, "text": text}, nil)
}
func atoi(s string) int { n, _ := strconv.Atoi(s); return n }
func toggled(ids []string, id string) []string {
	out := slices.Clone(ids)
	if index := slices.Index(out, id); index >= 0 {
		return slices.Delete(out, index, index+1)
	}
	return append(out, id)
}
func draftVersion(id string, rev int) string { return fmt.Sprintf("%s/%d", id, rev) }
func (s *session) matchesPreview() bool {
	return s.TaskID == "" && s.DraftID != "" && slices.Equal(s.LastPreview.SelectedBackends, s.Backends) && slices.Equal(s.LastPreview.Selection.Selected, effectiveItems(s)) && sameParams(s.Params, s.LastPreview.Params) && s.previewed == s.currentKey()
}

// sameParams compares the parameters the way control stores them. The speed
// durations are compared as entered: 0 means the effective default of each
// backend, which is not necessarily the engine default an explicit value may
// equal, so a draft previewed with one cannot be confirmed for the other.
func sameParams(a, b control.Params) bool {
	return a.Normalized() == b.Normalized() && a.DownloadSeconds == b.DownloadSeconds && a.UploadSeconds == b.UploadSeconds
}

// previewCard shows the draft. During a callback it replaces the tapped card;
// the message carrying the preview is recorded for the launch so a later
// confirmation turns that same message into the progress card.
func (b *Bot) previewCard(ctx context.Context, s *session, p control.Preview, prefix string) error {
	text := prefix + formatPreview(s.lang, p)
	zeroValid := p.Filtered == 0 && p.Valid == 0 && (s.Input != nil || len(p.BackendItems) == 0)
	var rows [][]choice
	if !zeroValid {
		if p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Restrictions) == 0 {
			rows = append(rows, []choice{{"开始测试", "confirm", draftVersion(p.DraftID, p.Revision)}})
		} else if s.Input != nil && p.Valid > 0 && p.Filtered == 0 && !p.Filter.Empty() {
			rows = append(rows, []choice{{"清除筛选", "filter-clear", ""}})
		}
		if s.Input != nil {
			rows = append(rows, []choice{{"检测项", "items", ""}, {"后端", "backends", ""}, {"更多", "more", ""}})
		} else if len(p.BackendItems) > 0 {
			rows = append(rows, []choice{{"后端能力", "capabilities", "0/0"}})
		}
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if !zeroValid && s.Input == nil && b.cfg.MiniAppName != "" && s.Launch != "" {
		if name, err := b.botName(ctx); err == nil {
			appBtn := button{Text: tr(s.lang, "在工作台继续"), URL: "https://t.me/" + name + "/" + b.cfg.MiniAppName + "?startapp=launch_" + s.Launch}
			if len(p.BackendItems) > 0 && len(keys) > 0 {
				keys[len(keys)-1] = append(keys[len(keys)-1], appBtn)
			} else {
				keys = append(keys, []button{appBtn})
			}
		}
	}
	msg, err := b.show(ctx, s, text, keys)
	if err == nil && s.Launch != "" && !zeroValid {
		_, err = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, s.Launch, s.ChatID, msg)
		if err == nil {
			// One message shows one draft: a card reused by another launch no
			// longer anchors the previous one.
			_, err = b.db.ExecContext(ctx, `DELETE FROM tg_preview_cards WHERE chat=? AND card=? AND launch<>?`, s.ChatID, msg, s.Launch)
		}
	}
	return err
}

// moreCard replaces the preview card in place with secondary draft actions.
func (b *Bot) moreCard(ctx context.Context, s *session) error {
	l := s.lang
	p := s.LastPreview
	lines := []string{tr(l, "更多设置")}
	if f := filterSummary(l, s.Filter); f != "" {
		lines = append(lines, fact(l, "筛选", f))
	} else {
		lines = append(lines, fact(l, "筛选", tr(l, "无")))
	}
	lines = append(lines, tr(l, "选择轻量检查、筛选节点、规则或后端能力。"))
	rows := [][]choice{
		{{"轻量检查", "light", ""}, {"筛选节点", "draft-options", ""}},
		{{"套用规则", "rules", ""}, {"存为规则", "save", ""}},
		{{"快捷方案", "presets", ""}, {"报告样式", "style", ""}},
	}
	var extra []choice
	if len(p.BackendItems) > 0 {
		extra = append(extra, choice{"后端能力", "capabilities", "0/0"})
	}
	if len(extra) > 0 {
		rows = append(rows, extra)
	}
	rows = append(rows, []choice{{"返回预览", "current-preview", ""}})
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if b.cfg.MiniAppName != "" && s.Launch != "" {
		if name, err := b.botName(ctx); err == nil {
			appBtn := button{Text: tr(l, "在工作台继续"), URL: "https://t.me/" + name + "/" + b.cfg.MiniAppName + "?startapp=launch_" + s.Launch}
			if len(extra) > 0 {
				idx := len(keys) - 2
				keys[idx] = append(keys[idx], appBtn)
			} else {
				last := keys[len(keys)-1]
				keys = append(keys[:len(keys)-1], []button{appBtn}, last)
			}
		}
	}
	_, err = b.show(ctx, s, strings.Join(lines, "\n"), keys)
	return err
}

// categoryEnabledIndexes returns the indices in s.Offered of enabled items
// belonging to category catID.
func categoryEnabledIndexes(s *session, catID string) []int {
	var out []int
	for i, item := range s.Offered {
		if item.Enabled && categoryOf(item).id == catID {
			out = append(out, i)
		}
	}
	return out
}

func toggleCategoryItems(s *session, catID string) {
	indexes := categoryEnabledIndexes(s, catID)
	if len(indexes) == 0 {
		return
	}
	chosen := effectiveItems(s)
	allOn := true
	for _, i := range indexes {
		if !slices.Contains(chosen, s.Offered[i].ID) {
			allOn = false
			break
		}
	}
	setCategoryItems(s, catID, !allOn)
}

func setCategoryItems(s *session, catID string, enable bool) {
	indexes := categoryEnabledIndexes(s, catID)
	chosen := slices.Clone(effectiveItems(s))
	if enable {
		for _, i := range indexes {
			id := s.Offered[i].ID
			if !slices.Contains(chosen, id) {
				chosen = append(chosen, id)
			}
		}
	} else {
		drop := make(map[string]bool, len(indexes))
		for _, i := range indexes {
			drop[s.Offered[i].ID] = true
		}
		kept := make([]string, 0, len(chosen))
		for _, id := range chosen {
			if !drop[id] {
				kept = append(kept, id)
			}
		}
		chosen = kept
	}
	s.Items = chosen
	s.ItemsKnown = true
	s.ItemsModified = true
}

// itemsCategoryOverviewCard shows categories with whole-category switches so
// users can toggle entire categories or dive into one category without deep pagination.
func (b *Bot) itemsCategoryOverviewCard(ctx context.Context, s *session) error {
	l := s.lang
	chosen := effectiveItems(s)
	chosenSet := make(map[string]bool, len(chosen))
	for _, id := range chosen {
		chosenSet[id] = true
	}
	var rows [][]choice
	for _, c := range categories {
		indexes := categoryEnabledIndexes(s, c.id)
		if len(indexes) == 0 {
			continue
		}
		on := 0
		for _, i := range indexes {
			if chosenSet[s.Offered[i].ID] {
				on++
			}
		}
		toggleLabel := "整类开"
		if on == len(indexes) {
			toggleLabel = "整类关"
		}
		rows = append(rows, []choice{
			{fmt.Sprintf("%s %s %d/%d", c.dot, tr(l, c.name), on, len(indexes)), "items-cat", c.id + "|0"},
			{toggleLabel, "items-cat-toggle", c.id},
		})
	}
	rows = append(rows, []choice{{"全选", "items-all", ""}, {"清空", "items-none", ""}, {"完成", "ready", ""}})
	counts, selected, available, unavailable := itemCounts(l, s)
	lines := append([]string{trf(l, "检测项 · 已选 %d/%d", selected, available)}, counts...)
	if unavailable > 0 {
		lines = append(lines, trf(l, "⚠️ 不可用 %d 项", unavailable))
	}
	return b.card(ctx, s, strings.Join(lines, "\n"), rows...)
}

// itemsCategoryDetailCard displays enabled items within one category in a
// compact 2-column grid (up to 12 items per page) with whole-category switches.
func (b *Bot) itemsCategoryDetailCard(ctx context.Context, s *session, catID string, page int) error {
	l := s.lang
	indexes := categoryEnabledIndexes(s, catID)
	if len(indexes) == 0 {
		return b.itemsCategoryOverviewCard(ctx, s)
	}
	pages := max(1, (len(indexes)+itemsPerCategoryPage-1)/itemsPerCategoryPage)
	if page < 0 || page >= pages {
		page = 0
	}
	chosen := effectiveItems(s)
	on := 0
	for _, i := range indexes {
		if slices.Contains(chosen, s.Offered[i].ID) {
			on++
		}
	}
	var rows [][]choice
	var row []choice
	slice := indexes[page*itemsPerCategoryPage : min(len(indexes), (page+1)*itemsPerCategoryPage)]
	for _, i := range slice {
		mark := "○ "
		if slices.Contains(chosen, s.Offered[i].ID) {
			mark = "✓ "
		}
		row = append(row, choice{mark + itemLabel(l, s.Offered[i]), "pick-item", fmt.Sprintf("%d|%s|%d", i, catID, page)})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	var nav []choice
	if page > 0 {
		nav = append(nav, choice{"上一页", "items-cat", fmt.Sprintf("%s|%d", catID, page-1)})
	}
	if page+1 < pages {
		nav = append(nav, choice{"下一页", "items-cat", fmt.Sprintf("%s|%d", catID, page+1)})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows,
		[]choice{{"整类全选", "items-cat-on", catID}, {"整类清空", "items-cat-off", catID}},
		[]choice{{"返回分类", "items", ""}, {"完成", "ready", ""}},
	)
	cat, _ := categoryByID(catID)
	lines := []string{fmt.Sprintf("%s %s · %s", cat.dot, tr(l, cat.name), trf(l, "已选 %d/%d", on, len(indexes)))}
	if pages > 1 {
		lines = append(lines, trf(l, "第 %d/%d 页", page+1, pages))
	}
	return b.card(ctx, s, strings.Join(lines, "\n"), rows...)
}

func (b *Bot) backendsCard(ctx context.Context, s *session) error {
	l := s.lang
	backends, err := b.ctrl.ScopedBackends(ctx, s.Actor, s.GroupID)
	if err != nil {
		return err
	}
	if isStandaloneSession(s) && !s.BackendsModified {
		if prefs, pErr := b.ctrl.GetUserPreferences(ctx, s.Actor); pErr == nil {
			s.Backends = filterKnownBackends(prefs.LastBackends, backends)
		}
	}
	var rows [][]choice
	var lines []string
	selected := 0
	for _, backend := range backends {
		mark := "○ "
		if slices.Contains(s.Backends, backend.ID) {
			mark = "✓ "
			selected++
		}
		lines = append(lines, backendDot(backend.State)+" "+fact(l, backend.Name, backendStateName(l, backend.State)))
		rows = append(rows, []choice{{mark + backend.Name, "pick-backend", backend.ID}})
	}
	rows = append(rows, []choice{{"完成", "ready", ""}})
	head := trf(l, "后端 · 已选 %d/%d", selected, len(backends))
	return b.card(ctx, s, strings.Join(append([]string{head}, lines...), "\n"), rows...)
}

func (b *Bot) filterCard(ctx context.Context, s *session) error {
	rows := [][]choice{
		{{"包含", "include", ""}, {"排除", "exclude", ""}},
		{{"包含正则", "include-regex", ""}, {"排除正则", "exclude-regex", ""}},
		{{"按协议筛选", "filter-proto", ""}},
	}
	backLabel, backCmd := backCommandFor(s)
	if hasActiveDraft(s) {
		backLabel = "返回"
	}
	last := []choice{{backLabel, backCmd, ""}}
	if !s.Filter.Empty() {
		last = append([]choice{{"清除筛选", "filter-clear", ""}}, last...)
	}
	return b.card(ctx, s, formatFilter(s.lang, s.Filter), append(rows, last)...)
}

func (b *Bot) protocolFilterCard(ctx context.Context, s *session) error {
	l := s.lang
	var rows [][]choice
	var row []choice
	for _, proto := range commonFilterProtocols {
		mark := "○ "
		if slices.Contains(s.Filter.Protocols, proto) {
			mark = "✓ "
		}
		row = append(row, choice{mark + proto, "pick-proto", proto})
		if len(row) == 3 {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	nav := []choice{{"全部协议", "filter-proto-clear", ""}, {"完成", "draft-options", ""}}
	rows = append(rows, nav)
	cur := tr(l, "全部")
	if len(s.Filter.Protocols) > 0 {
		cur = listJoin(l, s.Filter.Protocols)
	}
	return b.card(ctx, s, tr(l, "按协议筛选")+"\n"+fact(l, "协议", cur), rows...)
}

func (b *Bot) rulesCard(ctx context.Context, s *session, offset int) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return err
	}
	var rows [][]choice
	if offset < 0 || offset >= len(rules) {
		offset = 0
	}
	for _, r := range rules[offset:min(len(rules), offset+12)] {
		rows = append(rows, []choice{{r.Name, "rule", r.ID}})
	}
	if nav := listNavigation("rules", offset, len(rules)); len(nav) != 0 {
		rows = append(rows, nav)
	}
	text := tr(s.lang, "常用规则")
	if len(rules) == 0 {
		text += "\n" + tr(s.lang, "暂无规则，可在预览的「更多」中存为规则。")
	} else if s.Input == nil {
		text += "\n" + tr(s.lang, "先发送订阅，再选择规则。")
	}
	if hasActiveDraft(s) {
		rows = append(rows, []choice{{"返回预览", "current-preview", ""}})
	} else {
		rows = append(rows, []choice{{"主页", "home", ""}})
	}
	return b.card(ctx, s, text, rows...)
}
func (b *Bot) confirm(ctx context.Context, s *session, id string, rev int) error {
	if id == "" {
		return b.reply(ctx, s.ChatID, msgNoInput)
	}
	b.deliveryMu.Lock()
	defer b.deliveryMu.Unlock()
	// A button owns its preview bubble. A typed /run starts a new status reply.
	if s.Launch != "" {
		var saveErr error
		if s.confirmCard > 0 {
			_, saveErr = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, s.Launch, s.ChatID, s.confirmCard)
		} else if s.GroupID == "" {
			_, saveErr = b.db.ExecContext(ctx, "DELETE FROM tg_preview_cards WHERE launch=?", s.Launch)
		}
		if saveErr != nil {
			return saveErr
		}
	}
	status, err := b.ctrl.Submit(ctx, s.Actor, control.SubmitRequest{DraftID: id, Revision: rev})
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.TaskID = status.TaskID
	res, err := b.keys(ctx, s, b.taskChoices(ctx, status.TaskID, status.State.Terminal(), true))
	if err != nil {
		return err
	}
	body := liveStatus(s.lang, status, b.now())
	kind := "private"
	if s.GroupID != "" {
		kind = "monitor"
	}
	d := delivery{Task: status.TaskID, Chat: s.ChatID, Kind: kind}
	var anchor int64
	err = b.db.QueryRowContext(ctx, "SELECT card FROM tg_delivery WHERE task=? AND chat=? AND kind=?", d.Task, d.Chat, kind).Scan(&anchor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if anchor > 0 {
		if err = b.edit(ctx, d.Chat, anchor, body, res); err != nil {
			return err
		}
		return b.setCard(ctx, d, anchor, body)
	}
	if kind == "monitor" {
		_, err = b.client.sendCard(ctx, d.Chat, 0, body, res)
		return err
	}
	return b.bindPrivateProgressCard(ctx, s, status)
}

// bindPrivateProgressCard atomically claims an unsent private delivery row and
// sends the initial live progress card so deliveryLoop edits it in place.
// Caller must hold b.deliveryMu.
func (b *Bot) bindPrivateProgressCard(ctx context.Context, s *session, status model.TaskStatus) error {
	res, err := b.keys(ctx, s, b.taskChoices(ctx, status.TaskID, status.State.Terminal(), true))
	if err != nil {
		return err
	}
	body := liveStatus(s.lang, status, b.now())
	d := delivery{Task: status.TaskID, Chat: s.ChatID, Kind: "private"}
	result, err := b.db.ExecContext(ctx, "UPDATE tg_delivery SET state='uncertain',reason='尚未确认卡片送达' WHERE task=? AND chat=? AND kind='private' AND card=0 AND state='pending' AND next<=?", d.Task, d.Chat, b.now().UnixMilli())
	if err != nil {
		return err
	}
	claimed, err := result.RowsAffected()
	if err != nil || claimed != 1 {
		return err
	}
	msg, err := b.client.sendCard(ctx, d.Chat, 0, body, res)
	if err != nil {
		state, delay := deliveryFault(err)
		return errors.Join(err, b.recordDelivery(ctx, d, state, "卡片投递未完成；可在我的任务中查询", b.now().Add(delay)))
	}
	_, err = b.db.ExecContext(ctx, "UPDATE tg_delivery SET card=?,last_text=?,state='pending',reason='' WHERE task=? AND chat=? AND kind='private'", msg.MessageID, body, d.Task, d.Chat)
	return err
}
func (b *Bot) acceptPreview(ctx context.Context, s *session, p control.Preview) error {
	s.restorePreview(p)
	return b.previewCard(ctx, s, p, "")
}

func (s *session) restorePreview(p control.Preview) {
	s.LastPreview = p
	s.DraftID = p.DraftID
	s.Revision = p.Revision
	s.GroupID = p.GroupID
	s.Backends = p.SelectedBackends
	s.Params = p.Params
	s.ItemsKnown = true
	s.Items = slices.Clone(p.Selection.Selected)
	s.Offered = p.Selection.Offered
	s.Filter = p.Filter
	s.Input = nil
	s.TaskID = ""
	s.previewed = s.currentKey()
}

// taskChoices are the buttons of a progress card and a task detail card.
func (b *Bot) taskChoices(ctx context.Context, id string, terminal, share bool) [][]choice {
	var rows [][]choice
	if terminal {
		rows = append(rows, []choice{{"获取报告", "pages", id}, {"复测", "retest", id}, {"新测试", "fresh", ""}})
	} else {
		rows = append(rows, []choice{{"实时报告", "page", id + "|1"}, {"中止", "stop", id}})
	}
	if share {
		var count int
		if b.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=? AND group_id='' AND chat<0", id).Scan(&count) == nil && count > 0 {
			rows = append(rows, []choice{{"分享到原话题", "share", id}})
		}
	}
	return rows
}

// taskView renders the task detail card: status, delivery problems, task
// buttons and navigation back to the list.
func (b *Bot) taskView(ctx context.Context, s *session, status model.TaskStatus) error {
	rows := b.taskChoices(ctx, status.TaskID, status.State.Terminal(), true)
	nav := []choice{{"我的任务", "history", ""}}
	if !status.State.Terminal() {
		nav = append([]choice{{"刷新", "status", status.TaskID}}, nav...)
	}
	rows = append(rows, nav)
	return b.card(ctx, s, formatStatus(s.lang, status)+b.deliveryNote(ctx, s.lang, s.Actor, status.TaskID), rows...)
}

func (b *Bot) taskCard(ctx context.Context, s *session, id string) error {
	status, err := b.ctrl.Status(ctx, s.Actor, id)
	if err != nil {
		return err
	}
	s.TaskID = id
	return b.taskView(ctx, s, status)
}
func (b *Bot) pagesCard(ctx context.Context, s *session, id string, offset int) error {
	res, err := b.ctrl.Result(ctx, s.Actor, id)
	if err != nil {
		return err
	}
	_, _, total, err := b.reportOptions(ctx, s.Actor, res)
	if err != nil {
		return err
	}
	if total == 1 {
		return b.sendSinglePage(ctx, s, id, 1)
	}
	if offset < 0 || offset >= total {
		offset = 0
	}
	var rows [][]choice
	var row []choice
	for i := offset + 1; i <= min(total, offset+8); i++ {
		row = append(row, choice{trf(s.lang, "第 %d 页", i), "page", id + "|" + strconv.Itoa(i)})
		if len(row) == 4 {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	var nav []choice
	if offset > 0 {
		nav = append(nav, choice{"上一组", "morepages", id + "|" + strconv.Itoa(offset-8)})
	}
	if offset+8 < total {
		nav = append(nav, choice{"下一组", "morepages", id + "|" + strconv.Itoa(offset+8)})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows, []choice{{"返回", "status", id}})
	return b.card(ctx, s, trf(s.lang, "报告 · 共 %d 页", total), rows...)
}
func (b *Bot) share(ctx context.Context, s *session, id string) error {
	var d delivery
	d.Actor = s.Actor
	d.TG = s.TGID
	d.Task = id
	d.Kind = "share"
	err := b.db.QueryRowContext(ctx, "SELECT chat,thread,card FROM tg_launches WHERE task=? AND actor=? AND tgid=? AND group_id='' AND chat<0", id, s.Actor, s.TGID).Scan(&d.Chat, &d.Thread, &d.Card)
	if err != nil {
		return b.reply(ctx, s.ChatID, "📭 此任务没有可分享的原话题")
	}
	if _, err = b.ctrl.RequireGroup(ctx, s.Actor, strconv.FormatInt(d.Chat, 10), false); err != nil {
		return err
	}
	if _, err = b.ctrl.Summary(ctx, s.Actor, id); err != nil {
		return err
	}
	_, err = b.db.ExecContext(ctx, `INSERT OR IGNORE INTO tg_delivery(task,actor,tgid,chat,thread,card,kind) VALUES(?,?,?,?,?,?,'share')`, id, s.Actor, s.TGID, d.Chat, d.Thread, d.Card)
	if err != nil {
		return err
	}
	if err = b.deliverOne(ctx, d); err != nil {
		return b.reply(ctx, s.ChatID, "❌ 分享未完成，可在任务中查看状态")
	}
	var state string
	if err = b.db.QueryRowContext(ctx, "SELECT state FROM tg_delivery WHERE task=? AND chat=? AND thread=? AND kind='share'", d.Task, d.Chat, d.Thread).Scan(&state); err != nil {
		return err
	}
	if state == "sent" {
		return b.reply(ctx, s.ChatID, "📣 已分享到原话题")
	}
	return b.reply(ctx, s.ChatID, tr(s.lang, "📝 已记录分享请求")+b.deliveryNote(ctx, s.lang, s.Actor, id))
}

// reuseOrigin binds a fresh attempt to its own progress card, even when
// a previous group task is used as the source for retest.
func (b *Bot) reuseOrigin(ctx context.Context, s *session, group, previous string) (string, error) {
	l := launch{ID: nonce(), Actor: s.Actor, TGID: s.TGID, Chat: s.ChatID, GroupID: group}
	if group != "" {
		if _, err := b.ctrl.RequireGroup(ctx, s.Actor, group, false); err != nil {
			return "", err
		}
		var origin launch
		var err error
		if previous != "" {
			err = b.db.QueryRowContext(ctx, "SELECT chat,thread FROM tg_launches WHERE task=? AND group_id=?", previous, group).Scan(&origin.Chat, &origin.Thread)
		} else if s.Launch != "" && s.GroupID == group {
			origin, err = b.readLaunch(ctx, s.Launch)
		} else {
			return "", errors.New(tr(s.lang, "请先从相应群话题发起操作"))
		}
		if err != nil || origin.Chat >= 0 {
			return "", errors.New(tr(s.lang, "缺少原话题，请从群内重新发起"))
		}
		l.Chat = origin.Chat
		l.Thread = origin.Thread
	}
	if err := b.createLaunch(ctx, l); err != nil {
		return "", err
	}
	return l.ID, nil
}
func (b *Bot) retestCard(ctx context.Context, s *session, id string) error {
	status, err := b.ctrl.Status(ctx, s.Actor, id)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	l, err := b.reuseOrigin(ctx, s, status.GroupID, id)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	p, err := b.ctrl.RetestPreview(ctx, s.Actor, id, l)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.Launch = l
	s.Key = l
	return b.acceptPreview(ctx, s, p)
}
func (b *Bot) ruleCard(ctx context.Context, s *session, id string) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	if !slices.ContainsFunc(rules, func(r control.Rule) bool { return r.ID == id }) {
		return b.reply(ctx, s.ChatID, "🚫 规则不属于当前空间")
	}
	l, err := b.reuseOrigin(ctx, s, s.GroupID, "")
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	p, err := b.ctrl.RulePreview(ctx, s.Actor, id, *s.Input, l)
	if err != nil {
		return b.replyControlError(ctx, s.ChatID, err)
	}
	s.Launch = l
	return b.acceptPreview(ctx, s, p)
}

func (b *Bot) capabilitiesCard(ctx context.Context, s *session, index, page int) error {
	l := s.lang
	matrix := s.LastPreview.BackendItems
	backends := slices.Sorted(maps.Keys(matrix))
	if index < 0 || index >= len(backends) {
		return b.reply(ctx, s.ChatID, "该预览没有后端能力记录")
	}
	id := backends[index]
	name := id
	for _, view := range s.LastPreview.Backends {
		if view.ID == id && view.Name != "" {
			name = view.Name
		}
	}
	items := slices.Sorted(maps.Keys(matrix[id]))
	if page < 0 || page*10 >= len(items) {
		page = 0
	}
	lines := []string{trf(l, "后端能力 · %s %d/%d", name, index+1, len(backends))}
	for _, item := range items[page*10 : min(len(items), page*10+10)] {
		label := item
		if offered, ok := offeredItem(s.Offered, item); ok && offered.Label != "" {
			label = itemLabel(l, offered)
		}
		dot, state := "⚪", "未知"
		switch matrix[id][item] {
		case "available":
			dot, state = "🟢", "可用"
		case "unavailable":
			dot, state = "🔴", "不可用"
		}
		lines = append(lines, dot+" "+label+" · "+tr(l, state))
	}
	var nav, pages []choice
	choiceFor := func(label string, backend, offset int) choice {
		return choice{label, "capabilities", fmt.Sprintf("%d/%d", backend, offset)}
	}
	if index > 0 {
		nav = append(nav, choiceFor("上个后端", index-1, 0))
	}
	if index+1 < len(backends) {
		nav = append(nav, choiceFor("下个后端", index+1, 0))
	}
	if page > 0 {
		pages = append(pages, choiceFor("上一页", index, page-1))
	}
	if (page+1)*10 < len(items) {
		pages = append(pages, choiceFor("下一页", index, page+1))
	}
	var rows [][]choice
	if len(nav) != 0 {
		rows = append(rows, nav)
	}
	if len(pages) != 0 {
		rows = append(rows, pages)
	}
	rows = append(rows, []choice{{"返回预览", "current-preview", ""}})
	return b.card(ctx, s, strings.Join(lines, "\n"), rows...)
}
