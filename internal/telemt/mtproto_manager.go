package telemt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/logger"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/mtproto"
)

// StateDir holds generated configs and telemt's caches, apart from anything the legacy engines read.
const StateDir = "/etc/we1ssboard/telemt"

type sidecar interface {
	IsRunning() bool
	Stop() error
	LastLine() string
}

type apiClient interface {
	UpsertUser(ctx context.Context, u User) error
	DeleteUser(ctx context.Context, name string) error
	ResetQuota(ctx context.Context, name string) error
	UserOctets(ctx context.Context, metricsURL string) (map[string]Octets, error)
}

type launcher func(cfgPath, label string) (sidecar, error)

func startSidecar(cfgPath, label string) (sidecar, error) {
	proc := mtproto.NewCommandProcess(BinaryPath(), []string{cfgPath}, label)
	return proc, proc.Start()
}

func loopbackClient(apiPort int, auth string) apiClient {
	return &Client{BaseURL: fmt.Sprintf("http://127.0.0.1:%d", apiPort), Auth: auth}
}

type runningInbound struct {
	proc         sidecar
	api          apiClient
	tag          string
	structuralFP string
	secretsFP    string
	metricsPort  int
	users        map[string]string // telemt name -> client email
	last         map[string]Octets
}

// MTProtoEngine runs each MTProto inbound as its own telemt process.
type MTProtoEngine struct {
	mu       sync.Mutex
	dir      string
	launch   launcher
	dial     func(apiPort int, auth string) apiClient
	inbounds map[int]*runningInbound
}

var (
	engineOnce sync.Once
	engine     *MTProtoEngine
)

// MTProtoManager returns the process-wide telemt MTProto engine.
func MTProtoManager() *MTProtoEngine {
	engineOnce.Do(func() { engine = newMTProtoEngine(StateDir, startSidecar, loopbackClient) })
	return engine
}

func newMTProtoEngine(dir string, launch launcher, dial func(int, string) apiClient) *MTProtoEngine {
	return &MTProtoEngine{dir: dir, launch: launch, dial: dial, inbounds: map[int]*runningInbound{}}
}

func (e *MTProtoEngine) configPath(id int) string {
	return filepath.Join(e.dir, fmt.Sprintf("mtproto-%d.toml", id))
}

func desiredUsers(inst mtproto.Instance) map[string]User {
	out := make(map[string]User, len(inst.Secrets))
	for _, s := range inst.Secrets {
		key, _, err := SplitFakeTLSSecret(s.Secret)
		if err != nil {
			continue
		}
		name := UserName(s.Name)
		out[name] = User{
			Name: name, Secret: key, AdTag: s.AdTag, QuotaBytes: s.QuotaBytes,
			ExpiresUnix: s.ExpiresUnix, MaxIPs: s.MaxIPs, Enabled: true,
		}
	}
	return out
}

func userEmails(inst mtproto.Instance) map[string]string {
	out := make(map[string]string, len(inst.Secrets))
	for _, s := range inst.Secrets {
		out[UserName(s.Name)] = s.Name
	}
	return out
}

func (e *MTProtoEngine) Ensure(inst mtproto.Instance) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.ensureLocked(inst)
}

func (e *MTProtoEngine) ensureLocked(inst mtproto.Instance) error {
	structFP, secFP := inst.StructuralFingerprint(), inst.SecretsFingerprint()
	if cur, ok := e.inbounds[inst.Id]; ok && cur.proc.IsRunning() && cur.structuralFP == structFP {
		cur.tag = inst.Tag
		if cur.secretsFP == secFP {
			return nil
		}
		if e.applyUsersLocked(cur, inst) {
			cur.secretsFP = secFP
			cur.users = userEmails(inst)
			logger.Infof("telemt: applied client update to inbound %d in place", inst.Id)
			return nil
		}
		logger.Warningf("telemt: live client update failed for inbound %d, restarting", inst.Id)
	}
	if cur, ok := e.inbounds[inst.Id]; ok {
		_ = cur.proc.Stop()
		delete(e.inbounds, inst.Id)
	}
	return e.startLocked(inst, structFP, secFP)
}

// applyUsersLocked pushes the client diff through the API; a later restart re-renders the config from the inbound.
func (e *MTProtoEngine) applyUsersLocked(cur *runningInbound, inst mtproto.Instance) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	want := desiredUsers(inst)
	for name := range cur.users {
		if _, keep := want[name]; !keep {
			if err := cur.api.DeleteUser(ctx, name); err != nil {
				return false
			}
		}
	}
	for _, u := range want {
		if err := cur.api.UpsertUser(ctx, u); err != nil {
			return false
		}
	}
	return true
}

