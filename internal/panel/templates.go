package panel

import (
	"fmt"
	"html/template"
	"strings"
	"time"
)

const baseLayout = `<!doctype html>
<html lang="ru" data-base="{{.Base}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · LM Relay</title>
<style>
:root { color-scheme: dark; --bg:#0e1116; --card:#161b23; --card2:#1b212b; --line:#29303c; --text:#e9ebf2; --muted:#98a1b2; --accent:#7aa2ff; --accent2:#a78bfa; --ok:#4ade80; --warn:#fbbf24; --err:#f87171; }
* { box-sizing: border-box; }
body { margin:0; background:radial-gradient(1100px 500px at 80% -10%, rgba(122,162,255,.10), transparent 60%), var(--bg); color:var(--text); font:14px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; min-height:100vh; }
a { color:var(--accent); text-decoration:none; }
a:hover { text-decoration:underline; }
header { position:sticky; top:0; z-index:20; display:flex; flex-wrap:wrap; gap:14px; align-items:center; padding:12px 20px; background:rgba(22,27,35,.92); backdrop-filter:blur(10px); border-bottom:1px solid var(--line); }
header .brand { display:flex; align-items:center; gap:9px; font-weight:750; letter-spacing:.2px; color:var(--text); }
header .brand:hover { text-decoration:none; }
header .logo { width:10px; height:10px; border-radius:50%; background:var(--ok); box-shadow:0 0 12px rgba(74,222,128,.8); }
header nav { display:flex; gap:4px; flex-wrap:wrap; }
header nav a { color:var(--muted); padding:6px 10px; border-radius:8px; }
header nav a:hover { background:var(--card2); color:var(--text); text-decoration:none; }
header nav a.active { background:rgba(122,162,255,.14); color:var(--accent); }
header .spacer { flex:1; }
header .who { color:var(--muted); font-size:13px; }
header form { margin:0; }
header button { padding:6px 10px; }
main { width:min(1180px, 100% - 32px); margin:24px auto 48px; }
.page-head { display:flex; gap:16px; align-items:flex-start; justify-content:space-between; margin-bottom:18px; }
h1 { font-size:23px; line-height:1.2; margin:0; letter-spacing:-.2px; }
.subtitle { color:var(--muted); font-size:13px; margin-top:4px; }
h2 { font-size:15px; margin:0 0 12px; letter-spacing:.1px; }
h3 { font-size:13px; margin:18px 0 8px; color:var(--muted); text-transform:uppercase; letter-spacing:.6px; }
.card { background:linear-gradient(180deg, rgba(255,255,255,.015), transparent 60%), var(--card); border:1px solid var(--line); border-radius:14px; padding:16px; margin-bottom:16px; }
.cards { display:grid; grid-template-columns:repeat(auto-fit, minmax(150px, 1fr)); gap:12px; margin-bottom:16px; }
.cards .card { margin:0; }
.stat { font-size:27px; font-weight:750; line-height:1.1; margin-top:2px; }
.stat a { color:inherit; }
.muted { color:var(--muted); }
.mono { font-family:ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace; font-size:12.5px; }
.token-id { max-width:190px; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
.notice, .error { padding:10px 12px; border-radius:10px; margin-bottom:14px; white-space:pre-wrap; }
.notice { background:rgba(74,222,128,.10); border:1px solid rgba(74,222,128,.32); }
.error { background:rgba(248,113,113,.10); border:1px solid rgba(248,113,113,.34); }
.alerts { display:grid; gap:8px; }
.alert { display:flex; gap:10px; align-items:center; padding:9px 11px; background:rgba(251,191,36,.07); border:1px solid rgba(251,191,36,.25); border-radius:10px; }
.alert .dot { width:7px; height:7px; border-radius:50%; background:var(--warn); flex:0 0 auto; }
.table-wrap { width:100%; overflow-x:auto; }
table { width:100%; border-collapse:collapse; }
th, td { text-align:left; padding:10px 9px; border-bottom:1px solid var(--line); vertical-align:top; }
th { color:var(--muted); font-weight:650; font-size:11px; text-transform:uppercase; letter-spacing:.55px; white-space:nowrap; }
tr:last-child td { border-bottom:0; }
tbody tr:hover { background:rgba(255,255,255,.015); }
input, select, textarea, button, .button { font:inherit; }
input, select { background:#0b0e13; color:var(--text); border:1px solid var(--line); border-radius:9px; padding:8px 10px; min-width:0; }
input:focus, select:focus { outline:2px solid rgba(122,162,255,.35); border-color:var(--accent); }
label { display:grid; gap:5px; color:var(--muted); font-size:12px; }
button, .button { display:inline-flex; align-items:center; justify-content:center; gap:6px; cursor:pointer; border:1px solid var(--line); background:var(--card2); color:var(--text); border-radius:9px; padding:7px 11px; text-decoration:none; white-space:nowrap; }
button:hover, .button:hover { border-color:#3a4353; text-decoration:none; }
button.primary, .button.primary { background:linear-gradient(135deg, var(--accent), var(--accent2)); color:#0a0d14; border-color:transparent; font-weight:700; }
button.danger { color:var(--err); border-color:rgba(248,113,113,.35); background:rgba(248,113,113,.07); }
button.small, .button.small { padding:5px 9px; font-size:12.5px; }
[data-copy] { cursor:pointer; }
.copied { color:var(--ok) !important; }
.grid-form { display:grid; grid-template-columns:repeat(auto-fit, minmax(180px, 1fr)); gap:10px; align-items:end; }
.toolbar { display:flex; flex-wrap:wrap; gap:8px; align-items:end; margin-bottom:14px; }
.toolbar label { min-width:130px; }
.toolbar input[type=text], .toolbar input[type=date] { width:100%; }
.row-actions { display:flex; flex-wrap:wrap; gap:6px; align-items:center; }
.pill { display:inline-flex; align-items:center; gap:5px; padding:2px 9px; border-radius:999px; font-size:12px; white-space:nowrap; }
.pill.ok { background:rgba(74,222,128,.13); color:var(--ok); }
.pill.off { background:rgba(154,163,178,.13); color:var(--muted); }
.pill.err { background:rgba(248,113,113,.13); color:var(--err); }
.pill.warn { background:rgba(251,191,36,.13); color:var(--warn); }
.pill.admin { background:rgba(122,162,255,.15); color:var(--accent); }
.pill.kind { background:rgba(167,139,250,.13); color:var(--accent2); font-family:ui-monospace, Consolas, monospace; font-size:11.5px; }
.kv { display:grid; grid-template-columns:repeat(auto-fit, minmax(220px, 1fr)); gap:12px 22px; }
.kv .item .label { color:var(--muted); font-size:11.5px; text-transform:uppercase; letter-spacing:.5px; margin-bottom:3px; }
.kv .item .value { overflow-wrap:anywhere; }
.empty { color:var(--muted); padding:10px 0 2px; }
.pager { display:flex; gap:8px; align-items:center; justify-content:flex-end; margin-top:14px; color:var(--muted); font-size:12.5px; }
pre { white-space:pre-wrap; word-break:break-all; background:#0b0e13; border:1px solid var(--line); border-radius:11px; padding:13px; }
details summary { cursor:pointer; color:var(--muted); }
.section-head { display:flex; gap:10px; align-items:center; justify-content:space-between; margin-bottom:12px; }
.section-head h2 { margin:0; }
.split { display:grid; grid-template-columns:minmax(0, 2fr) minmax(260px, 1fr); gap:16px; align-items:start; }
.stack { display:grid; gap:16px; }
footer { text-align:center; color:var(--muted); font-size:12px; padding:18px; }
.pill-row { display:flex; flex-wrap:wrap; gap:6px; margin-top:6px; }
@media (max-width: 900px) { .split { grid-template-columns:1fr; } }
@media (max-width: 700px) {
  main { width:calc(100% - 20px); margin-top:16px; }
  header { padding:10px 12px; gap:8px; }
  header .who { display:none; }
  table.responsive thead { display:none; }
  table.responsive tr { display:block; border:1px solid var(--line); border-radius:11px; padding:10px 12px; margin-bottom:10px; background:rgba(255,255,255,.01); }
  table.responsive td { display:flex; justify-content:space-between; gap:14px; border:0; padding:4px 0; text-align:right; }
  table.responsive td::before { content:attr(data-label); color:var(--muted); text-align:left; flex:0 0 auto; }
  table.responsive td:last-child { padding-top:8px; }
  table.responsive td[data-label=""]::before { content:none; }
  .toolbar label { flex:1 1 150px; }
  .grid-form { grid-template-columns:1fr; }
}
</style>
</head>
<body>
{{if .User}}
<header>
  <a class="brand" href="{{.Base}}/"><span class="logo"></span>LM Relay</a>
  <nav>
    <a href="{{.Base}}/" {{if eq .Section "dashboard"}}class="active"{{end}}>Обзор</a>
    <a href="{{.Base}}/devices" {{if eq .Section "devices"}}class="active"{{end}}>Устройства</a>
    <a href="{{.Base}}/users" {{if eq .Section "users"}}class="active"{{end}}>Пользователи</a>
    <a href="{{.Base}}/tokens" {{if eq .Section "tokens"}}class="active"{{end}}>Токены</a>
    <a href="{{.Base}}/audit" {{if eq .Section "audit"}}class="active"{{end}}>Журнал</a>
    <a href="{{.Base}}/settings" {{if eq .Section "settings"}}class="active"{{end}}>Настройки</a>
  </nav>
  <div class="spacer"></div>
  <span class="who">{{.User.Username}}</span>
  <form method="post" action="{{.Base}}/logout">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <button type="submit">Выйти</button>
  </form>
</header>
{{end}}
<main>
  <div class="page-head">
    <div>
      <h1>{{.Title}}</h1>
      {{if .Subtitle}}<div class="subtitle">{{.Subtitle}}</div>{{end}}
    </div>
  </div>
  {{if .Notice}}<div class="notice">{{.Notice}}</div>{{end}}
  {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  {{template "content" .}}
</main>
<footer>lm-relay {{.Version}}</footer>
{{if .User}}<script src="{{.Base}}/assets/app.js" defer></script>{{end}}
</body>
</html>`

