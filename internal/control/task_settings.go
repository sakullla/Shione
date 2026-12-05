package control

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	return loadTaskSettings(ctx, c.store.db)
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
	settings, err := loadTaskSettings(ctx, c.store.db)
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
