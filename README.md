# Lumen Bridge Relay

Небольшой relay для Lumen Bridge: агент на машине с LM Studio открывает исходящее
WebSocket-соединение, а relay на VPS мультиплексирует в него HTTP-запросы
приложения. Входящие порты дома не открываются, NAT и CGNAT не мешают.

```text
телефон/ПК                     VPS                         дом с LM Studio
Lumen Bridge ── HTTPS/SSE ──▶ nginx (TLS) ──▶ relay ◀── WSS ── agent
                                       :8787              ├─ 1234 LM Studio
                                                          ├─ 1235 мост
                                                          └─ 1236 плагин
```

Один публичный origin `/d/<device>/…` заменяет три локальных адреса:

| Путь | Куда |
|---|---|
| `/v1/*`, `/api/v1/*` | LM Studio `1234` |
| `/api/*` (кроме `/api/v1/*`) | плагин `1236` |
| `/health`, `/ps`, `/load`, `/unload`, `/estimate`, `/chat`, `/chat/*` | мост `1235` |

Порт `1237` (MCP) наружу не выносится: LM Studio вызывает плагин локально.

## Состояние

Реализовано: протокол кадров, relay, агент, маршрутизация, аутентификация,
flow control, SSE без буферизации, конфиги, nginx, systemd, режим relay в
приложении и опциональное E2E-шифрование.

Relay 0.3 добавляет SQLite, аккаунты, автоматическую привязку устройств и
веб-панель администратора. Старый `relay.json` с `devices` продолжает работать:
при первом запуске устройства импортируются в базу, их секреты и токены
хешируются, агенты и приложения не требуют перенастройки.

Ещё не сделано: пиннинг самоподписанного сертификата для варианта «IP без
домена» и вики панели.

## Быстрый старт 0.3

1. Создайте `relay.json` из `relay.example.json`. Укажите `public_url` и
   `admin_password` (или оставьте пустым — пароль будет сгенерирован и напечатан
   один раз).
2. Запустите relay. В stderr появятся адрес панели и пароль администратора:
   `LM Relay panel: https://lm.example.com/<random>/panel`.
3. Войдите в панель и создайте пользователя.
4. В Lumen Bridge: **Аккаунт relay → Подключить сервер**, скопируйте одноразовый
   код. На компьютере с LM Studio выполните привязку:

   ```bash
   lm-relay-agent enroll \
     --relay https://lm.example.com \
     --code K7M4-P9QX \
     --config ~/.config/lm-computer/relay-agent.json
   ```

   Код действует 10 минут и срабатывает один раз. Старый вариант
   `-username alice` остался как резервный: пароль спрашивается один раз и не
   сохраняется. Агент создаёт устройство, записывает `device_id` и `agent_secret`
   с правами `0600` и подключается сам. На Windows привязку и автозапуск делает
   `deploy\windows\install-agent.ps1` (см. раздел «Агент рядом с LM Studio»).
5. В Lumen Bridge: **Настройки → Аккаунт relay** → адрес, логин и пароль. Устройства
   появятся в списке серверов автоматически в смешанном режиме.

Владелец может открыть сервер другим клиентам через LM Computer-плагин:

```json
{ "relaySharing": ["alice", "bob"] }
```

`~/.config/lm-computer/config.json` читается relay-агентом и синхронизируется с
relay в течение ~10 секунд. Удаление из списка сразу отзывает доступ; профиль
скрывается в приложении, запись остаётся в панели.

Агент передаёт владельцу API-токен LM Studio, токен плагина и E2E-ключ. Они
попадают в профиль при синхронизации аккаунта. Общим клиентам токены не
передаются — для них используется relay.

Если LM Studio требует API-токен, передайте его агенту один раз:

```bash
lm-relay-agent enroll ... -lmstudio-token <токен>
```

Токен плагина и моста агенту не нужен: он читает
`~/.config/lm-computer/token.txt` и подставляет его локально.


## Репозитории

