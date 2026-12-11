# telemt Engine Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A dev build of We1ssBoard where an engine switch runs MTProto inbounds and TG Web Proxy on a bundled telemt instead of mtg-multi and the tproxy-server/MTProxy/Caddy stack, with routing through Xray outbounds and a full rollback path.

**Architecture:** A new package `internal/telemt` renders telemt TOML, talks to its loopback API and supervises one process per MTProto inbound plus one WEB process. `internal/mtproto` gains an `Engine` interface that both the existing mtg `Manager` and the telemt manager implement; callers go through `mtproto.Active()`. The panel terminates TLS on :443 for the WEB host and reverse-proxies to telemt; the decoy is the existing public-site directory.

**Tech Stack:** Go 1.27 (stdlib `net/http`, `net/http/httputil`, `crypto/tls`), telemt 3.5.17 (Rust binary, bundled), React 19 + Ant Design 6.

**Spec:** `docs/superpowers/specs/2026-12-11-telemt-engine-design.md`

## Global Constraints

- telemt version **3.5.17**, archives `telemt-x86_64-linux-musl.tar.gz` (sha256 `f1591635849e0aad31f147692b21726da2f49499aae3ece79f8760c92925133a`) and `telemt-aarch64-linux-musl.tar.gz` (sha256 `c80b0159b41cf410b2a87cf62676d67a16a537bd7207602b60dd9ce56e14d1f6`); each archive holds a single `telemt` file. Bundled as `bin/telemt-linux-amd64` / `bin/telemt-linux-arm64` with `bin/LICENSE-telemt`.
- telemt runs only on Linux `amd64`/`arm64`, only on the main panel host. Nodes are untouched.
- Setting key `mtprotoEngine`: `legacy` (default) or `telemt`. One switch for MTProto and web-proxy together.
- Switching to telemt first writes a DB backup to `/etc/we1ssboard/backups/telemt-switch-<UTC yyyymmdd-hhmmss>.db`.
- telemt state lives in `/etc/we1ssboard/telemt/` (`mtproto-<inboundId>.toml`, `web.toml`, `tlsfront/`); no existing table changes schema.
- MTProto client secrets and links do not change. telemt user = client email, user secret = the 32-hex middle of the stored `ee…` secret, `censorship.tls_domain` = the hex-decoded domain tail.
- WEB: port **443**, `secret_mode` `plain`/`dd` only, `web.carrier = "https"` by default.
- Xray SOCKS bridge for MTProto unchanged (`injectMtprotoEgress`); web-proxy gets its own bridge with inbound tag `tgweb-egress`.
- Comments ≤ 2 lines; conventional commits without Co-Authored-By trailers; every new route in `frontend/src/pages/api-docs/endpoints.ts` + `make gen`; new i18n keys in all 13 locale files.

## Review Focus

1. **Clients of one MTProto inbound with different FakeTLS domains** (old data before `HealMtprotoClientSecrets`): expect all domains in `censorship.tls_domains` and every client still connecting — test in Task 2.
2. **telemt binary missing or not runnable when the switch is pressed:** expect the switch to refuse with a readable error and the legacy engines to keep running — test in Task 5.
3. **Port 443 already taken when web-proxy starts on telemt:** expect web-proxy not to start, MTProto and Xray unaffected, status showing the reason — test in Task 7.
4. **A client disabled, expired or over quota in the panel while connected:** expect telemt to drop that user via the API without restarting the process — test in Task 4.
5. **Panel restart with `mtprotoEngine = telemt`:** expect telemt processes to come back and no mtg process to start — test in Task 5.

---

### Task 1: Bundle the telemt binary

**Files:**

- Modify: `.github/workflows/release.yml` (next to the `mtg-multi` download, ~line 191)
- Modify: `docker/DockerInit.sh`
- Create: `internal/telemt/binary.go`
- Test: `internal/telemt/binary_test.go`

