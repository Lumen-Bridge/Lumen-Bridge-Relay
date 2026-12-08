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
:root {
  color-scheme: dark;
  --bg: #080a0f;
  --bg2: #0b0e14;
  --card: #11151d;
  --card2: #161c26;
  --line: #232b38;
  --line2: #2f394a;
  --text: #e9edf5;
  --muted: #8b96a8;
  --faint: #5f6b7d;
  --accent: #7c9cff;
  --accent2: #a78bfa;
  --accent3: #4fd1c5;
  --ok: #34d399;
  --warn: #fbbf24;
  --err: #fb7185;
  --radius: 16px;
  --shadow: 0 18px 50px rgba(0, 0, 0, .38);
}
* { box-sizing: border-box; }
html { scroll-behavior: smooth; }
body {
  margin: 0;
  min-height: 100vh;
  background: var(--bg);
  color: var(--text);
  font: 14px/1.55 "Inter", system-ui, -apple-system, "Segoe UI", sans-serif;
  -webkit-font-smoothing: antialiased;
  text-rendering: optimizeLegibility;
}
body::before {
  content: "";
  position: fixed;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  background:
    radial-gradient(920px 540px at 10% -10%, rgba(124, 156, 255, .17), transparent 62%),
    radial-gradient(760px 480px at 94% 2%, rgba(167, 139, 250, .13), transparent 64%),
    radial-gradient(820px 620px at 68% 112%, rgba(79, 209, 197, .07), transparent 60%);
}
body::after {
  content: "";
  position: fixed;
  inset: 0;
  z-index: 0;
  pointer-events: none;
  opacity: .4;
  background-image:
    linear-gradient(rgba(255, 255, 255, .03) 1px, transparent 1px),
    linear-gradient(90deg, rgba(255, 255, 255, .03) 1px, transparent 1px);
  background-size: 54px 54px;
  -webkit-mask-image: radial-gradient(ellipse at 50% 0%, #000 18%, transparent 76%);
  mask-image: radial-gradient(ellipse at 50% 0%, #000 18%, transparent 76%);
}
a { color: var(--accent); text-decoration: none; }
a:hover { text-decoration: underline; }
.icon { width: 18px; height: 18px; flex: 0 0 auto; }

/* shell */
.app { position: relative; z-index: 1; display: flex; min-height: 100vh; }
.sidebar {
  position: sticky;
  top: 0;
  align-self: flex-start;
  z-index: 40;
  display: flex;
  flex-direction: column;
  gap: 16px;
  width: 252px;
  flex: 0 0 252px;
  height: 100vh;
  padding: 20px 16px;
  background: linear-gradient(180deg, rgba(17, 21, 29, .92), rgba(11, 14, 20, .94));
  border-right: 1px solid var(--line);
  backdrop-filter: blur(14px);
}
.brand { display: flex; align-items: center; gap: 11px; padding: 3px 6px 4px; font-size: 15px; font-weight: 750; letter-spacing: .2px; color: var(--text); }
.brand:hover { text-decoration: none; }
.brand small { display: block; margin-top: 1px; font-size: 10px; font-weight: 650; letter-spacing: .14em; text-transform: uppercase; color: var(--faint); }
.logo { position: relative; width: 31px; height: 31px; flex: 0 0 auto; border-radius: 10px; background: linear-gradient(135deg, var(--accent), var(--accent2)); box-shadow: 0 7px 20px rgba(124, 156, 255, .35); }
.logo::after { content: ""; position: absolute; inset: 9px; border-radius: 4px; background: rgba(8, 10, 15, .88); }
.sidebar nav { display: flex; flex-direction: column; gap: 3px; }
.nav-label { padding: 11px 10px 6px; font-size: 10px; font-weight: 750; letter-spacing: .15em; text-transform: uppercase; color: var(--faint); }
.nav-item { position: relative; display: flex; align-items: center; gap: 11px; padding: 9px 11px; border-radius: 10px; color: var(--muted); font-weight: 550; transition: background .16s ease, color .16s ease; }
.nav-item:hover { background: rgba(255, 255, 255, .04); color: var(--text); text-decoration: none; }
.nav-item.active { background: linear-gradient(90deg, rgba(124, 156, 255, .17), rgba(124, 156, 255, .04)); color: #d8e2ff; }
.nav-item.active::before { content: ""; position: absolute; left: -16px; top: 50%; width: 3px; height: 20px; border-radius: 0 3px 3px 0; transform: translateY(-50%); background: linear-gradient(180deg, var(--accent), var(--accent2)); }
.nav-icon { width: 18px; height: 18px; flex: 0 0 auto; opacity: .9; }
.sidebar-foot { margin-top: auto; display: grid; gap: 10px; padding-top: 14px; border-top: 1px solid var(--line); }
.who { display: flex; align-items: center; gap: 10px; min-width: 0; padding: 7px 6px; }
.avatar { display: grid; place-items: center; width: 34px; height: 34px; flex: 0 0 auto; border-radius: 10px; background: linear-gradient(135deg, rgba(124, 156, 255, .24), rgba(167, 139, 250, .24)); border: 1px solid rgba(124, 156, 255, .26); color: #d3ddff; font-size: 13px; font-weight: 750; text-transform: uppercase; }
.who .meta { min-width: 0; }
.who .name { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-size: 13px; font-weight: 650; }
.who .role { display: block; font-size: 11px; color: var(--faint); }
.logout { display: flex; align-items: center; justify-content: center; gap: 8px; width: 100%; }
.content { position: relative; display: flex; flex-direction: column; min-width: 0; flex: 1; }
.topbar { position: sticky; top: 0; z-index: 30; display: flex; align-items: center; gap: 14px; height: 62px; padding: 0 26px; background: rgba(8, 10, 15, .72); border-bottom: 1px solid var(--line); backdrop-filter: blur(14px); }
.crumbs { display: flex; align-items: center; gap: 8px; min-width: 0; color: var(--faint); font-size: 12.5px; }
.crumbs strong { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted); font-weight: 600; }
.crumbs .sep { opacity: .45; }
.topbar .spacer { flex: 1; }
.status-chip { display: inline-flex; align-items: center; gap: 7px; padding: 5px 10px; border: 1px solid var(--line); border-radius: 999px; background: rgba(255, 255, 255, .02); color: var(--muted); font-size: 11.5px; }
.status-chip .dot { width: 7px; height: 7px; border-radius: 50%; background: var(--ok); box-shadow: 0 0 10px rgba(52, 211, 153, .8); animation: pulse 2.6s ease-in-out infinite; }
@keyframes pulse { 0%, 100% { opacity: 1; } 50% { opacity: .4; } }
.menu-btn { display: none; }
.scrim { display: none; }
main { flex: 1; width: min(1240px, 100%); margin: 0 auto; padding: 28px 26px 56px; animation: rise .35s ease both; }
@keyframes rise { from { opacity: 0; transform: translateY(7px); } to { opacity: 1; transform: none; } }

/* typography */
.page-head { display: flex; gap: 16px; align-items: flex-start; justify-content: space-between; margin-bottom: 20px; }
h1 { margin: 0; font-size: 25px; line-height: 1.15; font-weight: 750; letter-spacing: -.4px; }
.subtitle { margin-top: 5px; color: var(--muted); font-size: 13px; }
h2 { margin: 0 0 12px; font-size: 15px; font-weight: 700; letter-spacing: .1px; }
h3 { margin: 20px 0 9px; color: var(--faint); font-size: 11px; font-weight: 750; letter-spacing: .12em; text-transform: uppercase; }
.muted { color: var(--muted); }
.mono { font-family: ui-monospace, SFMono-Regular, Consolas, "Liberation Mono", monospace; font-size: 12.5px; }
.token-id { max-width: 190px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }

/* cards */
.card { position: relative; margin-bottom: 16px; padding: 18px; background: linear-gradient(180deg, rgba(255, 255, 255, .025), transparent 55%), var(--card); border: 1px solid var(--line); border-radius: var(--radius); box-shadow: inset 0 1px 0 rgba(255, 255, 255, .03); }
.cards { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 14px; margin-bottom: 18px; }
.cards .card { margin: 0; }
.stat-card { display: flex; flex-direction: column; gap: 3px; overflow: hidden; color: var(--text); transition: transform .18s ease, border-color .18s ease, background .18s ease; }
.stat-card:hover { transform: translateY(-2px); border-color: var(--line2); text-decoration: none; }
.stat-card::after { content: ""; position: absolute; inset: auto 0 0 0; height: 2px; background: linear-gradient(90deg, var(--tone, var(--accent)), transparent 78%); opacity: .8; }
.stat-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; }
.stat-label { color: var(--muted); font-size: 12px; font-weight: 600; }
.stat-icon { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 10px; color: var(--tone, var(--accent)); background: rgba(124, 156, 255, .12); background: color-mix(in srgb, var(--tone, var(--accent)) 13%, transparent); border: 1px solid rgba(124, 156, 255, .2); border-color: color-mix(in srgb, var(--tone, var(--accent)) 22%, transparent); }
.stat-icon svg { width: 17px; height: 17px; }
.stat { margin-top: 4px; font-size: 29px; font-weight: 780; line-height: 1.1; letter-spacing: -.4px; }
.stat a { color: inherit; }
.stat-foot { margin-top: 5px; color: var(--faint); font-size: 11.5px; }
.stat-card:hover .stat-foot { color: var(--accent); }

/* notices */
.notice, .error { margin-bottom: 14px; padding: 11px 13px; border-radius: 11px; white-space: pre-wrap; }
.notice { background: rgba(52, 211, 153, .09); border: 1px solid rgba(52, 211, 153, .3); }
.error { background: rgba(251, 113, 133, .09); border: 1px solid rgba(251, 113, 133, .32); }
.alerts { display: grid; gap: 8px; }
.alert { display: flex; gap: 11px; align-items: center; padding: 10px 12px; background: rgba(251, 191, 36, .06); border: 1px solid rgba(251, 191, 36, .22); border-radius: 11px; }
.alert .dot { width: 7px; height: 7px; flex: 0 0 auto; border-radius: 50%; background: var(--warn); box-shadow: 0 0 9px rgba(251, 191, 36, .6); }
.alert .button { margin-left: auto; }

/* tables */
.table-wrap { width: 100%; overflow-x: auto; border-radius: 12px; }
table { width: 100%; border-collapse: separate; border-spacing: 0; }
th, td { padding: 11px 12px; text-align: left; vertical-align: middle; border-bottom: 1px solid var(--line); }
th { color: var(--faint); font-size: 10.5px; font-weight: 750; letter-spacing: .1em; text-transform: uppercase; white-space: nowrap; background: rgba(255, 255, 255, .015); }
thead th:first-child { border-top-left-radius: 10px; border-bottom-left-radius: 10px; }
thead th:last-child { border-top-right-radius: 10px; border-bottom-right-radius: 10px; }
tbody tr { transition: background .14s ease; }
tbody tr:hover { background: rgba(124, 156, 255, .05); }
tr:last-child td { border-bottom: 0; }
td.muted { white-space: nowrap; }
td .mono.muted { margin-top: 2px; }

/* forms */
input, select, textarea, button, .button { font: inherit; }
input, select, textarea { min-width: 0; padding: 9px 11px; color: var(--text); background: #0a0d13; border: 1px solid var(--line); border-radius: 10px; transition: border-color .15s ease, box-shadow .15s ease; }
textarea { width: 100%; resize: vertical; }
input:focus, select:focus, textarea:focus { outline: none; border-color: rgba(124, 156, 255, .65); box-shadow: 0 0 0 3px rgba(124, 156, 255, .15); }
label { display: grid; gap: 6px; color: var(--muted); font-size: 12px; }
button, .button { display: inline-flex; align-items: center; justify-content: center; gap: 7px; padding: 8px 13px; color: var(--text); background: var(--card2); border: 1px solid var(--line); border-radius: 10px; font-weight: 600; white-space: nowrap; text-decoration: none; cursor: pointer; transition: background .15s ease, border-color .15s ease, transform .15s ease; }
button:hover, .button:hover { background: #1b2230; border-color: var(--line2); text-decoration: none; transform: translateY(-1px); }
button.primary, .button.primary { color: #080b12; background: linear-gradient(135deg, #7c9cff, #a78bfa); border-color: transparent; font-weight: 750; box-shadow: 0 9px 22px rgba(124, 156, 255, .24); }
button.primary:hover, .button.primary:hover { filter: brightness(1.06); }
button.danger { color: var(--err); background: rgba(251, 113, 133, .07); border-color: rgba(251, 113, 133, .32); }
button.danger:hover { background: rgba(251, 113, 133, .12); border-color: rgba(251, 113, 133, .5); }
button.small, .button.small { padding: 5px 10px; font-size: 12.5px; }
[data-copy] { cursor: pointer; }
.copied { color: var(--ok) !important; }
.grid-form { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 10px; align-items: end; }
.toolbar { display: flex; flex-wrap: wrap; gap: 9px; align-items: end; margin-bottom: 14px; }
.toolbar label { min-width: 130px; }
.toolbar input[type=text], .toolbar input[type=date] { width: 100%; }
.row-actions { display: flex; flex-wrap: wrap; gap: 7px; align-items: center; }

/* pills */
.pill { display: inline-flex; align-items: center; gap: 6px; padding: 3px 10px; border: 1px solid transparent; border-radius: 999px; font-size: 11.5px; font-weight: 650; white-space: nowrap; }
.pill::before { content: ""; width: 6px; height: 6px; flex: 0 0 auto; border-radius: 50%; background: currentColor; opacity: .9; }
.pill.ok { color: var(--ok); background: rgba(52, 211, 153, .12); border-color: rgba(52, 211, 153, .2); }
.pill.off { color: var(--muted); background: rgba(139, 150, 168, .1); border-color: rgba(139, 150, 168, .16); }
.pill.err { color: var(--err); background: rgba(251, 113, 133, .12); border-color: rgba(251, 113, 133, .2); }
.pill.warn { color: var(--warn); background: rgba(251, 191, 36, .12); border-color: rgba(251, 191, 36, .2); }
.pill.admin { color: var(--accent); background: rgba(124, 156, 255, .14); border-color: rgba(124, 156, 255, .22); }
.pill.kind { color: var(--accent2); background: rgba(167, 139, 250, .12); border-color: rgba(167, 139, 250, .18); font-family: ui-monospace, Consolas, monospace; font-size: 11px; }
.pill.admin::before, .pill.kind::before { display: none; }
.pill-row { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 6px; }

/* details */
.kv { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px 24px; }
.kv .item { min-width: 0; }
.kv .item .label { margin-bottom: 3px; color: var(--faint); font-size: 10.5px; font-weight: 700; letter-spacing: .1em; text-transform: uppercase; }
.kv .item .value { overflow-wrap: anywhere; word-break: break-word; }
.empty { padding: 10px 0 2px; color: var(--muted); }
.pager { display: flex; gap: 8px; align-items: center; justify-content: flex-end; margin-top: 14px; color: var(--muted); font-size: 12.5px; }
pre { padding: 14px; background: #0a0d13; border: 1px solid var(--line); border-radius: 12px; white-space: pre-wrap; word-break: break-all; }
details summary { cursor: pointer; color: var(--muted); }
.section-head { display: flex; gap: 10px; align-items: center; justify-content: space-between; margin-bottom: 12px; }
.section-head h2 { margin: 0; }
.split { display: grid; grid-template-columns: minmax(0, 2fr) minmax(270px, 1fr); gap: 16px; align-items: start; }
.stack { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; }
footer { padding: 18px; text-align: center; color: var(--faint); font-size: 11.5px; }

@media (max-width: 1080px) {
  .sidebar { position: fixed; left: 0; top: 0; bottom: 0; height: 100dvh; transform: translateX(-104%); transition: transform .25s ease; box-shadow: var(--shadow); }
  body.nav-open .sidebar { transform: none; }
  .menu-btn { display: inline-flex; padding: 7px; }
  .scrim { display: block; position: fixed; inset: 0; z-index: 35; background: rgba(4, 6, 10, .62); backdrop-filter: blur(2px); opacity: 0; pointer-events: none; transition: opacity .2s ease; }
  body.nav-open .scrim { opacity: 1; pointer-events: auto; }
  .split { grid-template-columns: 1fr; }
}
@media (max-width: 760px) {
  .topbar { height: 56px; padding: 0 14px; }
  .status-chip { display: none; }
  main { padding: 20px 14px 42px; }
  h1 { font-size: 22px; }
  .cards { grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 10px; }
  .stat { font-size: 25px; }
  .toolbar label { flex: 1 1 150px; }
  .grid-form { grid-template-columns: 1fr; }
  table.responsive thead { display: none; }
  table.responsive tr { display: block; margin-bottom: 10px; padding: 11px 13px; background: rgba(255, 255, 255, .012); border: 1px solid var(--line); border-radius: 11px; }
  table.responsive td { display: flex; justify-content: space-between; gap: 14px; padding: 4px 0; border: 0; text-align: right; }
  table.responsive td::before { content: attr(data-label); flex: 0 0 auto; text-align: left; color: var(--faint); }
  table.responsive td:last-child { padding-top: 8px; }
  table.responsive td[data-label=""]::before { content: none; }
  table.responsive tbody tr:hover { background: rgba(255, 255, 255, .012); }
}
</style>
</head>
<body>
{{if .User}}
<div class="app">
  <aside class="sidebar" id="sidebar">
    <a class="brand" href="{{.Base}}/">
      <span class="logo"></span>
      <span>LM Relay<small>Панель управления</small></span>
    </a>
    <nav>
      <div class="nav-label">Управление</div>
      <a class="nav-item {{if eq .Section "dashboard"}}active{{end}}" href="{{.Base}}/">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="3" width="7" height="7" rx="2"/><rect x="14" y="3" width="7" height="7" rx="2"/><rect x="3" y="14" width="7" height="7" rx="2"/><rect x="14" y="14" width="7" height="7" rx="2"/></svg>
        Обзор
      </a>
      <a class="nav-item {{if eq .Section "devices"}}active{{end}}" href="{{.Base}}/devices">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="4" width="19" height="13" rx="2.5"/><path d="M8 21h8M12 17v4"/></svg>
        Устройства
      </a>
      <a class="nav-item {{if eq .Section "users"}}active{{end}}" href="{{.Base}}/users">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/></svg>
        Пользователи
      </a>
      <a class="nav-item {{if eq .Section "tokens"}}active{{end}}" href="{{.Base}}/tokens">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="7.5" cy="15.5" r="5.5"/><path d="M21 2l-9.6 9.6M15 8l3 3"/></svg>
        Токены
      </a>
      <a class="nav-item {{if eq .Section "audit"}}active{{end}}" href="{{.Base}}/audit">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/></svg>
        Журнал
      </a>
      <div class="nav-label">Система</div>
      <a class="nav-item {{if eq .Section "settings"}}active{{end}}" href="{{.Base}}/settings">
        <svg class="nav-icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 1 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 1 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 1 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 1 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"/></svg>
        Настройки
      </a>
    </nav>
    <div class="sidebar-foot">
      <div class="who">
        <span class="avatar">{{initial .User.Username}}</span>
        <span class="meta">
          <span class="name">{{.User.Username}}</span>
          <span class="role">{{if .User.IsAdmin}}администратор{{else}}пользователь{{end}}</span>
        </span>
      </div>
      <form method="post" action="{{.Base}}/logout">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <button class="logout" type="submit">
          <svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"/><path d="M16 17l5-5-5-5M21 12H9"/></svg>
          Выйти
        </button>
      </form>
    </div>
  </aside>
  <div class="scrim" data-nav-close></div>
  <div class="content">
    <header class="topbar">
      <button class="menu-btn" type="button" data-nav-toggle aria-label="Открыть меню">
        <svg class="icon" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 6h16M4 12h16M4 18h16"/></svg>
      </button>
      <div class="crumbs"><span>LM Relay</span><span class="sep">/</span><strong>{{.Title}}</strong></div>
      <div class="spacer"></div>
      <span class="status-chip"><span class="dot"></span>relay online</span>
    </header>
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
  </div>
</div>
{{else}}
<main>
  {{if .Notice}}<div class="notice">{{.Notice}}</div>{{end}}
  {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
  {{template "content" .}}
</main>
{{end}}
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
        {{if eq .Status "active"}}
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
  <a class="card stat-card" href="{{.Base}}/users" style="--tone:#7c9cff">
    <div class="stat-head"><span class="stat-label">Пользователи</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.87M16 3.13a4 4 0 0 1 0 7.75"/></svg></span></div>
    <div class="stat">{{.Stats.Users}}</div>
    <div class="stat-foot">Управлять →</div>
  </a>
  <a class="card stat-card" href="{{.Base}}/devices" style="--tone:#a78bfa">
    <div class="stat-head"><span class="stat-label">Устройства</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2.5" y="4" width="19" height="13" rx="2.5"/><path d="M8 21h8M12 17v4"/></svg></span></div>
    <div class="stat" data-stat="devices">{{.Stats.Devices}}</div>
    <div class="stat-foot">Все устройства →</div>
  </a>
  <div class="card stat-card" style="--tone:#34d399">
    <div class="stat-head"><span class="stat-label">Онлайн</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12.55a11 11 0 0 1 14 0M1.5 8.5a16 16 0 0 1 21 0M8.5 16.5a6 6 0 0 1 7 0"/><path d="M12 20h.01"/></svg></span></div>
    <div class="stat" data-stat="online">{{.Stats.Online}}</div>
    <div class="stat-foot">агентов подключено</div>
  </div>
  <div class="card stat-card" style="--tone:#4fd1c5">
    <div class="stat-head"><span class="stat-label">Потоки</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M22 12h-4l-3 9L9 3l-3 9H2"/></svg></span></div>
    <div class="stat" data-stat="streams">{{.Stats.Streams}}</div>
    <div class="stat-foot">активных запросов</div>
  </div>
  <a class="card stat-card" href="{{.Base}}/tokens?kind=refresh&state=active" style="--tone:#fbbf24">
    <div class="stat-head"><span class="stat-label">Активные сессии</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="7.5" cy="15.5" r="5.5"/><path d="M21 2l-9.6 9.6M15 8l3 3"/></svg></span></div>
    <div class="stat">{{.Stats.Sessions}}</div>
    <div class="stat-foot">Открыть →</div>
  </a>
  <a class="card stat-card" href="{{.Base}}/audit" style="--tone:#fb7185">
    <div class="stat-head"><span class="stat-label">События за сутки</span><span class="stat-icon"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 3v5h5"/><path d="M3.05 13A9 9 0 1 0 6 5.3L3 8"/><path d="M12 7v5l4 2"/></svg></span></div>
    <div class="stat">{{.Stats.EventsToday}}</div>
    <div class="stat-foot">Журнал →</div>
  </a>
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
    {{if ne .ID $.User.ID}}
    {{if eq .Devices 0}}
    <form method="post" action="{{$.Base}}/users/delete" data-confirm="Удалить пользователя {{.Username}}? Его токены, доступы и данные сессий будут удалены без возможности восстановления.">
      <input type="hidden" name="csrf" value="{{$.CSRF}}">
      <input type="hidden" name="id" value="{{.ID}}">
      <button class="danger" type="submit">Удалить пользователя</button>
    </form>
    {{else}}
    <p class="muted" style="margin:0">У пользователя есть устройства — сначала удалите или передайте их.</p>
    {{end}}
    {{end}}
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
      <h2>Обновление</h2>
      <div class="kv">
        <div class="item"><div class="label">Установленная версия</div><div class="value mono">{{.Version}}</div></div>
        {{if .UpdateLatest}}<div class="item"><div class="label">Последняя версия</div><div class="value mono">{{.UpdateLatest}}</div></div>{{end}}
        {{if .UpdateStatus}}<div class="item"><div class="label">Последнее обновление</div><div class="value mono">{{.UpdateStatus}}</div></div>{{end}}
      </div>
      {{if .UpdateEnabled}}
        {{if .UpdateCheckError}}
        <p class="error" style="margin:12px 0 0">Не удалось проверить обновления: {{.UpdateCheckError}}</p>
        <a class="button" href="{{.Base}}/settings?check=1" style="margin-top:10px">Повторить проверку</a>
        {{else if .UpdateAvailable}}
        <form method="post" action="{{.Base}}/update" data-confirm="Скачать релиз {{.UpdateLatest}}, проверить SHA-256 и перезапустить службу? Панель вернётся через несколько секунд.">
          <input type="hidden" name="csrf" value="{{.CSRF}}">
          <button class="primary" type="submit" style="margin-top:12px">Обновить до {{.UpdateLatest}}</button>
        </form>
        <p class="muted" style="margin:10px 0 0">Скачивается последний релиз с GitHub, проверяется SHA-256, служба перезапускается. При ошибке — откат на резервную копию.</p>
        {{else if .UpdateLatest}}
        <p class="badge ok" style="margin-top:12px">Установлена последняя версия</p>
        <a class="button" href="{{.Base}}/settings?check=1">Проверить снова</a>
        {{else}}
        <p class="muted" style="margin:12px 0 0">Не удалось определить последнюю версию.</p>
        <a class="button" href="{{.Base}}/settings?check=1">Проверить обновления</a>
        {{end}}
      {{else}}
      <p class="muted" style="margin:12px 0 0">Самообновление выключено. Установите path/service из <span class="mono">deploy/systemd</span> и укажите <span class="mono">update_request_file</span>.</p>
      {{end}}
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
        <div class="item"><div class="label">Активные сессии</div><div class="value">{{.Stats.Sessions}}</div></div>
        <div class="item"><div class="label">Архив токенов</div><div class="value">{{.Stats.Archive}}{{if .Stats.Archive}} <span class="muted">({{.Stats.Expired}} истекли, {{.Stats.TokenRevoked}} отозваны)</span>{{end}}</div></div>
      </div>
      <p class="muted" style="margin:12px 0 0">Истёкшие access-токены старше 7 дней и отозванные refresh-токены старше 30 дней удаляются автоматически.</p>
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
:root { color-scheme: dark; --bg:#080a0f; --card:#11151d; --line:#232b38; --line2:#2f394a; --text:#e9edf5; --muted:#8b96a8; --faint:#5f6b7d; --accent:#7c9cff; --accent2:#a78bfa; --err:#fb7185; --ok:#34d399; }
* { box-sizing: border-box; }
body { position: relative; display: grid; place-items: center; min-height: 100vh; margin: 0; padding: 24px; overflow: hidden; background: var(--bg); color: var(--text); font: 14px/1.55 "Inter", system-ui, -apple-system, "Segoe UI", sans-serif; -webkit-font-smoothing: antialiased; }
body::before { content: ""; position: fixed; inset: 0; pointer-events: none; background: radial-gradient(760px 520px at 18% 0%, rgba(124, 156, 255, .2), transparent 62%), radial-gradient(680px 460px at 92% 100%, rgba(167, 139, 250, .14), transparent 64%); }
body::after { content: ""; position: fixed; inset: 0; pointer-events: none; opacity: .4; background-image: linear-gradient(rgba(255, 255, 255, .03) 1px, transparent 1px), linear-gradient(90deg, rgba(255, 255, 255, .03) 1px, transparent 1px); background-size: 54px 54px; -webkit-mask-image: radial-gradient(ellipse at 50% 0%, #000 20%, transparent 78%); mask-image: radial-gradient(ellipse at 50% 0%, #000 20%, transparent 78%); }
.shell { position: relative; z-index: 1; display: grid; grid-template-columns: 1.02fr .98fr; width: min(920px, 100%); overflow: hidden; background: var(--card); border: 1px solid var(--line); border-radius: 22px; box-shadow: 0 32px 90px rgba(0, 0, 0, .52); }
.intro { display: flex; flex-direction: column; gap: 16px; padding: 38px; background: linear-gradient(160deg, rgba(124, 156, 255, .15), rgba(167, 139, 250, .06) 46%, transparent 78%), #0d1119; border-right: 1px solid var(--line); }
.brand { display: flex; align-items: center; gap: 11px; font-size: 15px; font-weight: 750; letter-spacing: .2px; }
.brand small { display: block; margin-top: 1px; font-size: 10px; font-weight: 650; letter-spacing: .14em; text-transform: uppercase; color: var(--faint); }
.logo { position: relative; width: 33px; height: 33px; flex: 0 0 auto; border-radius: 10px; background: linear-gradient(135deg, var(--accent), var(--accent2)); box-shadow: 0 8px 22px rgba(124, 156, 255, .38); }
.logo::after { content: ""; position: absolute; inset: 10px; border-radius: 4px; background: rgba(8, 10, 15, .88); }
.intro h2 { margin: 10px 0 0; font-size: 26px; font-weight: 760; line-height: 1.18; letter-spacing: -.6px; }
.intro p { margin: 0; max-width: 34ch; color: var(--muted); font-size: 13px; }
.features { display: grid; gap: 12px; margin: auto 0 0; padding: 18px 0 0; list-style: none; }
.features li { display: flex; gap: 10px; align-items: flex-start; color: var(--muted); font-size: 12.5px; }
.tick { display: grid; place-items: center; width: 18px; height: 18px; flex: 0 0 auto; border-radius: 6px; background: rgba(52, 211, 153, .13); border: 1px solid rgba(52, 211, 153, .24); color: var(--ok); font-size: 11px; font-weight: 750; }
.login { display: flex; flex-direction: column; justify-content: center; padding: 38px; }
.login h1 { margin: 0 0 6px; font-size: 22px; font-weight: 750; letter-spacing: -.4px; }
.hint { margin: 0 0 22px; color: var(--muted); font-size: 13px; }
label { display: grid; gap: 6px; margin-bottom: 14px; color: var(--muted); font-size: 12px; font-weight: 600; }
.field { position: relative; display: block; }
.field svg { position: absolute; left: 12px; top: 50%; width: 17px; height: 17px; transform: translateY(-50%); color: var(--faint); pointer-events: none; }
input { width: 100%; padding: 11px 12px 11px 38px; color: var(--text); background: #0a0d13; border: 1px solid var(--line); border-radius: 11px; font: inherit; transition: border-color .15s ease, box-shadow .15s ease; }
input:focus { outline: none; border-color: rgba(124, 156, 255, .65); box-shadow: 0 0 0 3px rgba(124, 156, 255, .15); }
button { display: inline-flex; align-items: center; justify-content: center; gap: 8px; width: 100%; margin-top: 6px; padding: 11px 13px; color: #080b12; background: linear-gradient(135deg, #7c9cff, #a78bfa); border: 0; border-radius: 11px; font: inherit; font-weight: 750; cursor: pointer; box-shadow: 0 10px 26px rgba(124, 156, 255, .26); transition: filter .15s ease, transform .15s ease; }
button:hover { filter: brightness(1.06); transform: translateY(-1px); }
.error { margin-bottom: 14px; padding: 10px 12px; background: rgba(251, 113, 133, .09); border: 1px solid rgba(251, 113, 133, .32); border-radius: 10px; white-space: pre-wrap; }
.foot { display: flex; align-items: center; justify-content: center; gap: 7px; margin-top: 20px; color: var(--faint); font-size: 11.5px; }
.foot .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--ok); box-shadow: 0 0 9px rgba(52, 211, 153, .8); }
@media (max-width: 760px) {
  body { padding: 14px; }
  .shell { grid-template-columns: 1fr; }
  .intro { display: none; }
  .login { padding: 30px 22px; }
}
</style>
</head>
<body>
<div class="shell">
  <aside class="intro">
    <div class="brand"><span class="logo"></span><span>LM Relay<small>Панель управления</small></span></div>
    <h2>Всё под контролем</h2>
    <p>Устройства, доступы и токены вашего relay — в одном месте.</p>
    <ul class="features">
      <li><span class="tick">✓</span>Статус агентов в реальном времени</li>
      <li><span class="tick">✓</span>Общий доступ к серверам</li>
      <li><span class="tick">✓</span>Журнал событий и токены</li>
    </ul>
  </aside>
  <form class="login" method="post" action="{{.Base}}/login">
    <h1>Вход в панель</h1>
    <p class="hint">Логин и пароль администратора</p>
    {{if .Error}}<div class="error">{{.Error}}</div>{{end}}
    <label>Логин<span class="field"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/></svg><input name="username" value="{{.Username}}" autocomplete="username" required autofocus></span></label>
    <label>Пароль<span class="field"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="11" width="18" height="10" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg><input name="password" type="password" autocomplete="current-password" required></span></label>
    <button type="submit">Войти<svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M5 12h14M13 6l6 6-6 6"/></svg></button>
    <div class="foot"><span class="dot"></span> lm-relay {{.Version}}</div>
  </form>
</div>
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
		"initial": func(value string) string {
			value = strings.TrimSpace(value)
			if value == "" {
				return "?"
			}
			return strings.ToUpper(string([]rune(value)[0]))
		},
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
