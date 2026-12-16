# Клиенты каталога, PR 1: признак и ограничение подписки — план

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Панель знает, какие клиенты пришли из LDAP, и по включённой настройке закрывает им ссылку подписки, ключи в кабинете и ссылки в боте, отдавая подписку только вошедшему We1ssConnect.

**Architecture:** Синхронизация LDAP и вход через каталог ставят признак на `ClientRecord`. Решение «клиент ограничен» принимает одна функция пакета `portal`; публичные маршруты подписки закрывает один gin-обработчик, остальные места (API кабинета, бот, карточка) спрашивают ту же функцию.

**Tech Stack:** Go 1.27, Gin, GORM, go-ldap; React 19, Ant Design 6, Zod, Vitest.

**Spec:** `docs/superpowers/specs/2026-12-16-directory-clients-2fa-design.md`, разделы 3–5, 8, 10. Разделы 6–7 (2FA) — план PR 2, раздел 9 (We1ssConnect) — план PR 3.

## Global Constraints

- Обычные клиенты не меняются ни при каком значении настройки; при выключенной настройке не меняется никто.
- `portalRestrictDirectory` по умолчанию `false`, `ldapMailAttr` по умолчанию `mail`.
- Заголовок запроса `X-We1ssConnect-Features: auto-only`, ответа `X-We1ssBoard-Policy: auto-only`.
- Коды ошибок: `app_update_required`, `directory_restricted` (оба 403).
- Решение об ограничении принимается только в `portal.Service.Restricted`; ошибка чтения настройки — ответ 500, а не открытая подписка.
- Комментарии не длиннее 2 строк. Новый ключ перевода — во все 13 файлов `internal/web/translation/`.
- Новый эндпоинт: `endpoints.ts`, `make gen`, копия `openapi.json` в `docs/public/`, `cd docs && pnpm gen:api`.
- Тест сначала красный по нужной причине. `git add` только по именам файлов: в каталоге лежат личные файлы владельца. В коммитах нет `Co-Authored-By`.
- Go-тесты запускать после `make dist-stub`.

## Review Focus

1. Админ редактирует клиента каталога в панели (лимит, срок) — признак и адрес сохраняются. Задача 1.
2. Логин в каталоге и в панели различается регистром — это тот же клиент. Задача 1.
3. Старая база, где на один `subId` ссылаются обычный клиент и клиент каталога, — ссылка закрыта. Задача 3.
4. В настройках задан адрес профиля с `{{SUB_ID}}` — заголовок подписки приложения не должен выдать ссылку. Задача 4.
5. Клиент скрыл ключи до ограничения — они снова работают в «Авто», а после снятия ограничения снова скрыты. Задача 2.

## Файлы

| Файл                                                                     | Ответственность                              |
| ------------------------------------------------------------------------ | -------------------------------------------- |
| `internal/util/ldap/ldap.go`                                             | Чтение адреса вместе с флагом                |
| `internal/web/service/portal/directory.go` (новый)                       | Пометка, снятие, `Restricted`                |
| `internal/sub/directory.go` (новый)                                      | Обработчик маршрутов, фильтр Telegram-ссылок |
| `internal/web/job/ldap_sync_job.go`                                      | Вызов пометки                                |
| `internal/sub/controller.go`, `portal_controller.go`, `portal_hidden.go` | Применение ограничения                       |
| `internal/web/service/tgbot/tgbot_portal.go`, `tgbot_router.go`          | Отказ боту                                   |
| `internal/web/controller/client_portal.go`, `client.go`                  | Карточка и снятие признака                   |
| `frontend/src/pages/{settings,portal,clients}`                           | Интерфейс                                    |

---

### Task 1: Признак «из каталога»

**Files:**

- Modify: `internal/database/model/model.go` (`ClientRecord`), `internal/util/ldap/ldap.go`, `internal/web/job/ldap_sync_job.go`, `internal/web/service/portal/auth.go`
- Modify: `internal/web/service/setting.go`, `internal/web/entity/entity.go` (`ldapMailAttr`)
- Create: `internal/web/service/portal/directory.go`
- Test: `internal/util/ldap/ldap_test.go`, `internal/web/service/portal/directory_test.go`, `internal/web/job/ldap_directory_test.go`

