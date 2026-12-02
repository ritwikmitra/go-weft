package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// auditEntry is one line of the audit log: a tool an agent called.
type auditEntry struct {
	Time       time.Time `json:"time"`
	Tool       string    `json:"tool"`
	Arguments  any       `json:"arguments"`
	OK         bool      `json:"ok"`
	Error      string    `json:"error,omitempty"`
	DurationMS int64     `json:"duration_ms"`
}

// auditLog appends entries as JSON lines to a file. It is safe for
// concurrent use.
type auditLog struct {
	mu   sync.Mutex
	path string
}

// defaultAuditPath is ~/.config/weft/audit.jsonl (the OS's user config
// directory), so every agent session on the machine lands in one place.
func defaultAuditPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "weft", "audit.jsonl")
}

// record appends e as one JSON line. addTool reports a write failure to
// the agent as a failed call, so a missing audit trail is never silent.
func (a *auditLog) record(e auditEntry) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(a.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}
