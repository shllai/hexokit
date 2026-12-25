package planmachine

import "sync"

// NotifyDedupe ensures Plan Machine notifies the human at most once per
// unchanged HITL blocker or quiescence signature within a daemon lifetime.
type NotifyDedupe struct {
	mu   sync.Mutex
	seen map[string]bool
}

// NewNotifyDedupe constructs an empty in-memory dedupe tracker.
func NewNotifyDedupe() *NotifyDedupe {
	return &NotifyDedupe{seen: make(map[string]bool)}
}

// Mark returns true the first time key is observed and false on duplicates.
func (d *NotifyDedupe) Mark(key string) bool {
	if d == nil {
		return true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.seen[key] {
		return false
	}
	d.seen[key] = true
	return true
}

// Clear removes a previously notified key (e.g. once the issue leaves Needs Input).
func (d *NotifyDedupe) Clear(key string) {
	if d == nil {
		return
	}
	d.mu.Lock()
	delete(d.seen, key)
	d.mu.Unlock()
}