const deviceStatus = `{{define "device_status"}}{{if eq .Status "revoked"}}<span class="pill err">отозвано</span>{{else if eq .Status "online"}}<span class="pill ok js-device-status" data-status-device="{{.ID}}">онлайн · {{.Streams}}</span>{{else}}<span class="pill off js-device-status" data-status-device="{{.ID}}">офлайн</span>{{end}}{{end}}`

const tokenStatus = `{{define "token_status"}}{{if eq .Status "revoked"}}<span class="pill err">отозван</span>{{else if eq .Status "expired"}}<span class="pill warn">истёк</span>{{else}}<span class="pill ok">активен</span>{{end}}{{end}}`

const deviceTable = `{{define "device_table"}}
{{if .Devices}}
<div class="table-wrap">
<table class="responsive">
  <thead><tr><th>Устройство</th><th>Владелец</th><th>Статус</th><th>Локальный адрес</th><th>Агент</th><th></th></tr></thead>
  <tbody>
  {{range .Devices}}
    <tr>
      <td data-label="Устройство"><a href="{{$.Base}}/devices/{{.ID}}"><strong>{{.Name}}</strong></a><div class="mono muted">{{.ID}}</div></td>
      <td data-label="Владелец"><a href="{{$.Base}}/users/{{.UserID}}">{{.Username}}</a></td>
      <td data-label="Статус">{{template "device_status" .}}</td>
      <td data-label="Адрес" class="mono">{{if .LocalLMStudio}}{{.LocalLMStudio}}{{else}}<span class="muted">—</span>{{end}}</td>
      <td data-label="Агент"><span class="mono">{{if .AgentVersion}}{{.AgentVersion}}{{else}}—{{end}}</span><div class="muted">{{rel .LastSeenAt}}</div></td>
      <td data-label=""><a class="button small" href="{{$.Base}}/devices/{{.ID}}">Открыть</a></td>
    </tr>
  {{end}}
  </tbody>
</table>
</div>
{{else}}<div class="empty">Устройств пока нет. Пользователь подключает компьютер командой <span class="mono">lm-relay-agent enroll</span>.</div>{{end}}
{{end}}`

