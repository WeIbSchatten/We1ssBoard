# Личный кабинет — PR 4: вход по логину в We1ssConnect

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** в We1ssConnect (Android и десктоп) можно добавить подписку входом по логину и паролю кабинета; приложение хранит токен устройства (не пароль), обновляет подписку по нему и при отзыве токена просит войти снова, не теряя серверы.

**Architecture:** репозиторий `D:\We1ssConnect` (ветка `claude/portal-login`, PR в WeIbSchatten/We1ssConnect). `Profile` получает поле `account {base, login, token, expired?}`; для такого профиля `url` = `<base>/portal/api/sub`, а загрузка идёт с `Authorization: Bearer`. Все HTTP-запросы портала идут через одну функцию `request()`: на Android — `fetch` JS, на десктопе — новый Go-метод `Request` (иначе CORS). Вход — `POST <base>/portal/api/login {login, password, client:"app", device}` (PR 1 сервера).

**Tech Stack:** Expo / React Native (TypeScript, jest-expo), Wails (Go) для десктопа.

**Spec:** `docs/superpowers/specs/2026-11-12-client-portal-design.md` §9, §10 (панель); API — `internal/sub/portal_controller.go` (We1ssBoard).

## Global Constraints

- Коммиты без `Co-Authored-By`; conventional commits.
- Тесты — jest (`npm test`), `npm run typecheck`, `npm run lint`; Go — `go test ./...` в `desktop/`. TDD, без фейковых тестов.
- Пароль на устройстве не хранится; в `store` попадает только токен.
- Ошибки входа по кодам сервера: 401 `invalid_credentials` → «Неверный логин или пароль»; 429 → «Слишком много попыток, повторите через N с» (`Retry-After`); 403 `must_change_password` → «Сначала смените временный пароль в личном кабинете» + адрес `<base>/portal`; 404 → «Личный кабинет на этом сервере выключен».
- Строки — в `src/lib/i18n.ts`, обе локали (en, ru).
- Клиент OpenWrt не меняется. CHANGELOG и release notes обновляются при релизе (политика репозитория), в этом PR — страница документации.

## Review Focus

1. Адрес сервера в разных формах (`vpn.example.com:2096`, `https://vpn.example.com:2096/`, `…/portal`, `…/portal/`) приводится к одной базе. — тест в Task 1.
2. Повторный вход тем же логином на тот же сервер обновляет существующий профиль (id и выбор сервера сохраняются), а не создаёт дубль. — тест в Task 2.
3. Токен отозван (смена пароля на сайте, отзыв админом): обновление → 401 → профиль помечен «Требуется вход», серверы остаются и работают. — тест в Task 2.
4. Удаление профиля-аккаунта отзывает токен на сервере (best-effort, без ошибки при недоступном сервере). — тест в Task 2.
5. Сетевой сбой при обновлении не помечает профиль как «Требуется вход». — тест в Task 2.

---

### Task 1: `request()`, нормализация адреса и Go-метод `Request`

**Files:**
- Modify: `desktop/app.go` — `func (a *App) Request(method, url, userAgent string, headers map[string]string, body string) (*FetchResult, error)`; `Fetch` вызывает его (`GET`, без тела); тело до 16 МиБ, таймаут 30 с
- Test: `desktop/app_request_test.go` (`httptest`): метод, заголовки (`Authorization`), тело и статус доходят как есть
- Modify: `modules/xray-vpn/index.ts` (тип `request?`), `index.web.ts` (мост `Request`)
- Create: `src/lib/portal.ts` — `portalBase(input: string): string`; `request(method, url, opts: {headers?, body?}): Promise<Fetched>` (`XrayVpn.request` или `fetch`)
- Test: `src/lib/portal.test.ts`

- [ ] **Step 1: Failing tests** — Go: `TestRequestPassesMethodHeadersAndBody`; jest: `portalBase` (таблица: `vpn.example.com:2096` → `https://vpn.example.com:2096`; `https://vpn.example.com:2096/` → то же; `…/portal`, `…/portal/` → без `/portal`; `http://10.0.0.1:2096` сохраняет `http`); пустая строка → ошибка.
- [ ] **Step 2:** Run `cd desktop && go test ./... -run TestRequest` → FAIL; `npx jest src/lib/portal.test.ts` → FAIL.
- [ ] **Step 3:** Реализация.
- [ ] **Step 4:** Run → PASS.
- [ ] **Step 5:** Commit `feat(portal): portal request helper and desktop Request bridge`.