**Interfaces — Produces:**

- `ClientRecord.DirectoryManaged bool` (`json:"directoryManaged"`, колонка `directory_managed`, default `false`)
- `ClientRecord.DirectoryEmail string` (`json:"-"`, колонка `directory_email`, default `''`)
- `ldaputil.Config.MailAttr string`; `type ldaputil.User struct { Enabled bool; Mail string }`
- `ldaputil.FetchUsers(cfg Config) (map[string]User, error)` вместо `FetchVlessFlags`
- `ldaputil.usersFromEntries(cfg Config, entries []*ldap.Entry) map[string]User`
- `LdapSyncJob.FetchUsers func(ldaputil.Config) (map[string]ldaputil.User, error)`, `NewLdapSyncJob` ставит `ldaputil.FetchUsers`
- `(*portal.Service).MarkDirectory(mailByLogin map[string]string) error`
- `(*portal.Service).ClearDirectory(clientID int) error`
- `SettingService.GetLdapMailAttr() (string, error)`

- [ ] **Step 1: Тесты**

`ldap_test.go`:

```go
func TestUsersFromEntries(t *testing.T) {
	cfg := Config{UserAttr: "uid", MailAttr: "mail", FlagField: "vpn", TruthyVals: []string{"yes"}}
	got := usersFromEntries(cfg, []*ldap.Entry{
		ldap.NewEntry("cn=a", map[string][]string{"uid": {"ivanov"}, "mail": {"ivanov@corp.example"}, "vpn": {"yes"}}),
		ldap.NewEntry("cn=b", map[string][]string{"uid": {"petrov"}, "vpn": {"no"}}),
		ldap.NewEntry("cn=c", map[string][]string{"mail": {"nologin@corp.example"}, "vpn": {"yes"}}),
	})
	want := map[string]User{"ivanov": {Enabled: true, Mail: "ivanov@corp.example"}, "petrov": {}}
	if !maps.Equal(got, want) {
		t.Fatalf("users = %v, want %v", got, want)
	}
}
```

`directory_test.go` (использует `initPortalDB`, `addClient`, `setSetting` пакета):

```go
func TestMarkDirectory(t *testing.T) {
	initPortalDB(t)
	svc := New(&service.SettingService{})
	dir := addClient(t, "Ivanov", "")
	plain := addClient(t, "plain", "own-pass-1")
	mark := func(users map[string]string) {
		t.Helper()
		if err := svc.MarkDirectory(users); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id int, managed bool, mail string) {
		t.Helper()
		var rec model.ClientRecord
		database.GetDB().First(&rec, id)
		if rec.DirectoryManaged != managed || rec.DirectoryEmail != mail {
			t.Fatalf("%s: managed=%v mail=%q, want %v %q", rec.Email, rec.DirectoryManaged, rec.DirectoryEmail, managed, mail)
		}
	}
	mark(map[string]string{"ivanov": "ivanov@corp.example"})
	check(dir.Id, true, "ivanov@corp.example")
	check(plain.Id, false, "")

	mark(map[string]string{"someone": "x@corp.example"}) // left the directory: stays marked
	check(dir.Id, true, "ivanov@corp.example")
	if _, err := svc.IssueTemporaryPassword(dir.Id); err != nil {
		t.Fatal(err)
	}
	check(dir.Id, true, "ivanov@corp.example")

	mark(map[string]string{"ivanov": ""}) // the directory cleared the address
	check(dir.Id, true, "")
	if err := svc.ClearDirectory(dir.Id); err != nil {
		t.Fatal(err)
	}
	check(dir.Id, false, "")
}
```

Там же `TestAuthenticate_LDAPMarksDirectory`: `ldapEnable=true`, `LdapAuth` возвращает `true`; после `Authenticate` и возвращённая запись, и строка в базе имеют `DirectoryManaged == true`. Вход клиента со своим паролем признак не ставит.