const userTable = `{{define "user_table"}}
{{if .Users}}
<div class="table-wrap">
<table class="responsive">
  <thead><tr><th>Логин</th><th>Роль</th><th>Статус</th><th>Устройства</th><th>Токены</th><th>Последний вход</th><th></th></tr></thead>
  <tbody>
  {{range .Users}}
    <tr>
      <td data-label="Логин"><a href="{{$.Base}}/users/{{.ID}}"><strong>{{.Username}}</strong></a></td>
      <td data-label="Роль">{{if .IsAdmin}}<span class="pill admin">admin</span>{{else}}<span class="pill off">user</span>{{end}}</td>
      <td data-label="Статус">{{if .Disabled}}<span class="pill err">выключен</span>{{else}}<span class="pill ok">активен</span>{{end}}</td>
      <td data-label="Устройства">{{.Devices}}{{if .Online}} <span class="muted">({{.Online}} онлайн)</span>{{end}}</td>
      <td data-label="Токены">{{.Tokens}}</td>
      <td data-label="Последний вход" class="muted">{{rel .LastLoginAt}}</td>
      <td data-label=""><a class="button small" href="{{$.Base}}/users/{{.ID}}">Открыть</a></td>
    </tr>
  {{end}}
  </tbody>
</table>
</div>
{{else}}<div class="empty">Пользователей нет.</div>{{end}}
{{end}}`

const tokenTable = `{{define "token_table"}}
{{if .Tokens}}
<div class="table-wrap">
<table class="responsive">
  <thead><tr><th>Тип</th><th>Пользователь</th><th>Устройство</th><th>Создан</th><th>Истекает</th><th>Использован</th><th>Статус</th><th></th></tr></thead>
  <tbody>
  {{range .Tokens}}
    <tr>
      <td data-label="Тип"><span class="pill kind">{{kind .Kind}}</span><div class="mono muted token-id" title="{{.ID}}">{{.ID}}</div></td>
      <td data-label="Пользователь"><a href="{{$.Base}}/users/{{.UserID}}">{{.Username}}</a></td>
      <td data-label="Устройство">{{if .DeviceID}}<a href="{{$.Base}}/devices/{{.DeviceID}}">{{if .DeviceName}}{{.DeviceName}}{{else}}{{.DeviceID}}{{end}}</a>{{else}}<span class="muted">—</span>{{end}}</td>
      <td data-label="Создан" class="muted">{{ts .CreatedAt}}</td>
      <td data-label="Истекает">{{if .ExpiresAt}}{{ts .ExpiresAt}}{{else}}<span class="muted">бессрочно</span>{{end}}</td>
      <td data-label="Использован" class="muted">{{rel .LastUsedAt}}</td>
      <td data-label="Статус">{{template "token_status" .}}</td>
      <td data-label="">
        {{if ne .Status "revoked"}}
        <form method="post" action="{{$.Base}}/tokens/revoke" data-confirm="Отозвать этот токен? Приложение потеряет доступ.">
          <input type="hidden" name="csrf" value="{{$.CSRF}}">
          <input type="hidden" name="id" value="{{.ID}}">
          <button class="danger small" type="submit">Отозвать</button>
        </form>
        {{end}}
      </td>
    </tr>
  {{end}}
  </tbody>
</table>
</div>
{{else}}<div class="empty">Токенов по этому фильтру нет.</div>{{end}}
{{end}}`

const auditTable = `{{define "audit_table"}}
{{if .Audit}}
<div class="table-wrap">
<table class="responsive">
  <thead><tr><th>Время</th><th>Пользователь</th><th>Действие</th><th>Объект</th><th>IP</th></tr></thead>
  <tbody>
  {{range .Audit}}
    <tr>
      <td data-label="Время" class="muted">{{ts .TS}}</td>
      <td data-label="Пользователь">{{if .Username}}{{.Username}}{{else}}<span class="muted">система</span>{{end}}</td>
      <td data-label="Действие" title="{{.Action}}">{{action .Action}}</td>
      <td data-label="Объект" class="mono">{{if .Target}}{{.Target}}{{else}}<span class="muted">—</span>{{end}}</td>
      <td data-label="IP" class="mono muted">{{.IP}}</td>
    </tr>
  {{end}}
  </tbody>
</table>
</div>
{{else}}<div class="empty">Записей пока нет.</div>{{end}}
{{end}}`