**Interfaces:**

- Produces: `telemt.BinaryPath() string` (`config.GetBinFolderPath()+"/telemt-linux-"+arch`), `telemt.Available() error` (nil, or an error naming the reason: unsupported OS/arch, file missing, `telemt --version` failed), `telemt.Version() string`.

- [ ] **Step 1:** Write `TestAvailableRefusesUnsupportedArch` (inject `runtime.GOOS/GOARCH` via package vars `goos`, `goarch`; `goarch="386"` → error contains `"amd64 or arm64"`) and `TestAvailableReportsMissingBinary` (temp `XUI_BIN_FOLDER`, no file → error contains the path). Add `TestVersionReadsTheBinary` (Unix only: fixture script printing `telemt 3.5.17` → `Version()=="3.5.17"`; skip on Windows like `internal/xray/process_version_test.go`).
- [ ] **Step 2:** Run `go test ./internal/telemt/ -run "Available|Version"` → FAIL (package missing).
- [ ] **Step 3:** Implement `binary.go`. In `release.yml`, for `amd64` and `arm64` only, download the pinned archive, check the sha256 above, extract `telemt` to `bin/telemt-linux-<platform>`, copy the release's `LICENSE` to `bin/LICENSE-telemt`; same in `DockerInit.sh` (map `TARGETARCH` amd64→x86_64, arm64→aarch64).
- [ ] **Step 4:** Run the tests → PASS. Check the workflow step with `bash -n` on the extracted script block.
- [ ] **Step 5:** Commit `feat(telemt): bundle telemt 3.5.17 for amd64 and arm64`.

### Task 2: Render telemt config for an MTProto inbound

**Files:**

- Create: `internal/telemt/mtproto_config.go`
- Test: `internal/telemt/mtproto_config_test.go`

**Interfaces:**

