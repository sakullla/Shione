// Package agent implements the reverse-connected test backend: "shione agent
// enroll" redeems a one-time code for a long-lived credential, and "shione
// agent run" dials the control service, serves the worker protocol inside the
// tunnel and reconnects with exponential backoff. The agent listens on no
// port.
package agent

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/tideecho/tideecho/internal/engine"
	"github.com/tideecho/tideecho/internal/model"
)

// StateFile is the agent's persistent identity inside the data directory.
const StateFile = "agent.json"

// State is the content of agent.json. Credential is a secret; the file is
// written with mode 0600.
type State struct {
	Server             string              `json:"server,omitempty"`
	BackendID          string              `json:"backend_id,omitempty"`
	Credential         string              `json:"credential,omitempty"`
	Targets            []engine.Target     `json:"targets,omitempty"`
	CustomProbes       []model.CustomProbe `json:"custom_probes,omitempty"`
	MaxConcurrentNodes int                 `json:"max_concurrent_nodes,omitempty"`
	// Revoked records why the credential was cleared or the last enrollment
	// code was refused, so a later start can explain why it stays idle.
	Revoked string `json:"revoked,omitempty"`
	// RejectedCodeHash stores the SHA-256 hex digest of an enrollment code
	// that was refused or belonged to a revoked backend, preventing container
	// restart policies from storming the control service with a stale code.
	RejectedCodeHash string `json:"rejected_code_hash,omitempty"`
}

// Enrolled reports whether the state holds a usable identity.
func (s State) Enrolled() bool {
	return s.Server != "" && s.BackendID != "" && s.Credential != ""
}

func hashEnrollmentCode(code string) string {
	code = strings.TrimSpace(code)
	if code == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

func (s State) isRejectedCode(code string) bool {
	h := hashEnrollmentCode(code)
	return h != "" && s.RejectedCodeHash != "" && subtle.ConstantTimeCompare([]byte(s.RejectedCodeHash), []byte(h)) == 1
}

// LoadState reads agent.json. A missing file returns an empty state and false.
func LoadState(dir string) (State, bool, error) {
	raw, err := os.ReadFile(filepath.Join(dir, StateFile))
	if errors.Is(err, os.ErrNotExist) {
		return State{}, false, nil
	}
	if err != nil {
		return State{}, false, fmt.Errorf("read agent state: %w", err)
	}
	var s State
	if err := json.Unmarshal(raw, &s); err != nil {
		return State{}, false, fmt.Errorf("agent state %s is corrupt: %w", filepath.Join(dir, StateFile), err)
	}
	return s, true, nil
}

// SaveState atomically replaces agent.json with mode 0600.
func SaveState(dir string, s State) error {
	raw, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-*.json")
	if err != nil {
		return fmt.Errorf("write agent state: %w", err)
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write agent state: %w", err)
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write agent state: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write agent state: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write agent state: %w", err)
	}
	if err := replaceFile(name, filepath.Join(dir, StateFile)); err != nil {
		return fmt.Errorf("write agent state: %w", err)
	}
	return nil
}

var (
	// renameFile and renameRetryable are replaced by tests.
	renameFile      = os.Rename
	renameRetryable = isTransientRenameError
	// renameBackoff spaces the retries of a transient rename failure; about
	// 1.6s in total, far below the control service's push timeout.
	renameBackoff = []time.Duration{
		10 * time.Millisecond, 20 * time.Millisecond, 50 * time.Millisecond,
		100 * time.Millisecond, 200 * time.Millisecond, 400 * time.Millisecond, 800 * time.Millisecond,
	}
)

// replaceFile renames from over to. On Windows, replacing a file that another
// process (an operator, a backup tool, a test) is reading fails with a
// sharing or access-denied error until the reader closes it, so those errors
// are retried with a short backoff instead of losing the write.
func replaceFile(from, to string) error {
	err := renameFile(from, to)
	for _, wait := range renameBackoff {
		if err == nil || !renameRetryable(err) {
			return err
		}
		time.Sleep(wait)
		err = renameFile(from, to)
	}
	return err
}

// prepareDataDir creates the data directory and proves it is writable.
func prepareDataDir(dir string) error {
	if dir == "" {
		return errors.New("agent data directory is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("agent data directory %s is not usable: %w", dir, err)
	}
	probe, err := os.CreateTemp(dir, ".probe-*")
	if err != nil {
		return fmt.Errorf("agent data directory %s is not writable: %w", dir, err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return nil
}