const pager = `{{define "pager"}}
{{if .Total}}
<div class="pager">
  <span>Всего: {{.Total}}</span>
  {{if .PrevHref}}<a class="button small" href="{{.PrevHref}}">← Назад</a>{{end}}
  {{if .NextHref}}<a class="button small" href="{{.NextHref}}">Вперёд →</a>{{end}}
</div>
{{end}}
{{end}}`

const dashboardPage = `{{define "content"}}
<div class="cards">
  <div class="card"><div class="muted">Пользователи</div><div class="stat">{{.Stats.Users}}</div><a class="muted" href="{{.Base}}/users">Управлять</a></div>
  <div class="card"><div class="muted">Устройства</div><div class="stat" data-stat="devices">{{.Stats.Devices}}</div><a class="muted" href="{{.Base}}/devices">Все устройства</a></div>
  <div class="card"><div class="muted">Онлайн</div><div class="stat" data-stat="online">{{.Stats.Online}}</div><span class="muted">агентов подключено</span></div>
  <div class="card"><div class="muted">Потоки</div><div class="stat" data-stat="streams">{{.Stats.Streams}}</div><span class="muted">активных запросов</span></div>
  <div class="card"><div class="muted">Активные токены</div><div class="stat">{{.Stats.Tokens}}</div><a class="muted" href="{{.Base}}/tokens?state=active">Открыть</a></div>
  <div class="card"><div class="muted">События за сутки</div><div class="stat">{{.Stats.EventsToday}}</div><a class="muted" href="{{.Base}}/audit">Журнал</a></div>
</div>
{{if .Alerts}}
<div class="card">
  <h2>Требует внимания</h2>
  <div class="alerts">
  {{range .Alerts}}
    <div class="alert"><span class="dot"></span><span>{{.Text}}</span><a class="button small" href="{{.Href}}">Перейти</a></div>
  {{end}}
  </div>
</div>
{{end}}
<div class="card">
  <div class="section-head"><h2>Устройства</h2><a class="button small" href="{{.Base}}/devices">Все устройства</a></div>
  {{template "device_table" .}}
</div>
<div class="card">
  <div class="section-head"><h2>Последние действия</h2><a class="button small" href="{{.Base}}/audit">Весь журнал</a></div>
  {{template "audit_table" .}}
</div>
{{end}}`

const usersPage = `{{define "content"}}
<div class="card">
  <h2>Новый пользователь</h2>
  <form method="post" action="{{.Base}}/users/create" class="grid-form">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <label>Логин<input type="text" name="username" required minlength="3" autocomplete="off" placeholder="например, alex"></label>
    <label>Пароль (пусто — сгенерировать)<input type="text" name="password" autocomplete="new-password" minlength="8" placeholder="минимум 8 символов"></label>
    <label>Роль<select name="role"><option value="user">user</option><option value="admin">admin</option></select></label>
    <button class="primary" type="submit">Создать</button>
  </form>
</div>
<div class="card">
  <div class="section-head"><h2>Все пользователи</h2></div>
  {{template "user_table" .}}
</div>
{{end}}`

const userPage = `{{define "content"}}
{{with .UserDetail}}
<div class="card">
  <div class="section-head">
    <div>
      <h2 style="font-size:19px">{{.Username}}</h2>
      <div class="pill-row">
        {{if .IsAdmin}}<span class="pill admin">admin</span>{{else}}<span class="pill off">user</span>{{end}}
        {{if .Disabled}}<span class="pill err">выключен</span>{{else}}<span class="pill ok">активен</span>{{end}}
      </div>
    </div>
    <a class="button small" href="{{$.Base}}/users">← К списку</a>
  </div>
  <div class="kv">
    <div class="item"><div class="label">ID</div><div class="value mono">{{.ID}}</div></div>
    <div class="item"><div class="label">Создан</div><div class="value">{{ts .CreatedAt}}</div></div>
    <div class="item"><div class="label">Последний вход</div><div class="value">{{rel .LastLoginAt}}</div></div>
    <div class="item"><div class="label">Устройства</div><div class="value">{{.Devices}}{{if .Online}} · {{.Online}} онлайн{{end}}</div></div>
    <div class="item"><div class="label">Активные токены</div><div class="value">{{.Tokens}}</div></div>
  </div>
</div>
<div class="card">
  <h2>Действия</h2>
  <div class="row-actions">
    <form method="post" action="{{$.Base}}/users/role" class="row-actions">
      <input type="hidden" name="csrf" value="{{$.CSRF}}">
      <input type="hidden" name="id" value="{{.ID}}">
      <select name="role">
        <option value="user" {{if not .IsAdmin}}selected{{end}}>user</option>
        <option value="admin" {{if .IsAdmin}}selected{{end}}>admin</option>
      </select>
      <button type="submit">Сменить роль</button>
    </form>
    {{if ne .ID $.User.ID}}
    <form method="post" action="{{$.Base}}/users/toggle" {{if not .Disabled}}data-confirm="Выключить пользователя? Его токены перестанут работать."{{end}}>
      <input type="hidden" name="csrf" value="{{$.CSRF}}">
      <input type="hidden" name="id" value="{{.ID}}">
      <input type="hidden" name="disabled" value="{{if .Disabled}}0{{else}}1{{end}}">
      <button type="submit">{{if .Disabled}}Включить{{else}}Выключить{{end}}</button>
    </form>
    {{end}}
    <form method="post" action="{{$.Base}}/users/password" data-confirm="Выпустить новый пароль? Старый перестанет работать.">
      <input type="hidden" name="csrf" value="{{$.CSRF}}">
      <input type="hidden" name="id" value="{{.ID}}">
      <button type="submit">Новый пароль</button>
    </form>
    <form method="post" action="{{$.Base}}/users/tokens/revoke" data-confirm="Отозвать все токены пользователя? Приложение потребует повторный вход.">
      <input type="hidden" name="csrf" value="{{$.CSRF}}">
      <input type="hidden" name="id" value="{{.ID}}">
      <button class="danger" type="submit">Отозвать все токены</button>
    </form>
  </div>
  {{if and .IsAdmin (le $.ActiveAdmins 1)}}<p class="muted" style="margin:10px 0 0">Это последний активный администратор — снять роль нельзя.</p>{{end}}
</div>
{{end}}
<div class="card">
  <h2>Устройства</h2>
  {{if .UserDevices}}
  <div class="table-wrap">
  <table class="responsive">
    <thead><tr><th>Устройство</th><th>Статус</th><th>Адрес</th><th>Агент</th><th></th></tr></thead>
    <tbody>
    {{range .UserDevices}}
      <tr>
        <td data-label="Устройство"><a href="{{$.Base}}/devices/{{.ID}}"><strong>{{.Name}}</strong></a><div class="mono muted">{{.ID}}</div></td>
        <td data-label="Статус">{{template "device_status" .}}</td>
        <td data-label="Адрес" class="mono">{{if .LocalLMStudio}}{{.LocalLMStudio}}{{else}}<span class="muted">—</span>{{end}}</td>
        <td data-label="Агент"><span class="mono">{{if .AgentVersion}}{{.AgentVersion}}{{else}}—{{end}}</span><div class="muted">{{rel .LastSeenAt}}</div></td>
        <td data-label=""><a class="button small" href="{{$.Base}}/devices/{{.ID}}">Открыть</a></td>
      </tr>
    {{end}}
    </tbody>
  </table>
  </div>
  {{else}}<div class="empty">У пользователя пока нет устройств.</div>{{end}}
</div>
<div class="card">
  <div class="section-head"><h2>Токены</h2><a class="button small" href="{{.Base}}/tokens?user={{if .UserDetail}}{{.UserDetail.ID}}{{end}}">Все токены</a></div>
  {{template "token_table" .}}
</div>
<div class="card">
  <h2>Действия пользователя</h2>
  {{template "audit_table" .}}
</div>
{{end}}`