`ldap_directory_test.go` (использует `initLdapJobDB`): `TestLdapSync_MarksExistingAndCreatedClients` — `ldapEnable=true`, `ldapAutoCreate=true`, один inbound в `ldapInboundTags`, существующий клиент `old.user`; `FetchUsers` возвращает `old.user` и `new.user`, у обоих `Enabled: true` и адреса. После `Run()` обе строки помечены и несут свои адреса. Второй случай: `ldapInboundTags` пуст — `old.user` всё равно помечен.

`TestDirectoryMarkSurvivesClientEdit` там же: помеченному клиенту меняют `LimitIP` через `ClientService.Update` тем же вызовом, что в `internal/web/controller/client.go`; признак и адрес на месте, `LimitIP` новый.

- [ ] **Step 2: Убедиться, что тесты красные**

Run: `go test ./internal/util/ldap ./internal/web/service/portal ./internal/web/job -run 'UsersFromEntries|MarkDirectory|MarksDirectory|LdapSync_Marks|DirectoryMark'`
Expected: FAIL, не определены `User`, `MarkDirectory`, `FetchUsers`.

- [ ] **Step 3: Реализация**

Колонки добавляет существующий `AutoMigrate`. `FetchUsers` запрашивает в поиске ещё `cfg.MailAttr`, пустой заменяет на `mail`. `MarkDirectory` сравнивает логины без учёта регистра, обновляет только изменившиеся строки и в одной транзакции. В `Run()` вызов идёт после `createClients` и не зависит от `resolvedTags`; ошибка пишется предупреждением и не прерывает синхронизацию. `GetLdapConfig` и конфигурация в `Run()` заполняют `MailAttr`. Настройка `ldapMailAttr` добавляется в `defaultValueMap` и `AllSetting` рядом с `ldapUserAttr`.

- [ ] **Step 4: Тесты зелёные**

Run: `go test ./internal/util/ldap ./internal/web/service/... ./internal/web/job ./internal/database/...`
Expected: PASS.

- [ ] **Step 5: Commit** — `feat(portal): mark clients that come from the directory`

---

### Task 2: Настройка и решение «ограничен»

**Files:**

- Modify: `internal/web/service/setting.go`, `internal/web/entity/entity.go` (`CheckValid`), `internal/web/service/portal/directory.go`, `hidden.go`, `internal/sub/portal_hidden.go`
- Test: `internal/web/service/portal/directory_test.go`, `internal/web/entity/check_valid_test.go`

**Interfaces:**

- Consumes: `ClientRecord.DirectoryManaged` (задача 1)
- Produces:
  - `AllSetting.PortalRestrictDirectory bool` (`json:"portalRestrictDirectory"`), `SettingService.GetPortalRestrictDirectory() (bool, error)`
  - `(*portal.Service).Restricted(rec *model.ClientRecord) (bool, error)`
  - `(*portal.Service).RestrictedSubID(subID string) (bool, error)` — `true`, если ограничен хотя бы один клиент с этим `sub_id`

- [ ] **Step 1: Тесты**

```go
func TestRestricted(t *testing.T) {
	for _, tc := range []struct {
		name              string
		directory, enabled  bool
		want              bool
	}{
		{"directory client, switch on", true, true, true},
		{"directory client, switch off", true, false, false},
		{"ordinary client, switch on", false, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initPortalDB(t)
			setSetting(t, "portalRestrictDirectory", fmt.Sprint(tc.enabled))
			rec := addClient(t, "user", "")
			if tc.directory {
				_ = New(&service.SettingService{}).MarkDirectory(map[string]string{"user": ""})
				database.GetDB().First(rec, rec.Id)
			}
			got, err := New(&service.SettingService{}).Restricted(rec)
			if err != nil || got != tc.want {
				t.Fatalf("Restricted = %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}
```

- `TestHiddenBySubID_RestrictedClient`: фикстура `newKeysFixture`, клиент скрыл ключ; с ограничением `HiddenBySubID` возвращает пустой набор, после выключения настройки — снова скрытый ключ.
- `check_valid_test.go`: `PortalRestrictDirectory: true, PortalEnabled: false` — ошибка `directory clients can only be restricted while the client portal is on`; оба `true` — без ошибки.

- [ ] **Step 2: Красные** — `go test ./internal/web/service/portal ./internal/web/entity -run 'Restricted|CheckValid'`, FAIL: нет `Restricted` и поля.

