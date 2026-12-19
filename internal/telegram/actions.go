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
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

// itemsPerCategoryPage is the number of item toggles on one page of a category detail card (2 columns x 6 rows).
const itemsPerCategoryPage = 12

var commonFilterProtocols = []string{
	"vmess", "vless", "trojan",
	"ss", "hysteria2", "tuic",
	"anytls", "socks5", "http",
}

func isSponsorInviteCommand(cmd string) bool {
	switch cmd {
	case "inv-cfg", "inv-back", "inv-cancel", "inv-reissue", "inv-presets", "inv-set-quick", "inv-set-rule",
		"inv-items", "inv-item-cat", "inv-item-toggle",
		"inv-backends", "inv-toggle-backend", "inv-pick-backend", "inv-pick-page", "inv-toggle-target", "inv-toggle-quota", "inv-toggle-pick",
		"inv-toggle-confirm", "inv-toggle-group-report":
		return true
	}
	return false
}

func isGroupSourceCommand(cmd string) bool {
	switch cmd {
	case "gs-run", "gs-cfg", "gs-back", "gs-presets", "gs-set-quick", "gs-set-rule",
		"gs-backends", "gs-toggle-backend", "gs-pick-backend", "gs-pick-page", "gs-pick-preset", "gs-toggle-multi", "gs-multi-toggle",
		"gs-toggle-quota", "gs-clear-filter", "gs-reset-params":
		return true
	}
	return false
}

func isInviteeDMCommand(cmd string) bool {
	switch cmd {
	case "inv-dm-presets", "inv-dm-set-preset", "inv-dm-items", "inv-dm-item-cat", "inv-dm-item-toggle",
		"inv-dm-confirm", "inv-dm-filter", "inv-dm-resend",
		"inv-dm-abandon", "inv-dm-back", "inv-page", "inv-pages", "inv-pages-all", "inv-slot-keep", "inv-slot-leave":
		return true
	}
	return false
}