const devicesPage = `{{define "content"}}
<div class="card">
  <form method="get" action="{{.Base}}/devices" class="toolbar">
    <label>Поиск<input type="text" name="q" value="{{.Query}}" placeholder="имя, ID, адрес, владелец"></label>
    <label>Статус
      <select name="status">
        <option value="all" {{if or (eq .Status "") (eq .Status "all")}}selected{{end}}>все</option>
        <option value="online" {{if eq .Status "online"}}selected{{end}}>онлайн</option>
        <option value="offline" {{if eq .Status "offline"}}selected{{end}}>офлайн</option>
        <option value="revoked" {{if eq .Status "revoked"}}selected{{end}}>отозванные</option>
      </select>
    </label>
    <label>Владелец
      <select name="owner">
        <option value="">все</option>
        {{range .Owners}}<option value="{{.ID}}" {{if eq .ID $.Owner}}selected{{end}}>{{.Username}}</option>{{end}}
      </select>
    </label>
    <button class="primary" type="submit">Показать</button>
    <a class="button" href="{{.Base}}/devices">Сбросить</a>
  </form>
  {{template "device_table" .}}
</div>
{{end}}`

const devicePage = `{{define "content"}}
{{with .Device}}
<div class="card">
  <div class="section-head">
    <div>
      <h2 style="font-size:19px">{{.Name}}</h2>
      <div class="pill-row">{{template "device_status" .}}</div>
    </div>
    <a class="button small" href="{{$.Base}}/devices">← К устройствам</a>
  </div>
  <div class="kv">
    <div class="item"><div class="label">ID</div><div class="value mono"><span data-copy="{{.ID}}" title="Копировать">{{.ID}}</span></div></div>
    <div class="item"><div class="label">Владелец</div><div class="value"><a href="{{$.Base}}/users/{{.UserID}}">{{.Username}}</a></div></div>
    <div class="item"><div class="label">Версия агента</div><div class="value mono">{{if .AgentVersion}}{{.AgentVersion}}{{else}}—{{end}}</div></div>
    <div class="item"><div class="label">Instance ID</div><div class="value mono">{{if .InstanceID}}{{.InstanceID}}{{else}}—{{end}}</div></div>
    <div class="item"><div class="label">Последняя связь</div><div class="value">{{rel .LastSeenAt}}</div></div>
    <div class="item"><div class="label">Создано</div><div class="value">{{ts .CreatedAt}}</div></div>
    {{if .RevokedAt}}<div class="item"><div class="label">Отозвано</div><div class="value">{{ts .RevokedAt}}</div></div>{{end}}
  </div>
  <h3>Сервисы</h3>
  <div class="pill-row">{{if .Services}}{{range .Services}}<span class="pill off">{{.}}</span>{{end}}{{else}}<span class="muted">не сообщались</span>{{end}}</div>
</div>
<div class="split">
  <div class="stack">
    <div class="card">
      <h2>Локальные адреса</h2>
      {{if or .LocalLMStudio .LocalBridge .LocalPlugin}}
      <div class="kv">
        {{if .LocalLMStudio}}<div class="item"><div class="label">LM Studio</div><div class="value mono" data-copy="{{.LocalLMStudio}}" title="Копировать">{{.LocalLMStudio}}</div></div>{{end}}
        {{if .LocalBridge}}<div class="item"><div class="label">Мост</div><div class="value mono" data-copy="{{.LocalBridge}}" title="Копировать">{{.LocalBridge}}</div></div>{{end}}
        {{if .LocalPlugin}}<div class="item"><div class="label">Плагин</div><div class="value mono" data-copy="{{.LocalPlugin}}" title="Копировать">{{.LocalPlugin}}</div></div>{{end}}
      </div>
      {{else}}<div class="empty">Агент ещё не сообщал адреса.</div>{{end}}
      <h3>E2E-ключ</h3>
      {{if .E2EPublicKey}}<div class="mono" data-copy="{{.E2EPublicKey}}" title="Копировать">{{.E2EPublicKey}}</div>{{else}}<div class="empty">Ключ появится после подключения агента 0.3+.</div>{{end}}
    </div>
    <div class="card">
      <h2>Доступ</h2>
      <div class="kv">
        <div class="item"><div class="label">Владелец</div><div class="value"><a href="{{$.Base}}/users/{{.UserID}}">{{.Username}}</a></div></div>
      </div>
      <h3>Дополнительные клиенты</h3>
      {{if $.Shares}}
      <div class="table-wrap">
      <table>
        <thead><tr><th>Клиент</th><th>Добавлен</th><th>Статус</th></tr></thead>
        <tbody>
        {{range $.Shares}}
          <tr>
            <td><a href="{{$.Base}}/users/{{.UserID}}">{{.Username}}</a></td>
            <td class="muted">{{ts .CreatedAt}}</td>
            <td>{{if .Active}}<span class="pill ok">активен</span>{{else}}<span class="pill err">отозван {{ts .RevokedAt}}</span>{{end}}</td>
          </tr>
        {{end}}
        </tbody>
      </table>
      </div>
      {{else}}<div class="empty">Сервер доступен только владельцу.</div>{{end}}
    </div>
    <div class="card">
      <div class="section-head"><h2>Токены устройства</h2>
        {{if $.Tokens}}<form method="post" action="{{$.Base}}/devices/tokens/revoke" data-confirm="Отозвать все токены устройства?"><input type="hidden" name="csrf" value="{{$.CSRF}}"><input type="hidden" name="id" value="{{.ID}}"><button class="danger small" type="submit">Отозвать все</button></form>{{end}}
      </div>
      {{template "token_table" $}}
    </div>
    <div class="card">
      <h2>История устройства</h2>
      {{template "audit_table" $}}
    </div>
  </div>
  <div class="stack">
    <div class="card">
      <h2>Управление</h2>
      <form method="post" action="{{$.Base}}/devices/rename" class="grid-form">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="id" value="{{.ID}}">
        <label>Имя устройства<input type="text" name="name" value="{{.Name}}" required></label>
        <button type="submit">Сохранить имя</button>
      </form>
      <h3>Владелец</h3>
      <form method="post" action="{{$.Base}}/devices/owner" class="row-actions">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="id" value="{{.ID}}">
        <select name="user">
          {{range $.Owners}}<option value="{{.ID}}" {{if eq .ID $.DeviceUser.ID}}selected{{end}}>{{.Username}}</option>{{end}}
        </select>
        <button type="submit">Сменить</button>
      </form>
      <h3>Секрет агента</h3>
      <form method="post" action="{{$.Base}}/devices/rotate" data-confirm="Перевыпустить секрет? Старый агент перестанет подключаться.">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="id" value="{{.ID}}">
        <button type="submit">Новый секрет и конфиг</button>
      </form>
      <h3>Опасная зона</h3>
      {{if .Revoked}}
      <form method="post" action="{{$.Base}}/devices/delete" data-confirm="Удалить отозванное устройство навсегда? Токены тоже будут удалены.">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="id" value="{{.ID}}">
        <button class="danger" type="submit">Удалить устройство</button>
      </form>
      {{else}}
      <form method="post" action="{{$.Base}}/devices/revoke" data-confirm="Отозвать устройство и все его токены? Агент отключится.">
        <input type="hidden" name="csrf" value="{{$.CSRF}}">
        <input type="hidden" name="id" value="{{.ID}}">
        <button class="danger" type="submit">Отозвать устройство</button>
      </form>
      {{end}}
    </div>
  </div>
</div>
{{end}}
{{end}}`

