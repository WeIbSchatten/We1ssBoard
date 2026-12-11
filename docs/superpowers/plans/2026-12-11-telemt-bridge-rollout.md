# Дев-сборка с telemt: установка на мост, проверка и откат

Сборка из ветки `claude/telemt-engine` (релиз `dev-latest`, канал **Dev** в панели). Версия
панели в ней — та же 1.11.1, но внутри есть переключатель движка MTProto и web-proxy на telemt
3.5.17. Существующая панель остаётся на старом движке (mtg-multi + tproxy-server), пока
переключатель не нажат; новая установка сразу работает на telemt.

Ниже `bridge.example.com`, `203.0.113.10` — примеры; подставьте адрес и домен моста.

## 0. Что нужно заранее

- Свободный порт **443/tcp** на мосту (`ss -tlnp | grep ':443 '` — пусто) и открытый в ufw
  (`ufw allow 443/tcp`).
- Домен для web-proxy с сертификатом, например выпущенный acme.sh:
  `/root/cert/bridge.example.com/fullchain.pem` и `privkey.pem`.
- Архив дев-сборки `we1ssboard-linux-amd64.tar.gz` из артефактов запуска GitHub Actions:

  ```powershell
  gh run download <id запуска> -R WeIbSchatten/We1ssBoard -n we1ssboard-linux-amd64
  scp we1ssboard-linux-amd64.tar.gz root@bridge.example.com:/root/
  ```

## 1. Бэкап и установка

На мосту:

```bash
systemctl stop we1ssboard
cp /etc/we1ssboard/we1ssboard.db /root/we1ssboard-before-telemt.db
tar czf /root/we1ssboard-1.11.1.tgz -C /usr/local we1ssboard
tar xzf /root/we1ssboard-linux-amd64.tar.gz -C /usr/local/
ls -la /usr/local/we1ssboard/bin/telemt-linux-amd64
systemctl start we1ssboard
journalctl -u we1ssboard --since "-2 min" --no-pager | tail -20
```

Панель и все входящие должны работать как раньше: движок ещё старый.

## 2. Включение telemt

Панель → **TG Web Proxy** → **Обзор** → карточка «Движок MTProto и web-proxy» →
**Перейти на telemt** → подтвердить.

Панель сама сделает бэкап базы в `/etc/we1ssboard/backups/telemt-switch-<время>.db` (путь
показан в карточке), остановит mtg-multi и службы tproxy-server/mtproxy/caddy (если работали) и
запустит telemt для каждого входящего MTProto. Клиенты MTProto переподключатся сами.

## 3. Настройка web-proxy

**Мост, где web-proxy на telemt уже настроен первой дев-сборкой.** После обновления панель
сама создаст входящий **TG Web Proxy** (порт 443) с прежними доменом, IP, сертификатом,
транспортом и маршрутом. Клиенты с личным профилем будут подключены к нему, секреты и ссылки
не меняются. Проверьте его в **Входящие**.

**Новая настройка.** **Входящие** → **Добавить** → протокол `tgwebproxy` (виден, только пока
работает telemt и такого входящего ещё нет), порт 443 подставится сам:

| Поле                 | Значение                                                       |
| -------------------- | -------------------------------------------------------------- |
| Публичное имя        | `bridge.example.com`                                           |
| Публичный IP         | `203.0.113.10`                                                 |
| Файл сертификата     | `/root/cert/bridge.example.com/fullchain.pem`                  |
| Файл закрытого ключа | `/root/cert/bridge.example.com/privkey.pem`                    |
| Транспорт            | HTTPS (работает на iOS)                                        |
| Базовый профиль      | пусто — панель создаст `default`                               |
| Маршрут через Xray   | включить и выбрать исходящий на узел, или оставить выключенным |

**Клиенты.** Откройте клиента → в списке входящих отметьте web-proxy → сохранить. Через пару
секунд у клиента появится свой профиль `fb:<email>`, а ссылка `tg://webproxy?...` — в его
подписке и на странице **TG Web Proxy → Профили**. Трафик, «онлайн» и лимиты клиента
работают как у MTProto.

**Публичный сайт** (то, что видит браузер на `https://bridge.example.com/`) — в
**Настройки → Публичный сайт**.

## 4. Приёмка

1. MTProto: Android, iOS и Telegram Desktop подключаются по **старым** ссылкам; в панели у
   клиентов растёт трафик и видно «онлайн».
2. Входящий MTProto с «Через Xray»: IP выхода в Telegram (или на `https://ifconfig.me` через
   этот же маршрут) — адрес исходящего, а не моста.
3. Web-proxy: Desktop, Android, iOS подключаются по ссылке клиента; браузер на
   `https://bridge.example.com/` видит публичный сайт со всеми стилями и шрифтами.
4. Web-proxy с маршрутом через исходящий: выход через выбранный исходящий.
5. У клиента web-proxy растёт трафик и видно «онлайн»; выключенный или истёкший клиент не
   подключается, после включения подключается по той же ссылке.
6. Откат уровня 1 (ниже) и повторное включение — всё снова работает.

Журнал: `journalctl -u we1ssboard -f | grep -i telemt`. Конфиги telemt —
`/etc/we1ssboard/telemt/*.toml`.

## 5. Откат

**Уровень 1 — переключатель.** Карточка движка → **Вернуть mtg-multi + tproxy-server**.
telemt останавливается, mtg-multi и службы web-proxy, которые работали до переключения,
запускаются снова.

**Уровень 2 — версия 1.11.1.** Старая версия не знает настроек telemt и работает на mtg:

```bash
systemctl stop we1ssboard
rm -rf /usr/local/we1ssboard
tar xzf /root/we1ssboard-1.11.1.tgz -C /usr/local/
systemctl start we1ssboard
```

**Уровень 3 — база.** Если что-то пошло не так с данными:

```bash
systemctl stop we1ssboard
cp /root/we1ssboard-before-telemt.db /etc/we1ssboard/we1ssboard.db
systemctl start we1ssboard
```

(или бэкап, который панель сделала при переключении, из `/etc/we1ssboard/backups/`).
Каталог `/etc/we1ssboard/telemt` после отката можно удалить — старая версия его не читает.
