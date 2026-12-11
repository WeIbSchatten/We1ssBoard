# TG Web Proxy Inbound Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** TG Web Proxy becomes an inbound: attaching a client issues its own metered profile; telemt is the default engine on new installs; the decoy keeps its styles and moves to panel Settings.

**Architecture:** A new protocol `tgwebproxy` stores the web-proxy settings in `inbound.Settings`. Client attachments (`client_inbounds`) are reconciled into `ClientTgWebProxy` rows marked `ViaInbound`, which the existing dedicated-profile sync turns into per-client telemt profiles. `ApplyTelemt` reads the inbound, renders quotas/expiries per client and points telemt's decoy at a panel-run loopback file server (`http_upstream`), escaping telemt's fixed CSP.

**Tech Stack:** Go 1.27, GORM, Gin; telemt 3.5.17 sidecar; React 19 + Ant Design 6 + RHF/Zod.

**Spec:** `docs/superpowers/specs/2026-12-11-telemt-webproxy-inbound-design.md`

## Global Constraints

- Protocol value: `tgwebproxy`. Port fixed at `443`. One such inbound, local only (`NodeID == nil`), creatable only while telemt is the active engine.
- `mtprotoEngine` values: `auto` (default), `telemt`, `legacy`. `auto` = telemt if `telemt.Available()` is nil, else legacy. Existing databases get an explicit `legacy`.
- telemt WEB decoy: `mode = "http_upstream"`, `upstream = "http://127.0.0.1:<port>"`.
- Dedicated profile names stay `tgwebproxy.DedicatedProfileName(email)`; secrets of existing profiles never change.
- Every new route → `frontend/src/pages/api-docs/endpoints.ts` + `npm run gen`; removed routes leave it too. New response structs → openapigen `StructAllow`. New strings → all 13 files in `internal/web/translation/`. Comments ≤ 2 lines. Conventional commits, no Co-Authored-By.
- Inbound/client state changes reach engines through `internal/web/runtime/local.go`, never from controllers.

## Review Focus

1. A client disabled by the quota/expiry job must drop out of the telemt WEB config on the next sync (Task 5 test `TestDisabledClientLeavesTelemtConfig`).
2. Disabling the inbound from the list stops the web-proxy; enabling starts it (Task 4 test `TestDisabledInboundStopsWebProxy`).
3. Switching to the legacy engine with a `tgwebproxy` inbound stops telemt WEB and pushes no inbound clients into the tproxy-server store (Task 5 test `TestLegacyEngineIgnoresInboundBindings`).
4. A client whose email is too long for a plain profile name (hashed name) still gets its traffic (Task 6 test `TestWebTrafficForHashedProfileName`).
5. The bridge after upgrade keeps its domain, certificate, profiles and secrets (Task 7 test `TestTelemtWebSettingsBecomeInbound`).

---

### Task 1: `auto` engine default and explicit legacy for existing databases

**Files:**

- Modify: `internal/web/service/setting.go` (default `"mtprotoEngine": "auto"`)
- Modify: `internal/web/service/mtproto_engine.go`
- Modify: `internal/database/db.go` (new seeder before `initUser()`)
- Test: `internal/web/service/mtproto_engine_test.go`, `internal/database/db_engine_seed_test.go`

**Interfaces:**

- Produces: `const EngineAuto = "auto"`; `func resolveEngine(stored string, availErr error) string` (returns `EngineTelemt` or `EngineLegacy`); `EngineStatus.Engine` is always the resolved engine; `func seedMtprotoEngineExplicitLegacy() error` in package `database`, seeder name `MtprotoEngineExplicitLegacy`.

- [ ] **Step 1: Write failing tests**
  - `TestResolveEngine` table: `("auto", nil) → telemt`, `("auto", errNoBinary) → legacy`, `("", nil) → telemt`, `("legacy", nil) → legacy`, `("telemt", errNoBinary) → telemt` (explicit choice is kept; ApplyStored already logs that it cannot run).
  - `TestFreshInstallStartsOnTelemt`: rig with `available = nil`, no stored key → `ApplyStored()` makes `mtproto.Active() == r.telemt` and `telemt.IsActive()`.
  - `TestSwitchFromAutoToLegacy`: no stored key, telemt available → `Switch(EngineLegacy)` stops telemt (`r.telemt.stopped == 1`) and stores `legacy`.
  - `TestSeedKeepsExistingInstallsOnLegacy` (database): DB with one row in `users` and no `mtprotoEngine` setting → seeder writes `legacy`; on a DB with no users it writes nothing; a second run never overwrites.