const tokensPage = `{{define "content"}}
<div class="card">
  <form method="get" action="{{.Base}}/tokens" class="toolbar">
    <label>Поиск<input type="text" name="q" value="{{.Query}}" placeholder="ID, пользователь, устройство"></label>
    <label>Пользователь
      <select name="user">
        <option value="">все</option>
        {{range .Users}}<option value="{{.ID}}" {{if eq .ID $.Owner}}selected{{end}}>{{.Username}}</option>{{end}}
      </select>
    </label>
    <label>Тип
      <select name="kind">
        <option value="">все</option>
        <option value="access" {{if eq .Kind "access"}}selected{{end}}>access</option>
        <option value="refresh" {{if eq .Kind "refresh"}}selected{{end}}>refresh</option>
        <option value="legacy" {{if eq .Kind "legacy"}}selected{{end}}>legacy</option>
      </select>
    </label>
    <label>Состояние
      <select name="state">
        <option value="">все</option>
        <option value="active" {{if eq .TokenState "active"}}selected{{end}}>активные</option>
        <option value="expired" {{if eq .TokenState "expired"}}selected{{end}}>истёкшие</option>
        <option value="revoked" {{if eq .TokenState "revoked"}}selected{{end}}>отозванные</option>
      </select>
    </label>
    <button class="primary" type="submit">Показать</button>
    <a class="button" href="{{.Base}}/tokens">Сбросить</a>
  </form>
  {{template "token_table" .}}
  {{template "pager" .}}
</div>
{{end}}`