func (b *Bot) action(ctx context.Context, q *CallbackQuery) error {
	if q.From == nil || q.From.IsBot || q.Message == nil {
		return nil
	}
	l := b.resolveUserLang(ctx, q.From.ID, q.From.LanguageCode)
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	var a actionRecord
	err := b.db.QueryRowContext(ctx, `SELECT actor,tgid,chat,thread,slot,version,command,value FROM tg_actions WHERE id=? AND expires>?`, q.Data, b.now().Unix()).Scan(&a.Actor, &a.TGID, &a.Chat, &a.Thread, &a.Key, &a.Version, &a.Command, &a.Value)
	actor, resolveErr := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(q.From.ID, 10))
	if err != nil || q.Message.Chat.ID != a.Chat || q.Message.ThreadID != a.Thread {
		return toast(toastExpired)
	}
	if resolveErr != nil {
		// ResolveTelegram fails only on an invalid ID or a storage error;
		// unbound users resolve to their own Telegram ID.
		return toast(toastRetryLater)
	}
	if strings.HasPrefix(a.Command, "diag-") {
		return b.diagnosticAction(ctx, q, a, actor, l)
	}
	if a.Chat < 0 {
		if isSponsorInviteCommand(a.Command) {
			if q.From.ID != a.TGID || a.Actor != actor {
				return toast("🚫 仅发起人可调整或取消此邀请")
			}
			return b.handleSponsorInviteAction(ctx, q, a, actor, l)
		}
		if isGroupSourceCommand(a.Command) {
			if q.From.ID != a.TGID || a.Actor != actor {
				return toast(toastOwnerOnly)
			}
			return b.handleGroupSourceAction(ctx, q, a, actor, l)
		}
		if a.Command == "group-report-doc" {
			return b.handleGroupReportDoc(ctx, q, a, actor, l, false)
		}
		if a.Command == "group-publish-doc" {
			if q.From.ID != a.TGID || a.Actor != actor {
				return toast("🚫 仅发起人可公开到本群")
			}
			return b.handleGroupReportDoc(ctx, q, a, actor, l, true)
		}
		if a.Command == "group-report" || a.Command == "group-refresh" {
			if q.From.ID == a.TGID && a.Actor == actor {
				return b.groupAction(ctx, q, a, actor, l)
			}
			return b.inviteeGroupTaskAction(ctx, q, a, l)
		}
		if q.From.ID != a.TGID || a.Actor != actor {
			return toast(toastOwnerOnly)
		}
		return b.groupAction(ctx, q, a, actor, l)
	}
	if isInviteeDMCommand(a.Command) {
		if q.From.ID != a.TGID {
			return toast(toastOwnerOnly)
		}
		return b.handleInviteeDMAction(ctx, q, a, actor, l)
	}
	if q.From.ID != a.TGID {
		return toast(toastOwnerOnly)
	}
	allowActorRefresh := a.Chat > 0 && (a.Command == "home" || a.Command == "help")
	if !allowActorRefresh && a.Actor != actor {
		// The Telegram identity was rebound since the card was sent.
		return toast(toastExpired)
	}
	if !knownPrivateCommand(a.Command) {
		return toast(toastExpired)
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
			return toast(toastGroupChanged)
		}
	}
	answered := false
	switch a.Command {
	case "stop", "params-dl", "params-ul", "params-dl-t", "params-ul-t", "params-set-conc", "pick-backend", "pick-direct-toggle", "pick-direct-start":
	default:
		b.answerAsync(ctx, q.ID)
		answered = true
	}
	s.replyTo = q.Message.MessageID
	// Navigation replaces the tapped card. Progress cards belong to delivery
	// and are kept; navigation from them opens a new card.
	if !b.isDeliveryCard(ctx, a.Chat, q.Message.MessageID) {
		s.editCard = q.Message.MessageID
	}
	if s.GroupID == "" {
		switch a.Command {
		case "home", "help", "link":
		default:
			if ok, rErr := b.requireUser(ctx, s); !ok || rErr != nil {
				if !answered {
					_ = b.answer(ctx, q.ID, "")
				}
				return rErr
			}
		}
	}
	s.Version++
	switch a.Command {
	case "include", "exclude", "include-regex", "exclude-regex", "save", "style-title", "style-brand", "style-footer":
	default:
		s.Pending = ""
	}
	// Live task buttons use the task ID and always re-check access. Draft
	// buttons are tied to one actor, private slot and revision.
	switch a.Command {
	case "fresh":
		s = &session{Key: "personal", TGID: a.TGID, Actor: actor, ChatID: a.Chat, Version: s.Version + 1, editCard: s.editCard, lang: l}
		if ok, rErr := b.requireUser(ctx, s); !ok || rErr != nil {
			err = rErr
		} else {
			err = b.card(ctx, s, hb(tr(l, "🚀 新测试"))+"\n"+tr(l, "直接发送订阅链接、节点或配置文件即可开测。"),
				[]choice{{lblSettings, "settings", ""}, homeChoice()},
			)
		}
	case "launch-discard":
		s, err = b.discardLaunchDraft(ctx, s)
	case "home":
		err = b.home(ctx, s)
	case "help":
		err = b.helpCard(ctx, s)
	case "settings":
		s.ItemsModified = false
		s.BackendsModified = false
		b.hydratePersonalPrefs(ctx, s)
		err = b.settingsCard(ctx, s)
	case "settings-lang":
		err = b.settingsLangCard(ctx, s)
	case "settings-set-lang":
		if err = b.setUserLangPref(ctx, s.TGID, a.Value); err == nil {
			s.lang = b.resolveUserLang(ctx, q.From.ID, q.From.LanguageCode)
			err = b.settingsLangCard(ctx, s)
		}
	case "config":
		s.ItemsModified = false
		s.BackendsModified = false
		b.hydratePersonalPrefs(ctx, s)
		err = b.settingsCard(ctx, s)
	case "history":
		err = b.tasksCard(ctx, s, atoi(a.Value))
	case "rules":
		err = b.rulesCard(ctx, s, atoi(a.Value))
	case "rule-detail":
		err = b.ruleDetailCard(ctx, s, a.Value)
	case "rule-set-default":
		var rules []control.Rule
		rules, err = b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
		if err == nil {
			for _, r := range rules {
				if r.ID == a.Value {
					err = b.applyDefaultRule(ctx, s, r)
					break
				}
			}
		}
		if err == nil {
			err = b.ruleDetailCard(ctx, s, a.Value)
		}
	case "rule-unset-default":
		if s.GroupID == "" {
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.DefaultRuleID = "" })
		}
		if err == nil {
			err = b.ruleDetailCard(ctx, s, a.Value)
		}
	case "rule-delete":
		err = b.ctrl.DeleteRule(ctx, s.Actor, a.Value)
		if err == nil {
			err = b.rulesCard(ctx, s, 0)
		}
	case "usage":
		err = b.usageCard(ctx, s, a.Value)
	case "presets", "default-plan":
		err = b.presetCard(ctx, s, atoi(a.Value))
	case "preset-quick":
		var cat control.CatalogView
		cat, err = b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, catalogBackends(s))
		if err == nil {
			for _, qp := range cat.QuickPresets {
				if qp.ID == a.Value {
					err = b.applyQuickPreset(ctx, s, qp)
					break
				}
			}
		}
		if err == nil {
			err = b.presetCard(ctx, s, 0)
		}
	case "preset-rule":
		var cat control.CatalogView
		cat, err = b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, catalogBackends(s))
		if err == nil {
			for _, r := range cat.Rules {
				if r.ID == a.Value {
					err = b.applyDefaultRule(ctx, s, r)
					break
				}
			}
		}
		if err == nil {
			err = b.presetCard(ctx, s, 0)
		}
	case "params":
		b.hydratePersonalPrefs(ctx, s)
		err = b.paramsCard(ctx, s)
	case "params-dl", "params-ul":
		b.hydratePersonalPrefs(ctx, s)
		speed, _, sErr := b.paramsPolicy(ctx, s)
		if sErr != nil {
			_ = b.answer(ctx, q.ID, "")
			err = sErr
		} else if a.Command == "params-dl" {
			if a.Value == "cycle" {
				_ = b.answer(ctx, q.ID, "")
				s.Params.DownloadSeconds = nextCyclePreset(s.Params.DownloadSeconds, quickDurationCycle, speed.Combined.MaxDownloadSeconds)
			} else {
				sec := atoi(a.Value)
				if sec > 0 && speed.Combined.MaxDownloadSeconds > 0 && sec > speed.Combined.MaxDownloadSeconds {
					return toast(speedLimitText(l, "download", speed.Combined.MaxDownloadSeconds, speed, func(e control.SpeedEffective) int { return e.MaxDownloadSeconds }))
				}
				_ = b.answer(ctx, q.ID, "")
				if s.Params.DownloadSeconds == sec {
					s.Params.DownloadSeconds = 0
				} else {
					s.Params.DownloadSeconds = sec
				}
			}
			b.persistSessionParams(ctx, s)
			err = b.paramsCard(ctx, s)
		} else {
			if a.Value == "cycle" {
				_ = b.answer(ctx, q.ID, "")
				s.Params.UploadSeconds = nextCyclePreset(s.Params.UploadSeconds, quickDurationCycle, speed.Combined.MaxUploadSeconds)
			} else {
				sec := atoi(a.Value)
				if sec > 0 && speed.Combined.MaxUploadSeconds > 0 && sec > speed.Combined.MaxUploadSeconds {
					return toast(speedLimitText(l, "upload", speed.Combined.MaxUploadSeconds, speed, func(e control.SpeedEffective) int { return e.MaxUploadSeconds }))
				}
				_ = b.answer(ctx, q.ID, "")
				if s.Params.UploadSeconds == sec {
					s.Params.UploadSeconds = 0
				} else {
					s.Params.UploadSeconds = sec
				}
			}
			b.persistSessionParams(ctx, s)
			err = b.paramsCard(ctx, s)
		}
	case "params-dl-t", "params-ul-t":
		b.hydratePersonalPrefs(ctx, s)
		speed, _, sErr := b.paramsPolicy(ctx, s)
		if sErr != nil {
			_ = b.answer(ctx, q.ID, "")
			err = sErr
		} else if a.Command == "params-dl-t" {
			if a.Value == "cycle" {
				_ = b.answer(ctx, q.ID, "")
				capT := speed.Combined.MaxDownloadThreads
				if capT <= 0 || capT > engine.MaxSpeedThreads {
					capT = engine.MaxSpeedThreads
				}
				s.Params.DownloadThreads = nextCyclePreset(s.Params.DownloadThreads, quickThreadPresets, capT)
			} else {
				n := atoi(a.Value)
				if n > 0 && speed.Combined.MaxDownloadThreads > 0 && n > speed.Combined.MaxDownloadThreads {
					return toast(threadLimitText(l, "download", speed.Combined.MaxDownloadThreads, speed, func(e control.SpeedEffective) int { return e.MaxDownloadThreads }))
				}
				if n > engine.MaxSpeedThreads {
					return toast(trf(l, "🧵 下载线程不能超过 %d", engine.MaxSpeedThreads))
				}
				_ = b.answer(ctx, q.ID, "")
				if n == 0 || s.Params.DownloadThreads == n {
					s.Params.DownloadThreads = 0
				} else {
					s.Params.DownloadThreads = n
				}
			}
			b.persistSessionParams(ctx, s)
			err = b.paramsCard(ctx, s)
		} else {
			if a.Value == "cycle" {
				_ = b.answer(ctx, q.ID, "")
				capT := speed.Combined.MaxUploadThreads
				if capT <= 0 || capT > engine.MaxSpeedThreads {
					capT = engine.MaxSpeedThreads
				}
				s.Params.UploadThreads = nextCyclePreset(s.Params.UploadThreads, quickThreadPresets, capT)
			} else {
				n := atoi(a.Value)
				if n > 0 && speed.Combined.MaxUploadThreads > 0 && n > speed.Combined.MaxUploadThreads {
					return toast(threadLimitText(l, "upload", speed.Combined.MaxUploadThreads, speed, func(e control.SpeedEffective) int { return e.MaxUploadThreads }))
				}
				if n > engine.MaxSpeedThreads {
					return toast(trf(l, "🧵 上传线程不能超过 %d", engine.MaxSpeedThreads))
				}
				_ = b.answer(ctx, q.ID, "")
				if n == 0 || s.Params.UploadThreads == n {
					s.Params.UploadThreads = 0
				} else {
					s.Params.UploadThreads = n
				}
			}
			b.persistSessionParams(ctx, s)
			err = b.paramsCard(ctx, s)
		}
	case "params-conc":
		b.hydratePersonalPrefs(ctx, s)
		err = b.paramsConcurrencyCard(ctx, s)
	case "params-set-conc":
		b.hydratePersonalPrefs(ctx, s)
		n := atoi(a.Value)
		_, maxConc, sErr := b.paramsPolicy(ctx, s)
		if sErr != nil {
			_ = b.answer(ctx, q.ID, "")
			err = sErr
		} else if n > 0 && maxConc > 0 && n > maxConc {
			return toast(trf(l, "⚡ 并发数 %d 超过当前策略上限 %d", n, maxConc))
		} else {
			_ = b.answer(ctx, q.ID, "")
			s.Params.Concurrency = n
			b.persistSessionParams(ctx, s)
			err = b.paramsCard(ctx, s)
		}
	case "params-timeout":
		b.hydratePersonalPrefs(ctx, s)
		err = b.paramsTimeoutCard(ctx, s)
	case "params-set-timeout":
		b.hydratePersonalPrefs(ctx, s)
		s.Params.TimeoutSeconds = atoi(a.Value)
		b.persistSessionParams(ctx, s)
		err = b.paramsTimeoutCard(ctx, s)
	case "params-set-single":
		b.hydratePersonalPrefs(ctx, s)
		s.Params.SingleTimeoutSeconds = atoi(a.Value)
		b.persistSessionParams(ctx, s)
		err = b.paramsTimeoutCard(ctx, s)
	case "params-limit":
		b.hydratePersonalPrefs(ctx, s)
		err = b.paramsLimitCard(ctx, s)
	case "params-set-limit":
		b.hydratePersonalPrefs(ctx, s)
		if a.Value == "clear" {
			s.PerNodeLimit = nil
		} else if dir, mbStr, ok := strings.Cut(a.Value, ":"); ok {
			mb := int64(atoi(mbStr))
			bytesVal := mb << 20
			cur := model.PayloadBytes{}
			if s.PerNodeLimit != nil {
				cur = *s.PerNodeLimit
			}
			if dir == "dl" {
				if cur.DownloadBytes == bytesVal {
					cur.DownloadBytes = 0
				} else {
					cur.DownloadBytes = bytesVal
				}
			} else if dir == "ul" {
				if cur.UploadBytes == bytesVal {
					cur.UploadBytes = 0
				} else {
					cur.UploadBytes = bytesVal
				}
			}
			if cur.DownloadBytes == 0 && cur.UploadBytes == 0 {
				s.PerNodeLimit = nil
			} else {
				s.PerNodeLimit = &cur
			}
		}
		err = b.paramsLimitCard(ctx, s)
	case "params-reset":
		s.Params = control.Params{}
		s.PerNodeLimit = nil
		s.PendingThread = 0
		b.persistSessionParams(ctx, s)
		err = b.paramsCard(ctx, s)
	case "params-mode":
		b.hydratePersonalPrefs(ctx, s)
		switch model.NormalizeBackendMode(s.Params.BackendMode) {
		case model.BackendModeParallel:
			s.Params.BackendMode = model.BackendModePipeline
		case model.BackendModePipeline:
			s.Params.BackendMode = model.BackendModeSerial
		default:
			s.Params.BackendMode = model.BackendModeParallel
		}
		b.persistSessionParams(ctx, s)
		err = b.paramsCard(ctx, s)
	case "checkslave-refresh":
		err = b.handleCheckSlaveRefresh(ctx, s, a.Value)
	case "style":
		err = b.styleCard(ctx, s)
	case "style-theme":
		raw := strings.TrimSpace(a.Value)
		if raw == "" || raw == "toggle" || raw == "cycle" {
			defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
			if dErr != nil {
				err = dErr
			} else {
				err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					eff := effectiveReportPrefs(p.ReportPrefs, defaults)
					switch model.NormalizeReportTheme(eff.Theme) {
					case model.ReportThemeLight:
						p.ReportPrefs.Theme = model.ReportThemeDark
					case model.ReportThemeDark:
						p.ReportPrefs.Theme = model.ReportThemeOcean
					case model.ReportThemeOcean:
						p.ReportPrefs.Theme = model.ReportThemePaper
					default:
						p.ReportPrefs.Theme = model.ReportThemeLight
					}
				})
			}
		} else {
			theme := raw
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.Theme = theme })
		}
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-visual":
		raw := strings.TrimSpace(a.Value)
		if raw == "" || raw == "toggle" || raw == "cycle" {
			defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
			if dErr != nil {
				err = dErr
			} else {
				err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					eff := effectiveReportPrefs(p.ReportPrefs, defaults)
					switch model.NormalizeReportStyle(eff.Style) {
					case model.ReportStyleModern:
						p.ReportPrefs.Style = model.ReportStyleClassic
					case model.ReportStyleClassic:
						p.ReportPrefs.Style = model.ReportStyleMinimal
					default:
						p.ReportPrefs.Style = model.ReportStyleModern
					}
				})
			}
		} else if model.ValidReportStyle(raw) {
			style := model.NormalizeReportStyle(raw)
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.Style = style })
		}
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-unit":
		raw := strings.TrimSpace(a.Value)
		if raw == "" || raw == "toggle" {
			defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
			if dErr != nil {
				err = dErr
			} else {
				err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					eff := effectiveReportPrefs(p.ReportPrefs, defaults)
					if model.NormalizeSpeedUnit(eff.SpeedUnit) == model.SpeedUnitMbps {
						p.ReportPrefs.SpeedUnit = model.SpeedUnitMBs
					} else {
						p.ReportPrefs.SpeedUnit = model.SpeedUnitMbps
					}
				})
			}
		} else if model.ValidSpeedUnit(raw) {
			unit := model.NormalizeSpeedUnit(raw)
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.SpeedUnit = unit })
		}
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-single":
		raw := strings.TrimSpace(a.Value)
		if raw == "" || raw == "toggle" {
			defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
			if dErr != nil {
				err = dErr
			} else {
				err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
					eff := effectiveReportPrefs(p.ReportPrefs, defaults)
					if model.NormalizeSingleNodeView(eff.SingleNodeView) == model.SingleNodeViewTable {
						p.ReportPrefs.SingleNodeView = model.SingleNodeViewCard
					} else {
						p.ReportPrefs.SingleNodeView = model.SingleNodeViewTable
					}
				})
			}
		} else if model.ValidSingleNodeView(raw) {
			view := model.NormalizeSingleNodeView(raw)
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.SingleNodeView = view })
		}
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-scale":
		scale := atoi(a.Value)
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.Scale = scale })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-sort-menu":
		err = b.styleSortCard(ctx, s)
	case "style-text":
		err = b.styleTextCard(ctx, s)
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
	case "style-hide":
		err = b.styleHideCard(ctx, s)
	case "style-hide-toggle":
		defaults, dErr := b.ctrl.LoadStoredReportDefaults(ctx)
		if dErr != nil {
			err = dErr
		} else {
			col := a.Value
			err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
				eff := effectiveReportPrefs(p.ReportPrefs, defaults)
				next := toggled(eff.HideColumns, col)
				if next == nil {
					next = []string{}
				}
				p.ReportPrefs.HideColumns = next
			})
		}
		if err == nil {
			err = b.styleHideCard(ctx, s)
		}
	case "style-hide-clear":
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.HideColumns = []string{} })
		if err == nil {
			err = b.styleHideCard(ctx, s)
		}
	case "style-page":
		err = b.stylePageCard(ctx, s)
	case "style-set-page":
		pageSize := atoi(a.Value)
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs.PageSize = pageSize })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-title", "style-brand", "style-footer":
		s.Pending = a.Command
		prompt := map[string]string{
			"style-title":  hb(tr(l, "自定义标题")) + "\n" + tr(l, "发送报告标题文本（发送 clear 恢复默认）。"),
			"style-brand":  hb(tr(l, "自定义品牌")) + "\n" + tr(l, "发送品牌名称（发送 clear 恢复默认）。"),
			"style-footer": hb(tr(l, "自定义页脚")) + "\n" + tr(l, "发送页脚说明文本（发送 clear 恢复默认）。"),
		}[a.Command]
		err = b.card(ctx, s, prompt, []choice{{lblClearValue, "style-clear-text", a.Command}, {lblBackStyle, "style", ""}})
	case "style-clear-text":
		which := a.Value
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
			switch which {
			case "style-title":
				p.ReportPrefs.Title = ""
			case "style-brand":
				p.ReportPrefs.Brand = ""
			case "style-footer":
				p.ReportPrefs.Footer = ""
			}
		})
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "style-reset":
		err = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) { p.ReportPrefs = model.ReportPreferences{} })
		if err == nil {
			err = b.styleCard(ctx, s)
		}
	case "invite-mode":
		err = b.selfInvite(ctx, s, "")
	case "more":
		err = b.moreCard(ctx, s)
	case "current-preview":
		if s.Input != nil && !s.matchesPreview() {
			err = b.previewAndReply(ctx, s)
		} else {
			err = b.previewCard(ctx, s, s.LastPreview, "")
		}
	case "preview":
		if s.Input == nil && hasActiveDraft(s) {
			err = b.previewCard(ctx, s, s.LastPreview, "")
		} else {
			err = b.previewAndReply(ctx, s)
		}
	case "items", "default-items":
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
			s.clearPickPreset()
			toggleCategoryItems(s, a.Value)
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "items-cat-on":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
			setCategoryItems(s, a.Value, true)
			err = b.itemsCategoryDetailCard(ctx, s, a.Value, 0)
		}
	case "items-cat-off":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
			setCategoryItems(s, a.Value, false)
			err = b.itemsCategoryDetailCard(ctx, s, a.Value, 0)
		}
	case "items-all":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
			s.Items, s.ItemsKnown, s.ItemsModified = nil, true, true
			err = b.itemsCategoryOverviewCard(ctx, s)
		}
	case "items-none":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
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
	case "backends", "default-backends":
		if a.Value != "" {
			s.BackendPage = atoi(a.Value)
		} else {
			s.BackendPage = 0
		}
		err = b.backendsCard(ctx, s)
	case "capabilities":
		index, page, _ := strings.Cut(a.Value, "/")
		err = b.capabilitiesCard(ctx, s, atoi(index), atoi(page))
	case "pick-item":
		idxStr, rest, hasCat := strings.Cut(a.Value, "|")
		index := atoi(idxStr)
		s.clearPickPreset()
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
		next, reject, pErr := b.pickBackend(ctx, s, a.Value)
		if pErr == nil && reject != "" {
			return toast(reject)
		}
		b.answerAsync(ctx, q.ID)
		if err = pErr; err == nil {
			s.Backends = next
			s.BackendsModified = true
			err = b.backendsCard(ctx, s)
		}
	case "backends-clear":
		s.Backends = nil
		s.BackendsModified = false
		if s.GroupID == "" {
			_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
				p.DefaultBackends = nil
				p.LastBackends = nil
			})
		}
		err = b.backendsCard(ctx, s)
	case "pick-launch-backend":
		if s.Input == nil {
			err = b.noInputCard(ctx, s)
		} else {
			list, lErr := b.ctrl.ScopedBackends(ctx, s.Actor, s.GroupID)
			if lErr != nil {
				err = lErr
			} else if !slices.ContainsFunc(list, func(v control.BackendView) bool { return v.ID == a.Value && v.State != model.BackendOffline }) {
				err = b.card(ctx, s, tr(l, "🔴 该测速后端当前离线或不可用，请重新选择。"), navRow(homeChoice()))
			} else {
				s.Backends = []string{a.Value}
				s.ConfirmMode = true
				preview, pErr := b.refreshPreview(ctx, s)
				if pErr != nil {
					err = b.replySessionControlError(ctx, s, pErr)
				} else {
					err = b.confirmReadyCard(ctx, s, preview, "")
				}
			}
		}
	case "pick-direct-backend":
		if s.Input == nil && s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				err = cErr
			} else if !slices.ContainsFunc(cat.Backends, func(v control.BackendView) bool { return v.ID == a.Value && v.State != model.BackendOffline }) {
				err = b.directBackendPickCard(ctx, s, cat, true, tr(l, "🔴 该测速后端当前离线或不可用，请重新选择。"))
			} else {
				s.Backends = []string{a.Value}
				s.PickMulti = false
				err = b.launchFromDirectPicker(ctx, s)
			}
		}
	case "pick-direct-preset":
		if s.Input == nil && s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.scopedLightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
			if cErr != nil {
				err = cErr
			} else {
				notice := tr(l, "当前后端不支持此方案，已保留原选择。")
				for _, qp := range cat.QuickPresets {
					if qp.ID == a.Value && len(qp.Items) > 0 {
						notice = ""
						s.Items = slices.Clone(qp.Items)
						s.ItemsKnown = true
						if qp.SortBy != "" {
							s.Params.SortBy = qp.SortBy
						}
						s.PickPresetKind, s.PickPresetID, s.PickPresetName = "quick", qp.ID, qp.Name
						break
					}
				}
				err = b.directBackendPickCard(ctx, s, cat, true, notice)
			}
		}
	case "pick-backend-multi":
		if s.Input == nil && s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				err = cErr
			} else {
				s.PickMulti = !s.PickMulti
				if !s.PickMulti {
					s.Backends = nil
				}
				err = b.directBackendPickCard(ctx, s, cat, true)
			}
		}
	case "pick-backend-page":
		if s.Input == nil && s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				err = cErr
			} else {
				modeStr, pageStr, _ := strings.Cut(a.Value, "|")
				s.BackendPage = atoi(pageStr)
				err = b.directBackendPickCard(ctx, s, cat, modeStr != "0")
			}
		}
	case "pick-direct-toggle":
		if s.Input == nil && s.DraftID == "" {
			b.answerAsync(ctx, q.ID)
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				b.answerAsync(ctx, q.ID)
				err = cErr
			} else {
				idx := slices.IndexFunc(cat.Backends, func(v control.BackendView) bool { return v.ID == a.Value })
				if idx < 0 {
					return toast("🚫 所选后端不可用")
				}
				current := filterOnlineBackends(s.Backends, cat.Backends)
				if slices.Contains(current, a.Value) {
					s.Backends = slices.DeleteFunc(current, func(v string) bool { return v == a.Value })
				} else {
					if cat.Backends[idx].State == model.BackendOffline {
						return toast("🔴 该后端当前离线，不可选择")
					}
					limit := maxBackendsOf(cat)
					if len(current) >= limit {
						if limit == 1 {
							s.Backends = []string{a.Value}
						} else {
							return toast(trf(l, "⚠️ 单次测试最多 %d 个后端，请先取消一个", limit))
						}
					} else {
						s.Backends = append(current, a.Value)
					}
				}
				b.answerAsync(ctx, q.ID)
				s.PickMulti = true
				err = b.directBackendPickCard(ctx, s, cat, true)
			}
		}
	case "pick-direct-start":
		if s.Input == nil && s.DraftID == "" {
			b.answerAsync(ctx, q.ID)
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				b.answerAsync(ctx, q.ID)
				err = cErr
			} else {
				online := filterOnlineBackends(s.Backends, cat.Backends)
				if len(online) != len(s.Backends) || len(online) > maxBackendsOf(cat) {
					b.answerAsync(ctx, q.ID)
					err = b.directBackendPickCard(ctx, s, cat, true)
					break
				}
				if len(online) == 0 {
					return toast("🖥 请至少选择 1 个在线后端")
				}
				b.answerAsync(ctx, q.ID)
				s.Backends = online
				s.PickMulti = false
				err = b.launchFromDirectPicker(ctx, s)
			}
		}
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
						p.DefaultItems = chosenItems
						p.LastItems = chosenItems
					}
					if backendsModified {
						p.DefaultBackends = chosenBackends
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
			err = b.settingsCard(ctx, s)
		}
	case "light":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
			s.Items = lightItems(s)
			s.ItemsKnown = true
			err = b.previewAndReply(ctx, s)
		}
	case "light-run":
		if err = b.ensureOffered(ctx, s); err == nil {
			s.clearPickPreset()
			s.Items = lightItems(s)
			s.ItemsKnown = true
			err = b.directLaunchWithSession(ctx, s)
		}
	case "fix-drop-unavailable":
		var cat control.CatalogView
		cat, err = b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
		if err == nil {
			s.clearPickPreset()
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
		s.PendingThread = 0
		if s.GroupID == "" {
			_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
				p.LastParams = control.Params{}
			})
		}
		err = b.directLaunchWithSession(ctx, s)
	case "include", "exclude", "include-regex", "exclude-regex", "save":
		s.Pending = a.Command
		prompt := map[string]string{
			"include":       hb(tr(l, "包含关键词")) + "\n" + tr(l, "发送要保留的节点关键词，多个用逗号分隔。"),
			"exclude":       hb(tr(l, "排除关键词")) + "\n" + tr(l, "发送要排除的节点关键词，多个用逗号分隔。"),
			"include-regex": hb(tr(l, "包含正则")) + "\n" + tr(l, "发送保留节点的正则表达式（发送 clear 清除）。"),
			"exclude-regex": hb(tr(l, "排除正则")) + "\n" + tr(l, "发送排除节点的正则表达式（发送 clear 清除）。"),
			"save":          hb(tr(l, "存为规则")) + "\n" + tr(l, "发送规则名称。"),
		}[a.Command]
		backLabel, backCmd := backCommandFor(s)
		if a.Command != "save" {
			backLabel, backCmd = lblBack, "draft-options"
			if hasActiveDraft(s) && (a.Command == "include" || a.Command == "exclude") {
				backLabel, backCmd = backCommandFor(s)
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
	case "pages-all":
		sessCopy := *s
		taskID := a.Value
		b.sendTyping(sessCopy.ChatID, sessCopy.ThreadID, "upload_photo")
		err = b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			return b.sendAllPages(bgCtx, &sessCopy, taskID)
		})
	case "live-report":
		id := a.Value
		page := 1
		if s.ActivePageTask == id && s.ActivePage > 1 {
			page = s.ActivePage
		}
		if res, rErr := b.privateResult(ctx, s.Actor, s.ChatID, id); rErr == nil {
			if _, _, total, oErr := b.reportOptions(ctx, s.Actor, res, b.langOf(ctx, s.ChatID)); oErr == nil && page > total {
				page = total
			}
		}
		sessCopy := *s
		b.sendTyping(sessCopy.ChatID, sessCopy.ThreadID, "upload_photo")
		err = b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			return b.sendSinglePage(bgCtx, &sessCopy, id, page)
		})
	case "page":
		id, p, _ := strings.Cut(a.Value, "|")
		page := atoi(p)
		s.ActivePageTask = id
		s.ActivePage = page
		sessCopy := *s
		b.sendTyping(sessCopy.ChatID, sessCopy.ThreadID, "upload_photo")
		err = b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			return b.sendSinglePage(bgCtx, &sessCopy, id, page)
		})
	case "stop":
		if _, e := b.ctrl.Cancel(ctx, s.Actor, a.Value); e != nil {
			err = toast("❌ 未能中止，请刷新查看")
		} else if err = toast("⏹ 已请求中止"); err == nil && s.editCard > 0 {
			err = b.taskCard(ctx, s, a.Value)
		}
	case "retest":
		err = b.retestCard(ctx, s, a.Value)
	case "retest-backend":
		err = b.retestBackendCard(ctx, s, a.Value)
	case "retest-preset":
		err = b.retestPresetCard(ctx, s, a.Value)
	case "retest-pick-quick":
		if s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.scopedLightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
			if cErr != nil {
				err = cErr
			} else {
				found := false
				for _, qp := range cat.QuickPresets {
					if qp.ID == a.Value && len(qp.Items) > 0 {
						s.Items = slices.Clone(qp.Items)
						s.ItemsKnown = true
						if qp.SortBy != "" {
							s.Params.SortBy = qp.SortBy
						}
						s.PickPresetKind, s.PickPresetID, s.PickPresetName = "quick", qp.ID, qp.Name
						found = true
						break
					}
				}
				if !found {
					err = b.card(ctx, s, tr(l, "⛔ 所选方案当前不可用"), []choice{{lblSettings, "settings", ""}, homeChoice()})
				} else if offlineNames := selectedBackendsOfflineNames(cat.Backends, s.Backends); len(offlineNames) > 0 {
					if len(filterOnlineBackends(s.Backends, cat.Backends)) == 0 && needsManualBackendPick(cat) {
						s.Backends = nil
						s.PickMulti = false
						err = b.directBackendPickCard(ctx, s, cat, true)
					} else {
						text := trf(l, "🔴 所选后端离线：%s\n请切换在线后端后重试。", esc(listJoin(l, offlineNames)))
						err = b.card(ctx, s, text,
							[]choice{{lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
							navRow(homeChoice()),
						)
					}
				} else if len(filterOnlineBackends(s.Backends, cat.Backends)) == 0 && needsManualBackendPick(cat) {
					s.Backends = nil
					s.PickMulti = false
					err = b.directBackendPickCard(ctx, s, cat, true)
				} else {
					err = b.launchFromDirectPicker(ctx, s)
				}
			}
		}
	case "retest-pick-rule":
		if s.DraftID == "" {
			err = b.noInputCard(ctx, s)
		} else {
			cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
			if cErr != nil {
				err = cErr
			} else {
				var chosen control.Rule
				found := false
				for _, r := range cat.Rules {
					if r.ID == a.Value {
						chosen = r
						found = true
						break
					}
				}
				if !found {
					err = b.card(ctx, s, tr(l, "⌛ 规则已不存在"), []choice{{lblSettings, "settings", ""}, homeChoice()})
				} else {
					if chosen.Items != nil {
						s.Items = slices.Clone(chosen.Items)
					} else {
						s.Items = nil
					}
					s.ItemsKnown = true
					s.Filter = chosen.Filter
					s.Params = chosen.Params
					if s.Params.SortBy == "" {
						s.Params.SortBy = chosen.SortBy
					}
					s.PerNodeLimit = chosen.PerNodeLimit
					s.PickPresetKind, s.PickPresetID, s.PickPresetName = "rule", chosen.ID, chosen.Name
					if len(chosen.Backends) > 0 {
						known := filterKnownBackends(chosen.Backends, cat.Backends)
						limit := maxBackendsOf(cat)
						switch {
						case len(known) != len(chosen.Backends):
							err = b.card(ctx, s, tr(l, "🚫 规则包含当前不可用的后端，请编辑规则"), []choice{{lblSettings, "settings", ""}, homeChoice()})
						case len(known) > limit:
							err = b.card(ctx, s, trf(l, "❌ 单次测试最多 %d 个后端，请编辑规则", limit), []choice{{lblSettings, "settings", ""}, homeChoice()})
						default:
							s.Backends = known
							if offlineNames := selectedBackendsOfflineNames(cat.Backends, known); len(offlineNames) > 0 {
								text := trf(l, "🔴 所选后端离线：%s\n请切换在线后端后重试。", esc(listJoin(l, offlineNames)))
								err = b.card(ctx, s, text,
									[]choice{{lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
									navRow(homeChoice()),
								)
							} else {
								err = b.launchFromDirectPicker(ctx, s)
							}
						}
					} else if offlineNames := selectedBackendsOfflineNames(cat.Backends, s.Backends); len(offlineNames) > 0 {
						if len(filterOnlineBackends(s.Backends, cat.Backends)) == 0 && needsManualBackendPick(cat) {
							s.Backends = nil
							s.PickMulti = false
							err = b.directBackendPickCard(ctx, s, cat, true)
						} else {
							text := trf(l, "🔴 所选后端离线：%s\n请切换在线后端后重试。", esc(listJoin(l, offlineNames)))
							err = b.card(ctx, s, text,
								[]choice{{lblSwitchBackend, "backends", ""}, {lblReview, "preview", ""}},
								navRow(homeChoice()),
							)
						}
					} else if len(filterOnlineBackends(s.Backends, cat.Backends)) == 0 && needsManualBackendPick(cat) {
						s.Backends = nil
						s.PickMulti = false
						err = b.directBackendPickCard(ctx, s, cat, true)
					} else {
						err = b.launchFromDirectPicker(ctx, s)
					}
				}
			}
		}
	case "rule":
		err = b.ruleCard(ctx, s, a.Value)
	case "link":
		err = b.ctrl.ConfirmTelegramLink(ctx, strconv.FormatInt(a.TGID, 10), a.Value)
		if err == nil {
			err = b.card(ctx, s, hb(tr(l, "✅ 身份已确认"))+"\n"+tr(l, "请回到网页完成绑定。"), []choice{{lblRefreshState, "home", ""}})
		}
	case "pick-cancel":
		s.RetestTaskID = ""
		if s.GroupID != "" || (s.Launch != "" && s.Key != "personal") {
			s, err = b.discardLaunchDraft(ctx, s)
			break
		}
		_ = b.discardDraft(ctx, s)
		s.Launch = ""
		s.Input, s.TaskID = nil, ""
		s.DraftID = ""
		s.Revision = 0
		s.ConfirmMode = false
		s.LastPreview = control.Preview{}
		b.resetChoice(s)
		err = b.home(ctx, s)
	case "share":
		err = b.share(ctx, s, a.Value)
	}
	if err != nil {
		var re *control.RequestError
		if errors.As(err, &re) {
			err = b.replySessionControlError(ctx, s, err)
		}
	}
	return errors.Join(err, b.saveSession(ctx, s, true))
}

// knownPrivateCommand reports whether a private card button command is still
// handled. Buttons of retired commands answer with an "expired" toast only.
func knownPrivateCommand(cmd string) bool {
	switch cmd {
	case
		"fresh", "home", "help", "settings", "settings-lang", "settings-set-lang", "config", "history",
		"rules", "rule-detail", "rule-set-default", "rule-unset-default", "rule-delete", "usage", "presets", "default-plan", "preset-quick",
		"preset-rule", "params", "params-dl", "params-ul", "params-dl-t", "params-ul-t", "params-conc", "params-set-conc", "params-timeout", "params-set-timeout",
		"params-set-single", "params-limit", "params-set-limit", "params-reset", "params-mode", "checkslave-refresh", "style", "style-theme", "style-visual", "style-unit", "style-single", "style-scale", "style-sort-menu", "style-sort",
		"style-mask", "style-hide", "style-hide-toggle", "style-hide-clear", "style-page", "style-set-page", "style-text", "style-title", "style-brand",
		"style-footer", "style-clear-text", "style-reset", "invite-mode", "more", "current-preview", "preview", "items", "default-items",
		"items-cat", "items-cat-toggle", "items-cat-on", "items-cat-off", "items-all", "items-none", "draft-options", "filter-proto",
		"pick-proto", "filter-proto-clear", "backends", "default-backends", "backends-clear", "capabilities", "pick-item", "pick-backend", "pick-launch-backend", "pick-direct-backend", "pick-direct-preset", "pick-backend-multi", "pick-backend-page", "pick-direct-toggle", "pick-direct-start", "pick-cancel", "ready", "light",
		"light-run", "fix-drop-unavailable", "fix-reset-params", "include", "exclude", "include-regex", "exclude-regex", "save",
		"filter-clear", "confirm", "status", "pages", "morepages", "pages-all", "live-report", "page",
		"stop", "retest", "retest-backend", "retest-preset", "retest-pick-quick", "retest-pick-rule", "rule", "link", "share", "launch-discard":
		return true
	}
	return false
}

// inviteeGroupTaskAction handles group-report and group-refresh clicks from
// the verified invitee of an invitation-originated task without granting any
// personal testing quota or access to other tasks.
func (b *Bot) inviteeGroupTaskAction(ctx context.Context, q *CallbackQuery, a actionRecord, l lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	inv, ln, isSponsor, authErr := b.authorizeInviteTask(ctx, "", a.Value, q.From.ID)
	if authErr != nil || isSponsor || ln.Chat != a.Chat {
		if inv.TaskID != "" && q.From.ID == inv.ClaimedBy {
			return toast("🚫 群成员身份或群策略已变更，无法查看报告")
		}
		return toast(toastOwnerOnly)
	}
	if a.Command == "group-refresh" {
		summary, sumErr := b.ctrl.Summary(ctx, ln.Actor, inv.TaskID)
		if sumErr != nil {
			return toast("❌ 暂时无法刷新")
		}
		kind := "group"
		if ln.GroupID == "" {
			kind = "group_personal"
		}
		d := delivery{Task: inv.TaskID, Actor: ln.Actor, TG: ln.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID, Kind: kind}
		sl := b.langOf(ctx, ln.TGID)
		body := b.groupCardBody(ctx, d, sl, summary, "")
		keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
		if keyErr == nil {
			unlock := b.lockCard(d)
			if b.edit(ctx, a.Chat, q.Message.MessageID, body, keys) == nil {
				_, _ = b.db.ExecContext(ctx, `UPDATE tg_delivery SET card=?,last_text=? WHERE task=? AND chat=? AND thread=? AND kind=? AND state='pending'`,
					q.Message.MessageID, body, d.Task, d.Chat, d.Thread, d.Kind)
			}
			unlock()
		}
		return toast("🔄 已刷新")
	}
	// group-report: deliver this single invite task's report to the invitee's DM.
	res, resErr := b.ctrl.Result(ctx, ln.Actor, inv.TaskID)
	if resErr != nil {
		return toast("❌ 暂时无法获取报告")
	}
	_, _, total, optErr := b.reportOptions(ctx, ln.Actor, res, b.langOf(ctx, q.From.ID))
	if optErr != nil {
		total = 1
	}
	toastText := tr(l, "📬 正在发送到你的私聊")
	if total > 1 {
		toastText = trf(l, "📬 正在发送第 1/%d 页，其他页可在私聊获取", total)
	}
	if err := b.answer(ctx, q.ID, toastText); err != nil {
		return err
	}
	inviteeTG := q.From.ID
	sponsorActor := ln.Actor
	invID := inv.ID
	b.sendTyping(inviteeTG, 0, "upload_photo")
	return b.offloadDelivery(ctx, func(bgCtx context.Context) error {
		if err := b.sendInviteeSinglePage(bgCtx, sponsorActor, inviteeTG, 0, res, 1); err != nil {
			return err
		}
		if total > 1 {
			return b.sendInviteePagesCard(bgCtx, invID, inviteeTG, total, l)
		}
		return nil
	})
}

// groupAction handles buttons on group cards: scope choice, the next-test
// shortcut and the live task buttons.
func (b *Bot) groupAction(ctx context.Context, q *CallbackQuery, a actionRecord, actor string, l lang) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	switch a.Command {
	case "group-checkslave-refresh":
		return b.handleGroupCheckSlaveRefresh(ctx, q, a, actor, l)
	case "group-new":
		g, e := b.ctrl.RequireGroup(ctx, actor, strconv.FormatInt(a.Chat, 10), false)
		if e != nil {
			return toast(toastGroupChanged)
		}
		b.answerAsync(ctx, q.ID)
		return b.startGroupInviteFromCallback(ctx, q, a, actor, g, l)
	case "group-cancel":
		if b.isDeliveryCard(ctx, a.Chat, q.Message.MessageID) {
			return toast(toastExpired)
		}
		if strings.HasPrefix(a.Value, "source_") {
			taken, err := b.takeGroupSource(ctx, a.Chat, a.Value, a.TGID, false)
			if err != nil {
				return err
			}
			if !taken {
				return toast(toastExpired)
			}
		}
		b.answerAsync(ctx, q.ID)
		// The staged input goes like an expired one: the source messages are
		// deleted and the card is cleaned up after a short while.
		return b.closeGroupCard(ctx, a.Chat, q.Message.MessageID, tr(l, "⏹ 已取消测试"))
	case "group-report", "group-stop", "group-refresh", "group-retest":
		status, e := b.ctrl.Status(ctx, actor, a.Value)
		chatID := strconv.FormatInt(a.Chat, 10)
		origInv, invLaunch, hasInv := b.inviteByTask(ctx, a.Value)
		isPersonalGroupInvite := hasInv && invLaunch.Chat == a.Chat && status.GroupID == ""
		isPersonalGroupTask := status.GroupID == "" && (isPersonalGroupInvite || b.hasPersonalGroupLaunch(ctx, a.Value, actor, a.Chat))
		if e != nil || (status.GroupID != chatID && !isPersonalGroupTask) {
			return toast(toastGroupChanged)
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
			kind := "group"
			if isPersonalGroupTask {
				kind = "group_personal"
			}
			d := delivery{Task: a.Value, Actor: actor, TG: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID, Kind: kind}
			body := b.groupCardBody(ctx, d, l, summary, "")
			keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
			if keyErr == nil {
				unlock := b.lockCard(d)
				card, showErr := b.show(ctx, &session{ChatID: a.Chat, ThreadID: a.Thread, editCard: q.Message.MessageID}, body, keys)
				if showErr == nil {
					_, _ = b.db.ExecContext(ctx, `UPDATE tg_delivery SET card=?,last_text=? WHERE task=? AND chat=? AND thread=? AND kind=? AND state='pending'`, card, body, d.Task, d.Chat, d.Thread, d.Kind)
				}
				unlock()
			}
			return toast("🔄 已刷新")
		}
		if a.Command == "group-retest" {
			groupID := strconv.FormatInt(a.Chat, 10)
			retestGroupID := groupID
			retestKind := "group"
			if isPersonalGroupTask {
				retestGroupID = ""
				retestKind = "group_personal"
			}
			newLaunch := launch{ID: nonce(), Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, GroupID: retestGroupID}
			if e = b.createLaunch(ctx, newLaunch); e != nil {
				return toast("❌ 暂时无法发起复测")
			}
			p, pErr := b.ctrl.RetestPreview(ctx, actor, a.Value, newLaunch.ID)
			if pErr != nil {
				_, _ = b.db.ExecContext(ctx, "DELETE FROM tg_launches WHERE id=? AND task=''", newLaunch.ID)
				return toast("❌ 无法复用原任务配置")
			}
			if b.rejectImplicitDiagnostic(ctx, actor, p) {
				return toast(diagRetest)
			}
			if isPersonalGroupInvite {
				retestInv := origInv
				retestInv.ID = newLaunch.ID
				retestInv.Expires = b.now().Add(inviteTTL).Unix()
				retestInv.Claimed = -1
				retestInv.ClaimExpires = 0
				retestInv.State = inviteStatePendingConfirm
				retestInv.DraftID = p.DraftID
				retestInv.DraftRev = p.Revision
				retestInv.DraftNodes = p.Filtered
				retestInv.TaskID = ""
				retestInv.CardSyncedState = ""
				if e = b.insertInvite(ctx, retestInv); e != nil {
					return toast("❌ 暂时无法发起复测")
				}
			}
			st, subErr := b.ctrl.Submit(ctx, actor, control.SubmitRequest{DraftID: p.DraftID, Revision: p.Revision})
			if subErr == nil {
				if retestKind == "group_personal" && !b.hasGroupPersonalDelivery(ctx, st.TaskID) {
					cardSess := &session{Actor: actor, TGID: a.TGID, ChatID: a.TGID, Key: "personal", lang: b.langOf(ctx, a.TGID), TaskID: st.TaskID}
					_ = b.bindPrivateProgressCard(ctx, cardSess, st)
					return toast("✅ 已用个人额度发起复测，请在私聊查看")
				}
				d := delivery{Task: st.TaskID, Actor: actor, TG: a.TGID, Chat: a.Chat, Thread: a.Thread, Kind: retestKind}
				if summary, sumErr := b.ctrl.Summary(ctx, actor, st.TaskID); sumErr == nil {
					body := d.groupProgress(l, summary, st.QueuePosition, st.QueueLength, b.now())
					keys, keyErr := b.groupTaskKeys(ctx, d, summary.State.Terminal())
					if keyErr == nil {
						unlock := b.lockCard(d)
						if msg, sendErr := b.client.sendCard(ctx, a.Chat, a.Thread, body, keys); sendErr == nil {
							_ = b.setCard(ctx, d, msg.MessageID, body)
						}
						unlock()
					}
				}
				return toast("🔁 已在本话题发起复测")
			}
			b.answerAsync(ctx, q.ID)
			name, nameErr := b.botName(ctx)
			var keys keyboard
			if nameErr == nil {
				keys = keyboard{{{Text: tr(l, lblDMAdjust), URL: "https://t.me/" + name + "?start=launch_" + newLaunch.ID, Style: "primary"}}}
				if b.cfg.MiniAppName != "" {
					keys = append(keys, []button{{Text: tr(l, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+newLaunch.ID)}})
				}
			}
			lines := []string{hb(tr(l, "⚠️ 复测未能直接启动，请在私聊调整"))}
			if hint := b.directBlockHint(l, subErr); hint != "" {
				lines = append(lines, hint)
			}
			_, err := b.client.replyCard(ctx, a.Chat, a.Thread, strings.Join(lines, "\n"), keys, q.Message.MessageID)
			return err
		}
		dmSess := &session{TGID: a.TGID, ChatID: a.TGID, Actor: actor, Key: "personal", lang: l}
		res, resErr := b.privateResult(ctx, actor, a.TGID, a.Value)
		if resErr != nil {
			return toast("❌ 暂时无法获取报告")
		}
		_, _, total, optErr := b.reportOptions(ctx, actor, res, b.langOf(ctx, a.TGID))
		if optErr != nil {
			total = 1
		}
		toastText := tr(l, "📬 正在发送到你的私聊")
		if total > 1 {
			toastText = trf(l, "📬 正在发送第 1/%d 页，其他页可在私聊获取", total)
		}
		if err := b.answer(ctx, q.ID, toastText); err != nil {
			return err
		}
		taskID := a.Value
		b.sendTyping(dmSess.ChatID, 0, "upload_photo")
		return b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			if err := b.sendSinglePage(bgCtx, dmSess, taskID, 1); err != nil {
				return err
			}
			if total > 1 {
				return b.pagesCard(bgCtx, dmSess, taskID, 0)
			}
			return nil
		})
	case "personal", "group":
		b.answerAsync(ctx, q.ID)
		return b.chooseGroup(ctx, launch{ID: q.Data, Actor: actor, TGID: a.TGID, Chat: a.Chat, Thread: a.Thread, Card: q.Message.MessageID}, a.Command, a.Value, l)
	}
	return toast("请在私聊操作")
}