- [ ] **Step 2: Run** `go test ./internal/web/service/ -run 'Engine|Auto' ./internal/database/ -run Seed` → FAIL (undefined `resolveEngine`, seeder).
- [ ] **Step 3: Implement.** `stored()` returns the raw value; `Status`, `ApplyStored` and `Switch` use `resolveEngine(stored, engineHooks.available())`. Seeder runs before `initUser()` (so a fresh DB has no users yet), records itself in `HistoryOfSeeders` on every DB.
- [ ] **Step 4: Run** the same command → PASS; `go test ./internal/web/service/ ./internal/database/` → ok.
- [ ] **Step 5: Commit** `feat(telemt): run telemt by default on new installs`.

### Task 2: Decoy through a panel-run loopback server

**Files:**

- Create: `internal/tgwebproxy/decoy_server.go`, test `internal/tgwebproxy/decoy_server_test.go`
- Modify: `internal/telemt/web_config.go` (`WebInput.DecoyDir` → `DecoyUpstream string`), `internal/telemt/web_config_test.go`
- Modify: `internal/tgwebproxy/telemt_mode.go` (`ApplyTelemt` starts the decoy server; stopping web also stops it)

**Interfaces:**

- Produces: `type decoyServer struct`; `func startDecoyServer(dir string) (*decoyServer, error)` (listens on `127.0.0.1:0`, serves via `network.ServeHTTP`); `func (d *decoyServer) URL() string` (`http://127.0.0.1:<port>`); `func (d *decoyServer) Stop()`. `Manager.decoy *decoyServer` started once and reused while telemt is active.

- [ ] **Step 1: Write failing tests**
  - `TestDecoyServerServesStylesWithoutCSP`: dir with `index.html` and `site.css` → `GET /` is `index.html` body with `text/html`; `GET /site.css` has `Content-Type: text/css; charset=utf-8`; neither response has a `Content-Security-Policy` header.
  - `TestDecoyServerRefusesOutsideFiles`: `GET /../etc/passwd` and `GET /x.exe` (extension not in `allowedPublicSiteExt`) → 404.
  - `TestRenderWebUsesHTTPUpstreamDecoy`: `RenderWeb` with `DecoyUpstream: "http://127.0.0.1:41000"` contains `mode = "http_upstream"` and `upstream = "http://127.0.0.1:41000"` and no `static_directory`.
- [ ] **Step 2: Run** `go test ./internal/tgwebproxy/ -run Decoy ./internal/telemt/ -run RenderWeb` → FAIL.
- [ ] **Step 3: Implement.** File handler: clean path, map `/` to `index.html`, only extensions in `allowedPublicSiteExt`, `http.ServeContent` from `publicSiteDir`. If `TELEMT_E2E_BINARY` is set, `TestRenderedConfigStarts` (Task 1 of the previous plan) must still start telemt with the new decoy block — run it if the binary is available.
- [ ] **Step 4: Run** the same command → PASS.
- [ ] **Step 5: Commit** `fix(telemt): serve the decoy from the panel so its styles load`.

### Task 3: The `tgwebproxy` protocol and its validation

**Files:**

- Modify: `internal/database/model/model.go` (`TgWebProxy Protocol = "tgwebproxy"`), `internal/database/model/client_tg_web_proxy.go` (`ViaInbound bool gorm:"column:via_inbound;default:false"`)
- Create: `internal/web/service/inbound_tgwebproxy.go`, test `internal/web/service/inbound_tgwebproxy_test.go`
- Modify: `internal/web/service/inbound.go` (call validation where MTProto is checked, lines ~65/82; Xray route-port allocation for `tgwebproxy` like MTProto, ~543), `internal/web/service/inbound_protocol.go` (not node-capable), `internal/web/service/port_conflict.go` (TCP), `internal/web/service/xray.go` (skip in Xray inbound generation ~214; include in the egress loop ~437 via `injectMtprotoEgress`)

**Interfaces:**