const auditPage = `{{define "content"}}
<div class="card">
  <form method="get" action="{{.Base}}/audit" class="toolbar">
    <label>Поиск<input type="text" name="q" value="{{.Query}}" placeholder="логин, объект, IP"></label>
    <label>Действие
      <select name="action">
        <option value="">все</option>
        {{range .Actions}}<option value="{{.}}" {{if eq . $.AuditAction}}selected{{end}}>{{action .}}</option>{{end}}
      </select>
    </label>
    <label>Пользователь
      <select name="user">
        <option value="">все</option>
        {{range .Users}}<option value="{{.ID}}" {{if eq .ID $.Owner}}selected{{end}}>{{.Username}}</option>{{end}}
      </select>
    </label>
    <label>С даты<input type="date" name="from" value="{{.From}}"></label>
    <label>По дату<input type="date" name="to" value="{{.To}}"></label>
    <button class="primary" type="submit">Показать</button>
    <a class="button" href="{{.Base}}/audit">Сбросить</a>
    <a class="button" href="{{.Base}}/audit.csv{{if .QueryString}}?{{.QueryString}}{{end}}">CSV</a>
  </form>
  {{template "audit_table" .}}
  {{template "pager" .}}
</div>
{{end}}`

const settingsPage = `{{define "content"}}
<div class="split">
  <div class="stack">
    <div class="card">
      <h2>Relay</h2>
      <div class="kv">
        <div class="item"><div class="label">Версия</div><div class="value mono">{{.Version}}</div></div>
        <div class="item"><div class="label">Uptime</div><div class="value">{{.Uptime}}</div></div>
        <div class="item"><div class="label">Запущен</div><div class="value">{{ts (.StartedAt.UnixMilli)}}</div></div>
        <div class="item"><div class="label">Публичный URL</div><div class="value mono">{{if .PublicURL}}{{.PublicURL}}{{else}}<span class="muted">не задан</span>{{end}}</div></div>
        <div class="item"><div class="label">Лимит устройств на пользователя</div><div class="value">{{if .MaxDevices}}{{.MaxDevices}}{{else}}<span class="muted">без лимита</span>{{end}}</div></div>
        <div class="item"><div class="label">Привязка новых агентов</div><div class="value">{{if .EnrollmentEnabled}}<span class="pill ok">включена</span>{{else}}<span class="pill err">выключена</span>{{end}}</div></div>
      </div>
    </div>
    <div class="card">
      <h2>Панель</h2>
      <div class="kv">
        <div class="item"><div class="label">Ссылка</div><div class="value mono" data-copy="{{.PanelURL}}" title="Копировать">{{.PanelURL}}</div></div>
        <div class="item"><div class="label">Секретный путь</div><div class="value mono">{{.Base}}</div></div>
      </div>
      <p class="muted" style="margin:12px 0 0">Ссылка и путь не заменяют пароль. Не публикуйте их в открытых каналах.</p>
    </div>
    <div class="card">
      <h2>База данных</h2>
      <div class="kv">
        <div class="item"><div class="label">Файл</div><div class="value mono">{{if .DBPath}}{{.DBPath}}{{else}}<span class="muted">в памяти</span>{{end}}</div></div>
        <div class="item"><div class="label">Размер</div><div class="value">{{if .DBSize}}{{humanSize .DBSize}}{{else}}—{{end}}</div></div>
      </div>
    </div>
  </div>
  <div class="stack">
    <div class="card">
      <h2>Сводка</h2>
      <div class="kv">
        <div class="item"><div class="label">Пользователи</div><div class="value">{{.Stats.Users}}{{if .Stats.Disabled}} <span class="muted">({{.Stats.Disabled}} выключено)</span>{{end}}</div></div>
        <div class="item"><div class="label">Администраторы</div><div class="value">{{.ActiveAdmins}}</div></div>
        <div class="item"><div class="label">Устройства</div><div class="value">{{.Stats.Devices}}{{if .Stats.Revoked}} <span class="muted">({{.Stats.Revoked}} отозвано)</span>{{end}}</div></div>
        <div class="item"><div class="label">Онлайн</div><div class="value">{{.Stats.Online}}</div></div>
        <div class="item"><div class="label">Активные токены</div><div class="value">{{.Stats.Tokens}}</div></div>
        <div class="item"><div class="label">Истёкшие токены</div><div class="value">{{.Stats.Expired}}</div></div>
      </div>
    </div>
    <div class="card">
      <h2>Безопасность</h2>
      <ul class="muted" style="margin:0;padding-left:18px">
        <li>Все изменения защищены CSRF-токеном.</li>
        <li>Сессия панели хранится в HttpOnly-cookie.</li>
        <li>Пароль администратора меняется только на сервере.</li>
        <li>Журнал хранит действия, но не секреты и токены.</li>
      </ul>
    </div>
  </div>
</div>
{{end}}`

const secretPage = `{{define "content"}}
<div class="card">
  <h2>{{.SecretTitle}}</h2>
  <p class="muted">{{.SecretHint}}</p>
  <pre>{{.Secret}}</pre>
  <div class="row-actions">
    <button class="primary" type="button" data-copy="{{.Secret}}" data-copied="Скопировано">Скопировать</button>
    <a class="button" href="{{.Base}}/devices">← К устройствам</a>
  </div>
</div>
{{end}}`