// handleGroupReportDoc sends lossless PNG report document(s) directly to the
// group topic. For non-private group cards (publish == false), any current
// verified group member may trigger it with per-(task, chat) cooldown. For
// private/personal-unshared cards (publish == true), only the task initiator
// may explicitly publish to the group.
func (b *Bot) handleGroupReportDoc(ctx context.Context, q *CallbackQuery, a actionRecord, clickerActor string, l lang, publish bool) error {
	toast := func(text string) error { return b.answer(ctx, q.ID, tr(l, text)) }
	groupID := strconv.FormatInt(a.Chat, 10)
	g, err := b.ctrl.Group(ctx, groupID)
	if err != nil || !g.Enabled || !g.Policy.Enabled {
		return toast(toastGroupChanged)
	}
	currentSponsor, err := b.ctrl.ResolveTelegram(ctx, strconv.FormatInt(a.TGID, 10))
	if err != nil || currentSponsor != a.Actor {
		return toast(toastGroupChanged)
	}
	if _, err := b.ctrl.RequireGroup(ctx, a.Actor, groupID, false); err != nil {
		if errors.Is(err, control.ErrMembershipUnavailable) {
			return toast("⏳ 暂时无法核实群成员身份，请稍后再试")
		}
		return toast(toastGroupChanged)
	}
	// Verify the clicking user is a current valid member of this group.
	m, mErr := b.membership(ctx, groupID, strconv.FormatInt(q.From.ID, 10))
	if mErr != nil {
		return toast("⏳ 暂时无法核实群成员身份，请稍后再试")
	}
	if !m.Member {
		return toast("🚫 仅当前群成员可获取本群报告")
	}
	status, sErr := b.ctrl.Status(ctx, a.Actor, a.Value)
	if sErr != nil {
		return toast(toastGroupChanged)
	}
	inv, invLaunch, hasInv := b.inviteByTask(ctx, a.Value)
	isPersonalGroupInvite := hasInv && invLaunch.Chat == a.Chat && status.GroupID == ""
	var hasPersonalGroupDelivery bool
	if status.GroupID == "" && !isPersonalGroupInvite {
		_ = b.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM tg_delivery WHERE task=? AND chat=? AND kind='group_personal')", a.Value, a.Chat).Scan(&hasPersonalGroupDelivery)
	}
	isPersonalGroupTask := isPersonalGroupInvite || hasPersonalGroupDelivery
	isShareTask := false
	if status.GroupID == "" && !isPersonalGroupTask {
		var cnt int
		if b.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=? AND actor=? AND chat=?", a.Value, a.Actor, a.Chat).Scan(&cnt) == nil && cnt > 0 {
			isShareTask = true
		}
	}
	if status.GroupID != groupID && !isPersonalGroupTask && !isShareTask {
		return toast(toastGroupChanged)
	}
	_ = inv
	if !publish {
		if g.Policy.PrivateDetails {
			return toast("🔒 本群已开启私密详情，请使用私聊查看")
		}
		if isPersonalGroupTask && !g.Policy.DirectImageEnabled() {
			return toast("🔒 本群未开启直出图，请使用私聊查看")
		}
		if isShareTask {
			return toast("🚫 仅发起人可公开到本群")
		}
	} else if q.From.ID != a.TGID || a.Actor != clickerActor {
		return toast("🚫 仅发起人可公开到本群")
	}

	cdKey := groupDocCooldownKey{task: a.Value, chat: a.Chat}
	now := b.now()
	b.groupDocMu.Lock()
	if until, ok := b.groupDocCooldown[cdKey]; ok && now.Before(until) {
		remain := int(until.Sub(now).Seconds()) + 1
		if remain < 1 {
			remain = 1
		}
		b.groupDocMu.Unlock()
		return b.answer(ctx, q.ID, trf(l, "⏳ 刚刚已发送过原图，请 %d 秒后再试", remain))
	}
	b.groupDocCooldown[cdKey] = now.Add(groupDocCooldownWindow)
	b.groupDocMu.Unlock()

	clearCooldown := func() {
		b.groupDocMu.Lock()
		delete(b.groupDocCooldown, cdKey)
		b.groupDocMu.Unlock()
	}

	res, resErr := b.ctrl.Result(ctx, a.Actor, a.Value)
	if resErr != nil {
		clearCooldown()
		return toast("❌ 暂时无法获取报告")
	}
	if len(res.NodeOrder) == 0 && res.Failure == nil {
		clearCooldown()
		return toast("📭 任务没有可渲染的节点")
	}
	opts, size, total, optErr := b.reportOptions(ctx, a.Actor, res, l)
	if optErr != nil {
		clearCooldown()
		return toast("❌ 暂时无法获取报告")
	}
	// The upload can wait for a delivery slot, rendering or an earlier
	// batch. Recheck the current audience before every network request.
	clickerTG := strconv.FormatInt(q.From.ID, 10)
	accessChanged := errors.New("group report access changed")
	checkUpload := func(sendCtx context.Context) error {
		sponsorTG := strconv.FormatInt(a.TGID, 10)
		current, err := b.ctrl.ResolveTelegram(sendCtx, sponsorTG)
		if err != nil || current != a.Actor {
			return accessChanged
		}
		sendCtx = b.withMembershipLookup(sendCtx, groupID, sponsorTG)
		group, err := b.ctrl.RequireGroup(sendCtx, a.Actor, groupID, false)
		if err != nil {
			return accessChanged
		}
		if !publish && (group.Policy.PrivateDetails || isPersonalGroupTask && !group.Policy.DirectImageEnabled()) {
			return accessChanged
		}
		member, err := b.membership(sendCtx, groupID, clickerTG)
		if err != nil || !member.Member {
			return accessChanged
		}
		scope, err := b.ctrl.ResultGroupID(sendCtx, a.Actor, a.Value)
		if err != nil || scope != status.GroupID {
			return accessChanged
		}
		return nil
	}
	sendGroupDocs := func(sendCtx context.Context, replyID int64) error {
		const maxMediaGroup = 10
		if total <= 1 {
			firstPage, renderErr := report.RenderPage(res.ResultSet, model.NewPage(0, size, len(res.NodeOrder)), opts)
			if renderErr != nil {
				return renderErr
			}
			if err := checkUpload(sendCtx); err != nil {
				return err
			}
			_, sendErr := b.client.sendDocumentTo(sendCtx, a.Chat, reportFilename(res, 1, firstPage.Total), firstPage.PNG, reportCaption(l, res, firstPage, opts.SpeedUnit), a.Thread, replyID)
			return sendErr
		}
		batch := make([]mediaItem, 0, min(total, maxMediaGroup))
		flushDocs := func() error {
			if len(batch) == 0 {
				return nil
			}
			if len(batch) >= 2 {
				if err := checkUpload(sendCtx); err != nil {
					return err
				}
				if _, err := b.client.sendMediaGroup(sendCtx, a.Chat, batch, a.Thread, replyID); err == nil {
					clear(batch)
					batch = batch[:0]
					replyID = 0
					return nil
				} else {
					var api *APIError
					if !errors.As(err, &api) || !(api.Code == 400 || api.Code == 413 || (api.Code == 429 && api.RetryAfter == 0)) {
						return err
					}
				}
			}
			for _, item := range batch {
				if err := checkUpload(sendCtx); err != nil {
					return err
				}
				if _, sErr := b.client.sendDocumentTo(sendCtx, a.Chat, item.Filename, item.Data, item.Caption, a.Thread, replyID); sErr != nil {
					return sErr
				}
				replyID = 0
			}
			clear(batch)
			batch = batch[:0]
			return nil
		}
		for i := 0; i < total; i++ {
			page, pErr := report.RenderPage(res.ResultSet, model.NewPage(i, size, len(res.NodeOrder)), opts)
			if pErr != nil {
				return pErr
			}
			batch = append(batch, mediaItem{
				Filename: reportFilename(res, page.Index+1, page.Total),
				Data:     page.PNG,
				Caption:  reportCaption(l, res, page, opts.SpeedUnit),
				AsPhoto:  false,
			})
			if len(batch) == maxMediaGroup || i+1 == total {
				if err := flushDocs(); err != nil {
					return err
				}
			}
		}
		return nil
	}
	sendFailure := func(err error) string {
		switch {
		case errors.Is(err, accessChanged):
			return toastGroupChanged
		case isTelegramPermissionError(err):
			return "🚫 机器人缺少在本群发送文件的权限，请授权后重试，或点击「私聊看原图」/ 工作台查看"
		}
		state, _ := deliveryFault(err)
		if state == "uncertain" {
			return "⚠️ 原图送达不确定，请先核对聊天记录再补发。"
		}
		return "❌ 群内发送原图失败，请稍后重试或点击「私聊看原图」查看"
	}
	if isAsyncDelivery(ctx) {
		var ack string
		switch {
		case total > 1:
			ack = trf(l, "🖼 正在发送 %d 页无损原图到本群", total)
		case publish:
			ack = tr(l, "📤 正在公开无损原图到本群")
		default:
			ack = tr(l, "🖼 正在发送无损原图到本群")
		}
		if err := b.answer(ctx, q.ID, ack); err != nil {
			clearCooldown()
			return err
		}
		b.sendTyping(a.Chat, a.Thread, "upload_document")
		replyMsgID := q.Message.MessageID
		return b.offloadDelivery(ctx, func(bgCtx context.Context) error {
			if sendErr := sendGroupDocs(bgCtx, replyMsgID); sendErr != nil {
				clearCooldown()
				_, _ = b.client.replyCard(bgCtx, a.Chat, a.Thread, tr(l, sendFailure(sendErr)), nil, replyMsgID)
				return sendErr
			}
			return nil
		})
	}
	if sendErr := sendGroupDocs(ctx, q.Message.MessageID); sendErr != nil {
		clearCooldown()
		return toast(sendFailure(sendErr))
	}
	if total > 1 {
		return b.answer(ctx, q.ID, trf(l, "🖼 正在发送 %d 页无损原图到本群", total))
	}
	if publish {
		return toast("📤 已公开发送无损原图到本群")
	}
	return toast("🖼 已发送无损原图到本群")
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
		if len(effectiveItems(s)) == 0 && (s.ItemsKnown || !isStandaloneSession(s)) {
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

// answerAsync dispatches an empty answerCallbackQuery in the background so
// interactive callbacks do not pay an extra serial Telegram RTT before editing
// the card.
func (b *Bot) answerAsync(ctx context.Context, id string) {
	if id == "" || b.client == nil {
		return
	}
	if !b.startBackground(func(bgCtx context.Context) {
		c, cancel := context.WithTimeout(bgCtx, 5*time.Second)
		defer cancel()
		_ = b.answer(withInteractiveRetry(c), id, "")
	}) {
		_ = b.answer(ctx, id, "")
	}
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
func sameFilter(a, b model.Filter) bool {
	return slices.Equal(a.Include, b.Include) &&
		slices.Equal(a.Exclude, b.Exclude) &&
		strings.TrimSpace(a.IncludeRegex) == strings.TrimSpace(b.IncludeRegex) &&
		strings.TrimSpace(a.ExcludeRegex) == strings.TrimSpace(b.ExcludeRegex) &&
		slices.Equal(a.Protocols, b.Protocols)
}

func samePerNodeLimit(a, b *model.PayloadBytes) bool {
	var av, bv model.PayloadBytes
	if a != nil {
		av = *a
	}
	if b != nil {
		bv = *b
	}
	return av == bv
}

func (s *session) matchesPreview() bool {
	return s.TaskID == "" && s.DraftID != "" && slices.Equal(s.LastPreview.SelectedBackends, s.Backends) && slices.Equal(s.LastPreview.Selection.Selected, effectiveItems(s)) && sameFilter(s.Filter, s.LastPreview.Filter) && sameParams(s.Params, s.LastPreview.Params) && samePerNodeLimit(s.PerNodeLimit, s.LastPreview.PerNodeLimit) && s.previewed == s.currentKey()
}

// sameParams compares the parameters the way control stores them. The speed
// durations are compared as entered: 0 means the effective default of each
// backend, which is not necessarily the engine default an explicit value may
// equal, so a draft previewed with one cannot be confirmed for the other.
func sameParams(a, b control.Params) bool {
	na, nb := a.Normalized(), b.Normalized()
	na.BackendMode = model.NormalizeBackendMode(na.BackendMode)
	nb.BackendMode = model.NormalizeBackendMode(nb.BackendMode)
	return na == nb &&
		a.DownloadSeconds == b.DownloadSeconds &&
		a.UploadSeconds == b.UploadSeconds &&
		a.DownloadThreads == b.DownloadThreads &&
		a.UploadThreads == b.UploadThreads
}

// previewCard shows the draft. During a callback it replaces the tapped card;
// the message carrying the preview is recorded for the launch so a later
// confirmation turns that same message into the progress card.
func (b *Bot) previewCard(ctx context.Context, s *session, p control.Preview, prefix string) error {
	if s.ConfirmMode {
		return b.confirmReadyCard(ctx, s, p, prefix)
	}
	text := prefix + formatPreview(s.lang, p)
	zeroValid := p.Filtered == 0 && p.Valid == 0 && (s.Input != nil || len(p.BackendItems) == 0)
	var rows [][]choice
	if !zeroValid {
		needBackendPick := p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Restrictions) == 0 && len(p.SelectedBackends) == 0 && s.Input != nil
		if p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Restrictions) == 0 && len(p.SelectedBackends) > 0 {
			rows = append(rows, []choice{{lblLaunch, "confirm", draftVersion(p.DraftID, p.Revision)}})
		} else if needBackendPick {
			rows = append(rows, []choice{{lblBackends, "backends", ""}})
		} else if s.Input != nil && p.Valid > 0 && p.Filtered == 0 && !p.Filter.Empty() {
			rows = append(rows, []choice{{lblClearFilter, "filter-clear", ""}})
		}
		if s.Input != nil {
			if needBackendPick {
				rows = append(rows, []choice{{lblItems, "items", ""}, {lblAdjust, "more", ""}})
			} else {
				rows = append(rows, []choice{{lblItems, "items", ""}, {lblBackends, "backends", ""}}, []choice{{lblAdjust, "more", ""}})
			}
		} else if len(p.BackendItems) > 0 {
			rows = append(rows, []choice{{lblCapabilities, "capabilities", "0/0"}})
		}
	} else if s.Input != nil {
		rows = append(rows, []choice{{lblHelp, "help", ""}})
	}
	if p.Params.Diagnostic != "" {
		if len(rows) > 0 && len(rows[0]) > 0 && rows[0][0].command == "confirm" {
			rows[0][0].label = lblStartDiagnostic
		}
		text = b.diagnosticPreviewText(ctx, s.Actor, p, s.lang) + "\n" + text
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if !zeroValid && s.Input == nil && b.cfg.MiniAppName != "" && s.Launch != "" {
		if name, err := b.botName(ctx); err == nil {
			appBtn := button{Text: tr(s.lang, lblAppContinue), URL: miniAppURL(name, b.cfg.MiniAppName, "launch_"+s.Launch)}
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

func allBackendsOffline(backends []control.BackendView) bool {
	if len(backends) == 0 {
		return false
	}
	for _, bv := range backends {
		if bv.State != model.BackendOffline {
			return false
		}
	}
	return true
}

func previewQuotaStatus(p control.Preview) (blocked, tasksExhausted bool) {
	check := func(rem, est control.GroupLimits, checkBytes bool) {
		if rem.Tasks >= 0 && est.Tasks > rem.Tasks {
			blocked = true
			tasksExhausted = true
		}
		if checkBytes && ((rem.DownloadBytes >= 0 && est.DownloadBytes > rem.DownloadBytes) ||
			(rem.UploadBytes >= 0 && est.UploadBytes > rem.UploadBytes)) {
			blocked = true
		}
	}
	check(p.Usage.Remaining, p.Estimate, true)
	selectedCount := len(p.SelectedBackends)
	if selectedCount == 0 {
		selectedCount = len(p.Backends)
	}
	singleBackend := selectedCount <= 1
	for _, bq := range p.Usage.Backends {
		if len(p.SelectedBackends) > 0 && !slices.Contains(p.SelectedBackends, bq.ID) {
			continue
		}
		// p.Estimate sums transfer bytes across all selected backends, whereas
		// admitBackendQuotas checks each backend against its own share. Only
		// compare per-backend byte limits against p.Estimate for single-backend
		// previews; always check per-backend task count.
		check(bq.Remaining, p.Estimate, singleBackend)
	}
	return blocked, tasksExhausted
}

func hasEnabledOffered(offered []model.TestItem) bool {
	for _, it := range offered {
		if it.Enabled {
			return true
		}
	}
	return false
}

// confirmReadyCard renders 1 concise confirmation card for raw private DM input,
// surfacing 2 primary actions (lblLaunch and lblAdjust) or 1-tap repair
// controls when a fixable blocker prevents launch.
func (b *Bot) confirmReadyCard(ctx context.Context, s *session, p control.Preview, prefix string) error {
	cat, catErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
	allOffline := allBackendsOffline(p.Backends)
	quotaBlocked, tasksExhausted := previewQuotaStatus(p)
	text := prefix + formatConfirmCard(s.lang, p, cat, catErr == nil, allOffline, quotaBlocked)
	zeroValid := p.Filtered == 0 && p.Valid == 0 && (s.Input != nil || len(p.BackendItems) == 0)
	var rows [][]choice
	if !zeroValid {
		switch {
		case len(p.SelectedBackends) == 0 && s.Input != nil:
			rows = append(rows, []choice{{lblBackends, "backends", ""}})
		case p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Unavailable) == 0 && len(p.Restrictions) == 0 && !allOffline && !quotaBlocked:
			rows = append(rows, []choice{{lblLaunch, "confirm", draftVersion(p.DraftID, p.Revision)}})
		case s.Input != nil && p.Valid > 0 && p.Filtered == 0 && !p.Filter.Empty():
			rows = append(rows, []choice{{lblClearFilter, "filter-clear", ""}})
		case allOffline:
			rows = append(rows, []choice{{lblSwitchBackend, "backends", ""}})
		case len(p.Unavailable) > 0:
			if len(p.Selection.Selected) > 0 || hasEnabledOffered(s.Offered) {
				rows = append(rows, []choice{{lblDropUnavailable, "fix-drop-unavailable", ""}})
			} else {
				rows = append(rows, []choice{{lblSwitchBackend, "backends", ""}})
			}
		case len(p.Restrictions) > 0 || quotaBlocked:
			if !tasksExhausted && len(lightItems(s)) > 0 && (len(p.Restrictions) > 0 || p.Estimate.DownloadBytes > 0 || p.Estimate.UploadBytes > 0) {
				rows = append(rows, []choice{{lblLightRun, "light-run", ""}})
			} else if quotaBlocked {
				// Nothing on this card lifts a quota block; point to usage.
				rows = append(rows, []choice{{lblAccount, "usage", ""}})
			} else {
				// Remaining restrictions are backend limits (e.g. no metered
				// speed test); another backend resolves them.
				rows = append(rows, []choice{{lblSwitchBackend, "backends", ""}})
			}
		case len(p.Selection.Selected) == 0:
			rows = append(rows, []choice{{lblItems, "items", ""}})
		}
		if s.Input != nil {
			rows = append(rows, []choice{{lblAdjust, "more", ""}})
		}
	} else {
		rows = append(rows, []choice{{lblHelp, "help", ""}})
	}
	if p.Params.Diagnostic != "" {
		if len(rows) > 0 && len(rows[0]) > 0 && rows[0][0].command == "confirm" {
			rows[0][0].label = lblStartDiagnostic
		}
		text = b.diagnosticPreviewText(ctx, s.Actor, p, s.lang) + "\n" + text
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	msg, err := b.show(ctx, s, text, keys)
	if err == nil && s.Launch != "" && !zeroValid {
		_, err = b.db.ExecContext(ctx, `INSERT INTO tg_preview_cards(launch,chat,card) VALUES(?,?,?) ON CONFLICT(launch) DO UPDATE SET chat=excluded.chat,card=excluded.card`, s.Launch, s.ChatID, msg)
		if err == nil {
			_, err = b.db.ExecContext(ctx, `DELETE FROM tg_preview_cards WHERE chat=? AND card=? AND launch<>?`, s.ChatID, msg, s.Launch)
		}
	}
	return err
}

// moreCard replaces the preview card in place with the grouped adjust panel:
// when opened from previewCard (where Items & Backends already sit on the main
// card), it only shows non-duplicated controls; when opened from the 2-row
// confirmReadyCard, it includes Items & Backends too, staying within 9 buttons.
func (b *Bot) moreCard(ctx context.Context, s *session) error {
	l := s.lang
	flt := tr(l, "无")
	if f := filterSummary(l, s.Filter); f != "" {
		flt = f
	}
	back := lblBack
	if s.ConfirmMode {
		back = lblBackConfirm
	}
	text := hb(tr(l, lblAdjust)) + "\n<blockquote>" + fact(l, "筛选", flt) + "</blockquote>"
	var rows [][]choice
	var diagRow int
	if s.ConfirmMode {
		rows = [][]choice{
			{{lblPresets, "presets", ""}, {lblItems, "items", ""}},
			{{lblFilter, "draft-options", ""}, {lblBackends, "backends", ""}},
			{{lblParams, "params", ""}, {lblStyle, "style", ""}},
			{{lblSavedPresets, "rules", ""}},
			navRow(choice{back, "current-preview", ""}),
		}
		diagRow = 3
	} else {
		rows = [][]choice{
			{{lblPresets, "presets", ""}, {lblFilter, "draft-options", ""}},
			{{lblParams, "params", ""}, {lblStyle, "style", ""}},
			{{lblSavedPresets, "rules", ""}},
			navRow(choice{back, "current-preview", ""}),
		}
		diagRow = 2
	}
	if s.matchesPreview() {
		rows[diagRow] = append(rows[diagRow], b.draftDiagnostic(ctx, s, s.LastPreview)...)
	}
	keys, err := b.keys(ctx, s, rows)
	if err != nil {
		return err
	}
	if s.Launch != "" {
		if app, ok := b.appButton(ctx, l, lblAppContinue, "launch_"+s.Launch); ok {
			keys = insertBeforeNav(keys, []button{app})
		}
	}
	_, err = b.show(ctx, s, text, keys)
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
		toggleLabel := lblCategoryOn
		if on == len(indexes) {
			toggleLabel = lblCategoryOff
		}
		rows = append(rows, []choice{
			{fmt.Sprintf("%s %s %d/%d", c.dot, tr(l, c.name), on, len(indexes)), "items-cat", c.id + "|0"},
			{toggleLabel, "items-cat-toggle", c.id},
		})
	}
	if hasActiveDraft(s) && s.Input != nil && len(lightItems(s)) > 0 {
		// The quick check replaces the selection with the light items and
		// returns to the confirmation in one tap.
		rows = append(rows, []choice{{lblLight, "light", ""}})
	}
	rows = append(rows, []choice{{lblSelectAll, "items-all", ""}, {lblSelectNone, "items-none", ""}, {lblDone, "ready", ""}})
	if !hasActiveDraft(s) {
		rows = append(rows, []choice{{lblBackSettings, "settings", ""}, homeChoice()})
	}
	counts, selected, available, unavailable := itemCounts(l, s)
	lines := []string{hb(trf(l, "🧪 检测项 · 已选 %d/%d", selected, available))}
	if len(counts) > 0 {
		lines = append(lines, "<blockquote>"+strings.Join(counts, "\n")+"</blockquote>")
	}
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
		nav = append(nav, choice{lblPrevPage, "items-cat", fmt.Sprintf("%s|%d", catID, page-1)})
	}
	if page+1 < pages {
		nav = append(nav, choice{lblNextPage, "items-cat", fmt.Sprintf("%s|%d", catID, page+1)})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	rows = append(rows,
		[]choice{{lblCategoryAll, "items-cat-on", catID}, {lblCategoryNone, "items-cat-off", catID}},
		[]choice{{lblBackCategories, "items", ""}, {lblDone, "ready", ""}},
	)
	cat, _ := categoryByID(catID)
	lines := []string{hb(fmt.Sprintf("%s %s · %s", cat.dot, esc(tr(l, cat.name)), trf(l, "已选 %d/%d", on, len(indexes))))}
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
	if len(backends) == 0 {
		return b.card(ctx, s, hb(tr(l, "🖥 执行后端"))+"\n"+tr(l, "尚未注册后端"), []choice{{lblBackSettings, "settings", ""}, homeChoice()})
	}
	if isStandaloneSession(s) && !s.BackendsModified {
		if prefs, pErr := b.ctrl.GetUserPreferences(ctx, s.Actor); pErr == nil {
			s.Backends = filterKnownBackends(prefs.DefaultBackends, backends)
		}
	}
	limit := b.maxBackends(ctx)
	// Drop backends the user can no longer see before applying the limit, so
	// the kept ones are visible (never "0 selected" after a cut).
	var clampNote string
	if len(s.Backends) > 0 {
		s.Backends, clampNote = clampBackends(l, s.Backends, backends, limit)
	}
	selected := 0
	for _, backend := range backends {
		if slices.Contains(s.Backends, backend.ID) {
			selected++
		}
	}
	pageSlice, curPage, totalPages := paginateBackends(backends, s.BackendPage)
	s.BackendPage = curPage

	var rows [][]choice
	var lines []string
	var cur []choice
	for _, backend := range pageSlice {
		mark := "○ "
		if slices.Contains(s.Backends, backend.ID) {
			mark = "✓ "
		}
		state := backendStateName(l, backend.State)
		if backend.Hidden {
			// Only administrators see hidden backends.
			state += " · " + tr(l, "🙈 已隐藏")
		}
		lines = append(lines, backendDot(backend.State)+" "+fact(l, backend.Name, state))
		btn := choice{mark + backend.Name, "pick-backend", backend.ID}
		if totalPages > 1 {
			cur = append(cur, btn)
			if len(cur) == 2 {
				rows = append(rows, cur)
				cur = nil
			}
		} else {
			rows = append(rows, []choice{btn})
		}
	}
	if len(cur) > 0 {
		rows = append(rows, cur)
	}
	if nav := backendPagerRow(curPage, totalPages, "backends", ""); len(nav) > 0 {
		rows = append(rows, nav)
	}
	if hasActiveDraft(s) && len(s.LastPreview.BackendItems) > 0 {
		rows = append(rows, []choice{{lblCapabilities, "capabilities", "0/0"}})
	}
	if isStandaloneSession(s) && len(s.Backends) > 0 {
		rows = append(rows, []choice{{lblManualBackend, "backends-clear", ""}, {lblDone, "ready", ""}})
	} else {
		rows = append(rows, []choice{{lblDone, "ready", ""}})
	}
	if !hasActiveDraft(s) {
		rows = append(rows, []choice{{lblBackSettings, "settings", ""}, homeChoice()})
	}
	head := hb(trf(l, "🖥 后端 · 已选 %d/%d", selected, len(backends)))
	if totalPages > 1 {
		head = hb(trf(l, "🖥 后端 · 已选 %d/%d · 第 %d/%d 页", selected, len(backends), curPage+1, totalPages))
	}
	hint := trf(l, "单次测试最多 %d 个后端", limit)
	if isStandaloneSession(s) && selected == 0 {
		hint = tr(l, "未固定默认后端：多后端在线时每次手动选择。")
	} else if limit == 1 {
		hint += tr(l, "，点选即切换")
	}
	out := []string{head, "<blockquote>" + strings.Join(lines, "\n") + "</blockquote>", hint}
	if clampNote != "" {
		out = append(out, clampNote)
	}
	return b.card(ctx, s, strings.Join(out, "\n"), rows...)
}

// pickBackend toggles one backend of the selection. Only backends the user
// may see are accepted (a stale or forged button for a hidden or removed
// backend is refused). At the instance limit a limit of one replaces the
// selection, a larger limit refuses the addition. reject is a toast text.
func (b *Bot) pickBackend(ctx context.Context, s *session, id string) (next []string, reject string, err error) {
	list, err := b.ctrl.ScopedBackends(ctx, s.Actor, s.GroupID)
	if err != nil {
		return nil, "", err
	}
	idx := slices.IndexFunc(list, func(v control.BackendView) bool { return v.ID == id })
	if idx < 0 {
		return nil, tr(s.lang, "🚫 所选后端不可用"), nil
	}
	current := filterKnownBackends(s.Backends, list)
	if slices.Contains(current, id) {
		return slices.DeleteFunc(current, func(v string) bool { return v == id }), "", nil
	}
	if list[idx].State == model.BackendOffline {
		return nil, tr(s.lang, "🔴 该后端当前离线，不可选择"), nil
	}
	limit := b.maxBackends(ctx)
	if len(current) >= limit {
		if limit == 1 {
			return []string{id}, "", nil
		}
		return nil, trf(s.lang, "⚠️ 单次测试最多 %d 个后端，请先取消一个", limit), nil
	}
	return append(current, id), "", nil
}

func (b *Bot) configCard(ctx context.Context, s *session) error {
	return b.settingsCard(ctx, s)
}

func (b *Bot) settingsCard(ctx context.Context, s *session) error {
	l := s.lang
	cat, err := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, catalogBackends(s))
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	eff := effectiveReportPrefs(cat.Preferences.ReportPrefs, cat.ReportDefaults)
	langPref := b.userLangPref(ctx, s.TGID)
	text := formatSettingsHub(l, cat, eff, langPref)
	rows := [][]choice{
		{{lblDefaultPlan, "default-plan", ""}, {lblDefaultBackends, "default-backends", ""}},
		{{lblStyle, "style", ""}, {lblLanguage, "settings-lang", ""}},
		{{lblAccount, "usage", "settings"}, {lblParams, "params", ""}},
		navRow(homeChoice()),
	}
	return b.card(ctx, s, text, rows...)
}

func (b *Bot) settingsLangCard(ctx context.Context, s *session) error {
	l := s.lang
	pref := b.userLangPref(ctx, s.TGID)
	mark := func(active bool, label string) string {
		if active {
			return "✓ " + label
		}
		return "○ " + label
	}
	rows := [][]choice{
		{
			{mark(pref == "", tr(l, "自动跟随")), "settings-set-lang", "auto"},
		},
		{
			{mark(pref == string(langZH), tr(l, "简体中文")), "settings-set-lang", string(langZH)},
			{mark(pref == string(langEN), "English"), "settings-set-lang", string(langEN)},
		},
		{{lblBackSettings, "settings", ""}, homeChoice()},
	}
	text := hb(tr(l, "🌐 界面语言")) + "\n" +
		fact(l, "当前", langPrefLabel(l, pref)) + "\n" +
		tr(l, "选择 Bot 卡片与生成报告的默认语言。")
	return b.card(ctx, s, text, rows...)
}

func (b *Bot) filterCard(ctx context.Context, s *session) error {
	rows := [][]choice{
		{{lblInclude, "include", ""}, {lblExclude, "exclude", ""}},
		{{lblIncludeRegex, "include-regex", ""}, {lblExcludeRegex, "exclude-regex", ""}},
		{{lblFilterProto, "filter-proto", ""}},
	}
	if hasActiveDraft(s) {
		backLabel, _ := backCommandFor(s)
		last := []choice{{backLabel, "current-preview", ""}}
		if !s.Filter.Empty() {
			last = append([]choice{{lblClearFilter, "filter-clear", ""}}, last...)
		}
		rows = append(rows, last)
	} else {
		if !s.Filter.Empty() {
			rows = append(rows, []choice{{lblClearFilter, "filter-clear", ""}})
		}
		rows = append(rows, []choice{{lblBackSettings, "settings", ""}, homeChoice()})
	}
	return b.card(ctx, s, formatFilter(s.lang, s.Filter), rows...)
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
	nav := []choice{{lblAllProtocols, "filter-proto-clear", ""}, {lblDone, "draft-options", ""}}
	rows = append(rows, nav)
	cur := tr(l, "全部")
	if len(s.Filter.Protocols) > 0 {
		cur = listJoin(l, s.Filter.Protocols)
	}
	return b.card(ctx, s, hb(tr(l, "按协议筛选"))+"\n"+fact(l, "协议", esc(cur)), rows...)
}

func (b *Bot) paramsPolicy(ctx context.Context, s *session) (control.SpeedSummary, int, error) {
	targetBackends := catalogBackends(s)
	if isStandaloneSession(s) {
		if cat, catErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil); catErr == nil && len(cat.DefaultBackends) > 0 {
			targetBackends = cat.DefaultBackends
		}
	}
	speed, err := b.ctrl.ScopedSpeed(ctx, s.Actor, s.GroupID, targetBackends)
	if err != nil {
		return control.SpeedSummary{}, 0, err
	}
	maxConc, _ := b.maxConcurrencyFor(ctx, s.Actor, s.GroupID, targetBackends)
	return speed, maxConc, nil
}

func (b *Bot) persistSessionParams(ctx context.Context, s *session) {
	if s.GroupID != "" {
		return
	}
	saved := s.Params
	_ = b.updateUserPrefs(ctx, s.Actor, func(p *control.UserPreferences) {
		p.LastParams = saved
	})
}

var quickDurationPresets = []int{5, 10, 15, 30}
var quickDurationCycle = []int{0, 5, 10, 15, 30}
var quickThreadPresets = []int{0, 1, 4, 8}

// nextCyclePreset returns the next preset in presets that fits within capLimit
// (when capLimit > 0), wrapping back to 0 (default).
func nextCyclePreset(cur int, presets []int, capLimit int) int {
	var allowed []int
	for _, v := range presets {
		if v == 0 || capLimit <= 0 || v <= capLimit {
			allowed = append(allowed, v)
		}
	}
	if len(allowed) == 0 {
		return 0
	}
	for i, v := range allowed {
		if v == cur {
			return allowed[(i+1)%len(allowed)]
		}
		if v > cur {
			return v
		}
	}
	return allowed[0]
}

func (b *Bot) paramsCard(ctx context.Context, s *session) error {
	l := s.lang
	speed, maxConc, err := b.paramsPolicy(ctx, s)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	durVal := func(sec int) string {
		if sec <= 0 {
			return tr(l, "默认")
		}
		return fmt.Sprintf("%ds", sec)
	}
	threadVal := func(n int) string {
		if n <= 0 {
			return tr(l, "默认")
		}
		return fmt.Sprintf("%dT", n)
	}
	modeLabel := lblBackendModeParallel
	switch model.NormalizeBackendMode(s.Params.BackendMode) {
	case model.BackendModePipeline:
		modeLabel = lblBackendModePipeline
	case model.BackendModeSerial:
		modeLabel = lblBackendModeSerial
	}
	rows := [][]choice{
		{
			{"↓ " + trf(l, "时长：%s", durVal(s.Params.DownloadSeconds)), "params-dl", "cycle"},
			{"↑ " + trf(l, "时长：%s", durVal(s.Params.UploadSeconds)), "params-ul", "cycle"},
		},
		{
			{"↓ " + trf(l, "线程：%s", threadVal(s.Params.DownloadThreads)), "params-dl-t", "cycle"},
			{"↑ " + trf(l, "线程：%s", threadVal(s.Params.UploadThreads)), "params-ul-t", "cycle"},
		},
		{{lblConcurrency, "params-conc", ""}, {lblTimeout, "params-timeout", ""}},
		{{lblNodeLimit, "params-limit", ""}, {modeLabel, "params-mode", ""}},
	}
	if hasActiveDraft(s) {
		backLabel := lblBack
		if s.ConfirmMode {
			backLabel = lblBackConfirm
		}
		rows = append(rows, []choice{{lblResetDefault, "params-reset", ""}, {backLabel, "current-preview", ""}})
	} else {
		rows = append(rows, []choice{{lblResetDefault, "params-reset", ""}, {lblBackSettings, "settings", ""}})
	}
	return b.card(ctx, s, formatParams(l, s.Params, s.PerNodeLimit, speed.Combined, maxConc), rows...)
}

func (b *Bot) paramsConcurrencyCard(ctx context.Context, s *session) error {
	l := s.lang
	_, maxConc, err := b.paramsPolicy(ctx, s)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	mark := func(n int, label string) string {
		if s.Params.Concurrency == n {
			return "✓ " + label
		}
		return "○ " + label
	}
	rows := [][]choice{
		{
			{mark(0, tr(l, "默认")), "params-set-conc", "0"},
			{mark(2, "2"), "params-set-conc", "2"},
			{mark(4, "4"), "params-set-conc", "4"},
		},
		{
			{mark(8, "8"), "params-set-conc", "8"},
			{mark(16, "16"), "params-set-conc", "16"},
			{mark(32, "32"), "params-set-conc", "32"},
		},
		{{lblBackParams, "params", ""}},
	}
	cur := tr(l, "默认")
	if s.Params.Concurrency > 0 {
		cur = strconv.Itoa(s.Params.Concurrency)
	}
	if maxConc > 0 {
		cur += trf(l, "（上限 %d）", maxConc)
	}
	return b.card(ctx, s, hb(tr(l, "并发数"))+"\n"+fact(l, "当前", cur), rows...)
}

func (b *Bot) paramsTimeoutCard(ctx context.Context, s *session) error {
	l := s.lang
	n := s.Params.Normalized()
	tMark := func(val, cur int, label string) string {
		if cur == val {
			return "✓ " + label
		}
		return "○ " + label
	}
	rows := [][]choice{
		{
			{tMark(0, s.Params.TimeoutSeconds, tr(l, "总默认")), "params-set-timeout", "0"},
			{tMark(30, s.Params.TimeoutSeconds, tr(l, "总 30s")), "params-set-timeout", "30"},
			{tMark(60, s.Params.TimeoutSeconds, tr(l, "总 60s")), "params-set-timeout", "60"},
			{tMark(180, s.Params.TimeoutSeconds, tr(l, "总 180s")), "params-set-timeout", "180"},
		},
		{
			{tMark(0, s.Params.SingleTimeoutSeconds, tr(l, "单项默认")), "params-set-single", "0"},
			{tMark(3, s.Params.SingleTimeoutSeconds, tr(l, "单项 3s")), "params-set-single", "3"},
			{tMark(5, s.Params.SingleTimeoutSeconds, tr(l, "单项 5s")), "params-set-single", "5"},
			{tMark(15, s.Params.SingleTimeoutSeconds, tr(l, "单项 15s")), "params-set-single", "15"},
		},
		{{lblBackParams, "params", ""}},
	}
	text := hb(tr(l, "超时设置")) + "\n" + fact(l, "当前", trf(l, "总 %ds · 单项 %ds · 脚本 %ds", n.TimeoutSeconds, n.SingleTimeoutSeconds, n.ScriptTimeoutSeconds))
	return b.card(ctx, s, text, rows...)
}

func (b *Bot) paramsLimitCard(ctx context.Context, s *session) error {
	l := s.lang
	var dlMB, ulMB int64
	if s.PerNodeLimit != nil {
		dlMB = s.PerNodeLimit.DownloadBytes >> 20
		ulMB = s.PerNodeLimit.UploadBytes >> 20
	}
	dlMark := func(mb int64) string {
		lbl := fmt.Sprintf("↓ %d MiB", mb)
		if dlMB == mb {
			return "✓ " + lbl
		}
		return lbl
	}
	ulMark := func(mb int64) string {
		lbl := fmt.Sprintf("↑ %d MiB", mb)
		if ulMB == mb {
			return "✓ " + lbl
		}
		return lbl
	}
	rows := [][]choice{
		{
			{dlMark(10), "params-set-limit", "dl:10"},
			{dlMark(50), "params-set-limit", "dl:50"},
			{dlMark(100), "params-set-limit", "dl:100"},
			{dlMark(256), "params-set-limit", "dl:256"},
		},
		{
			{ulMark(10), "params-set-limit", "ul:10"},
			{ulMark(50), "params-set-limit", "ul:50"},
			{ulMark(100), "params-set-limit", "ul:100"},
		},
		{{lblUnlimited, "params-set-limit", "clear"}, {lblBackParams, "params", ""}},
	}
	text := hb(tr(l, "单节点流量上限")) + "\n" + fact(l, "当前", formatPerNodeLimit(l, s.PerNodeLimit))
	return b.card(ctx, s, text, rows...)
}

func (b *Bot) usageCard(ctx context.Context, s *session, from ...string) error {
	u, err := b.ctrl.Usage(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	var infoPtr *accessInfo
	if s.GroupID == "" {
		if info, iErr := b.inspectAccess(ctx, s); iErr == nil {
			infoPtr = &info
		}
	}
	if !hasActiveDraft(s) && len(from) > 0 && from[0] == "settings" {
		return b.card(ctx, s, formatAccountUsageCard(s.lang, s.GroupID, infoPtr, u), navRow(choice{lblBackSettings, "settings", ""}, homeChoice()))
	}
	backLabel, backCmd := backCommandFor(s)
	return b.card(ctx, s, formatAccountUsageCard(s.lang, s.GroupID, infoPtr, u), []choice{{backLabel, backCmd, ""}})
}

const rulesPerPage = 8

func (b *Bot) rulesCard(ctx context.Context, s *session, offset int) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return err
	}
	defaultID := ""
	if s.GroupID == "" {
		if prefs, pErr := b.ctrl.GetUserPreferences(ctx, s.Actor); pErr == nil {
			defaultID = prefs.DefaultRuleID
		}
	}
	var rows [][]choice
	if offset < 0 || offset >= len(rules) {
		offset = 0
	}
	applyMode := s.Input != nil && s.TaskID == ""
	for _, r := range rules[offset:min(len(rules), offset+rulesPerPage)] {
		label := "📌 " + r.Name
		if r.ID == defaultID {
			label = "★ " + r.Name
		}
		cmd := "rule-detail"
		if applyMode {
			cmd = "rule"
		}
		rows = append(rows, []choice{{label, cmd, r.ID}})
	}
	if nav := listNavigation("rules", offset, rulesPerPage, len(rules)); len(nav) != 0 {
		rows = append(rows, nav)
	}
	text := hb(tr(s.lang, lblRules))
	switch {
	case applyMode:
		// Applying and saving rules share this card.
		rows = append(rows, []choice{{lblSaveRule, "save", ""}})
		if len(rules) == 0 {
			text += "\n" + tr(s.lang, "暂无规则，可点「💾 存为规则」保存当前配置。")
		} else {
			text += "\n" + tr(s.lang, "点选规则套用到本次测试，或把当前配置存为规则。")
		}
	case len(rules) == 0:
		text += "\n" + tr(s.lang, "暂无规则，可在确认卡「🛠 调整 → 📚 常用规则」中存为规则。")
	default:
		text += "\n" + tr(s.lang, "点击规则可查看详情、设为默认或删除。")
	}
	if hasActiveDraft(s) {
		backLabel := lblBack
		if s.ConfirmMode {
			backLabel = lblBackConfirm
		}
		rows = append(rows, []choice{{backLabel, "current-preview", ""}})
	} else {
		rows = append(rows, []choice{{lblSettings, "settings", ""}, homeChoice()})
	}
	return b.card(ctx, s, text, rows...)
}

