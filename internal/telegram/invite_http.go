package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/diagnostics"
	"github.com/tideecho/tideecho/internal/model"
	"github.com/tideecho/tideecho/internal/report"
)

type invitePresetOption struct {
	Kind        string   `json:"kind"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Items       []string `json:"items,omitempty"`
	SortBy      string   `json:"sort_by,omitempty"`
}

type inviteBackendSummary struct {
	Diagnostics *diagnostics.Offer `json:"diagnostics,omitempty"`
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	State       string             `json:"state"`
}

type inviteContextResponse struct {
	DraftPreview         *control.Preview        `json:"draft_preview,omitempty"`
	Diagnostic           string                  `json:"diagnostic,omitempty"`
	ID                   string                  `json:"id"`
	State                string                  `json:"state"`
	Role                 string                  `json:"role"`
	CanSubmit            bool                    `json:"can_submit"`
	GroupID              string                  `json:"group_id"`
	GroupTitle           string                  `json:"group_title"`
	SponsorName          string                  `json:"sponsor_name"`
	RecipientID          int64                   `json:"recipient_id"`
	RecipientName        string                  `json:"recipient_name,omitempty"`
	QuotaScope           string                  `json:"quota_scope"`
	QuotaLabel           string                  `json:"quota_label"`
	PersonalGroupReport  bool                    `json:"personal_group_report"`
	RequireConfirm       bool                    `json:"require_confirm"`
	AllowPick            bool                    `json:"allow_pick"`
	Preset               invitePresetOption      `json:"preset"`
	AvailablePresets     []invitePresetOption    `json:"available_presets,omitempty"`
	Backends             []inviteBackendSummary  `json:"backends"`
	AvailableBackends    []inviteBackendSummary  `json:"available_backends,omitempty"`
	MaxBackends          int                     `json:"max_backends,omitempty"`
	BackendSelectionMode string                  `json:"backend_selection_mode,omitempty"`
	Items                []string                `json:"items,omitempty"`
	OfferedItems         []model.TestItem        `json:"offered_items,omitempty"`
	Speed                *control.SpeedEffective `json:"speed,omitempty"`
	Filter               model.Filter            `json:"filter"`
	FilterLocked         bool                    `json:"filter_locked"`
	ExpiresAt            time.Time               `json:"expires_at"`
	ClaimExpiresAt       *time.Time              `json:"claim_expires_at,omitempty"`
	ServerNow            time.Time               `json:"server_now"`
	DraftID              string                  `json:"draft_id,omitempty"`
	DraftRevision        int                     `json:"draft_revision,omitempty"`
	DraftNodes           int                     `json:"draft_nodes,omitempty"`
	TaskID               string                  `json:"task_id,omitempty"`
	ReportPrefs          model.ReportPreferences `json:"report_prefs,omitempty"`
}

type invitePreviewRequest struct {
	DiagnosticVersions map[string]string    `json:"diagnostic_versions,omitempty"`
	Diagnostic         string               `json:"diagnostic,omitempty"`
	Input              control.InputRequest `json:"input"`
	Filter             *model.Filter        `json:"filter,omitempty"`
	PresetKind         string               `json:"preset_kind,omitempty"`
	PresetID           string               `json:"preset_id,omitempty"`
	Items              []string             `json:"items,omitempty"`
	Backends           []string             `json:"backends,omitempty"`
	DownloadThreads    int                  `json:"download_threads,omitempty"`
	UploadThreads      int                  `json:"upload_threads,omitempty"`
}

type invitePreviewResponse struct {
	control.Preview
	Preset         invitePresetOption `json:"preset"`
	ClaimExpiresAt *time.Time         `json:"claim_expires_at,omitempty"`
}

type inviteSubmitRequest struct {
	Diagnostic      string                `json:"diagnostic,omitempty"`
	DraftID         string                `json:"draft_id,omitempty"`
	Revision        int                   `json:"revision,omitempty"`
	Input           *control.InputRequest `json:"input,omitempty"`
	Filter          *model.Filter         `json:"filter,omitempty"`
	PresetKind      string                `json:"preset_kind,omitempty"`
	PresetID        string                `json:"preset_id,omitempty"`
	Items           []string              `json:"items,omitempty"`
	Backends        []string              `json:"backends,omitempty"`
	DownloadThreads int                   `json:"download_threads,omitempty"`
	UploadThreads   int                   `json:"upload_threads,omitempty"`
}

type inviteSubmitResponse struct {
	ID         string            `json:"id"`
	State      string            `json:"state"`
	TaskID     string            `json:"task_id,omitempty"`
	DraftID    string            `json:"draft_id,omitempty"`
	DraftNodes int               `json:"draft_nodes,omitempty"`
	Status     *model.TaskStatus `json:"status,omitempty"`
}

func writeInviteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeInviteError(w http.ResponseWriter, status int, code, msg string, extra ...func(map[string]any)) {
	payload := map[string]any{
		"code":  code,
		"error": msg,
	}
	for _, fn := range extra {
		fn(payload)
	}
	writeInviteJSON(w, status, payload)
}

func writeInviteAccessErr(w http.ResponseWriter, err error) {
	var accErr *inviteAccessError
	if errors.As(err, &accErr) {
		status := http.StatusForbidden
		switch accErr.Code {
		case "not_found":
			status = http.StatusNotFound
		case "expired", "canceled":
			status = http.StatusGone
		case "used", "claimed_by_other", "claim_expired", "conflict", "backend_offline", "preset_unavailable":
			status = http.StatusConflict
		case "invalid_request":
			status = http.StatusBadRequest
		}
		var extras []func(map[string]any)
		if accErr.ClaimExpiresAt != nil {
			exp := *accErr.ClaimExpiresAt
			extras = append(extras, func(m map[string]any) { m["claim_expires_at"] = exp })
		}
		writeInviteError(w, status, accErr.Code, accErr.Message, extras...)
		return
	}
	var reqErr *control.RequestError
	if errors.As(err, &reqErr) {
		status := http.StatusBadRequest
		switch reqErr.Code {
		case control.CodeUnauthorized:
			status = http.StatusUnauthorized
		case control.CodeForbidden:
			status = http.StatusForbidden
		case control.CodeNotFound:
			status = http.StatusNotFound
		case control.CodeConflict:
			status = http.StatusConflict
		case control.CodeRateLimited:
			status = http.StatusTooManyRequests
		}
		payload := map[string]any{
			"code":  string(reqErr.Code),
			"error": reqErr.Error(),
		}
		if reqErr.Details != nil {
			payload["details"] = reqErr.Details
		}
		writeInviteJSON(w, status, payload)
		return
	}
	writeInviteError(w, http.StatusInternalServerError, "internal_error", "服务器内部错误，请稍后重试")
}

func (b *Bot) authenticateInviteCaller(r *http.Request, auth func(*http.Request) (string, bool)) (actor string, tgID int64, displayName string, status int, code, msg string) {
	actor, ok := auth(r)
	if !ok || strings.TrimSpace(actor) == "" {
		return "", 0, "", http.StatusUnauthorized, "unauthorized", "请先通过 Telegram 打开此邀请，或登录已绑定 Telegram 的账号"
	}
	tgStr, err := b.ctrl.TelegramIDForActor(r.Context(), actor)
	if err != nil {
		return actor, 0, "", http.StatusForbidden, "telegram_unlinked", "当前网页账号尚未绑定 Telegram，请先绑定或在 Telegram 内打开"
	}
	tgID, err = strconv.ParseInt(tgStr, 10, 64)
	if err != nil || tgID <= 0 {
		return actor, 0, "", http.StatusForbidden, "telegram_unlinked", "无法识别有效的 Telegram 身份"
	}
	displayName = tgStr
	if acc, err := b.ctrl.Account(r.Context(), actor); err == nil {
		if strings.TrimSpace(acc.Name) != "" && acc.Name != tgStr {
			displayName = acc.Name
		} else if strings.TrimSpace(acc.Username) != "" {
			displayName = acc.Username
		}
	}
	return actor, tgID, displayName, 0, "", ""
}

func buildInviteContext(ctx context.Context, b *Bot, ln launch, inv inviteRecord, viewer int64, role string, canSubmit bool) inviteContextResponse {
	var resumedFilter model.Filter
	var diagnostic string
	var draftPreview *control.Preview
	if inv.State == inviteStatePendingConfirm && inv.DraftID != "" && !canSubmit && (viewer == inv.ClaimedBy || viewer == ln.TGID) {
		// The submission lease ends at handoff. Only restore the mode from the
		// exact approval draft. The sender still confirms via their launch.
		if p, err := b.ctrl.Draft(ctx, ln.Actor, inv.DraftID); err == nil && p.DraftID == inv.DraftID && p.Revision == inv.DraftRev && p.GroupID == ln.GroupID {
			var live int
			if b.db.QueryRowContext(ctx, `SELECT 1 FROM tg_invites WHERE id=? AND state=? AND draft_id=? AND draft_rev=? AND claim_generation=? AND claimed_by=? AND expires>?`, inv.ID, inviteStatePendingConfirm, p.DraftID, p.Revision, inv.ClaimGeneration, inv.ClaimedBy, b.now().Unix()).Scan(&live) == nil {
				diagnostic = p.Params.Diagnostic
			}
		}
	}
	if !canSubmit && (inv.State == inviteStateClaimed || inv.State == inviteStateOpen) {
		inv.DraftID, inv.DraftRev, inv.DraftNodes = "", 0, 0
	}
	if canSubmit && inv.DraftID != "" && (inv.State == inviteStateOpen || inv.State == inviteStateClaimed) {
		if p, err := b.currentInvitePreview(ctx, ln, inv, viewer); err == nil && p.GroupID == ln.GroupID {
			applyInvitePreview(&inv, p)
			resumedFilter = p.Filter
			diagnostic = p.Params.Diagnostic
			// currentInvitePreview checks the live claimant and draft revision.
			// The claimant is also the sponsor on a default self-invitation.
			draftPreview = &p
		} else {
			inv.DraftID, inv.DraftRev, inv.DraftNodes = "", 0, 0
		}
	}
	needDiagnostics := canSubmit && inv.AllowPick
	var cat control.CatalogView
	if needDiagnostics {
		cat, _ = b.ctrl.LightCatalog(ctx, ln.Actor, ln.GroupID, inv.Backends)
	} else {
		cat, _ = b.ctrl.LightCatalogBasic(ctx, ln.Actor, ln.GroupID, inv.Backends)
	}
	backends := make([]inviteBackendSummary, 0, len(inv.Backends))
	availableBackends := make([]inviteBackendSummary, 0, len(cat.Backends))
	byID := make(map[string]control.BackendView, len(cat.Backends))
	for _, bk := range cat.Backends {
		if !needDiagnostics {
			bk.Diagnostics = nil
		}
		byID[bk.ID] = bk
		name := bk.Name
		if name == "" {
			name = bk.ID
		}
		availableBackends = append(availableBackends, inviteBackendSummary{ID: bk.ID, Name: name, State: string(bk.State), Diagnostics: bk.Diagnostics})
	}
	targetIDs := inv.Backends
	if len(targetIDs) == 0 {
		targetIDs = resolvedSpaceBackends(cat)
		if len(targetIDs) > 0 && len(cat.Backends) > 1 && !equalStringSets(targetIDs, cat.DefaultBackends) {
			if resolvedCat, cErr := b.ctrl.LightCatalogBasic(ctx, ln.Actor, ln.GroupID, targetIDs); cErr == nil {
				cat = resolvedCat
			}
		}
	}
	selectionMode := cat.BackendSelectionMode
	if len(targetIDs) > 0 && len(inv.Backends) > 0 {
		hasOnline := false
		for _, id := range targetIDs {
			if bk, ok := byID[id]; ok && bk.State != model.BackendOffline {
				hasOnline = true
				break
			}
		}
		if hasOnline {
			selectionMode = control.BackendSelectionPinned
		} else if len(onlineBackends(cat)) >= 2 {
			selectionMode = control.BackendSelectionManualRequired
		}
	}
	for _, id := range targetIDs {
		if bk, ok := byID[id]; ok {
			name := bk.Name
			if name == "" {
				name = bk.ID
			}
			backends = append(backends, inviteBackendSummary{ID: bk.ID, Name: name, State: string(bk.State), Diagnostics: bk.Diagnostics})
		} else {
			backends = append(backends, inviteBackendSummary{ID: id, Name: id, State: string(model.BackendOffline)})
		}
	}

	presetOpt := invitePresetOption{
		Kind:  inv.PresetKind,
		ID:    inv.PresetID,
		Name:  inv.PresetName,
		Items: slices.Clone(inv.Items),
	}
	for _, qp := range cat.QuickPresets {
		if inv.PresetKind == "quick" && qp.ID == inv.PresetID {
			presetOpt.Name = qp.Name
			presetOpt.Description = qp.Description
			presetOpt.Items = slices.Clone(qp.Items)
			presetOpt.SortBy = qp.SortBy
			break
		}
	}
	for _, r := range cat.Rules {
		if inv.PresetKind == "rule" && r.ID == inv.PresetID {
			presetOpt.Name = r.Name
			presetOpt.Items = slices.Clone(r.Items)
			presetOpt.SortBy = r.Params.SortBy
			break
		}
	}

	var available []invitePresetOption
	if inv.AllowPick {
		for _, qp := range cat.QuickPresets {
			if len(qp.Items) == 0 {
				continue
			}
			available = append(available, invitePresetOption{
				Kind:        "quick",
				ID:          qp.ID,
				Name:        qp.Name,
				Description: qp.Description,
				Items:       slices.Clone(qp.Items),
				SortBy:      qp.SortBy,
			})
		}
		for _, r := range cat.Rules {
			available = append(available, invitePresetOption{
				Kind:   "rule",
				ID:     r.ID,
				Name:   r.Name,
				Items:  slices.Clone(r.Items),
				SortBy: r.Params.SortBy,
			})
		}
	}

	var filter model.Filter
	filter = resumedFilter
	filterLocked := false
	if sponsorSess, err := b.loadSession(ctx, ln.Actor, ln.TGID, ln.ID); err == nil && !sponsorSess.Filter.Empty() {
		filter = sponsorSess.Filter
		filterLocked = true
	}

	quotaScope := "group"
	quotaLbl := "本群额度"
	if ln.GroupID == "" {
		quotaScope = "personal"
		quotaLbl = "个人额度"
	}
	personalGroupReport := false
	if ln.Chat < 0 {
		if g, err := b.ctrl.Group(ctx, strconv.FormatInt(ln.Chat, 10)); err == nil {
			personalGroupReport = g.Policy.DirectImageEnabled()
		}
	}

	reportPrefs, rpErr := b.ctrl.ResolveScopedReportPreferences(ctx, ln.Actor, ln.GroupID, presetOpt.SortBy, model.ReportPreferences{})
	if rpErr != nil {
		reportPrefs = cat.ReportDefaults
	}

	speedEff := cat.Speed.Combined
	resp := inviteContextResponse{
		DraftPreview:         draftPreview,
		Diagnostic:           diagnostic,
		ID:                   inv.ID,
		State:                inv.State,
		Role:                 role,
		CanSubmit:            canSubmit,
		GroupID:              strconv.FormatInt(ln.Chat, 10),
		GroupTitle:           inv.GroupTitle,
		SponsorName:          inv.SponsorName,
		RecipientID:          inv.Recipient,
		RecipientName:        inv.RecipientName,
		QuotaScope:           quotaScope,
		QuotaLabel:           quotaLbl,
		PersonalGroupReport:  personalGroupReport,
		RequireConfirm:       inv.RequireConfirm,
		AllowPick:            inv.AllowPick,
		Preset:               presetOpt,
		AvailablePresets:     available,
		Backends:             backends,
		AvailableBackends:    availableBackends,
		MaxBackends:          maxBackendsOf(cat),
		BackendSelectionMode: selectionMode,
		Items:                slices.Clone(inv.Items),
		OfferedItems:         slices.Clone(cat.Items),
		Speed:                &speedEff,
		Filter:               filter,
		FilterLocked:         filterLocked,
		ExpiresAt:            time.Unix(inv.Expires, 0),
		ServerNow:            b.now(),
		DraftID:              inv.DraftID,
		DraftRevision:        inv.DraftRev,
		DraftNodes:           inv.DraftNodes,
		TaskID:               inv.TaskID,
		ReportPrefs:          reportPrefs,
	}
	if inv.ClaimExpires > 0 && inv.State == inviteStateClaimed {
		t := time.Unix(inv.ClaimExpires, 0)
		resp.ClaimExpiresAt = &t
	}
	return resp
}

// InviteHandler serves the isolated guest invitation HTTP API under
// /v1/telegram/invites/*. It verifies Telegram identity, live group membership,
// and single-invite ownership on every request without granting personal access.
func (b *Bot) InviteHandler(auth func(*http.Request) (string, bool)) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/telegram/invites/{id}", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, displayName, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		id := r.PathValue("id")
		inv, ln, err := b.readInvite(ctx, id)
		if err != nil {
			writeInviteError(w, http.StatusNotFound, "not_found", "邀请不存在或已失效")
			return
		}
		isSponsor := tgID == ln.TGID
		role := "invitee"
		if isSponsor {
			role = "sponsor"
		}

		if inv.State == inviteStateCanceled || (ln.Task == "discarded" && inv.State != inviteStateExpired) {
			b.syncCanceledInviteCard(ctx, inv.ID)
			writeInviteError(w, http.StatusGone, "canceled", "此邀请已被发起人取消")
			return
		}

		// Submitted or pending_confirm invites are readable strictly by the sponsor
		// and the verified invitee of this single invitation.
		if inv.State == inviteStateSubmitted || inv.State == inviteStatePendingConfirm {
			if !isSponsor && tgID != inv.ClaimedBy {
				writeInviteError(w, http.StatusConflict, "used", "此邀请已被其他成员使用")
				return
			}
			if inv.State == inviteStateSubmitted {
				if _, _, _, authErr := b.authorizeInviteTask(ctx, inv.ID, inv.TaskID, tgID); authErr != nil {
					writeInviteAccessErr(w, authErr)
					return
				}
			} else {
				nowUnix := b.now().Unix()
				if inv.Expires <= nowUnix || ln.Expires <= nowUnix {
					_, _ = b.db.ExecContext(ctx, "UPDATE tg_invites SET state=?,claimed_by=0,claim_expires=0,draft_id='',draft_rev=0,draft_nodes=0 WHERE id=? AND state=?",
						inviteStateExpired, inv.ID, inviteStatePendingConfirm)
					_ = b.ctrl.DiscardContinuation(ctx, ln.Actor, inv.ID)
					b.clearInviteActiveSlots(ctx, inv.ID)
					inv.State = inviteStateExpired
					_ = b.syncGroupInviteCard(ctx, ln, inv, b.langOf(ctx, ln.TGID))
					writeInviteError(w, http.StatusGone, "expired", "此邀请已过期（超过 15 分钟有效期）")
					return
				}
				if vErr := b.verifyInviteActors(ctx, ln, tgID, true); vErr != nil {
					writeInviteAccessErr(w, vErr)
					return
				}
			}
			writeInviteJSON(w, http.StatusOK, buildInviteContext(ctx, b, ln, inv, tgID, role, false))
			return
		}

		// If sponsor opens an open invite currently claimed by another member,
		// show read-only status without evicting the active invitee's lease.
		if isSponsor && inv.Recipient == 0 && inv.State == inviteStateClaimed && inv.ClaimedBy != tgID && inv.ClaimExpires > b.now().Unix() && inv.Expires > b.now().Unix() {
			if vErr := b.verifyInviteActors(ctx, ln, tgID, true); vErr != nil {
				writeInviteAccessErr(w, vErr)
				return
			}
			writeInviteJSON(w, http.StatusOK, buildInviteContext(ctx, b, ln, inv, tgID, "sponsor", false))
			return
		}

		// Open/claimed/expired/canceled: validate & atomically claim lease if eligible.
		claimedInv, claimedLn, claimErr := b.claimInvite(ctx, id, tgID, displayName, true)
		if claimErr != nil {
			writeInviteAccessErr(w, claimErr)
			return
		}
		writeInviteJSON(w, http.StatusOK, buildInviteContext(ctx, b, claimedLn, claimedInv, tgID, role, true))
	})

	mux.HandleFunc("POST /v1/telegram/invites/{id}/preview", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, displayName, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		var req invitePreviewRequest
		body := http.MaxBytesReader(w, r.Body, 17<<20)
		if err := json.NewDecoder(body).Decode(&req); err != nil {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "请求内容无效或超过大小限制")
			return
		}
		if strings.TrimSpace(req.Input.Value) == "" {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "请提供订阅链接、分享链接或节点配置")
			return
		}
		if len(req.Input.Value) > 16<<20 {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "节点配置超过 16 MiB 上限")
			return
		}
		id := r.PathValue("id")
		p, inv, _, err := b.previewInviteInput(ctx, id, tgID, displayName, req.Input, invitePreviewOptions{
			DiagnosticVersions: req.DiagnosticVersions,
			Diagnostic:         req.Diagnostic,
			Filter:             req.Filter,
			PresetKind:         req.PresetKind,
			PresetID:           req.PresetID,
			Items:              req.Items,
			ItemsSet:           req.Items != nil,
			Backends:           req.Backends,
			BackendsSet:        req.Backends != nil,
			DownloadThreads:    req.DownloadThreads,
			UploadThreads:      req.UploadThreads,
		})
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		resp := invitePreviewResponse{
			Preview: p,
			Preset: invitePresetOption{
				Kind:  inv.PresetKind,
				ID:    inv.PresetID,
				Name:  inv.PresetName,
				Items: slices.Clone(p.Selection.Selected),
			},
		}
		if inv.ClaimExpires > 0 && inv.State == inviteStateClaimed {
			t := time.Unix(inv.ClaimExpires, 0)
			resp.ClaimExpiresAt = &t
		}
		writeInviteJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("POST /v1/telegram/invites/{id}/submit", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, displayName, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		var req inviteSubmitRequest
		if r.Body != nil {
			body := http.MaxBytesReader(w, r.Body, 17<<20)
			if err := json.NewDecoder(body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeInviteError(w, http.StatusBadRequest, "invalid_request", "无效的提交参数")
				return
			}
		}
		id := r.PathValue("id")
		if req.Diagnostic != "" && (req.Input != nil || req.DraftID == "" || req.Revision <= 0) {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "请先预览诊断条件，再确认开始。")
			return
		}
		if req.Input != nil && strings.TrimSpace(req.Input.Value) != "" {
			if len(req.Input.Value) > 16<<20 {
				writeInviteError(w, http.StatusBadRequest, "invalid_request", "节点配置超过 16 MiB 上限")
				return
			}
			p, _, _, err := b.previewInviteInput(ctx, id, tgID, displayName, *req.Input, invitePreviewOptions{
				Diagnostic:      req.Diagnostic,
				Filter:          req.Filter,
				PresetKind:      req.PresetKind,
				PresetID:        req.PresetID,
				Items:           req.Items,
				ItemsSet:        req.Items != nil,
				Backends:        req.Backends,
				BackendsSet:     req.Backends != nil,
				DownloadThreads: req.DownloadThreads,
				UploadThreads:   req.UploadThreads,
			})
			if err != nil {
				writeInviteAccessErr(w, err)
				return
			}
			if p.Filtered == 0 {
				errMsg := "没有符合条件的有效节点"
				if p.Valid == 0 {
					errMsg = "未识别到可用节点，请检查订阅链接或节点配置"
				}
				writeInviteError(w, http.StatusBadRequest, "invalid_request", errMsg, func(m map[string]any) {
					m["preview"] = p
				})
				return
			}
			inv, _, status, err := b.commitInviteDraft(ctx, id, tgID, displayName, p.DraftID, p.Revision)
			if err != nil {
				writeInviteAccessErr(w, err)
				return
			}
			resp := inviteSubmitResponse{
				ID:         inv.ID,
				State:      inv.State,
				TaskID:     inv.TaskID,
				DraftID:    inv.DraftID,
				DraftNodes: inv.DraftNodes,
			}
			if status.TaskID != "" {
				resp.Status = &status
			}
			writeInviteJSON(w, http.StatusOK, resp)
			return
		}
		if req.Input != nil && strings.TrimSpace(req.DraftID) == "" {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "请提供订阅链接、分享链接或节点配置")
			return
		}
		if strings.TrimSpace(req.DraftID) == "" {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "请先预览有效节点后再提交")
			return
		}
		inv, _, status, err := b.commitInviteDraft(ctx, id, tgID, displayName, req.DraftID, req.Revision, req)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		resp := inviteSubmitResponse{
			ID:         inv.ID,
			State:      inv.State,
			TaskID:     inv.TaskID,
			DraftID:    inv.DraftID,
			DraftNodes: inv.DraftNodes,
		}
		if status.TaskID != "" {
			resp.Status = &status
		}
		writeInviteJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("POST /v1/telegram/invites/{id}/release", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, _, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		id := r.PathValue("id")
		inv, ln, err := b.readInvite(ctx, id)
		if err != nil {
			writeInviteError(w, http.StatusNotFound, "not_found", "邀请不存在或已失效")
			return
		}
		if vErr := b.verifyInviteActors(ctx, ln, tgID, true); vErr != nil {
			writeInviteAccessErr(w, vErr)
			return
		}
		if inv.State == inviteStateCanceled || (ln.Task == "discarded" && inv.State != inviteStateExpired) {
			writeInviteError(w, http.StatusGone, "canceled", "此邀请已被发起人取消")
			return
		}
		if inv.State == inviteStateExpired || inv.Expires <= b.now().Unix() {
			writeInviteError(w, http.StatusGone, "expired", "此邀请已过期（超过 15 分钟有效期）")
			return
		}
		if inv.State == inviteStateSubmitted || inv.State == inviteStatePendingConfirm {
			writeInviteError(w, http.StatusConflict, "used", "此邀请已提交完成")
			return
		}
		if inv.Recipient > 0 && inv.Recipient != tgID && tgID != ln.TGID {
			writeInviteError(w, http.StatusForbidden, "wrong_recipient", "此邀请不属于你")
			return
		}
		if inv.Recipient == 0 && inv.State == inviteStateClaimed && inv.ClaimedBy != tgID && inv.ClaimExpires > b.now().Unix() {
			writeInviteError(w, http.StatusConflict, "claimed_by_other", "此开放邀请正由其他群成员填写中，请稍后再试")
			return
		}
		updated, _, err := b.releaseInvite(ctx, id, tgID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		writeInviteJSON(w, http.StatusOK, map[string]any{"released": true, "state": updated.State})
	})

	mux.HandleFunc("GET /v1/telegram/invites/{id}/task", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, _, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		inv, ln, _, err := b.authorizeInviteTask(ctx, r.PathValue("id"), "", tgID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		sv, err := b.ctrl.StatusView(ctx, ln.Actor, inv.TaskID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		writeInviteJSON(w, http.StatusOK, sv)
	})

	mux.HandleFunc("GET /v1/telegram/invites/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, _, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		inviteID := r.PathValue("id")
		inv, ln, _, err := b.authorizeInviteTask(ctx, inviteID, "", tgID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		if _, err := b.ctrl.StatusView(ctx, ln.Actor, inv.TaskID); err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		b.ctrl.ServeTaskEvents(w, r, inv.TaskID, func(checkCtx context.Context) (control.TaskStatusView, error) {
			curInv, curLn, _, aErr := b.authorizeInviteTask(checkCtx, inviteID, inv.TaskID, tgID)
			if aErr != nil {
				return control.TaskStatusView{}, aErr
			}
			return b.ctrl.StatusView(checkCtx, curLn.Actor, curInv.TaskID)
		})
	})

	mux.HandleFunc("GET /v1/telegram/invites/{id}/result", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, _, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		inv, ln, isSponsor, err := b.authorizeInviteTask(ctx, r.PathValue("id"), "", tgID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		res, err := b.ctrl.Result(ctx, ln.Actor, inv.TaskID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		if !isSponsor {
			res.DiagnosticParams = nil
			res.CanExportNodes = false
			res.Measurements = slices.Clone(res.Measurements)
			for i, m := range res.Measurements {
				if m.Diagnostic != nil {
					res.Measurements[i].Diagnostic = m.Diagnostic.Public()
				}
			}
		}
		writeInviteJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /v1/telegram/invites/{id}/report.png", func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		_, tgID, _, st, code, msg := b.authenticateInviteCaller(r, auth)
		if st != 0 {
			writeInviteError(w, st, code, msg)
			return
		}
		inv, ln, _, err := b.authorizeInviteTask(ctx, r.PathValue("id"), "", tgID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		res, err := b.ctrl.Result(ctx, ln.Actor, inv.TaskID)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		queryPrefs, err := control.ParseReportQueryPrefs(r)
		if err != nil {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		opts, err := b.ctrl.ResolveScopedReportOptions(ctx, ln.Actor, res.GroupID, res.SortBy, queryPrefs)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		if control.ExplicitAutoPageSizeQuery(r) {
			opts.PageSize = 0
		}
		if rawLang := strings.TrimSpace(r.URL.Query().Get("lang")); rawLang != "" {
			opts.Lang = model.NormalizeReportLang(rawLang)
		} else {
			opts.Lang = model.NormalizeReportLang(string(b.langOf(ctx, tgID)))
		}
		if opts.Now.IsZero() {
			opts.Now = b.now()
		}
		if opts.PageSize <= 0 && opts.ViewMode != model.ReportViewTopology {
			sampleSize := len(res.NodeOrder)
			if sampleSize > 40 {
				sampleSize = 40
			}
			if sampleSize < 1 {
				sampleSize = 1
			}
			sampleView := report.BuildView(res.ResultSet, model.NewPage(0, sampleSize, len(res.NodeOrder)), opts)
			autoSize, autoScale := report.AutoPageLayout(sampleView, opts)
			opts.PageSize = autoSize
			opts.Scale = autoScale
		}
		pageIndex := 1
		if raw := strings.TrimSpace(r.URL.Query().Get("page")); raw != "" {
			if parsed, parseErr := strconv.Atoi(raw); parseErr == nil && parsed > 0 {
				pageIndex = parsed
			}
		}
		size := report.EffectivePageSize(opts.PageSize, len(res.NodeOrder))
		selected := model.NewPage(pageIndex-1, size, len(res.NodeOrder))
		if pageIndex > selected.TotalPages {
			writeInviteError(w, http.StatusBadRequest, "invalid_request", "页码超出范围")
			return
		}
		page, err := report.RenderPage(res.ResultSet, selected, opts)
		if err != nil {
			writeInviteAccessErr(w, err)
			return
		}
		totalPages := max(1, selected.TotalPages)
		currentPage := max(1, selected.Index+1)
		if currentPage > totalPages {
			currentPage = totalPages
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Report-Total-Pages", strconv.Itoa(totalPages))
		w.Header().Set("X-Report-Page-Size", strconv.Itoa(opts.PageSize))
		w.Header().Set("X-Report-Page", strconv.Itoa(currentPage))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(page.PNG)
	})

	return mux
}