| Репозиторий | Что внутри |
|---|---|
| [Lumen-Bridge-CB](https://github.com/Lumen-Bridge/Lumen-Bridge-CB) | приложение, панель Colibri Control, документация |
| [Lumen-Bridge-App](https://github.com/Lumen-Bridge/Lumen-Bridge-App) | релизы APK, EXE и Linux |
| **Lumen-Bridge-Relay** | relay, агент, deploy-скрипты и их релизы |

Готовые бинарники relay и агента лежат в
[Releases](https://github.com/Lumen-Bridge/Lumen-Bridge-Relay/releases).

## Сборка

```bash
git clone https://github.com/Lumen-Bridge/Lumen-Bridge-Relay.git
cd Lumen-Bridge-Relay
go build ./cmd/relay ./cmd/agent
go test ./...
```

Бинарники появятся в текущем каталоге: `relay` и `agent` (`agent.exe` на
Windows).

## Секреты

В режиме аккаунтов секреты выдаёт relay:

- `agent_secret` создаётся при привязке, хешируется в SQLite и хранится только
  в `relay-agent.json` на компьютере с LM Studio;
- access-токен приложения выдаётся при входе и живёт 15 минут;
- refresh-токен хранится в защищённом хранилище телефона/ПК и обновляется
  автоматически.

`X-Relay-Token` — это access-токен relay. Это не токен LM Studio и не токен
плагина: они идут дальше в `Authorization` и проверяются конечными сервисами.
Агент подставляет токен плагина и моста локально, если приложение его не знает.

Для старых установок без аккаунтов можно по-прежнему задать два секрета вручную:

```bash
openssl rand -base64 32   # agent_secret
openssl rand -base64 32   # access_token
```

Они импортируются в базу при первом запуске и продолжают работать.

## Relay на VPS

1. Скопируйте `relay.example.json` в `relay.json`, вставьте секреты.
2. Ограничьте доступ: `chmod 600 relay.json`.
3. Запустите:

```bash
./relay -config relay.json
```

Или в Docker:

```bash
RELAY_UID=$(id -u) RELAY_GID=$(id -g) docker compose -f deploy/docker-compose.yml up -d --build
```

Relay слушает `127.0.0.1:8787`; наружу его публикует nginx.

### Обновление через скрипт

В репозитории есть безопасный деплой с бэкапом и откатом:

- `deploy/deploy-relay.ps1` — Windows;
- `deploy/deploy-relay.sh` — Linux/macOS;
- `deploy/remote-install.sh` — общий установщик на сервере.

Скрипт собирает `linux/amd64`, копирует бинарник, останавливает сервис, делает
бэкап бинарника и SQLite (`relay.db`, `-wal`, `-shm`), ставит новую версию,
запускает сервис и проверяет `/healthz`. При ошибке возвращает старый бинарник.

Windows:

```powershell
.\deploy\deploy-relay.ps1 `
  -Server 87.120.165.9 `
  -KeyPath ~\.ssh\shorkey_deploy
```

Linux/macOS:

```bash
deploy/deploy-relay.sh \
  --server 87.120.165.9 \
  --key ~/.ssh/shorkey_deploy
```

Полезные параметры: `--service`, `--remote-dir`, `--db`, `--backup-dir`,
`--health-url`, `--skip-build`, `--binary`. Пути и имя сервиса можно задать
переменными `LM_RELAY_*`. Скрипт не содержит ключей и паролей.

Ручной запуск из GitHub Actions: **Deploy Relay**. Нужен секрет
`VPS_SSH_KEY`; хост, пользователь, порт и health URL задаются при запуске.

## nginx и сертификат

```bash
certbot certonly --nginx -d lm.example.com
```

Скопируйте `deploy/nginx/lm-relay.conf` в `/etc/nginx/conf.d/`, замените
`lm.example.com`, выполните `nginx -t && systemctl reload nginx`.

Критичные директивы уже выставлены: `proxy_buffering off`,
`proxy_request_buffering off`, `proxy_read_timeout 1200s`, `gzip off`,
WebSocket upgrade для `/_tunnel`. Без них SSE обрывается через 60 секунд или
приходит рывками.

Если 443 занят, используйте отдельный порт (`listen 8443 ssl default_server`)
или поддомен.

Панель администратора проксируется отдельным `location /<panel_path>/` на
`127.0.0.1:8788`; для него отключён access log, чтобы секретный путь не попадал
в журналы. Значение `panel_path` должно совпадать с `relay.json`.

В панели есть обзор с состоянием агентов, поиск и фильтры по устройствам и
пользователям, карточки устройств (адреса, E2E-ключ, версия агента, история),
управление ролями и владельцами, список access/refresh/legacy-токенов с отзывом,
журнал с фильтрами и экспортом CSV, а также настройки relay. Статусы онлайн
обновляются каждые 15 секунд без перезагрузки страницы. Все изменения защищены
CSRF-токеном; панель не показывает пароли, токены и `agent_secret` повторно.

### Синхронизация чатов

Relay хранит зашифрованные версии чатов и вложений для устройств одного
аккаунта. Ключ аккаунта создаётся на первом устройстве и передаётся остальным
автоматически: устройство с ключом заворачивает его на X25519-ключ нового
устройства. Relay видит только метаданные и ciphertext.

API: `/api/sync/devices`, `/api/sync/key`, `/api/sync/changes`,
`/api/sync/blobs/{id}`, `/api/sync/status`. Все запросы требуют обычный
access-токен аккаунта. Лимиты задаются `sync_max_blob_bytes` и `sync_max_bytes`.

### IP без домена

Публичный сертификат на IP Let's Encrypt не выдаёт. Вариант — самоподписанный
сертификат с IP SAN:

```bash
openssl req -x509 -newkey rsa:2048 -nodes -days 3650 \
  -keyout /etc/nginx/tls/relay.key \
  -out    /etc/nginx/tls/relay.crt \
  -subj "/CN=lm-relay" \
  -addext "subjectAltName=IP:203.0.113.5"
```

Приложение должно доверять этому сертификату (поле «CA/отпечаток»); одного
системного хранилища на Android недостаточно. В агенте укажите `ca_file`, если
он ходит на relay по самоподписанному сертификату.

## Агент рядом с LM Studio

1. Скопируйте `agent.example.json` в `~/.config/lm-computer/relay-agent.json`,
   вставьте тот же `agent_secret` и `device_id`.
2. `chmod 600 ~/.config/lm-computer/relay-agent.json`.
3. Установите бинарник и unit:

```bash
install -m 0755 agent ~/.local/bin/lm-relay-agent
mkdir -p ~/.config/systemd/user
cp deploy/systemd/lm-relay-agent.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now lm-relay-agent
```

На Windows агент привязывается и ставится в автозапуск одной командой. Код
создаётся в приложении: **Аккаунт relay → Подключить сервер**.

```powershell
cd Lumen-Bridge-Relay
.\deploy\windows\install-agent.ps1 `
  -AgentPath .\agent.exe `
  -Relay https://lm.example.com `
  -Code K7M4-P9QX
```

Если код недоступен, можно привязать по логину; пароль скрипт спросит один раз
и передаст агенту через переменную окружения, а не через командную строку:

```powershell
.\deploy\windows\install-agent.ps1 `
  -AgentPath .\agent.exe `
  -Relay https://lm.example.com `
  -Username alice
```

Конфиг по умолчанию пишется в
`%USERPROFILE%\.config\lm-computer\relay-agent.json`. Скрипт создаёт задачу
Планировщика `LM Relay Agent`, запускает её и не требует прав администратора.
Чтобы обновить автозапуск поверх готового конфига, добавьте `-SkipEnroll`; чтобы
только зарегистрировать задачу без запуска — `-NoStart`. Удалить задачу:
`.\deploy\windows\uninstall-agent.ps1`. Задача работает в сеансе пользователя —
так же, как LM Studio. Подробнее: вики
[«Аккаунты relay»](https://github.com/Lumen-Bridge/Lumen-Bridge-CB/wiki/Accounts).

## Проверка

Быстрый smoke-тест через nginx/relay:

```bash
RELAY=https://lm.example.com TOKEN=...access_token... DEVICE=home-pc \
  bash smoke.sh
```

С `MODEL=...` скрипт дополнительно проверяет потоковый чат. Ручные запросы:

```bash
export RELAY=https://lm.example.com
export TOKEN=...access_token...

curl -sS -H "X-Relay-Token: $TOKEN" "$RELAY/d/home-pc/api/status"
curl -sS -H "X-Relay-Token: $TOKEN" "$RELAY/d/home-pc/health"
curl -sS -H "X-Relay-Token: $TOKEN" "$RELAY/d/home-pc/api/v1/models"
```

Чат:

```bash
curl -sS -N -H "X-Relay-Token: $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"model":"...","messages":[{"role":"user","content":"hi"}]}' \
  "$RELAY/d/home-pc/v1/chat/completions"
```

Ожидаемые коды: без токена — `401`, неизвестное устройство — `404`, агент
офлайн — `503` с `Retry-After`.

## Статус relay

```bash
curl -sS -H "X-Relay-Token: $TOKEN" \
  "$RELAY/d/home-pc/_relay/status"
```

```json
{
  "ok": true,
  "online": true,
  "streams": 2,
  "version": "0.2.0",
  "uptime_ms": 123456
}
```

Эндпоинт отвечает сам relay, без агента: при офлайне он возвращает
`online: false` и `streams: 0`, а не ошибку. Аутентификация — тот же
`X-Relay-Token`; неизвестное устройство — `404`.

В приложении: **Настройки → Диагностика → карточка «Relay»**. Она показывает
онлайн/офлайн, число активных потоков, версию relay и режим (`TLS` или `E2E`),
а кнопка «Обновить» опрашивает эндпоинт снова. Запрос намеренно идёт вне E2E:
relay всё равно видит только факт подключения устройства.

## Конфигурация relay

| Поле | По умолчанию | Смысл |
|---|---|---|
| `listen` | `127.0.0.1:8787` | адрес HTTP-фронта |
| `max_body_bytes` | 16 МиБ | лимит тела запроса |
| `response_timeout` | `5m` | ожидание заголовков от агента |
| `max_streams` | 64 | параллельные потоки на устройство |
| `rate_per_second` / `rate_burst` | 20 / 40 | лимит запросов на устройство |
| `db_path` | `relay.db` | SQLite: пользователи, устройства, токены, сессии панели |
| `panel_enabled` | `true` | включить веб-панель |
| `panel_listen` | `127.0.0.1:8788` | отдельный listener панели |
| `panel_path` | генерируется | секретный путь, например `/<random>/panel` |
| `public_url` | — | публичный HTTPS-origin для ссылок и редиректов |
| `cookie_secure` | по `public_url` | cookie панели только по HTTPS |
| `panel_session_hours` | 24 | срок сессии панели |
| `admin_user` / `admin_password` | `admin` / генерируется | первый администратор |
| `allow_enrollment` | `true` | разрешить автоматическую привязку устройств |
| `max_devices_per_user` | 5 | лимит устройств на аккаунт |
| `sync_max_blob_bytes` | 16 МиБ | максимальный размер зашифрованного вложения |
| `sync_max_bytes` | 1 ГиБ | общий лимит вложений синхронизации на аккаунт |
| `devices.<id>.agent_secret` | — | секрет агента, ≥16 байт |
| `devices.<id>.access_token` | — | токен приложения, ≥16 байт |
| `devices.<id>.services` | все | какие сервисы видны снаружи |

`devices` нужен только для импорта старых установок. После первого запуска
источник истины — SQLite. Панель слушает отдельный порт; nginx проксирует на
него секретный путь и отключает для него access log.

## Конфигурация агента

| Поле | Смысл |
|---|---|
| `relay_url` | `wss://…/_tunnel` |
| `device_id` | ключ устройства в базе relay |
| `agent_secret` | секрет, выданный при привязке |
| `instance_id` | стабильный ID установки для повторной привязки |
| `services` | локальные базовые URL сервисов |
| `plugin_token_file` | токен lm-computer для plugin/bridge (по умолчанию `~/.config/lm-computer/token.txt`) |
| `lmstudio_token` | необязательный API-токен LM Studio |
| `ca_file` | PEM корневого CA для самоподписанного relay |
| `identity_file` | ключ E2E; по умолчанию `~/.config/lm-computer/relay-identity.json` |
| `allow_shutdown` | разрешить `POST /api/shutdown` (по умолчанию нет) |

Агент принимает только `GET`, `HEAD`, `POST`, `PUT`, `PATCH`, `DELETE`,
`OPTIONS`, отклоняет абсолютные URL и `..`, а `shutdown` требует ещё и
заголовок `X-Relay-Confirm: shutdown`.

## E2E-шифрование

Без E2E relay видит пути, заголовки и тела запросов: он терминирует TLS и
маршрутизирует их. С E2E приложение и агент договариваются о ключе, а relay
пересылает только непрозрачные кадры `POST /d/<device>/_e2e`.

**Ключ агента.** При первом запуске агент создаёт
`~/.config/lm-computer/relay-identity.json` (X25519, режим `0600`). Публичный
ключ и отпечаток можно вывести без запуска:

```bash
lm-relay-agent -config ~/.config/lm-computer/relay-agent.json -print-identity
```

```text
public_key: <44 символа base64>
fingerprint: 0123 4567 89AB CDEF 0123 4567 89AB CDEF 0123 4567 89AB CDEF 0123 4567 89AB CDEF
```

**Приложение.** Настройки сервера → блок relay → «Сквозное шифрование (E2E)» →
вставьте `public_key`. Приложение покажет отпечаток: сверьте его с выводом
агента. Пока ключ не указан, E2E не включится.

**Как устроено.**

- Приложение генерирует одноразовый X25519-ключ на каждый запрос.
- Общий секрет считается с **закреплённым** ключом агента; relay не может
  подставить свой ключ, потому что приложение использует не его, а сохранённый.
- HKDF-SHA256 выводит два ключа AES-256-GCM: app→agent и agent→app.
- Каждый кадр шифруется со своим счётчиком; счётчик входит в AAD, поэтому
  перестановка, повтор и подмена кадра отклоняются.
- Агент расшифровывает тело запроса (до 16 МиБ) и только потом присылает
  внешний `200`. Так большая загрузка не пересекается с ответом.
- Первый ответ агента — подтверждение ключа. Если оно не расшифровывается,
  приложение пишет «не удалось проверить ключ устройства» и **не** откатывается
  на открытый режим.
- Relay видит только `/d/<device>/_e2e`, размеры кадров и тайминги.

**Ротация.** Удалите `relay-identity.json`, перезапустите агент, вставьте новый
`public_key` в приложении. Старый ключ после этого не принимается.

**Ограничения.** E2E защищает от компрометации VPS и хостера, но не скрывает сам
факт обмена с устройством. Заголовок `Authorization` и токен плагина передаются
внутри шифрования; relay их не видит.

## Безопасность

- Наружу открыты только 80/443 VPS. Домашняя сеть не слушает ничего нового.
- `access_token` в режиме полного доступа эквивалентен shell-доступу к машине:
  используйте 32+ байта и отдельное значение для каждого устройства.
- Пароли панели хранятся как Argon2id, токены и `agent_secret` — как SHA-256.
  Access-токен приложения живёт 15 минут, refresh-токен — 30 дней; отзыв
  устройства или аккаунта действует сразу.
- Истёкшие access-токены и отозванные refresh-токены удаляются автоматически:
  access — через 7 дней, refresh — через 30 дней. Активные токены не
  затрагиваются.
- Секретный путь панели — дополнительная защита, не замена паролю. Не пишите
  его в публичные логи; в nginx для панели стоит `access_log off`.
- Автоматическая привязка использует логин и пароль один раз. Пароль не
  сохраняется на компьютере; лимит устройств ограничивает злоупотребление.
- Relay не пишет пути, query, тела и токены: только устройство, сервис,
  статус, миллисекунды и размеры.
- TLS обязателен. E2E включается в профиле сервера и защищает содержимое от
  самого relay; правильный ключ агента обязателен, тихого отката нет.
- `X-Relay-Token` никогда не пересылается агенту; `Authorization` и токен
  плагина остаются для конечных сервисов.

## Ограничения

- Нет пиннинга самоподписанного сертификата для варианта «IP без домена» и
  веб-интерфейса.
- Один relay может обслуживать несколько устройств; у каждого свои секреты.
