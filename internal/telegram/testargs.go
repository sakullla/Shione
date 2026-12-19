package telegram

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/tideecho/tideecho/internal/control"
	"github.com/tideecho/tideecho/internal/model"
)

// testOverrides are the per-launch choices carried by /test arguments. They
// take precedence over the rule, preset or remembered preferences the launch
// otherwise uses. Empty fields leave the base request unchanged.
type testOverrides struct {
	QueryRule string `json:"-"`
	// Backends are the raw backend tokens (ID or name) of s|slave|slaves|sg.
	Backends []string `json:"backends,omitempty"`
	// Include and Exclude are case-insensitive RE2 patterns ("(?i)…").
	Include         string `json:"include,omitempty"`
	Exclude         string `json:"exclude,omitempty"`
	SortBy          string `json:"sort_by,omitempty"`
	Duration        int    `json:"duration,omitempty"`
	Thread          int    `json:"thread,omitempty"`
	DownloadThreads int    `json:"download_threads,omitempty"`
	UploadThreads   int    `json:"upload_threads,omitempty"`
	BackendMode     string `json:"backend_mode,omitempty"`
}

func (o testOverrides) empty() bool {
	return len(o.Backends) == 0 && o.Include == "" && o.Exclude == "" && o.SortBy == "" && o.Duration == 0 && o.Thread == 0 && o.DownloadThreads == 0 && o.UploadThreads == 0 && o.BackendMode == ""
}

// testLaunch is everything /test asks for besides the node input.
type testLaunch struct {
	Preset    string        `json:"preset,omitempty"`
	Overrides testOverrides `json:"overrides,omitempty"`
	// Notes are user-facing remarks (ignored keys, approximated sort) shown
	// before the launch. They are already localized.
	Notes []string `json:"-"`
}

// testSource tells where /test takes its nodes from besides its arguments.
type testSource int

const (
	// sourceNone: the arguments carry the input.
	sourceNone testSource = iota
	// sourceFile: the command message itself carries a file.
	sourceFile
	// sourceReply: the command replies to a message or file.
	sourceReply
)

// parsedTest is the result of parsing a /test command.
type parsedTest struct {
	Launch testLaunch
	// Input is the node input carried by the arguments (subscription link,
	// share links or a pasted config). It is empty when the nodes come from
	// a file or the replied message.
	Input string
}

// parseTestArgs parses the koipy style /test arguments shared by private and
// group chats:
//
//	/test[?query] [#方案] <订阅|规则 [订阅]> [包含] [排除]
//	/test[?query] [#方案] <占位> [包含] [排除]   (with a file or a reply)
//
// query keys: s|slave|slaves|sg (backends), include, exclude, sort,
// d|duration, t|thread. Positional filters win over query filters, which win
// over the rule or preset. Filters become case-insensitive regular
// expressions; an invalid one is an error. isPreset reports whether a bare
// first token names a quick preset or a saved rule.
func parseTestArgs(l lang, query, args string, source testSource, isPreset func(string) bool) (parsedTest, error) {
	var out parsedTest
	ov, notes, err := parseTestQuery(l, query)
	if err != nil {
		return out, err
	}
	preset, rest := parsePresetAndInput(args)
	if preset == "" {
		preset = ov.QueryRule
	}
	ov.QueryRule = ""
	if source == sourceReply && looksLikeInputToken(firstField(strings.Fields(rest))) {
		// An explicit input beats the replied message, as before.
		source = sourceNone
	}
	var positional []string
	switch {
	case source != sourceNone:
		tokens := splitArgs(rest)
		if len(tokens) > 0 {
			// tokens[0] is the koipy placeholder, unless it names a rule or
			// preset (and none was given with #): then it is used as one.
			if preset == "" && isPreset != nil && !emptyFilterToken(tokens[0]) && isPreset(tokens[0]) {
				preset = tokens[0]
			}
			positional = tokens[1:]
		}
	default:
		fields := strings.Fields(rest)
		if len(fields) > 0 && preset == "" && isPreset != nil && !looksLikeInputToken(fields[0]) && isPreset(fields[0]) {
			preset = fields[0]
			rest = strings.TrimSpace(strings.TrimPrefix(rest, fields[0]))
			fields = fields[1:]
		}
		if len(fields) > 0 && isSubscriptionURL(fields[0]) {
			out.Input = fields[0]
			positional = splitArgs(strings.TrimSpace(strings.TrimPrefix(rest, fields[0])))
		} else {
			out.Input = rest
		}
	}
	if len(positional) > 2 {
		notes = append(notes, trf(l, "ℹ️ 已忽略多余参数：%s", esc(strings.Join(positional[2:], " "))))
		positional = positional[:2]
	}
	if len(positional) > 0 && !emptyFilterToken(positional[0]) {
		ov.Include = positional[0]
	}
	if len(positional) > 1 && !emptyFilterToken(positional[1]) {
		ov.Exclude = positional[1]
	}
	if ov.Include, err = koipyRegex(l, ov.Include); err != nil {
		return out, err
	}
	if ov.Exclude, err = koipyRegex(l, ov.Exclude); err != nil {
		return out, err
	}
	out.Launch = testLaunch{Preset: preset, Overrides: ov, Notes: notes}
	return out, nil
}

