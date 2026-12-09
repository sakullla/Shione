package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tideecho/tideecho/internal/model"
	"slices"
	"strings"
)

// taskSettingKey is the system_settings key of the instance-wide task
// settings.
const taskSettingKey = "task"

// DefaultMaxBackends is the number of backends one test may use when the
// administrator has not configured a limit.
const DefaultMaxBackends = 1

// TaskSettings are the instance-wide task admission settings (system_settings
// key "task").
type TaskSettings struct {
	// MaxBackends is the largest number of backends a single test may select.
	// Zero or a missing setting means DefaultMaxBackends. It applies to every
	// user, administrators included.
	MaxBackends int `json:"max_backends"`
}

// Normalized fills the defaults of unset fields.
func (s TaskSettings) Normalized() TaskSettings {
	if s.MaxBackends < 1 {
		s.MaxBackends = DefaultMaxBackends
	}
	return s
}

// TooManyBackends is the RequestError detail of a selection above the
// instance limit.
type TooManyBackends struct {
	MaxBackends int `json:"max_backends"`
	Requested   int `json:"requested"`
}

// loadTaskSettings returns the stored task settings with defaults applied.
func loadTaskSettings(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (TaskSettings, error) {
	var s TaskSettings
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM system_settings WHERE key=?", taskSettingKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return s.Normalized(), nil
	}
	if err != nil {
		return s.Normalized(), err
	}
	if err = json.Unmarshal([]byte(raw), &s); err != nil {
		return TaskSettings{}.Normalized(), err
	}
	return s.Normalized(), nil
}

// LoadTaskSettings returns the effective instance-wide task settings.
func (c *Controller) LoadTaskSettings(ctx context.Context) (TaskSettings, error) {
	return loadTaskSettings(ctx, c.store.reader())
}

// SaveTaskSettings validates and stores the instance-wide task settings
// (administrator only). Tasks already admitted are not affected.
func (c *Controller) SaveTaskSettings(ctx context.Context, actor string, in TaskSettings) (TaskSettings, error) {
	if _, err := c.requireAdmin(actor); err != nil {
		return TaskSettings{}, err
	}
	if in.MaxBackends < 1 {
		return TaskSettings{}, requestError(CodeInvalid, "max_backends must be an integer of at least 1")
	}
	// Serialize with admission so a task is checked under one setting.
	c.configMu.Lock()
	defer c.configMu.Unlock()
	if err := c.saveSettingJSON(ctx, actor, taskSettingKey, "settings.task", in); err != nil {
		return TaskSettings{}, err
	}
	return in, nil
}

// actorIsAdmin reports whether actor (a user ID or a bound Telegram ID) is an
// instance administrator. Unknown actors are not.
func (c *Controller) actorIsAdmin(ctx context.Context, actor string) bool {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return false
	}
	if u, err := c.store.loadUser(actor); err == nil {
		return u.Role == RoleAdmin
	}
	if validTelegramID(actor) {
		resolved, err := c.ResolveTelegram(ctx, actor)
		if err != nil {
			return false
		}
		if u, err := c.store.loadUser(resolved); err == nil {
			return u.Role == RoleAdmin
		}
	}
	return false
}

// hiddenBackends returns the IDs of hidden backends.
func (c *Controller) hiddenBackends() (map[string]bool, error) {
	list, err := c.store.listBackends()
	if err != nil {
		return nil, err
	}
	hidden := map[string]bool{}
	for _, b := range list {
		if b.Hidden {
			hidden[b.ID] = true
		}
	}
	return hidden, nil
}

// withoutHidden returns ids without hidden backends. It returns ids itself
// when nothing is removed.
func withoutHidden(ids []string, hidden map[string]bool) []string {
	if len(hidden) == 0 {
		return ids
	}
	keep := true
	for _, id := range ids {
		if hidden[id] {
			keep = false
			break
		}
	}
	if keep {
		return ids
	}
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !hidden[id] {
			out = append(out, id)
		}
	}
	return out
}