- [ ] **Step 3: Реализация**

`Restricted` не читает настройку для клиента без признака. `loadHiddenKeys` сейчас создаёт `&portal.Service{}` без `Settings`; заменить на `portal.New(&service.SettingService{})`. Ограничение действует на всю подписку: сосед по `subId` ограничен тоже, поэтому `HiddenBySubID` возвращает пустой набор для всех её клиентов.

- [ ] **Step 4: Зелёные** — `go test ./internal/web/service/... ./internal/web/entity ./internal/sub`, PASS.

- [ ] **Step 5: Commit** — `feat(portal): setting that restricts directory clients`

---

### Task 3: Публичные маршруты подписки

**Files:**

- Create: `internal/sub/directory.go`
- Modify: `internal/sub/controller.go` (`initRouter`)
- Test: `internal/sub/directory_test.go`

**Interfaces:**

- Consumes: `portal.Service.RestrictedSubID`
- Produces: `(*SUBController).denyRestricted(c *gin.Context)`; тестовый помощник `restrictClient(t *testing.T, email string)`: помечает клиента и включает `portalRestrictDirectory`

- [ ] **Step 1: Тест**

`TestRestrictedClient_PublicRoutesLookUnknown` на `newPortalEnv(t, true)`. Пути: `/sub/`, `/sub/%s/hwid-status`, `/json/`, `/clash/`, `/mihomo/` и старый Clash-путь (взять значения `subPath`, `subJsonPath`, `subClashPath`, `subMihomoPath`, `subClashLegacyPath`); для каждого GET и HEAD, с `?html=1`, `?format=info`, `?view=raw` и без параметров:

```go
before := env.do(portalReq{method: method, path: path("s1")})
restrictClient(t, "a.smirnova")
got, unknown := env.do(portalReq{method: method, path: path("s1")}), env.do(portalReq{method: method, path: path("no-such-sub")})
if got.Code != unknown.Code || got.Body.String() != unknown.Body.String() || !reflect.DeepEqual(got.Header(), unknown.Header()) {
	t.Fatalf("restricted = %d %v %q, unknown = %d %v %q", ...)
}
```

Чтобы тест не проходил вхолостую, для GET без параметров на `/sub/`, `/json/`, `/clash/` проверить `before.Code == 200`.

Отдельные случаи: обычный клиент при включённой настройке получает то же тело, что до неё; второй клиент без признака с тем же `sub_id` `s1` (вставить строку прямо в базу) не открывает ссылку.

- [ ] **Step 2: Красный** — `go test ./internal/sub -run RestrictedClient`, FAIL: 200 вместо 404.

- [ ] **Step 3: Реализация**

`denyRestricted` ставится первым обработчиком на все пять групп `initRouter`. Ограниченный клиент — `writeSubError(c, nil)` и `c.Abort()`; ошибка — `writeSubError(c, err)` и `c.Abort()`. Если неизвестный `subId` на каком-то пути отвечает иначе, привести ответ к нему, а не менять тест.

- [ ] **Step 4: Зелёный** — `go test ./internal/sub`, PASS.

- [ ] **Step 5: Commit** — `feat(sub): close subscription links of directory clients`

---

### Task 4: API кабинета

**Files:**

- Modify: `internal/sub/portal_controller.go`, `internal/sub/controller.go` (`serveRawBody`), `internal/sub/directory.go`
- Test: `internal/sub/directory_test.go`

**Interfaces:**

- Consumes: `portal.Service.Restricted`, `restrictClient`
- Produces: `PortalProfile.Restricted bool` (`json:"restricted"`); `dropTelegramLinks(entry string) string`; `serveRawBody(c *gin.Context, autoOnly bool)`

- [ ] **Step 1: Тесты**

`TestPortalSub_Restricted` (токен из `loginApp`, клиент ограничен; в базе есть ещё MTProto-inbound этого клиента с секретом):