// looksLikeInputToken reports whether a token is node input rather than a
// placeholder, filter or rule name.
func looksLikeInputToken(token string) bool {
	return token != "" && (isSubscriptionURL(token) || strings.Contains(token, "://"))
}

// emptyFilterToken marks a positional filter slot as intentionally unset, so
// `/test 订阅 * 过期` only excludes.
func emptyFilterToken(token string) bool {
	switch strings.TrimSpace(token) {
	case "", "*", "-", "_":
		return true
	}
	return false
}

// koipyRegex turns a koipy keyword/regular expression into the
// case-insensitive RE2 pattern stored in model.Filter.
func koipyRegex(l lang, pattern string) (string, error) {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return "", nil
	}
	if !strings.HasPrefix(pattern, "(?i)") {
		pattern = "(?i)" + pattern
	}
	if _, err := regexp.Compile(pattern); err != nil {
		return "", errors.New(trf(l, "❌ 无效的筛选正则：%s", strings.TrimPrefix(pattern, "(?i)")))
	}
	return pattern, nil
}

// splitCommandQuery splits "/test?s=a,b&include=HK@bot args" into the
// lower-case command, the raw query, the bot mention and the arguments. The
// mention may precede ("/test@bot?s=a") or follow ("/test?s=a@bot") the query.
func splitCommandQuery(text string) (cmd, query, mention, args string) {
	raw := strings.TrimPrefix(strings.TrimSpace(text), "/")
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return "", "", "", ""
	}
	head := fields[0]
	args = strings.TrimSpace(strings.TrimPrefix(raw, head))
	if i := strings.IndexByte(head, '?'); i >= 0 {
		head, query = head[:i], head[i+1:]
	}
	if i := strings.IndexByte(head, '@'); i >= 0 {
		head, mention = head[:i], head[i+1:]
	}
	if mention == "" {
		if i := strings.LastIndexByte(query, '@'); i >= 0 && isBotUsername(query[i+1:]) {
			query, mention = query[:i], query[i+1:]
		}
	}
	cmd = strings.ToLower(head)
	if cmd == "testurl" {
		cmd = "test"
	}
	return cmd, query, mention, args
}