// hideFromRules removes hidden backends from rules shown to a
// non-administrator; submitting such a rule still fails in authorizeBackends.
func (c *Controller) hideFromRules(rules []Rule) ([]Rule, error) {
	hidden, err := c.hiddenBackends()
	if err != nil || len(hidden) == 0 {
		return rules, err
	}
	for i := range rules {
		rules[i].Backends = nonNilStrings(withoutHidden(rules[i].Backends, hidden))
	}
	return rules, nil
}

// hideFromPreferences removes hidden backends from remembered and pinned
// selections shown to a non-administrator.
func (c *Controller) hideFromPreferences(p UserPreferences) (UserPreferences, error) {
	hidden, err := c.hiddenBackends()
	if err != nil {
		return p, err
	}
	p.LastBackends = withoutHidden(p.LastBackends, hidden)
	p.DefaultBackends = withoutHidden(p.DefaultBackends, hidden)
	return p, nil
}

// hideFromPreview removes hidden backends from a stored preview shown to a
// non-administrator (a backend may have been hidden after the draft was
// saved). Confirming the draft re-checks the selection.
func (c *Controller) hideFromPreview(p Preview) (Preview, error) {
	hidden, err := c.hiddenBackends()
	if err != nil || len(hidden) == 0 {
		return p, err
	}
	p.SelectedBackends = withoutHidden(p.SelectedBackends, hidden)
	views := make([]BackendView, 0, len(p.Backends))
	for _, v := range p.Backends {
		if !hidden[v.ID] {
			views = append(views, v)
		}
	}
	p.Backends = views
	if len(p.Usage.Backends) > 0 {
		usage := make([]BackendQuotaView, 0, len(p.Usage.Backends))
		for _, u := range p.Usage.Backends {
			if !hidden[u.ID] {
				usage = append(usage, u)
			}
		}
		p.Usage.Backends = usage
	}
	for id := range hidden {
		delete(p.BackendItems, id)
		delete(p.BackendSpeed, id)
	}
	return p, nil
}

// visibleBackendIDs lists the backends a viewer may see in the personal
// scope. ok is false for administrators, who see every backend.
func (c *Controller) visibleBackendIDs(admin bool) ([]string, bool, error) {
	if admin {
		return nil, false, nil
	}
	list, err := c.store.listBackends()
	if err != nil {
		return nil, true, err
	}
	var ids []string
	for _, b := range list {
		if b.Hidden || (b.Kind == model.BackendMiaoSpeed && c.slaveSupportsFor(b.ID) == nil) {
			continue
		}
		ids = append(ids, b.ID)
	}
	return ids, true, nil
}

// visibleViews drops hidden backends unless the viewer is an administrator.
func visibleViews(views []BackendView, admin bool) []BackendView {
	if admin {
		return views
	}
	out := make([]BackendView, 0, len(views))
	for _, v := range views {
		if !v.Hidden {
			out = append(out, v)
		}
	}
	return out
}

// authorizeBackends is the single admission check of an explicit backend
// selection. In order it removes duplicates, checks the group allocation,
// existence and capability, refuses hidden backends to non-administrators
// (without telling whether the backend exists) and enforces the instance
// limit of backends per test. It returns the cleaned selection.
//
// The koipy compatibility entry uses its own executor and does not pass here.
func (c *Controller) authorizeBackends(ctx context.Context, actor string, g Group, ids []string) ([]string, error) {
	var unique []string
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id != "" && !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	if err := checkBackends(g, unique); err != nil {
		return nil, err
	}
	out, err := c.validateBackends(unique)
	if err != nil {
		return nil, err
	}
	if !c.actorIsAdmin(ctx, actor) {
		for _, id := range out {
			b, err := c.store.loadBackend(id)
			if err != nil {
				return nil, err
			}
			if b.Hidden {
				return nil, requestError(CodeForbidden, "backend is not available")
			}
		}
	}
	settings, err := loadTaskSettings(ctx, c.store.reader())
	if err != nil {
		return nil, err
	}
	if len(out) > settings.MaxBackends {
		return nil, &RequestError{
			Code:    CodeInvalid,
			Message: fmt.Sprintf("too many backends: at most %d per test", settings.MaxBackends),
			Details: TooManyBackends{MaxBackends: settings.MaxBackends, Requested: len(out)},
		}
	}
	return out, nil
}