### Task 2: Вход, обновление по токену, «Требуется вход», выход при удалении

**Files:**
- Modify: `src/lib/types.ts` — `Profile.account?: { base: string; login: string; token: string; expired?: boolean }`
- Modify: `src/lib/portal.ts` — `loginToPortal(base, login, password): Promise<Profile>` (сохраняет профиль через `upsertProfile`); `logoutAccount(profile): Promise<void>`; `class PortalError extends Error { code; retryAfter? }`
- Modify: `src/lib/subscription.ts` — `fetchSubscription` для `existing.account` добавляет `Authorization: Bearer <token>`; на 401 бросает `PortalError('unauthorized')`; `refreshProfile`/`refreshAll`/`refreshStale` на `unauthorized` сохраняют профиль с `account.expired = true` и прежними серверами
- Modify: `src/lib/store.ts` (`removeProfile` для аккаунта вызывает `logoutAccount` без ожидания результата)
- Test: `src/lib/portal.test.ts`

Поведение: имя профиля — `profile-title` ответа или `<login> @ <host>`; устройство — `Constants.deviceName` или `Platform.OS`; профиль с тем же `account.base` и `account.login` переиспользуется (id, выбранный сервер); `expired` снимается при успешном входе.

- [ ] **Step 1: Failing tests** (мок `global.fetch` и `xray-vpn.convertShareLinks`): вход шлёт `{login,password,client:'app',device}` на `<base>/portal/api/login`, затем GET `<base>/portal/api/sub` с `Authorization: Bearer t1`; в профиле `account.token === 't1'`, пароля нет нигде в состоянии store; коды 401/429/403/404 → `PortalError` с нужным `code` и `retryAfter`; повторный вход → тот же id; обновление с ответом 401 → `account.expired === true`, серверы те же; сетевой сбой (`fetch` reject) → `expired` не выставлен; `logoutAccount` шлёт POST `/portal/api/logout` с токеном и не бросает при сбое сети.
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Реализация.
- [ ] **Step 4:** Run → PASS; весь `npm test`, `npm run typecheck`.
- [ ] **Step 5:** Commit `feat(portal): log in with portal credentials and refresh by device token`.

### Task 3: Экраны: «Войти по логину» и «Требуется вход»

**Files:**
- Modify: `src/app/add.tsx` — переключатель `Segmented` «Ссылка / Логин»; режим логина: адрес сервера, логин, пароль (`secureTextEntry`), «Войти»; параметры маршрута `mode=login&base=…&login=…` предзаполняют форму
- Modify: `src/app/profile.tsx` — для аккаунта: строка «Аккаунт: <login>», при `expired` — карточка «Требуется вход» с кнопкой «Войти снова» (`router.push('/add?mode=login&base=…&login=…')`)
- Modify: `src/app/(tabs)/servers.tsx` (или где выводятся профили) — метка «Требуется вход» у такого профиля
- Modify: `src/lib/i18n.ts` — строки en/ru
- Test: по образцу существующих тестов экранов, если они есть; иначе — проверка логики выбора текста ошибки в `portal.test.ts` (`portalErrorText`) и ручная проверка на десктопной сборке

- [ ] **Step 1: Failing test** `portalErrorText` (коды → строки en).
- [ ] **Step 2:** Run → FAIL.
- [ ] **Step 3:** Реализация экранов и строк.
- [ ] **Step 4:** Run `npm test`, `npm run typecheck`, `npm run lint` → PASS.
- [ ] **Step 5:** Commit `feat(portal): login screen and re-login prompt`.

### Task 4: Документация и проверка

**Files:**
- Modify: `docs/content/docs/en/features/servers.mdx`, `docs/content/docs/ru/features/servers.mdx` — раздел «Вход по логину»: где взять адрес, временный пароль меняется на странице кабинета, что значит «Требуется вход»

- [ ] **Step 1:** Правка docs.
- [ ] **Step 2:** `npm test`, `npm run typecheck`, `npm run lint`, `cd desktop && go test ./...`.
- [ ] **Step 3:** Живая проверка на десктопной сборке против локальной тестовой панели (We1ssBoard с PR 3): вход, подписка появилась, смена пароля на сайте → обновление → «Требуется вход» → «Войти снова».
- [ ] **Step 4:** Commit `docs(portal): log in with portal credentials`.