| Запрос                                       | Ожидание                                                                          |
| -------------------------------------------- | --------------------------------------------------------------------------------- |
| `raw` без заголовка возможностей             | 403 `app_update_required`                                                         |
| `raw` с `X-We1ssConnect-Features: auto-only` | 200, `X-We1ssBoard-Policy: auto-only`, есть `vless://` и `trojan://`, нет `tg://` |
| то же, `format=json` и `format=clash`        | 403 `directory_restricted`                                                        |
| обычный клиент с заголовком                  | 200, нет `X-We1ssBoard-Policy`, есть `tg://`                                      |

Ещё один случай: `subProfileUrl` настроен как `https://vpn.example.com/sub/{{SUB_ID}}` — ни один заголовок и тело ответа ограниченному клиенту не содержат `s1`-ссылки `/sub/s1`.

`TestPortalMe_Restricted`: `restricted == true`, `subUrl == ""`, `keys` пуст, в теле ответа нет `/sub/s1`, `devices` содержит `Pixel 8`. `PUT /portal/api/hidden` → 403 `directory_restricted`, таблица `client_sub_hidden` не изменилась.

`TestDropTelegramLinks`: из `"vless://a\ntg://proxy?server=x\nhttps://t.me/webproxy?server=y\nhttps://t.me/proxy?server=z\ntrojan://b"` остаётся `"vless://a\ntrojan://b"`.

- [ ] **Step 2: Красные** — `go test ./internal/sub -run 'PortalSub_Restricted|PortalMe_Restricted|DropTelegramLinks'`, FAIL.

- [ ] **Step 3: Реализация**

Порядок в `subscription`: ограничение проверяется после `no_subscription` и до `enforceHwid`, чтобы отказ не занимал слот устройства. Сначала заголовок, затем формат. Заголовок возможностей — список через запятую, сравнение без учёта регистра. При `autoOnly` адрес профиля в `ApplyCommonHeaders` пустой. Публичный `/sub` вызывает `serveRawBody(c, false)`.

- [ ] **Step 4: Зелёные** — `go test ./internal/sub`, PASS.

- [ ] **Step 5: Commit** — `feat(portal): directory clients get an auto-only subscription`

---

### Task 5: Telegram-бот

**Files:**

- Modify: `internal/web/service/tgbot/tgbot_portal.go`, `tgbot_router.go` (ветка `splitClientLinkCallback`)
- Modify: 13 файлов `internal/web/translation/`
- Test: `internal/web/service/tgbot/tgbot_directory_test.go`

**Interfaces:**

- Consumes: `portal.Service.Restricted`, `ClientByEmail`, `PageURL(host string) string`
- Produces: `(t *Tgbot) refuseDirectoryLinks(chatID int64, email string) bool` — `true`, если сообщение об отказе отправлено
- Ключ `tgbot.messages.directoryNoLinks`:
  - en: `Your company account connects through the We1ssConnect app. Sign in there with your work login and password. Server: {{ .Url }}`
  - ru: `Корпоративный доступ работает через приложение We1ssConnect. Войдите в него с рабочим логином и паролем. Сервер: {{ .Url }}`

- [ ] **Step 1: Тест**

`TestDirectoryClientGetsNoLinks` на `newPortalBot`, клиент `ownerMail` ограничен. Для `client_sub_links`, `client_individual_links`, `client_qr_links` с `ownerMail`: отправлено ровно одно сообщение, в нём `We1ssConnect` и `/portal`, нет `sub-owned` и `://` протоколов ключей. Тот же запрос с `isAdmin = true` отдаёт `sub-owned`. Клиент без признака при включённой настройке получает `sub-owned`.

- [ ] **Step 2: Красный** — `go test ./internal/web/service/tgbot -run DirectoryClient`, FAIL: в сообщении есть `sub-owned`.

- [ ] **Step 3: Реализация**

Проверка стоит перед `switch action` для трёх действий со ссылками и только при `!isAdmin`. Хост для `PageURL` берётся из результата `buildSubscriptionURLs`, как в `clientSubLinks`. Если проверка вернула ошибку, бот отвечает `tgbot.answers.errorOperation` и ссылку не шлёт.

- [ ] **Step 4: Зелёный** — `go test ./internal/web/service/tgbot`, PASS.

- [ ] **Step 5: Commit** — `feat(tgbot): no subscription links for directory clients`