func newAuthToken() (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func (e *MTProtoEngine) startLocked(inst mtproto.Instance, structFP, secFP string) error {
	apiPort, err := mtproto.FreeLocalPort()
	if err != nil {
		return err
	}
	metricsPort, err := mtproto.FreeLocalPort()
	if err != nil {
		return err
	}
	auth, err := newAuthToken()
	if err != nil {
		return err
	}
	cfg, err := RenderMTProto(inst, apiPort, metricsPort, auth, e.dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(e.dir, 0o700); err != nil {
		return err
	}
	path := e.configPath(inst.Id)
	if err := os.WriteFile(path, []byte(cfg), 0o600); err != nil {
		return err
	}
	proc, err := e.launch(path, fmt.Sprintf("telemt inbound %d", inst.Id))
	if err != nil {
		return err
	}
	e.inbounds[inst.Id] = &runningInbound{
		proc: proc, api: e.dial(apiPort, auth), tag: inst.Tag,
		structuralFP: structFP, secretsFP: secFP, metricsPort: metricsPort,
		users: userEmails(inst), last: map[string]Octets{},
	}
	logger.Infof("telemt: started inbound %d on port %d", inst.Id, inst.Port)
	return nil
}

func (e *MTProtoEngine) Remove(id int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.removeLocked(id)
}

func (e *MTProtoEngine) removeLocked(id int) {
	if cur, ok := e.inbounds[id]; ok {
		_ = cur.proc.Stop()
		delete(e.inbounds, id)
	}
	_ = os.Remove(e.configPath(id))
}

func (e *MTProtoEngine) Reconcile(desired []mtproto.Instance) {
	e.mu.Lock()
	defer e.mu.Unlock()
	want := make(map[int]bool, len(desired))
	for _, inst := range desired {
		want[inst.Id] = true
	}
	for id := range e.inbounds {
		if !want[id] {
			e.removeLocked(id)
		}
	}
	for _, inst := range desired {
		if err := e.ensureLocked(inst); err != nil {
			logger.Warningf("telemt: reconcile failed for inbound %d: %v", inst.Id, err)
		}
	}
}

func (e *MTProtoEngine) StopAll() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for id := range e.inbounds {
		e.removeLocked(id)
	}
}

func (e *MTProtoEngine) HasRunning() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, cur := range e.inbounds {
		if cur.proc.IsRunning() {
			return true
		}
	}
	return false
}

// CollectTraffic returns per-client byte deltas since the previous scrape and the online clients.
func (e *MTProtoEngine) CollectTraffic() ([]mtproto.Traffic, []string) {
	type snap struct {
		id    int
		cur   runningInbound
		users map[string]string
	}
	e.mu.Lock()
	snaps := make([]snap, 0, len(e.inbounds))
	for id, cur := range e.inbounds {
		if cur.proc.IsRunning() {
			snaps = append(snaps, snap{id: id, cur: *cur, users: maps.Clone(cur.users)})
		}
	}
	e.mu.Unlock()

	var out []mtproto.Traffic
	var online []string
	for _, s := range snaps {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		now, err := s.cur.api.UserOctets(ctx, fmt.Sprintf("http://127.0.0.1:%d/metrics", s.cur.metricsPort))
		cancel()
		if err != nil {
			continue
		}
		for name, o := range now {
			email, known := s.users[name]
			if !known {
				continue
			}
			if o.Connections > 0 {
				online = append(online, email)
			}
			prev, had := s.cur.last[name]
			if !had {
				continue
			}
			up, down := max(o.Up-prev.Up, 0), max(o.Down-prev.Down, 0)
			if up > 0 || down > 0 {
				out = append(out, mtproto.Traffic{Tag: s.cur.tag, Email: email, Up: up, Down: down})
			}
		}
		e.mu.Lock()
		if cur, ok := e.inbounds[s.id]; ok {
			cur.last = now
		}
		e.mu.Unlock()
	}
	return out, online
}

func (e *MTProtoEngine) ResetQuota(email string) {
	if email == "" {
		return
	}
	e.mu.Lock()
	var clients []apiClient
	for _, cur := range e.inbounds {
		if cur.proc.IsRunning() {
			clients = append(clients, cur.api)
		}
	}
	e.mu.Unlock()
	for _, c := range clients {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := c.ResetQuota(ctx, UserName(email)); err != nil {
			logger.Debugf("telemt: quota reset for %s: %v", email, err)
		}
		cancel()
	}
}

var _ mtproto.Engine = (*MTProtoEngine)(nil)
