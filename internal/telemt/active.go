package telemt

import "sync/atomic"

var active atomic.Bool

// SetActive records whether the panel switch selected telemt; TG Web Proxy reads it to pick its engine.
func SetActive(on bool) { active.Store(on) }

// IsActive reports whether telemt is the selected engine.
func IsActive() bool { return active.Load() }