---

### Task 6: API панели

**Files:**

- Modify: `internal/web/entity/portal.go`, `internal/web/service/portal/admin.go` (`Access`), `internal/web/controller/client_portal.go`, `client.go`
- Modify: `frontend/src/pages/api-docs/endpoints.ts`; сгенерированные файлы, `docs/public/openapi.json`, `docs/content/docs/en/reference/api/*`
- Test: `internal/web/controller/client_portal_test.go`

**Interfaces — Produces:**

- `ClientPortalAccess.Directory bool` (`json:"directory" example:"true"`), `ClientPortalAccess.Restricted bool` (`json:"restricted" example:"false"`)
- `POST /panel/api/clients/directoryClear/:email`, ответ без `obj`, сообщение `pages.clients.portal.directoryCleared`

- [ ] **Step 1: Тест**

`TestClientDirectoryClear`: клиент `alice` помечен, настройка включена. `GET /portal/alice` даёт `directory: true, restricted: true`; `POST /directoryClear/alice` — `success: true`; повторный `GET` — оба `false`. Для неизвестного логина `success: false`.

- [ ] **Step 2: Красный** — `go test ./internal/web/controller -run DirectoryClear`, FAIL: нет полей и маршрута.

- [ ] **Step 3: Реализация** обработчика `directoryClear` по образцу `portalRevoke`; запись в `endpoints.ts`; затем `make gen`, копия `openapi.json`, `cd docs && pnpm gen:api`.

- [ ] **Step 4: Зелёный** — `go test ./internal/web/controller ./internal/web`, PASS (включая `TestRouteRegistryContract`).

- [ ] **Step 5: Commit** — `feat(clients): show and clear the directory mark`

---

### Task 7: Интерфейс

**Files:**

- Modify: `frontend/src/models/setting.ts`, `frontend/src/schemas/setting.ts`, `frontend/src/schemas/portal.ts`
- Modify: `frontend/src/pages/settings/SubscriptionGeneralTab.tsx`, `GeneralTab.tsx`
- Modify: `frontend/src/pages/portal/PortalProfile.tsx`, `portalErrors.ts`; create `PortalConnectApp.tsx`
- Modify: `frontend/src/pages/clients/ClientPortalSection.tsx`, `frontend/src/api/queries/useClientPortal.ts`
- Modify: 13 файлов `internal/web/translation/`
- Test: `frontend/src/test/portal-profile.test.tsx`, `client-portal-section.test.tsx`

**Interfaces:**

- Consumes: поля задач 2, 4, 6
- Produces: `PortalConnectApp({ server }: { server: string })`; `clearDirectory()` в `useClientPortalMutations`; `restricted: z.boolean().default(false)` в `PortalProfileSchema`

Тексты (en / ru), остальные 11 локалей переводятся по смыслу:

