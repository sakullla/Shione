package model

import (
	"strings"
	"time"
)

// ScriptKind separates built-in TideEcho checks, administrator scripts and
// scripts supplied by a compatibility request.
type ScriptKind string

const (
	ScriptBuiltin ScriptKind = "builtin"
	ScriptCustom  ScriptKind = "custom"
	ScriptCompat  ScriptKind = "compat"
)

// ScriptFormat identifies the JavaScript runtime convention used by a script.
const (
	ScriptFormatAuto      = ""
	ScriptFormatShione    = "shione"
	ScriptFormatMiaoSpeed = "miaospeed"
)

// ValidScriptFormat reports whether format is empty/"auto", "shione", or "miaospeed".
func ValidScriptFormat(format string) bool {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "auto", ScriptFormatShione, ScriptFormatMiaoSpeed:
		return true
	default:
		return false
	}
}

// NormalizeScriptFormat normalizes a script format value to "", "shione", or
// "miaospeed", defaulting empty/"auto"/unknown values to "" (auto-detect).
func NormalizeScriptFormat(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case ScriptFormatShione:
		return ScriptFormatShione
	case ScriptFormatMiaoSpeed:
		return ScriptFormatMiaoSpeed
	default:
		return ScriptFormatAuto
	}
}

// Script is a versioned detection script descriptor.
type Script struct {
	ID          string     `json:"id"`
	Name        string     `json:"name"`
	Version     string     `json:"version"`
	Description string     `json:"description,omitempty"`
	Kind        ScriptKind `json:"kind"`
	// Format selects the JS runtime convention: "" (auto), "shione" (Export),
	// or "miaospeed" (handler).
	Format  string `json:"format,omitempty"`
	Enabled bool   `json:"enabled"`
	// ItemID is the selectable test item this script implements.
	ItemID  string        `json:"item_id"`
	Timeout time.Duration `json:"timeout"`
	// Source is a path, module name or content digest, never raw credentials.
	Source string `json:"source,omitempty"`
}

// ScriptRun records one script invocation for a task.
type ScriptRun struct {
	TaskID    string            `json:"task_id"`
	NodeID    string            `json:"node_id"`
	BackendID string            `json:"backend_id"`
	ScriptID  string            `json:"script_id"`
	Version   string            `json:"version"`
	StartedAt time.Time         `json:"started_at"`
	Duration  time.Duration     `json:"duration"`
	Status    MeasurementStatus `json:"status"`
	Message   string            `json:"message,omitempty"`
}