// isBotUsername reports whether s is a Telegram bot username (5–32 letters,
// digits or underscores ending in "bot").
func isBotUsername(s string) bool {
	if len(s) < 3 || len(s) > 32 || !strings.HasSuffix(strings.ToLower(s), "bot") {
		return false
	}
	for _, r := range s {
		if !(r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// parseTestQuery parses the koipy "?key=value&…" command parameters.
func parseTestQuery(l lang, raw string) (testOverrides, []string, error) {
	var ov testOverrides
	var notes, unknown []string
	if strings.TrimSpace(raw) == "" {
		return ov, nil, nil
	}
	for _, pair := range strings.Split(raw, "&") {
		if strings.TrimSpace(pair) == "" {
			continue
		}
		key, value, _ := strings.Cut(pair, "=")
		key = strings.ToLower(strings.TrimSpace(key))
		if v, err := url.PathUnescape(value); err == nil {
			value = v
		}
		value = strings.TrimSpace(value)
		switch key {
		case "s", "slave", "slaves", "sg":
			for _, token := range parseList([]string{value}) {
				if !slices.Contains(ov.Backends, token) {
					ov.Backends = append(ov.Backends, token)
				}
			}
		case "r", "rule":
			value = strings.TrimPrefix(value, "#")
			if value == "" || (ov.QueryRule != "" && ov.QueryRule != value) {
				return ov, nil, errors.New(tr(l, "请指定一个有效的规则名。"))
			}
			ov.QueryRule = value
		case "include":
			ov.Include = value
		case "exclude":
			ov.Exclude = value
		case "sort":
			sortBy, approx, ok := koipySort(value)
			if !ok {
				return ov, nil, errors.New(trf(l, "❌ 不支持的排序方式：%s", value))
			}
			ov.SortBy = sortBy
			if approx {
				notes = append(notes, trf(l, "ℹ️ 排序「%s」暂无对应项，已改用%s", esc(value), sortByLabel(l, sortBy)))
			}
		case "d", "duration", "t", "thread", "dl_threads", "dthreads", "download_threads", "ul_threads", "uthreads", "upload_threads":
			n, err := strconv.Atoi(value)
			if err != nil || n <= 0 {
				return ov, nil, errors.New(trf(l, "❌ 参数须为正整数：%s", key+"="+value))
			}
			switch key {
			case "d", "duration":
				ov.Duration = n
			case "t", "thread":
				ov.Thread = n
			case "dl_threads", "dthreads", "download_threads":
				ov.DownloadThreads = n
			case "ul_threads", "uthreads", "upload_threads":
				ov.UploadThreads = n
			}
		case "mode", "m", "backend_mode", "speedscheduling", "speed_scheduling":
			mode, ok := parseBackendModeValue(value)
			if !ok {
				return ov, nil, errors.New(trf(l, "❌ 不支持的多后端调度模式：%s（支持 parallel/pipeline/serial）", value))
			}
			ov.BackendMode = mode
		default:
			if !slices.Contains(unknown, key) {
				unknown = append(unknown, key)
			}
		}
	}
	if len(unknown) > 0 {
		notes = append(notes, trf(l, "ℹ️ 已忽略未知参数：%s（支持 s、include、exclude、sort、d、t、mode）", esc(strings.Join(unknown, ", "))))
	}
	return ov, notes, nil
}

// parseBackendModeValue maps user-entered mode tokens (parallel/p/并发,
// pipeline/pipe/流水线, or serial/s/串行) to a canonical model.BackendMode constant.
func parseBackendModeValue(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case model.BackendModeParallel, "p", "par", "并发", "并行", "并发联测":
		return model.BackendModeParallel, true
	case model.BackendModePipeline, "pipe", "pl", "流水", "流水线", "流水线并发":
		return model.BackendModePipeline, true
	case model.BackendModeSerial, "s", "seq", "sequential", "serial_order", "串行", "顺序", "串行依次":
		return model.BackendModeSerial, true
	default:
		return "", false
	}
}

// koipySort maps a koipy sort name or shorthand (or a Shione sort id) to a
// Shione sort. approx is true when Shione has no exact counterpart and the
// closest order is used instead.
func koipySort(value string) (sortBy string, approx, ok bool) {
	key := strings.ToLower(strings.Join(strings.Fields(value), ""))
	if key == "" {
		return "", false, false
	}
	if model.ValidSortBy(key) {
		return key, false, true
	}
	switch key {
	case "订阅原序", "原序", "o", "origin":
		return model.SortOriginal, false, true
	case "http", "http升序", "h", "rtt升序", "rtt", "延迟升序", "latency":
		return model.SortLatencyAsc, false, true
	case "ras", "arspeed", "raspeed", "平均速度降序", "最大速度降序", "速度降序", "下载降序", "speed", "download":
		return model.SortDownloadDesc, false, true
	case "上传降序", "upload":
		return model.SortUploadDesc, false, true
	case "名称", "按名称":
		return model.SortName, false, true
	case "解锁数降序", "解锁降序", "unlock", "unlocks":
		return model.SortUnlocksDesc, false, true
	case "rrtt", "rh", "rhttp", "http降序", "rtt降序", "延迟降序":
		return model.SortLatencyAsc, true, true
	case "ms", "mspeed", "as", "aspeed", "rms", "mrspeed", "rmspeed", "平均速度升序", "最大速度升序", "速度升序":
		return model.SortDownloadDesc, true, true
	}
	return "", false, false
}

// presetMatcher reports whether a bare /test token names a quick preset or a
// saved rule of the scope. Catalog failures match nothing.
func (b *Bot) presetMatcher(ctx context.Context, actor, groupID string) func(string) bool {
	var cat *control.CatalogView
	loaded := false
	return func(token string) bool {
		if !loaded {
			loaded = true
			if c, err := b.ctrl.LightCatalog(ctx, actor, groupID, nil); err == nil {
				cat = &c
			}
		}
		return cat != nil && resolvePresetToken(*cat, token).Found
	}
}

// resolveBackendTokens maps s= tokens (ID or name, case-insensitive) to the
// visible backends. Unknown or invisible backends are reported the same way.
func resolveBackendTokens(visible []control.BackendView, tokens []string) ([]string, string) {
	var out []string
	for _, token := range tokens {
		id := ""
		for _, v := range visible {
			if strings.EqualFold(v.ID, token) {
				id = v.ID
				break
			}
		}
		if id == "" {
			for _, v := range visible {
				if strings.EqualFold(strings.TrimSpace(v.Name), token) {
					id = v.ID
					break
				}
			}
		}
		if id == "" {
			return nil, token
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, ""
}

// clampBackends keeps a remembered or session selection within the visible
// backends and the limit. note is non-empty (and localized) when the limit
// cut the selection.
func clampBackends(l lang, ids []string, visible []control.BackendView, limit int) (kept []string, note string) {
	kept = filterKnownBackends(ids, visible)
	if limit < 1 || len(kept) <= limit {
		return kept, ""
	}
	kept = kept[:limit]
	names := make(map[string]string, len(visible))
	for _, v := range visible {
		names[v.ID] = v.Name
	}
	var labels []string
	for _, id := range kept {
		labels = append(labels, esc(names[id]))
	}
	return kept, trf(l, "ℹ️ 单次测试最多 %d 个后端，本次只使用：%s", limit, listJoin(l, labels))
}

func ruleTooManyBackendsText(l lang, limit int) string {
	return trf(l, "❌ 单次测试最多 %d 个后端，请编辑规则", limit)
}

// ruleBackendErrorText words a server refusal of a saved rule's backends:
// above the limit, or holding a backend the user may not use (hidden,
// removed or outside the group allocation). ok is false for other errors.
func ruleBackendErrorText(l lang, err error) (string, bool) {
	var reqErr *control.RequestError
	if !errors.As(err, &reqErr) {
		return "", false
	}
	if tooMany, ok := reqErr.Details.(control.TooManyBackends); ok {
		return ruleTooManyBackendsText(l, tooMany.MaxBackends), true
	}
	msg := strings.ToLower(strings.TrimSpace(reqErr.Message))
	switch {
	case reqErr.Code == control.CodeForbidden && (msg == "backend is not available" || msg == "backend is outside group allocation"),
		reqErr.Code == control.CodeInvalid && (strings.HasPrefix(msg, "unknown backend") || strings.HasPrefix(msg, "slave ")):
		return tr(l, "🚫 规则包含当前不可用的后端，请编辑规则"), true
	}
	return "", false
}

// maxBackendsOf returns the instance limit of backends per test.
func maxBackendsOf(cat control.CatalogView) int {
	if cat.MaxBackends < 1 {
		return control.DefaultMaxBackends
	}
	return cat.MaxBackends
}

// applyTestOverrides applies /test overrides to a direct request and keeps
// its backend selection within what the user may use: visible backends and
// at most the instance limit. It returns notes about adjustments. Errors are
// plain, unescaped text.
//
// A saved rule is never trimmed: a rule with more visible backends than the
// limit is refused, and its backends are left to the server (req.Backends is
// cleared so the rule is expanded there), which refuses hidden or otherwise
// unavailable ones. Only a remembered selection is cut to the limit, with a
// note.
func applyTestOverrides(l lang, cat control.CatalogView, req *control.SubmitRequest, ov testOverrides) ([]string, error) {
	var notes []string
	limit := maxBackendsOf(cat)
	switch {
	case len(ov.Backends) > 0:
		ids, unknown := resolveBackendTokens(cat.Backends, ov.Backends)
		if unknown != "" {
			return nil, errors.New(trf(l, "❓ 未知后端：%s", unknown))
		}
		if len(ids) > limit {
			return nil, errors.New(trf(l, "❌ 单次测试最多 %d 个后端，已指定 %d 个", limit, len(ids)))
		}
		req.Backends = ids
	case req.RuleID != "":
		var unique []string
		for _, id := range req.Backends {
			if id = strings.TrimSpace(id); id != "" && !slices.Contains(unique, id) {
				unique = append(unique, id)
			}
		}
		if len(unique) > limit {
			return nil, errors.New(ruleTooManyBackendsText(l, limit))
		}
		req.Backends = nil
	case len(req.Backends) > 0:
		var note string
		req.Backends, note = clampBackends(l, req.Backends, cat.Backends, limit)
		if note != "" {
			notes = append(notes, note)
		}
	}
	if ov.Include != "" {
		req.Filter.Include = nil
		req.Filter.IncludeRegex = ov.Include
	}
	if ov.Exclude != "" {
		req.Filter.Exclude = nil
		req.Filter.ExcludeRegex = ov.Exclude
	}
	if ov.SortBy != "" || ov.Duration > 0 || ov.Thread > 0 || ov.DownloadThreads > 0 || ov.UploadThreads > 0 || ov.BackendMode != "" {
		var p control.Params
		if req.Params != nil {
			p = *req.Params
		}
		if ov.SortBy != "" {
			p.SortBy = ov.SortBy
		}
		if ov.Duration > 0 {
			p.DownloadSeconds = ov.Duration
			p.UploadSeconds = ov.Duration
		}
		targetBackends := req.Backends
		if len(targetBackends) == 0 && req.RuleID != "" {
			targetBackends = ruleBackends(cat, req.RuleID)
		}
		if ov.Thread > 0 {
			if len(targetBackends) > 0 {
				applyThreadOverrideForBackends(cat, targetBackends, &p, ov.Thread)
			} else if !needsManualBackendPick(cat) {
				p.Concurrency = ov.Thread
			}
		}
		if ov.DownloadThreads > 0 {
			p.DownloadThreads = ov.DownloadThreads
		}
		if ov.UploadThreads > 0 {
			p.UploadThreads = ov.UploadThreads
		}
		if ov.BackendMode != "" {
			p.BackendMode = ov.BackendMode
		}
		req.Params = &p
	}
	return notes, nil
}

func backendsAllMiaoSpeed(visible []control.BackendView, selected []string) bool {
	if len(selected) == 0 {
		return false
	}
	byID := make(map[string]model.BackendKind, len(visible))
	for _, v := range visible {
		byID[v.ID] = v.Kind
	}
	for _, id := range selected {
		if byID[id] != model.BackendMiaoSpeed {
			return false
		}
	}
	return true
}

func backendsHasMiaoSpeed(visible []control.BackendView, selected []string) bool {
	byID := make(map[string]model.BackendKind, len(visible))
	for _, v := range visible {
		byID[v.ID] = v.Kind
	}
	for _, id := range selected {
		if byID[id] == model.BackendMiaoSpeed {
			return true
		}
	}
	return false
}

func exceedsBackendMaxConcurrency(cat control.CatalogView, selected []string, requested int) bool {
	for _, id := range selected {
		if c := cat.MaxConcurrency[id]; c > 0 && requested > c {
			return true
		}
	}
	return false
}

// applyThreadOverrideForBackends maps koipy's ?t=/?thread= override to speedtest
// DownloadThreads/UploadThreads when targeting MiaoSpeed backends (avoiding
// checkConcurrency failures on MiaoSpeed's default MaxConcurrentNodes=1 while
// overriding DownloadThreading/UploadThreading), and preserves Concurrency for
// native/local/agent/remote backends.
func applyThreadOverrideForBackends(cat control.CatalogView, targetBackends []string, p *control.Params, thread int) {
	if thread <= 0 || p == nil {
		return
	}
	if backendsAllMiaoSpeed(cat.Backends, targetBackends) ||
		(backendsHasMiaoSpeed(cat.Backends, targetBackends) && exceedsBackendMaxConcurrency(cat, targetBackends, thread)) {
		p.DownloadThreads = thread
		p.UploadThreads = thread
		return
	}
	p.Concurrency = thread
}