- Produces: `type TgWebProxyInboundSettings struct { Hostname, PublicIP, CertFile, KeyFile, Carrier string; RouteThroughXray bool; RouteXrayPort int; OutboundTag, BaseProfile string; Clients []TgWebProxyInboundClient }` with json names `hostname, publicIp, certFile, keyFile, carrier, routeThroughXray, routeXrayPort, outboundTag, baseProfile, clients`; `type TgWebProxyInboundClient struct { Email string; Enable bool }`; `func parseTgWebProxySettings(raw string) (TgWebProxyInboundSettings, error)`; `func validateTgWebProxyInbound(ib *model.Inbound) error`; `func localTgWebProxyInbound(db *gorm.DB) (*model.Inbound, error)` (nil, nil when none).

- [ ] **Step 1: Write failing tests** (`inbound_tgwebproxy_test.go`, real DB via `dbtest`)
  - `TestTgWebProxyInboundRules` table, each asserting the exact error text: legacy engine → `"TG Web Proxy inbounds need the telemt engine"`; second inbound → `"only one TG Web Proxy inbound is allowed"`; `NodeID` set → `"TG Web Proxy inbounds run only on this panel"`; port 8443 → `"TG Web Proxy listens on port 443"`; bad hostname → error starting `"hostname:"`; empty cert or key file → `"certificate and key files are required"`; valid → nil.
  - `TestTgWebProxyPortConflict`: a VLESS TCP inbound on 443 makes adding the `tgwebproxy` inbound fail with the existing port-conflict error.
  - `TestTgWebProxyRoutesThroughXrayLikeMTProto`: inbound with `routeThroughXray` + `outboundTag` → generated Xray config has the loopback SOCKS inbound tagged with the inbound tag and a rule `inboundTag:[tag] → outboundTag`; no Xray inbound for the protocol itself.
- [ ] **Step 2: Run** `go test ./internal/web/service/ -run TgWebProxy` → FAIL.
- [ ] **Step 3: Implement** the model constant, column, settings type, validation and the four call sites listed under Files.
- [ ] **Step 4: Run** → PASS; `go test ./internal/web/service/ ./internal/database/...` → ok.
- [ ] **Step 5: Commit** `feat(tgwebproxy): add the TG Web Proxy inbound type`.

### Task 4: Apply the web-proxy from the inbound; drop the old settings

**Files:**

- Modify: `internal/tgwebproxy/telemt_mode.go` (`TelemtSettings` gains `Enabled bool`, `Tag string`, `Clients map[string]TelemtClient`; `ApplyTelemt` stops WEB + decoy when `!Enabled`)
- Modify: `internal/web/service/tg_web_proxy_telemt.go` (source = inbound; delete `TgWebProxyTelemtSettings`, `Load/SaveTgWebProxyTelemtSettings`, `injectTgWebEgress`, `telemtWeb*` keys from defaults)
- Modify: `internal/web/runtime/local.go` (add/update/delete of a `tgwebproxy` inbound and its clients call `TgWebProxyChanged`), `internal/web/controller/tg_web_proxy.go` (remove `/telemt` routes), `frontend/src/pages/api-docs/endpoints.ts`, `tools/openapigen/main.go`
- Test: `internal/tgwebproxy/telemt_mode_test.go`, `internal/web/service/tg_web_proxy_telemt_test.go`

**Interfaces:**

- Consumes: `localTgWebProxyInbound`, `parseTgWebProxySettings` (Task 3); `startDecoyServer` (Task 2).
- Produces: `type TelemtClient struct { Email string; Enabled bool; QuotaBytes, ExpiresUnix int64 }` (keyed by dedicated profile name); `var TgWebProxyChanged = func() {}` in package `runtime`, set by service `init()` to schedule `ApplyTelemt` + `scheduleTgWebProxySync()`.

- [ ] **Step 1: Write failing tests**
  - `TestApplyTelemtReadsTheInbound`: inbound with hostname `proxy.example.com`, IP `203.0.113.5`, carrier `auto` and one profile → the captured `telemt.WebInput` has those values and `Tag` = inbound tag; `FrontendConfig` has the inbound's cert/key.
  - `TestDisabledInboundStopsWebProxy`: inbound `Enable=false` → `applyTelemtWeb` is not called and the web engine stop hook ran; re-enabled → applied once.
  - `TestNoInboundNoWebProxy`: no inbound → status `Running=false`, no error.