const loginPage = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Вход · LM Relay</title>
<style>
:root { color-scheme:dark; --bg:#0e1116; --card:#161b23; --line:#29303c; --text:#e9ebf2; --muted:#98a1b2; --accent:#7aa2ff; --accent2:#a78bfa; --err:#f87171; }
* { box-sizing:border-box; }
body { margin:0; min-height:100vh; display:grid; place-items:center; background:radial-gradient(900px 420px at 50% -10%, rgba(122,162,255,.16), transparent 60%), var(--bg); color:var(--text); font:14px/1.5 system-ui,-apple-system,"Segoe UI",sans-serif; }
.card { width:min(370px, calc(100% - 28px)); background:var(--card); border:1px solid var(--line); border-radius:16px; padding:24px; box-shadow:0 20px 60px rgba(0,0,0,.35); }
.brand { display:flex; align-items:center; gap:9px; font-weight:750; }
.logo { width:10px; height:10px; border-radius:50%; background:#4ade80; box-shadow:0 0 12px rgba(74,222,128,.8); }
h1 { font-size:20px; margin:14px 0 4px; }
p { margin:0 0 18px; color:var(--muted); }
label { display:block; margin-bottom:12px; color:var(--muted); font-size:12px; }
input { width:100%; margin-top:5px; background:#0b0e13; color:var(--text); border:1px solid var(--line); border-radius:9px; padding:10px; font:inherit; }
input:focus { outline:2px solid rgba(122,162,255,.35); border-color:var(--accent); }
button { width:100%; padding:10px; border:0; border-radius:9px; background:linear-gradient(135deg,var(--accent),var(--accent2)); color:#0a0d14; font:inherit; font-weight:750; cursor:pointer; }
.error { background:rgba(248,113,113,.10); border:1px solid rgba(248,113,113,.34); padding:9px 11px; border-radius:9px; margin-bottom:12px; white-space:pre-wrap; }
.foot { margin-top:14px; color:var(--muted); font-size:11.5px; text-align:center; }
</style>
</head>
<body>
<form class="card" method="post" action="{{.Base}}/login">
  <div class="brand"><span class="logo"></span>LM Relay</div>
  <h1>Панель администратора</h1>
  <p>Вход по логину и паролю</p>
  {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  <label>Логин<input name="username" value="{{.Username}}" autocomplete="username" required autofocus></label>
  <label>Пароль<input name="password" type="password" autocomplete="current-password" required></label>
  <button type="submit">Войти</button>
  <div class="foot">lm-relay {{.Version}}</div>
</form>
</body>
</html>`

func templates() map[string]*template.Template {
	funcs := template.FuncMap{
		"ts": func(value int64) string {
			if value <= 0 {
				return "—"
			}
			return time.UnixMilli(value).Format("2006-01-02 15:04")
		},
		"rel":  relativeTime,
		"join": func(values []string) string { return strings.Join(values, ", ") },
		"action": func(value string) string {
			if label, ok := actionLabels[value]; ok {
				return label
			}
			return value
		},
		"kind": func(value string) string {
			switch value {
			case "access":
				return "access"
			case "refresh":
				return "refresh"
			case "legacy":
				return "legacy"
			}
			return value
		},
		"humanSize": humanSize,
	}
	pages := map[string]string{
		"dashboard": dashboardPage,
		"users":     usersPage,
		"user":      userPage,
		"devices":   devicesPage,
		"device":    devicePage,
		"tokens":    tokensPage,
		"audit":     auditPage,
		"settings":  settingsPage,
		"secret":    secretPage,
	}
	out := make(map[string]*template.Template, len(pages)+1)
	for name, content := range pages {
		root := template.New("base").Funcs(funcs)
		for _, partial := range []string{deviceStatus, tokenStatus, deviceTable, userTable, tokenTable, auditTable, pager} {
			root = template.Must(root.Parse(partial))
		}
		root = template.Must(root.Parse(baseLayout))
		root = template.Must(root.Parse(content))
		out[name] = root
	}
	login := template.New("login").Funcs(funcs)
	out["login"] = template.Must(login.Parse(loginPage))
	return out
}

func relativeTime(value int64) string {
	if value <= 0 {
		return "—"
	}
	diff := time.Since(time.UnixMilli(value))
	switch {
	case diff < time.Minute:
		return "только что"
	case diff < time.Hour:
		return fmt.Sprintf("%d мин назад", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%d ч назад", int(diff.Hours()))
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%d дн назад", int(diff.Hours()/24))
	default:
		return time.UnixMilli(value).Format("2006-01-02 15:04")
	}
}

var actionLabels = map[string]string{
	"panel.login":          "вход в панель",
	"panel.login.failed":   "неудачный вход",
	"panel.login.denied":   "вход без прав",
	"panel.logout":         "выход из панели",
	"auth.login":           "вход приложения",
	"auth.login.failed":    "неудачный вход приложения",
	"agent.enroll":         "привязка агента",
	"agent.enroll.failed":  "неудачная привязка агента",
	"user.create":          "создание пользователя",
	"user.password":        "сброс пароля",
	"user.toggle":          "блокировка",
	"user.enable":          "включение пользователя",
	"user.disable":         "выключение пользователя",
	"user.role":            "смена роли",
	"user.tokens.revoke":   "отзыв токенов пользователя",
	"device.rotate":        "новый секрет агента",
	"device.owner":         "смена владельца",
	"device.rename":        "переименование устройства",
	"device.revoke":        "отзыв устройства",
	"device.delete":        "удаление устройства",
	"device.tokens.revoke": "отзыв токенов устройства",
	"token.revoke":         "отзыв токена",
}