| Ключ                                         | en                                                                                                                                                                                               | ru                                                                                                                                                                                          |
| -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pages.settings.portalRestrictDirectory`     | Directory clients connect only through We1ssConnect                                                                                                                                              | Клиенты каталога подключаются только через We1ssConnect                                                                                                                                     |
| `pages.settings.portalRestrictDirectoryDesc` | Clients from LDAP lose the subscription link, QR codes and the key list. Hiddify, Incy, OpenWrt and older We1ssConnect versions stop getting their subscription. Other clients are not affected. | Клиенты из LDAP не видят ссылку подписки, QR-коды и список ключей. Hiddify, Incy, OpenWrt и старые версии We1ssConnect перестанут получать их подписку. Остальных клиентов это не касается. |
| `pages.settings.ldap.mailAttr`               | Email attribute                                                                                                                                                                                  | Атрибут почты                                                                                                                                                                               |
| `portal.connect.title`                       | Connect with We1ssConnect                                                                                                                                                                        | Подключение через We1ssConnect                                                                                                                                                              |
| `portal.connect.hint`                        | Install the app and sign in with your work login and password. The app picks the server itself.                                                                                                  | Установите приложение и войдите с рабочим логином и паролем. Сервер приложение выберет само.                                                                                                |
| `portal.connect.server`                      | Server address                                                                                                                                                                                   | Адрес сервера                                                                                                                                                                               |
| `portal.connect.download`                    | Download We1ssConnect                                                                                                                                                                            | Скачать We1ssConnect                                                                                                                                                                        |
| `pages.clients.portal.directory`             | From the directory                                                                                                                                                                               | Из каталога                                                                                                                                                                                 |
| `pages.clients.portal.directoryRestricted`   | This client's subscription link does not work: they connect only through We1ssConnect.                                                                                                           | Ссылка подписки этого клиента не работает: он подключается только через We1ssConnect.                                                                                                       |
| `pages.clients.portal.directoryClear`        | Remove the mark                                                                                                                                                                                  | Снять признак                                                                                                                                                                               |
| `pages.clients.portal.directoryClearConfirm` | If the login is still in LDAP, the next sync marks the client again. Remove the mark?                                                                                                            | Если логин ещё есть в LDAP, следующая синхронизация вернёт признак. Снять?                                                                                                                  |
| `pages.clients.portal.directoryCleared`      | The client is no longer marked as a directory client                                                                                                                                             | Признак «Из каталога» снят                                                                                                                                                                  |

- [ ] **Step 1: Тесты**

`portal-profile.test.tsx`: с `restricted: true, subUrl: '', keys: []` нет вкладок «ссылки» и «ключи», есть `portal.connect.title`, адрес `window.location.origin` и ссылка `https://github.com/WeIbSchatten/We1ssConnect/releases/latest`; вкладки устройств и безопасности на месте. С `restricted: false` вкладки прежние и карточки приложения нет.

`client-portal-section.test.tsx`: при `directory: true, restricted: true` видны метка и предупреждение; подтверждение «Снять признак» отправляет `POST /panel/api/clients/directoryClear/<email>`. При `directory: false` нет ни метки, ни кнопки.

- [ ] **Step 2: Красные** — `cd frontend && npx vitest run src/test/portal-profile.test.tsx src/test/client-portal-section.test.tsx`, FAIL.

- [ ] **Step 3: Реализация**

Переключатель ограничения — сразу под `portalEnabled`, при выключенном кабинете его можно только выключить; выключение кабинета его не сбрасывает, сохранение отклоняет `CheckValid`. Поле `ldapMailAttr` — под `ldapUserAttr`. Тип настроек и Zod-схемы получают оба поля.

- [ ] **Step 4: Зелёные** — `cd frontend && npm run typecheck && npm test`, PASS, включая `i18n-dead-keys`.

- [ ] **Step 5: Проверить в браузере** настройки, карточку клиента и `/portal` в светлой и тёмной темах и на ширине 375.

- [ ] **Step 6: Commit** — `feat(ui): directory clients in settings, portal and client card`

---

### Task 8: Документация и итоговая проверка

**Files:**

- Modify: `CHANGELOG.md`, `CHANGELOG.ru_RU.md` (`## [Unreleased]`)
- Modify: `docs/content/docs/{en,ru}/config/subscription.mdx`, `docs/content/docs/{en,ru}/config/clients.mdx`

- [ ] **Step 1:** Запись **Added** в обоих журналах: признак каталога, настройка, что именно закрывается, что по умолчанию выключено и что включать её можно после выхода We1ssConnect с режимом «только авто».
- [ ] **Step 2:** В `subscription.mdx` описать настройку и ограничения: сохранённые раньше ключи работают до смены учётных данных; сервер подписок на узле для клиентов каталога нужно выключить. В `clients.mdx` — признак и его снятие.
- [ ] **Step 3:** `make verify` и `make race` — без ошибок; `cd docs && pnpm build` — без ошибок.
- [ ] **Step 4:** Ручная проверка с LDAP-сервером в контейнере: синхронизация помечает клиента и сохраняет `mail`; при включённой настройке `/sub/<subId>` отвечает 404, `/portal` показывает карточку приложения; обычный клиент работает как раньше. Если Docker недоступен, записать проверку как невыполненную.
- [ ] **Step 5: Commit** — `docs(portal): directory clients`

Пуш, PR и слияние — только по слову владельца. Выпускать PR 1 отдельно можно: настройка выключена, пока админ её не включит.