- [ ] **Step 2: Run** `go test ./internal/tgwebproxy/ ./internal/web/service/ -run 'ApplyTelemt|InboundStops|NoInbound'` → FAIL.
- [ ] **Step 3: Implement**; `npm run gen` in `frontend/`; copy `frontend/public/openapi.json` → `docs/public/openapi.json`.
- [ ] **Step 4: Run** the tests → PASS; `go test ./internal/web/...` (includes `TestRouteRegistryContract`) → ok.
- [ ] **Step 5: Commit** `refactor(tgwebproxy): take web-proxy settings from the inbound`.

### Task 5: Attached clients get their own profile

**Files:**

- Modify: `internal/web/service/tg_web_proxy_binding.go` (`syncBindingsLocked` reconciles inbound bindings first), `internal/web/service/tg_web_proxy_dedicated_backend.go`
- Modify: `internal/web/service/inbound_tgwebproxy.go` (`ensureBaseProfile`), `internal/web/service/tg_web_proxy_telemt.go` (fill `TelemtSettings.Clients`)
- Modify: `internal/tgwebproxy/telemt_mode.go` (`ApplyTelemt` skips profiles whose `Clients` entry has `Enabled=false`)
- Test: `internal/web/service/tg_web_proxy_inbound_binding_test.go`

**Interfaces:**

- Consumes: Task 3 model/settings, Task 4 `TelemtClient`.
- Produces: `func reconcileInboundBindings(tx *gorm.DB) error`; `func ensureBaseProfile(ctx context.Context) (string, error)` (returns an existing non-`fb:` profile name or creates `default`).

- [ ] **Step 1: Write failing tests**
  - `TestAttachingClientCreatesItsProfile`: attach client `alice` to the inbound, run `SyncBindings` → telemt store has profile `fb:alice` with a 32-hex secret cloned from the base profile's carrier/limits; `ClientLinksBySubId(alice.subId)` returns its link.
  - `TestDetachingClientRemovesItsProfile`: detach → profile `fb:alice` gone; a manual (`ViaInbound=false`) binding of `bob` is untouched.
  - `TestAttachReplacesManualBinding`: `alice` had a shared manual binding → after attach her row is `Dedicated=true, ViaInbound=true, ProfileName=<base>`.
  - `TestChangingBaseProfileKeepsSecrets`: change `baseProfile` → `fb:alice` secret unchanged, limits from the new base.
  - `TestDisabledClientLeavesTelemtConfig`: set `alice.Enable=false` the way the depletion job does, run the sync → captured `WebInput.Profiles` has no `fb:alice`; enable again → present with the same secret.
  - `TestLegacyEngineIgnoresInboundBindings`: legacy engine active → `SyncBindings` writes no `fb:alice` into the legacy store.
  - `TestNewInboundGetsDefaultProfile`: empty telemt store + inbound saved with empty `baseProfile` → stored settings have `baseProfile: "default"` and the store has profile `default`.
- [ ] **Step 2: Run** `go test ./internal/web/service/ -run 'Attach|Detach|BaseProfile|DisabledClient|LegacyEngineIgnores|DefaultProfile'` → FAIL.
- [ ] **Step 3: Implement.** Check every path that flips a client's `Enable` (depletion/expiry job, bulk toggle) reaches `scheduleTgWebProxySync()`; add the call where missing.
- [ ] **Step 4: Run** → PASS; `go test ./internal/web/... ./internal/tgwebproxy/` → ok.
- [ ] **Step 5: Commit** `feat(tgwebproxy): give clients attached to the inbound their own profile`.

### Task 6: Traffic, online status and limits

**Files:**