func (b *Bot) ruleDetailCard(ctx context.Context, s *session, id string) error {
	l := s.lang
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	var target *control.Rule
	for i := range rules {
		if rules[i].ID == id {
			target = &rules[i]
			break
		}
	}
	if target == nil {
		return b.rulesCard(ctx, s, 0)
	}
	isDefault := false
	if s.GroupID == "" {
		if prefs, pErr := b.ctrl.GetUserPreferences(ctx, s.Actor); pErr == nil && prefs.DefaultRuleID == target.ID {
			isDefault = true
		}
	}
	var backendNames, itemNames []string
	if cat, cErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil); cErr == nil {
		bMap := make(map[string]string, len(cat.Backends))
		for _, bv := range cat.Backends {
			bMap[bv.ID] = bv.Name
		}
		for _, bid := range target.Backends {
			if name := bMap[bid]; name != "" {
				backendNames = append(backendNames, name)
			} else {
				backendNames = append(backendNames, bid)
			}
		}
		iMap := make(map[string]model.TestItem, len(cat.Items))
		for _, it := range cat.Items {
			iMap[it.ID] = it
		}
		for _, iid := range target.Items {
			if it, ok := iMap[iid]; ok {
				itemNames = append(itemNames, itemLabel(l, it))
			} else {
				itemNames = append(itemNames, iid)
			}
		}
	} else {
		backendNames = target.Backends
		itemNames = target.Items
	}
	var rows [][]choice
	var actionsRow []choice
	if s.GroupID == "" {
		if isDefault {
			actionsRow = append(actionsRow, choice{lblUnsetDefault, "rule-unset-default", target.ID})
		} else {
			actionsRow = append(actionsRow, choice{lblSetDefault, "rule-set-default", target.ID})
		}
	}
	actionsRow = append(actionsRow, choice{lblDeleteRule, "rule-delete", target.ID})
	rows = append(rows, actionsRow)
	rows = append(rows, []choice{{lblBack, "rules", "0"}, homeChoice()})
	return b.card(ctx, s, formatRuleDetail(l, *target, isDefault, backendNames, itemNames), rows...)
}
func (b *Bot) confirm(ctx context.Context, s *session, id string, rev int) error {
	if id == "" {
		return b.noInputCard(ctx, s)
	}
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
	notes := s.notes
	s.notes = nil
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	s.RetestTaskID = ""
	s.TaskID = status.TaskID
	res, err := b.keys(ctx, s, b.taskChoices(ctx, s.ChatID, status.TaskID, status.State.Terminal(), true))
	if err != nil {
		return err
	}
	sv := control.TaskStatusView{TaskStatus: status}
	if full, svErr := b.ctrl.StatusView(ctx, s.Actor, status.TaskID); svErr == nil {
		sv = full
	}
	kind := "private"
	if s.GroupID != "" || b.hasGroupPersonalDelivery(ctx, status.TaskID) {
		kind = "monitor"
	}
	d := delivery{Task: status.TaskID, Chat: s.ChatID, Kind: kind}
	_ = b.setCardNotes(ctx, d, notes)
	body := b.withCardNotes(ctx, d, liveStatusView(s.lang, sv, b.now()))
	var anchor int64
	err = b.db.QueryRowContext(ctx, "SELECT card FROM tg_delivery WHERE task=? AND chat=? AND kind=?", d.Task, d.Chat, kind).Scan(&anchor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if anchor > 0 {
		unlock := b.lockCard(d)
		defer unlock()
		card, showErr := b.show(ctx, &session{ChatID: d.Chat, ThreadID: d.Thread, editCard: anchor}, body, res)
		if showErr != nil {
			return showErr
		}
		return b.setCard(ctx, d, card, body)
	}
	if kind == "monitor" {
		_, err = b.client.sendCard(ctx, d.Chat, 0, body, res)
		return err
	}
	return b.bindPrivateProgressCard(ctx, s, status)
}

// bindPrivateProgressCard atomically claims an unsent private delivery row and
// sends the initial live progress card so deliveryLoop edits it in place.
func (b *Bot) bindPrivateProgressCard(ctx context.Context, s *session, status model.TaskStatus) error {
	res, err := b.keys(ctx, s, b.taskChoices(ctx, s.ChatID, status.TaskID, status.State.Terminal(), true))
	if err != nil {
		return err
	}
	sv := control.TaskStatusView{TaskStatus: status}
	if full, svErr := b.ctrl.StatusView(ctx, s.Actor, status.TaskID); svErr == nil {
		sv = full
	}
	d := delivery{Task: status.TaskID, Chat: s.ChatID, Kind: "private"}
	body := b.withCardNotes(ctx, d, liveStatusView(s.lang, sv, b.now()))
	unlock := b.lockCard(d)
	defer unlock()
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
	s.ConfirmMode = false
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
	s.PerNodeLimit = p.PerNodeLimit
	s.ItemsKnown = true
	s.Items = slices.Clone(p.Selection.Selected)
	s.Offered = p.Selection.Offered
	s.Filter = p.Filter
	s.Input = nil
	s.TaskID = ""
	s.previewed = s.currentKey()
}

// taskChoices are the buttons of a progress card and a task detail card in
// the private chat chat. A running task puts the stop action alone on the
// first row. A finished task leads with retest/new test once the report was
// delivered automatically to that chat, otherwise with fetching the report.
func (b *Bot) taskChoices(ctx context.Context, chat int64, id string, terminal, share bool) [][]choice {
	var rows [][]choice
	switch {
	case !terminal:
		rows = append(rows, []choice{{lblStop, "stop", id}}, []choice{{lblLiveReport, "live-report", id}, {lblPickPages, "pages", id}})
	case b.reportDelivered(ctx, chat, id):
		rows = append(rows,
			[]choice{{lblRetest, "retest", id}, {lblRetestBackend, "retest-backend", id}},
			[]choice{{lblRetestPreset, "retest-preset", id}, {lblNewTest, "fresh", ""}},
			[]choice{{lblReport, "pages", id}},
		)
	default:
		rows = append(rows,
			[]choice{{lblReport, "pages", id}},
			[]choice{{lblRetest, "retest", id}, {lblRetestBackend, "retest-backend", id}},
			[]choice{{lblRetestPreset, "retest-preset", id}, {lblNewTest, "fresh", ""}},
		)
	}
	if terminal {
		diag, diagnostic := b.taskDiagnostic(ctx, "", chat, id)
		if diagnostic {
			// A diagnostic must be reviewed again. Ordinary retest actions
			// would lead straight to a rejection.
			rows = [][]choice{append([]choice{{lblReport, "pages", id}}, diag...), {{lblNewTest, "fresh", ""}}}
		} else if len(diag) > 0 {
			// Pair the optional action with the single report button. Keep
			// normal shortcuts and their order independent of backend support.
			for i, row := range rows {
				if len(row) == 1 && row[0].command == "pages" {
					rows[i] = append(row, diag...)
					break
				}
			}
		}
	}
	if share && !b.hasGroupPersonalDelivery(ctx, id) {
		var count int
		if b.db.QueryRowContext(ctx, "SELECT count(*) FROM tg_launches WHERE task=? AND group_id='' AND chat<0", id).Scan(&count) == nil && count > 0 {
			rows = append(rows, []choice{{lblShare, "share", id}})
		}
	}
	return rows
}

// reportDelivered reports whether every automatically delivered report page
// of task reached chat. A failed or pending page keeps "get report" primary
// so the user has a retry entry.
func (b *Bot) reportDelivered(ctx context.Context, chat int64, task string) bool {
	if chat == 0 {
		return false
	}
	var sent, other int
	err := b.db.QueryRowContext(ctx, `SELECT coalesce(sum(state='sent'),0),coalesce(sum(state<>'sent'),0) FROM tg_pages WHERE task=? AND chat=?`, task, chat).Scan(&sent, &other)
	return err == nil && sent > 0 && other == 0
}

// taskView renders the task detail card: status, delivery problems, task
// buttons and navigation back to the list.
func (b *Bot) taskView(ctx context.Context, s *session, view control.TaskStatusView) error {
	status := view.TaskStatus
	rows := b.taskChoices(ctx, s.ChatID, status.TaskID, status.State.Terminal(), true)
	rows = append(rows, navRow(choice{lblRefresh, "status", status.TaskID}, choice{lblTaskList, "history", ""}))
	body := formatStatusView(s.lang, view)
	if status.State.Terminal() && view.DiagnosticMode != "" {
		body += b.diagnosticNote(ctx, s.lang, s.Actor, status.TaskID)
	}
	return b.card(ctx, s, body+b.deliveryNote(ctx, s.lang, s.Actor, status.TaskID), rows...)
}

func (b *Bot) taskCard(ctx context.Context, s *session, id string) error {
	view, err := b.ctrl.StatusView(ctx, s.Actor, id)
	if control.IsCode(err, control.CodeNotFound) || control.IsCode(err, control.CodeForbidden) {
		text := hb(tr(s.lang, "🔍 任务已不可用")) + "\n" + tr(s.lang, "任务可能已过期、被删除，或你已无权查看。")
		return b.card(ctx, s, text, navRow(choice{lblTaskList, "history", ""}))
	}
	if err != nil {
		return err
	}
	s.TaskID = id
	return b.taskView(ctx, s, view)
}

// pagesPerPicker is the number of page buttons on one report page picker.
const pagesPerPicker = 8

// pagePickerRows lays out a report page picker shared by the task owner and
// invitees: two pages per row with their node ranges, eight pages per group,
// group navigation and "send all pages". The commands carry key|page,
// key|offset and key as values.
func pagePickerRows(l lang, pageCmd, moreCmd, allCmd, key string, total, size, nodes, offset int) [][]choice {
	if offset < 0 || offset >= total {
		offset = 0
	}
	var rows [][]choice
	var row []choice
	for i := offset + 1; i <= min(total, offset+pagesPerPicker); i++ {
		start := (i-1)*size + 1
		end := min(nodes, i*size)
		row = append(row, choice{trf(l, "📄 第 %d 页 (%d–%d)", i, start, end), pageCmd, key + "|" + strconv.Itoa(i)})
		if len(row) == 2 {
			rows, row = append(rows, row), nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	var nav []choice
	if offset > 0 {
		nav = append(nav, choice{lblPrevGroup, moreCmd, key + "|" + strconv.Itoa(max(0, offset-pagesPerPicker))})
	}
	if offset+pagesPerPicker < total {
		nav = append(nav, choice{lblNextGroup, moreCmd, key + "|" + strconv.Itoa(offset+pagesPerPicker)})
	}
	if len(nav) > 0 {
		rows = append(rows, nav)
	}
	return append(rows, []choice{{lblAllPages, allCmd, key}})
}

// pagePickerText is the body of a report page picker.
func pagePickerText(l lang, total, nodes int) string {
	return hb(trf(l, "📄 报告 · 共 %d 页", total)) + "\n" + trf(l, "共 %d 个节点，点选单页或一次发送全部页。", nodes)
}

func (b *Bot) pagesCard(ctx context.Context, s *session, id string, offset int) error {
	res, err := b.ctrl.Result(ctx, s.Actor, id)
	if err != nil {
		return err
	}
	_, size, total, err := b.reportOptions(ctx, s.Actor, res, s.lang)
	if err != nil {
		return err
	}
	if total == 1 {
		return b.sendSinglePage(ctx, s, id, 1)
	}
	rows := pagePickerRows(s.lang, "page", "morepages", "pages-all", id, total, size, len(res.NodeOrder), offset)
	rows = append(rows, navRow(choice{lblBack, "status", id}))
	return b.card(ctx, s, pagePickerText(s.lang, total, len(res.NodeOrder)), rows...)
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
func (b *Bot) prepareRetestSession(ctx context.Context, s *session, id string) (control.Preview, error) {
	status, err := b.ctrl.Status(ctx, s.Actor, id)
	if err != nil {
		return control.Preview{}, b.retestErrorCard(ctx, s, id, "", err)
	}
	l, err := b.reuseOrigin(ctx, s, status.GroupID, id)
	if err != nil {
		return control.Preview{}, b.retestErrorCard(ctx, s, id, status.GroupID, err)
	}
	p, err := b.ctrl.RetestPreview(ctx, s.Actor, id, l)
	if err != nil {
		return control.Preview{}, b.retestErrorCard(ctx, s, id, status.GroupID, err)
	}
	if b.rejectImplicitDiagnostic(ctx, s.Actor, p) {
		return control.Preview{}, b.card(ctx, s, tr(s.lang, diagRetest), []choice{{lblBack, "status", id}})
	}
	s.Launch = l
	s.Key = l
	s.ConfirmMode = false
	s.restorePreview(p)
	s.Input = &control.InputRequest{}
	s.RetestTaskID = id
	return p, nil
}

func (b *Bot) retestCard(ctx context.Context, s *session, id string) error {
	p, err := b.prepareRetestSession(ctx, s, id)
	if err != nil || p.DraftID == "" {
		return err
	}
	cat, catErr := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
	if catErr == nil {
		populateSessionPickPreset(s, cat, "", "")
		onlineSelected := filterOnlineBackends(p.SelectedBackends, cat.Backends)
		if len(onlineSelected) == 0 && needsManualBackendPick(cat) {
			s.Backends = nil
			s.PickMulti = false
			return b.directBackendPickCard(ctx, s, cat, true)
		}
	}
	allOffline := allBackendsOffline(p.Backends)
	quotaBlocked, _ := previewQuotaStatus(p)
	if p.Filtered > 0 && len(p.Selection.Selected) > 0 && len(p.Unavailable) == 0 &&
		len(p.Restrictions) == 0 && !allOffline && !quotaBlocked && len(p.SelectedBackends) > 0 {
		s.confirmCard = s.editCard
		return b.confirm(ctx, s, p.DraftID, p.Revision)
	}
	s.ConfirmMode = true
	return b.confirmReadyCard(ctx, s, p, "")
}

func (b *Bot) retestBackendCard(ctx context.Context, s *session, id string) error {
	p, err := b.prepareRetestSession(ctx, s, id)
	if err != nil || p.DraftID == "" {
		return err
	}
	cat, err := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, nil)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	if len(onlineBackends(cat)) == 0 {
		return b.noVisibleBackendCard(ctx, s)
	}
	populateSessionPickPreset(s, cat, "", "")
	s.Backends = nil
	s.PickMulti = false
	return b.directBackendPickCard(ctx, s, cat, true)
}

func (b *Bot) retestPresetCard(ctx context.Context, s *session, id string) error {
	p, err := b.prepareRetestSession(ctx, s, id)
	if err != nil || p.DraftID == "" {
		return err
	}
	cat, err := b.ctrl.LightCatalog(ctx, s.Actor, s.GroupID, s.Backends)
	if err != nil {
		return b.replySessionControlError(ctx, s, err)
	}
	l := s.lang
	populateSessionPickPreset(s, cat, "", "")
	var rows [][]choice
	var quickRow []choice
	for _, qp := range cat.QuickPresets {
		if len(qp.Items) == 0 {
			continue
		}
		mark := quickPresetIcon(qp.ID) + " "
		if s.PickPresetKind == "quick" && s.PickPresetID == qp.ID {
			mark = "✓ "
		}
		quickRow = append(quickRow, choice{mark + tr(l, qp.Name), "retest-pick-quick", qp.ID})
		if len(quickRow) == 2 {
			rows = append(rows, quickRow)
			quickRow = nil
		}
	}
	if len(quickRow) > 0 {
		rows = append(rows, quickRow)
	}
	var ruleRow []choice
	for _, r := range cat.Rules[:min(len(cat.Rules), presetRulesPerPage)] {
		mark := "☆ "
		if s.PickPresetKind == "rule" && s.PickPresetID == r.ID {
			mark = "★ "
		}
		ruleRow = append(ruleRow, choice{mark + r.Name, "retest-pick-rule", r.ID})
		if len(ruleRow) == 2 {
			rows = append(rows, ruleRow)
			ruleRow = nil
		}
	}
	if len(ruleRow) > 0 {
		rows = append(rows, ruleRow)
	}
	rows = append(rows, navRow(choice{lblBackTask, "status", id}, homeChoice()))
	facts := []string{
		fact(l, "当前方案", esc(sessionPickPresetDisplay(l, s, cat))),
		fact(l, "后端", esc(backendNamesSummary(cat, s.Backends))),
	}
	text := hb(tr(l, "⚡ 换方案重测")) + "\n<blockquote>" + strings.Join(facts, "\n") + "</blockquote>\n" +
		tr(l, "点选下方方案将沿用原订阅立即重新开测：")
	return b.card(ctx, s, text, rows...)
}
func (b *Bot) ruleCard(ctx context.Context, s *session, id string) error {
	rules, err := b.ctrl.ScopedRules(ctx, s.Actor, s.GroupID)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	if !slices.ContainsFunc(rules, func(r control.Rule) bool { return r.ID == id }) {
		return b.reply(ctx, s.ChatID, "🚫 规则不属于当前空间")
	}
	l, err := b.reuseOrigin(ctx, s, s.GroupID, "")
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
	}
	p, err := b.ctrl.RulePreview(ctx, s.Actor, id, *s.Input, l)
	if err != nil {
		return b.sessionErrorCard(ctx, s, err)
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
	lines := []string{hb(trf(l, "后端能力 · %s %d/%d", esc(name), index+1, len(backends)))}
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
		lines = append(lines, dot+" "+esc(label)+" · "+tr(l, state))
	}
	var nav, pages []choice
	choiceFor := func(label string, backend, offset int) choice {
		return choice{label, "capabilities", fmt.Sprintf("%d/%d", backend, offset)}
	}
	if index > 0 {
		nav = append(nav, choiceFor(lblPrevBackend, index-1, 0))
	}
	if index+1 < len(backends) {
		nav = append(nav, choiceFor(lblNextBackend, index+1, 0))
	}
	if page > 0 {
		pages = append(pages, choiceFor(lblPrevPage, index, page-1))
	}
	if (page+1)*10 < len(items) {
		pages = append(pages, choiceFor(lblNextPage, index, page+1))
	}
	var rows [][]choice
	if len(nav) != 0 {
		rows = append(rows, nav)
	}
	if len(pages) != 0 {
		rows = append(rows, pages)
	}
	backLabel := lblBack
	if s.ConfirmMode {
		backLabel = lblBackConfirm
	}
	rows = append(rows, []choice{{backLabel, "current-preview", ""}})
	return b.card(ctx, s, strings.Join(lines, "\n"), rows...)
}
