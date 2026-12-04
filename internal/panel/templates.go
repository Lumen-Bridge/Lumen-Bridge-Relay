package panel

import (
	"html/template"
	"strings"
	"time"
)

const baseLayout = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · LM Relay</title>
<style>
:root { color-scheme: dark; --bg:#101318; --card:#171b22; --line:#2a303b; --text:#e8eaf0; --muted:#9aa3b2; --accent:#7aa2ff; --ok:#4ade80; --warn:#fbbf24; --err:#f87171; }
* { box-sizing: border-box; }
body { margin:0; background:var(--bg); color:var(--text); font:14px/1.45 system-ui, -apple-system, Segoe UI, sans-serif; }
header { display:flex; flex-wrap:wrap; gap:12px; align-items:center; padding:14px 20px; background:var(--card); border-bottom:1px solid var(--line); }
header .brand { font-weight:700; letter-spacing:.3px; }
header nav { display:flex; gap:6px; flex-wrap:wrap; }
header nav a { color:var(--muted); text-decoration:none; padding:7px 10px; border-radius:8px; }
header nav a:hover { background:#202632; color:var(--text); }
header .spacer { flex:1; }
main { width:min(1100px, 100% - 32px); margin:22px auto 40px; }
h1 { font-size:22px; margin:0 0 16px; }
h2 { font-size:16px; margin:22px 0 10px; }
.card { background:var(--card); border:1px solid var(--line); border-radius:12px; padding:16px; margin-bottom:16px; }
.cards { display:grid; grid-template-columns:repeat(auto-fit, minmax(160px, 1fr)); gap:12px; margin-bottom:16px; }
.cards .card { margin:0; }
.stat { font-size:28px; font-weight:700; }
.muted { color:var(--muted); }
.notice, .error { padding:10px 12px; border-radius:10px; margin-bottom:14px; white-space:pre-wrap; }
.notice { background:rgba(74,222,128,.12); border:1px solid rgba(74,222,128,.35); }
.error { background:rgba(248,113,113,.12); border:1px solid rgba(248,113,113,.35); }
table { width:100%; border-collapse:collapse; }
th, td { text-align:left; padding:9px 8px; border-bottom:1px solid var(--line); vertical-align:top; }
th { color:var(--muted); font-weight:600; font-size:12px; text-transform:uppercase; letter-spacing:.5px; }
tr:last-child td { border-bottom:0; }
input, select, textarea, button { font:inherit; }
input, select { background:#0d1015; color:var(--text); border:1px solid var(--line); border-radius:8px; padding:8px 10px; }
input[type=text], input[type=password] { width:100%; }
form.inline { display:inline; }
button { cursor:pointer; border:1px solid var(--line); background:#202632; color:var(--text); border-radius:8px; padding:7px 11px; }
button.primary { background:var(--accent); color:#0b1020; border-color:transparent; font-weight:600; }
button.danger { color:var(--err); border-color:rgba(248,113,113,.4); }
.grid-form { display:grid; grid-template-columns:repeat(auto-fit, minmax(190px, 1fr)); gap:10px; align-items:end; }
.row-actions { display:flex; flex-wrap:wrap; gap:6px; }
.pill { display:inline-block; padding:2px 8px; border-radius:999px; font-size:12px; }
.pill.ok { background:rgba(74,222,128,.14); color:var(--ok); }
.pill.off { background:rgba(154,163,178,.14); color:var(--muted); }
.pill.admin { background:rgba(122,162,255,.16); color:var(--accent); }
pre { white-space:pre-wrap; word-break:break-all; background:#0d1015; border:1px solid var(--line); border-radius:10px; padding:12px; }
.mono { font-family:ui-monospace, SFMono-Regular, Consolas, monospace; font-size:12.5px; }
footer { text-align:center; color:var(--muted); font-size:12px; padding:20px; }
@media (max-width:700px) { th:nth-child(n+5), td:nth-child(n+5) { display:none; } }
</style>
</head>
<body>
{{if .User}}
<header>
  <div class="brand">LM Relay</div>
  <nav>
    <a href="{{.Base}}/">Обзор</a>
    <a href="{{.Base}}/users">Пользователи</a>
    <a href="{{.Base}}/devices">Устройства</a>
    <a href="{{.Base}}/audit">Журнал</a>
  </nav>
  <div class="spacer"></div>
  <span class="muted">{{.User.Username}}</span>
  <form method="post" action="{{.Base}}/logout"><button>Выйти</button></form>
</header>
{{end}}
<main>
{{if .Notice}}<div class="notice">{{.Notice}}</div>{{end}}
{{if .Error}}<div class="error">{{.Error}}</div>{{end}}
{{template "content" .}}
</main>
<footer>lm-relay {{.Version}}</footer>
</body>
</html>`

const dashboardPage = `{{define "content"}}
<h1>Обзор</h1>
<div class="cards">
  <div class="card"><div class="muted">Пользователи</div><div class="stat">{{.Stats.Users}}</div></div>
  <div class="card"><div class="muted">Устройства</div><div class="stat">{{.Stats.Devices}}</div></div>
  <div class="card"><div class="muted">Онлайн</div><div class="stat">{{.Stats.Online}}</div></div>
</div>
<div class="card">
  <h2 style="margin-top:0">Устройства</h2>
  {{if .Devices}}
  <table>
    <thead><tr><th>Имя</th><th>Владелец</th><th>Статус</th><th>Локальный адрес</th><th>Последняя связь</th></tr></thead>
    <tbody>
    {{range .Devices}}
      <tr>
        <td>{{.Name}}</td>
        <td>{{.Username}}</td>
        <td>{{if .Online}}<span class="pill ok">онлайн · {{.Streams}}</span>{{else}}<span class="pill off">офлайн</span>{{end}}</td>
        <td class="mono">{{.LocalLMStudio}}</td>
        <td class="muted">{{ts .LastSeenAt}}</td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{else}}<p class="muted">Пока нет устройств. Пользователь подключает компьютер командой привязки агента.</p>{{end}}
</div>
<div class="card">
  <h2 style="margin-top:0">Последние действия</h2>
  {{template "audit_table" .}}
</div>
{{end}}`

const usersPage = `{{define "content"}}
<h1>Пользователи</h1>
<div class="card">
  <h2 style="margin-top:0">Новый пользователь</h2>
  <form method="post" action="{{.Base}}/users/create" class="grid-form">
    <input type="hidden" name="csrf" value="{{.CSRF}}">
    <label>Логин<input type="text" name="username" required minlength="3" autocomplete="off"></label>
    <label>Пароль (пусто — сгенерировать)<input type="text" name="password" autocomplete="off"></label>
    <label>Роль<select name="role"><option value="user">user</option><option value="admin">admin</option></select></label>
    <button class="primary" type="submit">Создать</button>
  </form>
</div>
<div class="card">
  <table>
    <thead><tr><th>Логин</th><th>Роль</th><th>Статус</th><th>Последний вход</th><th></th></tr></thead>
    <tbody>
    {{range .Users}}
      <tr>
        <td>{{.Username}}</td>
        <td>{{if .IsAdmin}}<span class="pill admin">admin</span>{{else}}user{{end}}</td>
        <td>{{if .Disabled}}<span class="pill off">выключен</span>{{else}}<span class="pill ok">активен</span>{{end}}</td>
        <td class="muted">{{ts .LastLoginAt}}</td>
        <td>
          <div class="row-actions">
            <form method="post" action="{{$.Base}}/users/toggle">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <input type="hidden" name="disabled" value="{{if .Disabled}}0{{else}}1{{end}}">
              <button type="submit">{{if .Disabled}}Включить{{else}}Выключить{{end}}</button>
            </form>
            <form method="post" action="{{$.Base}}/users/password">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <input type="hidden" name="password" value="">
              <button type="submit">Новый пароль</button>
            </form>
          </div>
        </td>
      </tr>
    {{end}}
    </tbody>
  </table>
</div>
{{end}}`

const devicesPage = `{{define "content"}}
<h1>Устройства</h1>
<div class="card">
  <p class="muted" style="margin-top:0">Компьютер с LM Studio привязывается сам: установите relay-агент и выполните <span class="mono">lm-relay-agent enroll</span> с логином пользователя. Устройство появится здесь и в приложении.</p>
  {{if .Devices}}
  <table>
    <thead><tr><th>Устройство</th><th>Владелец</th><th>Статус</th><th>Локальные адреса</th><th>Агент</th><th>Действия</th></tr></thead>
    <tbody>
    {{range .Devices}}
      {{$device := .}}
      <tr>
        <td>{{.Name}}<div class="muted mono">{{.ID}}</div></td>
        <td>{{.Username}}</td>
        <td>{{if .Online}}<span class="pill ok">онлайн · {{.Streams}}</span>{{else}}<span class="pill off">офлайн</span>{{end}}</td>
        <td class="mono">
          {{if .LocalLMStudio}}LM: {{.LocalLMStudio}}<br>{{end}}
          {{if .LocalBridge}}bridge: {{.LocalBridge}}<br>{{end}}
          {{if .LocalPlugin}}plugin: {{.LocalPlugin}}{{end}}
        </td>
        <td class="muted">{{.AgentVersion}}<br>{{ts .LastSeenAt}}</td>
        <td>
          <div class="row-actions">
            <form method="post" action="{{$.Base}}/devices/owner">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <select name="user">
                {{range $.Users}}<option value="{{.ID}}" {{if eq .ID $device.UserID}}selected{{end}}>{{.Username}}</option>{{end}}
              </select>
              <button type="submit">Владелец</button>
            </form>
            <form method="post" action="{{$.Base}}/devices/rename">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <input type="text" name="name" value="{{.Name}}" style="width:140px">
              <button type="submit">Имя</button>
            </form>
            <form method="post" action="{{$.Base}}/devices/rotate" onsubmit="return confirm('Перевыпустить секрет? Старый агент перестанет подключаться.')">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <button type="submit">Новый секрет</button>
            </form>
            <form method="post" action="{{$.Base}}/devices/revoke" onsubmit="return confirm('Отозвать устройство и все его токены?')">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="id" value="{{.ID}}">
              <button class="danger" type="submit">Отозвать</button>
            </form>
          </div>
        </td>
      </tr>
    {{end}}
    </tbody>
  </table>
  {{else}}<p class="muted">Пока нет устройств.</p>{{end}}
</div>
{{end}}`

const auditPage = `{{define "content"}}
<h1>Журнал</h1>
<div class="card">
{{template "audit_table" .}}
</div>
{{end}}`

const auditTable = `{{define "audit_table"}}
{{if .Audit}}
<table>
  <thead><tr><th>Время</th><th>Пользователь</th><th>Действие</th><th>Объект</th><th>IP</th></tr></thead>
  <tbody>
  {{range .Audit}}
    <tr><td class="muted">{{ts .TS}}</td><td>{{.Username}}</td><td>{{.Action}}</td><td class="mono">{{.Target}}</td><td class="mono">{{.IP}}</td></tr>
  {{end}}
  </tbody>
</table>
{{else}}<p class="muted">Записей пока нет.</p>{{end}}
{{end}}`

const secretPage = `{{define "content"}}
<h1>{{.SecretTitle}}</h1>
<div class="card">
  <p class="muted">{{.SecretHint}}</p>
  <pre>{{.Secret}}</pre>
  <p><a href="{{.Base}}/devices">← К устройствам</a></p>
</div>
{{end}}`

const loginPage = `<!doctype html>
<html lang="ru">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Вход · LM Relay</title>
<style>
:root { color-scheme: dark; --bg:#101318; --card:#171b22; --line:#2a303b; --text:#e8eaf0; --muted:#9aa3b2; --accent:#7aa2ff; --err:#f87171; }
* { box-sizing:border-box; }
body { margin:0; min-height:100vh; display:grid; place-items:center; background:var(--bg); color:var(--text); font:14px/1.45 system-ui,-apple-system,Segoe UI,sans-serif; }
.card { width:min(360px, calc(100% - 32px)); background:var(--card); border:1px solid var(--line); border-radius:14px; padding:22px; }
h1 { font-size:20px; margin:0 0 4px; }
p { margin:0 0 16px; color:var(--muted); }
label { display:block; margin-bottom:12px; }
input { width:100%; background:#0d1015; color:var(--text); border:1px solid var(--line); border-radius:8px; padding:9px 10px; font:inherit; }
button { width:100%; padding:10px; border:0; border-radius:8px; background:var(--accent); color:#0b1020; font:inherit; font-weight:700; cursor:pointer; }
.error { background:rgba(248,113,113,.12); border:1px solid rgba(248,113,113,.35); padding:9px 11px; border-radius:8px; margin-bottom:12px; white-space:pre-wrap; }
</style>
</head>
<body>
<form class="card" method="post" action="{{.Base}}/login">
  <h1>LM Relay</h1>
  <p>Панель администратора</p>
  {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  <label>Логин<input name="username" value="{{.Username}}" autocomplete="username" required autofocus></label>
  <label>Пароль<input name="password" type="password" autocomplete="current-password" required></label>
  <button type="submit">Войти</button>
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
		"join": func(values []string) string { return strings.Join(values, ", ") },
	}
	pages := map[string]string{
		"dashboard": dashboardPage,
		"users":     usersPage,
		"devices":   devicesPage,
		"audit":     auditPage,
		"secret":    secretPage,
	}
	out := make(map[string]*template.Template, len(pages)+1)
	for name, content := range pages {
		root := template.New("base").Funcs(funcs)
		root = template.Must(root.Parse(baseLayout))
		root = template.Must(root.Parse(auditTable))
		root = template.Must(root.Parse(content))
		out[name] = root
	}
	login := template.New("login").Funcs(funcs)
	out["login"] = template.Must(login.Parse(loginPage))
	return out
}
