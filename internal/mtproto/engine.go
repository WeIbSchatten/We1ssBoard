package mtproto

import "sync/atomic"

// Engine runs MTProto inbounds; mtg-multi (Manager) and telemt both implement it.
type Engine interface {
	Ensure(inst Instance) error
	Remove(id int)
	Reconcile(desired []Instance)
	StopAll()
	CollectTraffic() ([]Traffic, []string)
	HasRunning() bool
	ResetQuota(email string)
}

var active atomic.Pointer[Engine]

// Active returns the engine the panel switch selected; mtg until something else is set.
func Active() Engine {
	if e := active.Load(); e != nil {
		return *e
	}
	return GetManager()
}

// SetActive swaps the engine every MTProto caller goes through.
func SetActive(e Engine) { active.Store(&e) }