- Modify: `internal/telemt/web_config.go` (`WebProfile` gains `QuotaBytes, ExpiresUnix int64`; render `[access.user_data_quota]` / `[access.user_expirations]` exactly as `RenderMTProto` does), `internal/telemt/web_manager.go`
- Modify: `internal/tgwebproxy/telemt_mode.go` (fill quota/expiry and the profile→email map from `TelemtSettings.Clients`)
- Modify: `internal/web/job/mtproto_job.go` (also collect web traffic when `telemt.IsActive()`), the client traffic-reset path that calls `mtproto.Active().ResetQuota(email)` (also call `telemt.WebManager().ResetQuota(email)`)
- Test: `internal/telemt/web_traffic_test.go`, `internal/web/job/mtproto_job_test.go` (or the job's existing test file)

**Interfaces:**

- Consumes: Task 4 `TelemtClient`.
- Produces: `WebInput.Tag string`, `WebInput.RouteThroughXray bool`, `WebInput.Emails map[string]string` (telemt user name → client email); `func (w *WebEngine) CollectTraffic() ([]mtproto.Traffic, []string)`; `func (w *WebEngine) Routed() (tag string, routed bool)`; `func (w *WebEngine) ResetQuota(email string)`.

- [ ] **Step 1: Write failing tests**
  - `TestWebTrafficDeltas`: fake API returns octets `{up:100, down:200}` then `{up:150, down:260}` for `UserName("fb:alice")` → second `CollectTraffic` returns `[{Tag:"tgweb-443", Email:"alice", Up:50, Down:60}]`; `Connections:1` → `alice` online.
  - `TestWebTrafficForHashedProfileName`: a 70-char email → its hashed profile still maps to that email in the deltas.
  - `TestSharedProfileTrafficHasNoClient`: octets for a non-`fb:` profile produce no client delta.
  - `TestRenderWebWritesClientLimits`: profile with `QuotaBytes: 5368709120`, `ExpiresUnix: 1767225600` → config has `user_data_quota` `= 5368709120` and the RFC3339 expiry for that user.
  - `TestJobCountsWebTraffic`: job run with a web delta → `AddTraffic` receives the client delta; the inbound total only when `Routed()` is false.
- [ ] **Step 2: Run** `go test ./internal/telemt/ -run 'WebTraffic|SharedProfile|ClientLimits' ./internal/web/job/ -run WebTraffic` → FAIL.
- [ ] **Step 3: Implement**; reuse `apiClient.UserOctets` and the baseline/delta logic of `MTProtoEngine.CollectTraffic`.
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(telemt): meter TG Web Proxy clients and enforce their limits`.

### Task 7: Turn the bridge's current settings into the inbound

**Files:**

- Create: `internal/web/service/tg_web_proxy_migrate.go`, test `internal/web/service/tg_web_proxy_migrate_test.go`
- Modify: `internal/web/web.go` (call before `MtprotoEngine().ApplyStored()`)

**Interfaces:**

- Produces: `func MigrateTelemtWebSettings() error` — runs once (`HistoryOfSeeders` name `TelemtWebSettingsToInbound`).

- [ ] **Step 1: Write failing tests**
  - `TestTelemtWebSettingsBecomeInbound`: settings `telemtWebHostname=proxy.example.com`, `telemtWebPublicIP=203.0.113.5`, cert/key paths, `telemtWebCarrier=https`, `telemtWebRouteOutbound=node-fin`; telemt store with profile `main` and `fb:alice`; client `alice` with a dedicated local binding → one inbound `tgwebproxy`, port 443, settings carry those values with `routeThroughXray=true`, `outboundTag=node-fin`, `baseProfile=main`; `alice` attached and her binding `ViaInbound=true`; `fb:alice` secret unchanged; `telemtWeb*` rows deleted.
  - `TestMigrationRunsOnce`: second call with re-inserted `telemtWebHostname` creates nothing.
  - `TestNoSettingsNoInbound`: no `telemtWebHostname` → no inbound.
- [ ] **Step 2: Run** `go test ./internal/web/service/ -run 'TelemtWebSettings|MigrationRunsOnce|NoSettingsNoInbound'` → FAIL.
- [ ] **Step 3: Implement** (allocate `routeXrayPort` the same way Task 3 does for a new routed inbound).
- [ ] **Step 4: Run** → PASS.
- [ ] **Step 5: Commit** `feat(tgwebproxy): move existing web-proxy settings into an inbound`.

### Task 8: Inbound form, list and client attachment in the UI

**Files:**

- Modify: `frontend/src/schemas/primitives/protocol.ts` (`'tgwebproxy'`, `Protocols.TGWEBPROXY`), `frontend/src/schemas/protocols/inbound/index.ts`
- Create: `frontend/src/schemas/protocols/inbound/tgwebproxy.ts`, `frontend/src/pages/inbounds/form/protocols/tgwebproxy.tsx`
- Modify: `frontend/src/pages/inbounds/form/protocols/index.ts`, `frontend/src/lib/xray/inbound-defaults.ts` (port 443, carrier `https`), `frontend/src/lib/xray/protocol-capabilities.ts` (no stream/sniffing tabs), `frontend/src/lib/xray/inbound-form-adapter.ts`, `frontend/src/pages/inbounds/list/helpers.ts`, `frontend/src/pages/clients/ClientFormModal.tsx`, `BulkAttachInboundsModal.tsx`, `BulkDetachInboundsModal.tsx`
- Test: `frontend/src/test/tgwebproxy-inbound-form.test.tsx`

**Interfaces:**

- Consumes: settings json names from Task 3; `useMtprotoEngine` (existing) for the engine; profiles from the existing TG Web Proxy snapshot query.
- Produces: `TgWebProxyInboundSettingsSchema` (Zod) and its inferred type.

- [ ] **Step 1: Write failing tests**
  - protocol select offers "TG Web Proxy" only when `engine === 'telemt'` and no `tgwebproxy` inbound exists;
  - choosing it sets port 443 and the port field is disabled; route-through-Xray + outbound select behave as in the MTProto form; base-profile select lists non-`fb:` profiles;
  - saving posts settings with `hostname`, `publicIp`, `certFile`, `keyFile`, `carrier`, `routeThroughXray`, `outboundTag`, `baseProfile`;
  - the client form lists the `tgwebproxy` inbound among attachable inbounds.
  - with `engine === 'legacy'` the existing `tgwebproxy` row in the inbound list shows the tag "works only on telemt" and its enable switch is disabled.
- [ ] **Step 2: Run** `npx vitest run --project components src/test/tgwebproxy-inbound-form.test.tsx` → FAIL.
- [ ] **Step 3: Implement**; strings under `pages.inbounds.tgwebproxy.*` in all 13 locales (Russian in `ru-RU`).
- [ ] **Step 4: Run** the test, `npm run typecheck`, `npx vitest run --project unit src/test/i18n-dead-keys.test.ts` → PASS.
- [ ] **Step 5: Commit** `feat(ui): TG Web Proxy inbound form`.

### Task 9: TG Web Proxy page and the decoy in Settings

**Files:**

- Modify: `frontend/src/pages/tg-web-proxy/TgWebProxyPage.tsx`, `TelemtOverview.tsx` (link to the inbound or a "Create inbound" button; remove the telemt-settings and public-site tabs)
- Delete: `frontend/src/pages/tg-web-proxy/TelemtSettingsTab.tsx`, `frontend/src/schemas/telemt.ts`, telemt-settings hooks in `src/api/queries/useMtprotoEngine.ts` and `queryKeys.tgWebProxy.telemt`
- Move: `frontend/src/pages/tg-web-proxy/PublicSiteTab.tsx` → `frontend/src/pages/settings/PublicSiteSection.tsx`, registered as a section of the Settings page
- Test: `frontend/src/test/tg-web-proxy-telemt.test.tsx` (update), `frontend/src/test/settings-public-site.test.tsx`

- [ ] **Step 1: Write failing tests**
  - TG Web Proxy page on telemt has no "telemt settings" and no "Public site" tab; with no inbound it shows a "Create inbound" button that navigates to `/panel/inbounds`;
  - Settings page has a "Public site" section that loads `/panel/api/tgWebProxy/publicSite` and saves through it.
- [ ] **Step 2: Run** the two test files → FAIL.
- [ ] **Step 3: Implement**; remove now-dead i18n keys (`pages.tgWebProxy.telemt.hostname` etc.) from all 13 locales, add new ones.
- [ ] **Step 4: Run** the tests, `npm run typecheck`, the i18n dead-keys test → PASS.
- [ ] **Step 5: Commit** `feat(ui): web-proxy setup lives in Inbounds, the decoy in Settings`.

### Task 10: Changelog, verification and dev build

**Files:**

- Modify: `CHANGELOG.md`, `CHANGELOG.ru_RU.md` (`## [Unreleased]` bullets: telemt engine, TG Web Proxy inbound, traffic for web-proxy clients, decoy in Settings), `docs/superpowers/plans/2026-12-11-telemt-bridge-rollout.md` (setup now through Inbounds)

- [ ] **Step 1:** `mingw32-make verify` → only the Storybook browser project may fail, with "Executable doesn't exist" (no Chromium here).
- [ ] **Step 2:** `go test ./internal/web/... -run TestRepoChangelogsCoverEveryRelease` → ok.
- [ ] **Step 3: Commit** `docs: changelog and rollout for the TG Web Proxy inbound`; push; `gh workflow run release.yml --ref claude/telemt-engine -f publish_dev=true` → run succeeds; `dev-latest` points at the branch head.