- Consumes: `mtproto.Instance`, `mtproto.SecretEntry` (existing; add `MaxIPs int` to `SecretEntry`, filled from the client's `limitIp` in `InstanceFromInbound` and included in `secretsFingerprint`).
- Produces: `RenderMTProto(inst mtproto.Instance, apiPort, metricsPort int, apiAuth string, stateDir string) (string, error)`; `SplitFakeTLSSecret(secret string) (key, domain string, err error)`.

- [ ] **Step 1:** Write table test `TestRenderMTProto` asserting exact TOML for: (a) two clients, one with ad-tag → `use_middle_proxy = true`, `[access.user_ad_tags]` has it; (b) quota 5 GiB, expiry 1767225600 and `MaxIPs` 2 → `[access.user_data_quota] "a@x" = 5368709120`, `[access.user_expirations] "a@x" = "2026-01-01T00:00:00Z"`, `[access.user_max_unique_ips] "a@x" = 2`; (c) `RouteThroughXray`, port 31555 → `[[upstreams]] type = "socks5"`, `address = "127.0.0.1:31555"`; (d) not routed → `[[upstreams]] type = "direct"`; (e) `[general.modes] tls = true` only, `[server] port`, `[[server.listeners]] ip` from `Listen` (empty → `0.0.0.0`), `[server.api] listen = "127.0.0.1:<apiPort>"`, `auth_header = <apiAuth>`, `metrics_listen = "127.0.0.1:<metricsPort>"`, `censorship.tls_front_dir = <stateDir>/tlsfront`. Add `TestRenderMTProtoMixedDomains` (Review Focus 1): two clients with `ee` secrets for `a.com` and `b.com` → `tls_domain = "a.com"`, `tls_domains = ["a.com","b.com"]`. Add `TestSplitFakeTLSSecret`: `"ee"+32hex+hex("example.com")` → key, `"example.com"`; `"dd…"` and short strings → error.
- [ ] **Step 2:** Run `go test ./internal/telemt/ -run "RenderMTProto|SplitFakeTLS"` → FAIL.
- [ ] **Step 3:** Add `MaxIPs` to `SecretEntry`/`InstanceFromInbound`. Implement with `strings.Builder` and `strconv.Quote` for keys; keep users sorted by email so output is stable; a client whose secret does not split is skipped with a logged warning (it cannot work on telemt either).
- [ ] **Step 4:** Run → PASS. `TestRenderedConfigStarts` (skipped unless `TELEMT_E2E_BINARY` is set): start the binary with a rendered config on free loopback ports and expect `GET /v1/health` to answer within 5 s.
- [ ] **Step 5:** Commit `feat(telemt): render MTProto inbounds as telemt config`.

### Task 3: telemt API and metrics client

**Files:**

- Create: `internal/telemt/api.go`
- Test: `internal/telemt/api_test.go`

**Interfaces:**

- Produces: `type Client struct{ BaseURL, Auth string; HTTP *http.Client }`; `UpsertUser(ctx, u User) error` (PUT `/v1/users/{name}`), `DeleteUser(ctx, name) error`, `SetUserEnabled(ctx, name string, on bool) error` (`POST …/enable|disable`), `ResetQuota(ctx, name) error`, `UserOctets(ctx, metricsURL string) (map[string]Octets, error)` parsing `telemt_user_octets_from_client_total{user="…"}` and `telemt_user_octets_to_client_total{user="…"}`. `type User struct{ Name, Secret, AdTag string; QuotaBytes int64; ExpiresUnix int64; Enabled bool }`; `type Octets struct{ Up, Down int64 }` (Up = from client, Down = to client).

- [ ] **Step 1:** Write `TestUpsertUserSendsTelemtFields` (httptest server records the request: method PUT, path `/v1/users/a%40x`, header `Authorization` = Auth, JSON `secret`, `user_ad_tag` (null when empty), `data_quota_bytes` (null when 0), `expiration_rfc3339` (null when 0), `enabled`); `TestAPIErrorEnvelope` (`{"ok":false,"error":{"code":"unauthorized"}}` → error contains `unauthorized`); `TestUserOctetsParsesMetrics` (fixture lines for two users, plus a `# HELP` line and an unrelated metric → exact map).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement; success envelope `{"ok":true,"data":…}`.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(telemt): API and metrics client`.

### Task 4: MTProto engine on telemt

**Files:**

- Modify: `internal/mtproto/process.go` (add `NewCommandProcess(binary string, args []string, label string) *Process`; `newProcess` keeps mtg's `run <config>`)
- Create: `internal/mtproto/engine.go` (`Engine` interface, `Active()`, `SetActive(Engine)`)
- Create: `internal/telemt/mtproto_manager.go`
- Modify: `internal/web/runtime/local.go`, `internal/web/job/mtproto_job.go`, `internal/web/service/inbound_mtproto.go` (use `mtproto.Active()` instead of `mtproto.GetManager()`)
- Test: `internal/telemt/mtproto_manager_test.go`

**Interfaces:**

- Produces: `type Engine interface { Ensure(Instance) error; Remove(id int); Reconcile([]Instance); StopAll(); CollectTraffic() ([]Traffic, []string); HasRunning() bool; ResetQuota(email string) }` — the existing `*Manager` already has these methods. `telemt.MTProtoManager()` returns the telemt implementation. Exported fingerprints for reuse: `Instance.StructuralFingerprint()` and `Instance.SecretsFingerprint()` (rename of the unexported ones).

- [ ] **Step 1:** Write tests with a fake process launcher and an httptest telemt API (inject via package vars): `TestEnsureStartsOneProcessPerInbound` (two instances → two configs written under a temp state dir, two starts); `TestSecretsOnlyChangeUsesTheAPI` (Review Focus 4: second `Ensure` with a client disabled → one `POST /v1/users/{name}/disable`-or-upsert with `enabled:false`, no restart); `TestStructuralChangeRestarts` (port change → stop + start); `TestCollectTrafficReturnsDeltas` (metrics 100/200 then 150/260 → second call deltas 50/60, emails online); `TestResetQuotaCallsTheAPI`.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement, reusing `mtproto.FreeLocalPort` for API/metrics ports and a random 32-byte hex `auth_header` kept in memory per process (written into the TOML at start).
- [ ] **Step 4:** Run `go test ./internal/telemt/ ./internal/mtproto/ ./internal/web/runtime/ ./internal/web/job/` → PASS (existing mtg tests unchanged).
- [ ] **Step 5:** Commit `feat(mtproto): engine interface with a telemt implementation`.

### Task 5: Engine switch with backup and restore

**Files:**

- Create: `internal/web/service/mtproto_engine.go`
- Create: `internal/web/controller/mtproto_engine.go` (`GET /panel/api/mtprotoEngine/status`, `POST /panel/api/mtprotoEngine/switch` body `{"engine":"telemt"|"legacy"}`)
- Modify: `internal/web/controller/api.go` (register), `internal/web/service/setting.go` (`defaultValueMap["mtprotoEngine"]="legacy"`), panel startup (`main.go` or the web server init) to call `SetActive` from the stored setting before the first MTProto reconcile
- Modify: `frontend/src/pages/api-docs/endpoints.ts`, then `make gen`; copy `frontend/public/openapi.json` → `docs/public/openapi.json`, `cd docs && pnpm gen:api`
- Test: `internal/web/service/mtproto_engine_test.go`

**Interfaces:**

- Consumes: `telemt.Available()`, `mtproto.SetActive`, `ServerService.backupSQLite()` (Task-local helper `writeEngineBackup(dir string, now time.Time) (string, error)` copies its output).
- Produces: `telemt.SetActive(bool)` / `telemt.IsActive() bool` (set by `Switch` and at startup; read by `tgwebproxy` in Task 8); `type MtprotoEngineService struct{…}`; `Status() EngineStatus` (`{Engine, TelemtAvailable bool, TelemtError, TelemtVersion string, LastBackup string}`, with `example:` tags and added to `tools/openapigen` `StructAllow`); `Switch(target string) (EngineStatus, error)`.

- [ ] **Step 1:** Write `TestSwitchToTelemtRefusesWhenUnavailable` (Review Focus 2: `Available` stub returns error → `Switch` returns it, setting still `legacy`, legacy engine still active, no backup file); `TestSwitchToTelemtBacksUpFirst` (`dbtest.InitDB`, temp backup dir → file `telemt-switch-*.db` exists and is a valid SQLite DB, setting `telemt`, `Active()` is the telemt engine, legacy `StopAll` and `systemctl stop tproxy-server mtproxy caddy` recorded by the command-runner stub); `TestSwitchBackToLegacy` (active engine mtg, telemt `StopAll` called, no data rows changed — compare inbound settings before/after); `TestStartupUsesStoredEngine` (Review Focus 5).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement; stopping legacy web-proxy units uses the existing tgwebproxy command runner and ignores units that do not exist. MTProto inbounds are re-ensured on the new engine right after the switch (call the same reconcile the MTProto job runs).
- [ ] **Step 4:** Run the tests and `go test ./internal/web/ -run TestRouteRegistryContract` → PASS; `make gen` leaves no diff after commit.
- [ ] **Step 5:** Commit `feat(mtproto): switch between the legacy engines and telemt`.

### Task 6: Render telemt WEB config for TG Web Proxy

**Files:**

- Create: `internal/telemt/web_config.go`
- Modify: `internal/tgwebproxy/config.go` (new fields in the stored relay config: `TelemtCertFile`, `TelemtKeyFile`, `TelemtPublicIP`, `TelemtCarrier` (`https` default), `TelemtRouteOutbound` (tag or empty))
- Test: `internal/telemt/web_config_test.go`

**Interfaces:**

- Consumes: nothing from `tgwebproxy` (it imports `telemt`, so `telemt` must not import it back).
- Produces: `RenderWeb(cfg WebInput) (string, error)` with `type WebInput struct{ Hostname, PublicIP string; ListenPort, APIPort, MetricsPort int; APIAuth, DecoyDir, StateDir, Carrier string; Profiles []WebProfile; SocksPort int }` (`SocksPort` 0 = direct) and `type WebProfile struct{ Name, Secret string; MaxSessions, MaxStreams, MaxStreamsPerSession int }`; `tgwebproxy` converts its `RelayProfile` into `WebProfile` in Task 8.

- [ ] **Step 1:** Write `TestRenderWeb` asserting exact TOML: `[web] enabled = true`, `carrier = "https"`; `[[server.listeners]]` WEB listener on `127.0.0.1:<ListenPort>`; `[[web.vhosts]] host = "proxy.example.com"`, `public_addr = "203.0.113.5:443"`; `[web.vhosts.decoy] mode = "static_directory"`, `directory = <DecoyDir>`; one `[[web.vhosts.profiles]]` per profile with `user = <profile name>`, `secret_mode = "plain"` (secret without prefix) or `"dd"` (secret with `dd`), limits copied from `WebProfile` only when non-zero; `[access.users]` profile name → 32-hex secret; upstream socks5/direct as in Task 2. Add `TestRenderWebRejectsEESecret` (an `ee…` profile secret → error naming the profile).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(telemt): render TG Web Proxy profiles as telemt WEB config`.

### Task 7: TLS frontend and WEB process

**Files:**

- Create: `internal/telemt/webfront.go`
- Create: `internal/telemt/web_manager.go`
- Test: `internal/telemt/webfront_test.go`, `internal/telemt/web_manager_test.go`

**Interfaces:**

- Produces: `NewFrontend(addr, certFile, keyFile string, backend *url.URL) (*Frontend, error)`, `(*Frontend).Start() error`, `Stop()`; `WebManager()` with `Apply(in WebInput) error`, `Stop()`, `Status() WebStatus` (`{Running bool; Error, Hostname string; Port443Busy bool}`), `Logs(n int) []string`.

- [ ] **Step 1:** Write `TestFrontendForwardsCanonicalHeaders` (backend httptest records `Host` = SNI host and exactly one `X-Forwarded-For` = client IP even when the client sent its own XFF); `TestFrontendPassesWebSocketUpgrade` (backend upgrades with `101`, frontend returns 101 and relays a frame both ways); `TestFrontendReloadsCertificate` (rewrite cert/key files with a new self-signed pair, next handshake presents the new serial); `TestWebManagerReportsBusyPort` (Review Focus 3: listen on the address first → `Apply` returns an error, `Status().Port443Busy` true, MTProto manager untouched).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement with `httputil.ReverseProxy` (`Rewrite` sets `Out.Host`, replaces `X-Forwarded-For`, `FlushInterval: -1`), `tls.Config.GetCertificate` reloading when the cert file's mtime changes; the WEB process uses `mtproto.NewCommandProcess` like Task 4.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(telemt): TLS frontend and WEB process for TG Web Proxy`.

### Task 8: TG Web Proxy service on telemt

**Files:**

- Modify: `internal/tgwebproxy/manager.go` (engine-aware `Status`, `ControlUnit`, `Logs`, `Share`; `StartInstall`/`StartUpdate` return `ErrNotNeededWithTelemt` when telemt is active)
- Modify: `internal/web/service/xray.go` (inject the `tgweb-egress` SOCKS bridge when telemt is active and `TelemtRouteOutbound` is set, mirroring `injectMtprotoEgress`; port stored in the relay config as `TelemtSocksPort`, allocated once)
- Modify: profile add/update/delete and dedicated sync paths to call `telemt.WebManager().Apply` after writing `profiles.json` when telemt is active
- Test: `internal/tgwebproxy/manager_test.go`, `internal/web/service/xray_tgweb_egress_test.go`

**Interfaces:**

- Consumes: Tasks 5–7; `telemt.IsActive()` decides the engine.
- Produces: share links `tg://webproxy?server=<host>&secret=<secret as stored>` in telemt mode.

- [ ] **Step 1:** Write `TestShareUsesTelemtLinkFormat`; `TestInstallRefusedOnTelemt`; `TestProfileAddAppliesTelemtConfig` (stub `WebManager` records one `Apply` with the new profile); `TestTgWebEgressInjected` (generated Xray config has inbound tag `tgweb-egress` on `127.0.0.1:<port>` and a first routing rule to the outbound; absent when the outbound is empty or the engine is legacy).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./internal/tgwebproxy/ ./internal/web/service/ ./internal/telemt/` → PASS.
- [ ] **Step 5:** Commit `feat(tgwebproxy): run profiles on telemt when it is the active engine`.

### Task 9: Frontend

**Files:**

- Create: `frontend/src/pages/settings/MtprotoEngineTab.tsx`, `frontend/src/schemas/mtprotoEngine.ts`
- Modify: `frontend/src/pages/settings/SettingsPage.tsx` (new tab), `frontend/src/pages/tg-web-proxy/TgWebProxyPage.tsx` (hide install/update when engine is telemt), `frontend/src/pages/tg-web-proxy/ConfigTab.tsx` (telemt fields: cert file, key file, public IP, carrier `https`/`auto`, route outbound select)
- Modify: all 13 files in `internal/web/translation/` (keys under `pages.settings.mtprotoEngine.*` and `pages.tgWebProxy.telemt.*`)
- Test: `frontend/src/test/mtproto-engine-tab.test.tsx`, `frontend/src/test/tg-web-proxy-telemt.test.tsx`

**Interfaces:**

- Consumes: `GET/POST /panel/api/mtprotoEngine/*` (Task 5), relay config fields (Task 6).

- [ ] **Step 1:** Write `MtprotoEngineTab` tests: unavailable telemt → switch disabled and the error shown; confirm dialog states that a backup is made and connections reconnect; after switching, the backup path from the response is shown. TG Web Proxy test: engine `telemt` → no Install/Update buttons, telemt fields visible; engine `legacy` → page unchanged.
- [ ] **Step 2:** Run `npx vitest run --project components src/test/mtproto-engine-tab.test.tsx src/test/tg-web-proxy-telemt.test.tsx` → FAIL.
- [ ] **Step 3:** Implement (Ant Design only; Zod schema is the source of the types).
- [ ] **Step 4:** Run the tests, `npm run typecheck`, `npx vitest run --project unit src/test/i18n-dead-keys.test.ts` → PASS.
- [ ] **Step 5:** Commit `feat(ui): engine switch and telemt settings for TG Web Proxy`.

### Task 10: Dev build and rollout notes

**Files:**

- Create: `docs/superpowers/plans/2026-12-11-telemt-bridge-rollout.md` (owner-facing, Russian)

- [ ] **Step 1:** Run `mingw32-make verify` (Storybook browser project needs Chromium; run `npx vitest run --project unit --project components` if it is missing) → all green.
- [ ] **Step 2:** Push the branch and run `gh workflow run release.yml --ref claude/telemt-engine`; wait for the run; confirm the `linux-amd64` artifact contains `bin/telemt-linux-amd64` and `bin/LICENSE-telemt`.
- [ ] **Step 3:** Write the rollout notes: backup (`we1ssboard` DB copy and `/usr/local/we1ssboard` tarball), install the artifact, enable telemt, acceptance checklist from spec §10, and the three rollback levels from spec §5 with exact commands.
- [ ] **Step 4:** Commit `docs: telemt dev-build rollout for the bridge`.
