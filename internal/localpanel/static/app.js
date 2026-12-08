'use strict';

const token = document.querySelector('meta[name="panel-token"]').content;
const $ = (id) => document.getElementById(id);

const escapeHTML = (value) =>
  String(value ?? '').replace(/[&<>"']/g, (char) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[char]));

async function api(path, options = {}) {
  const request = { ...options, headers: { ...(options.headers || {}) } };
  if (request.method && request.method !== 'GET') {
    request.headers['X-Panel-Token'] = token;
  }
  if (request.body && typeof request.body !== 'string') {
    request.headers['Content-Type'] = 'application/json';
    request.body = JSON.stringify(request.body);
  }
  const response = await fetch(path, request);
  const text = await response.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : null;
  } catch {
    data = { error: text };
  }
  if (!response.ok) {
    throw new Error((data && data.error) || response.statusText || 'Ошибка запроса');
  }
  return data;
}

const showError = (element, message) => {
  if (!element) return;
  element.textContent = message || '';
  element.classList.toggle('hidden', !message);
};

const formatTime = (value) => {
  if (!value || value.startsWith('0001-')) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '—';
  return date.toLocaleString('ru-RU');
};

const formatUptime = (seconds) => {
  if (!seconds || seconds < 0) return '—';
  const days = Math.floor(seconds / 86400);
  const hours = Math.floor((seconds % 86400) / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (days) return `${days} д ${hours} ч`;
  if (hours) return `${hours} ч ${minutes} мин`;
  return `${minutes} мин`;
};

const shortKey = (value) => {
  if (!value) return '—';
  return value.length > 22 ? `${value.slice(0, 12)}…${value.slice(-8)}` : value;
};

// ------------------------------------------------------------------ status

async function refreshStatus() {
  try {
    const data = await api('/api/status');
    const pill = $('relay-pill');
    pill.dataset.state = data.connected ? 'online' : 'offline';
    $('relay-text').textContent = data.connected ? 'relay подключён' : 'relay не подключён';
    $('agent-version').textContent = data.version;

    $('relay-detail').innerHTML = [
      item('Адрес', escapeHTML(data.relay)),
      item('Устройство', `<code>${escapeHTML(data.device_id)}</code>`),
      item('Подключён с', formatTime(data.connected_since)),
      item('Последний запрос', formatTime(data.last_request)),
      item('Аптайм панели', formatUptime(data.uptime_seconds)),
    ].join('');

    $('counters').innerHTML = [
      item('Всего запросов', data.requests),
      item('Из них E2E', data.e2e_requests),
      item('Отклонено plaintext', data.rejected),
    ].join('');

    $('identity').innerHTML = [
      item('Отпечаток', `<code>${escapeHTML(data.fingerprint)}</code>`),
      item('Публичный ключ', `<code title="${escapeHTML(data.public_key)}">${escapeHTML(shortKey(data.public_key))}</code>`),
      item('Режим', data.e2e_enforced ? 'только E2E' : '—'),
    ].join('');

    const services = (data.services || []).map((service) => {
      const state = service.ok ? 'ok' : 'bad';
      const label = service.ok ? `${service.latency_ms} мс` : (service.error || 'нет ответа');
      return `<div class="service">
        <div><strong>${escapeHTML(service.name)}</strong><small>${escapeHTML(service.url || '')}</small></div>
        <span class="pill ${state}" title="${escapeHTML(label)}">${escapeHTML(service.ok ? 'ok' : 'нет')} · ${escapeHTML(label)}</span>
      </div>`;
    }).join('');
    $('services').innerHTML = services || '<p class="muted">Нет сервисов</p>';

    showError($('last-error'), data.last_error || '');
  } catch (error) {
    $('relay-pill').dataset.state = 'offline';
    $('relay-text').textContent = 'панель недоступна';
    showError($('last-error'), error.message);
  }
}

function item(label, value) {
  return `<div class="item"><span class="label">${escapeHTML(label)}</span><span class="value">${value}</span></div>`;
}

// ------------------------------------------------------------------ access

let accessLoading = false;

async function loadAccess() {
  if (accessLoading) return;
  accessLoading = true;
  showError($('access-error'), '');
  $('access-ok').classList.add('hidden');
  try {
    const data = await api('/api/access');
    const rows = [];
    rows.push(`<tr>
      <td>${escapeHTML(data.owner)}</td>
      <td>владелец</td>
      <td><span class="pill ok">активен</span></td>
      <td><input type="checkbox" checked disabled></td>
    </tr>`);
    for (const client of data.clients || []) {
      const state = client.active ? '<span class="pill ok">активен</span>' : '<span class="pill bad">выключен</span>';
      rows.push(`<tr>
        <td>${escapeHTML(client.username)}</td>
        <td>${escapeHTML(client.role)}</td>
        <td>${state}</td>
        <td><input type="checkbox" data-username="${escapeHTML(client.username)}"
             ${client.shared ? 'checked' : ''} ${client.active ? '' : 'disabled'}></td>
      </tr>`);
    }
    if (!data.clients || data.clients.length === 0) {
      rows.push('<tr><td colspan="4" class="muted">Кроме владельца аккаунтов нет. Создайте их в панели relay.</td></tr>');
    }
    $('access-body').innerHTML = rows.join('');
  } catch (error) {
    $('access-body').innerHTML = '<tr><td colspan="4" class="muted">Доступ недоступен</td></tr>';
    showError($('access-error'), error.message);
  } finally {
    accessLoading = false;
  }
}

async function saveAccess() {
  const clients = Array.from(document.querySelectorAll('#access-body input[data-username]'))
    .filter((input) => input.checked && !input.disabled)
    .map((input) => input.dataset.username);
  $('access-save').disabled = true;
  showError($('access-error'), '');
  try {
    await api('/api/access', { method: 'PUT', body: { clients } });
    $('access-ok').classList.remove('hidden');
    await loadAccess();
  } catch (error) {
    showError($('access-error'), error.message);
  } finally {
    $('access-save').disabled = false;
  }
}

// ------------------------------------------------------------------ models

let modelNames = [];

async function loadModels() {
  showError($('models-error'), '');
  try {
    const data = await api('/api/models');
    modelNames = [];
    const rows = (data.models || []).map((model) => {
      const id = model.id || model.model_key || '—';
      modelNames.push(id);
      const state = model.state || '—';
      const loaded = state === 'loaded';
      const actions = loaded
        ? `<button class="small danger" data-unload="${escapeHTML(id)}">Выгрузить</button>`
        : `<button class="small" data-load="${escapeHTML(id)}">Загрузить</button>`;
      return `<tr>
        <td><code>${escapeHTML(id)}</code></td>
        <td>${escapeHTML(state)}</td>
        <td>${escapeHTML(model.max_context_length ?? '—')}</td>
        <td>${escapeHTML(model.quantization ?? '—')}</td>
        <td>${actions}</td>
      </tr>`;
    });
    $('models-body').innerHTML = rows.join('') ||
      '<tr><td colspan="5" class="muted">Моделей нет</td></tr>';
    $('model-list').innerHTML = modelNames
      .map((name) => `<option value="${escapeHTML(name)}"></option>`)
      .join('');
    $('running').textContent = data.running
      ? JSON.stringify(data.running, null, 2)
      : (data.bridge_error || '—');
    if (data.lmstudio_error) showError($('models-error'), data.lmstudio_error);
    if (data.bridge_error && !data.running) {
      showError($('models-error'), `Мостик: ${data.bridge_error}`);
    }
  } catch (error) {
    $('models-body').innerHTML = '<tr><td colspan="5" class="muted">Список недоступен</td></tr>';
    showError($('models-error'), error.message);
  }
}

function loadPayload(form) {
  const data = new FormData(form);
  const payload = {
    model: String(data.get('model') || '').trim(),
    context_length: Number(data.get('context_length') || 0),
    gpu: String(data.get('gpu') || 'max'),
    ttl: Number(data.get('ttl') || 0),
  };
  if (!payload.model) throw new Error('Выберите модель');
  return payload;
}

async function startJob(path, payload, label) {
  $('job-status').textContent = `${label}…`;
  $('job-output').classList.add('hidden');
  try {
    const started = await api(path, { method: 'POST', body: payload });
    if (!started.job) {
      $('job-status').textContent = 'Готово';
      return;
    }
    await pollJob(started.job, label);
  } catch (error) {
    $('job-status').textContent = error.message;
  }
}

async function pollJob(id, label) {
  for (;;) {
    let job;
    try {
      job = await api(`/api/jobs/${encodeURIComponent(id)}`);
    } catch (error) {
      $('job-status').textContent = error.message;
      return;
    }
    if (job.done) {
      $('job-status').textContent = job.error ? `${label}: ошибка` : `${label}: готово`;
      $('job-output').classList.remove('hidden');
      $('job-output').textContent = job.error || JSON.stringify(job.result, null, 2);
      await loadModels();
      return;
    }
    await new Promise((resolve) => setTimeout(resolve, 1200));
  }
}

// ---------------------------------------------------------------- connector

async function enroll(form) {
  const data = new FormData(form);
  const relay = String(data.get('relay') || '').trim();
  const code = String(data.get('code') || '').trim();
  $('enroll-status').textContent = 'Привязываю…';
  try {
    const result = await api('/api/enroll', { method: 'POST', body: { relay, code } });
    $('enroll-status').textContent = `Готово: устройство ${result.device_id}`;
    form.reset();
    await refreshStatus();
  } catch (error) {
    $('enroll-status').textContent = error.message;
  }
}

function renderIdentity() {
  const fingerprint = $('identity').querySelector('code');
  $('identity-detail').innerHTML = `
    <div class="item"><span class="label">Отпечаток</span>
      <span class="value"><code>${fingerprint ? escapeHTML(fingerprint.textContent) : '—'}</code></span></div>
    <div class="item"><span class="label">Статус</span>
      <span class="value">E2E включён, отключить нельзя</span></div>`;
}

// ------------------------------------------------------------------ update

const PHASE_LABELS = {
  starting: 'Подготовка',
  downloading: 'Скачивание',
  verifying: 'Проверка',
  installing: 'Установка',
  restarting: 'Перезапуск',
  done: 'Готово',
  error: 'Ошибка',
};
const RUNNING_PHASES = ['starting', 'downloading', 'verifying', 'installing', 'restarting'];
let updatePolling = null;
let updateStartVersion = null;

async function loadUpdate() {
  try {
    renderUpdate(await api('/api/update'));
  } catch (error) {
    showError($('update-error'), error.message);
  }
}

function renderUpdate(data) {
  if (updateStartVersion === null) {
    updateStartVersion = data.current;
  }
  const running = RUNNING_PHASES.includes(data.phase);
  const lines = [
    item('Текущая версия', escapeHTML(data.current)),
    item('Последняя версия', escapeHTML(data.latest || 'не проверялась')),
  ];
  if (data.last_version) {
    lines.push(item('Обновлено', `${escapeHTML(data.last_version)} · ${formatTime(data.last_at)}`));
  }
  $('update-info').innerHTML = lines.join('');

  $('update-check').disabled = running;
  $('update-apply').disabled = running;
  if (running) {
    $('update-apply').classList.add('hidden');
  } else if (data.available) {
    $('update-apply').classList.remove('hidden');
    $('update-apply').textContent = `Обновить до ${data.latest}`;
  } else {
    $('update-apply').classList.add('hidden');
  }
  if (!running && data.latest && !data.available) {
    $('update-check').textContent = 'Проверить снова';
  } else {
    $('update-check').textContent = 'Проверить обновления';
  }
  showError($('update-error'), data.error || '');

  if (!running && data.current !== updateStartVersion) {
    const label = `Агент обновлён до ${data.current}`;
    updateStartVersion = data.current;
    showTaskbar(label, 100, false);
    setTimeout(hideTaskbar, 3500);
    refreshStatus();
  } else {
    renderTaskbar(data, running);
  }
  if (running) startUpdatePolling();
}

function renderTaskbar(data, running) {
  const bar = $('taskbar');
  if (!running) {
    if (data.phase === 'done') {
      showTaskbar('Готово', 100, false);
      setTimeout(hideTaskbar, 2500);
    } else {
      hideTaskbar();
    }
    return;
  }
  showTaskbar(PHASE_LABELS[data.phase] || 'Обновление агента', data.percent, data.percent < 0);
}

function showTaskbar(label, percent, indeterminate) {
  const bar = $('taskbar');
  const fill = $('taskbar-fill');
  bar.classList.remove('hidden');
  $('taskbar-label').textContent = label;
  if (indeterminate) {
    fill.classList.add('indeterminate');
    fill.style.width = '';
    $('taskbar-percent').textContent = '';
    return;
  }
  fill.classList.remove('indeterminate');
  fill.style.width = `${percent}%`;
  $('taskbar-percent').textContent = `${Math.max(0, percent)}%`;
}

function hideTaskbar() {
  $('taskbar').classList.add('hidden');
}

function startUpdatePolling() {
  if (updatePolling) return;
  let attempts = 0;
  updatePolling = setInterval(async () => {
    attempts += 1;
    if (attempts > 90) {
      stopUpdatePolling();
      return;
    }
    try {
      const data = await api('/api/update');
      renderUpdate(data);
      if (!RUNNING_PHASES.includes(data.phase)) {
        stopUpdatePolling();
      }
    } catch {
      showTaskbar('Перезапуск агента…', 0, true);
    }
  }, 800);
}

function stopUpdatePolling() {
  if (updatePolling) {
    clearInterval(updatePolling);
    updatePolling = null;
  }
}

async function checkUpdate() {
  $('update-check').disabled = true;
  showError($('update-error'), '');
  try {
    renderUpdate(await api('/api/update/check', { method: 'POST', body: {} }));
  } catch (error) {
    showError($('update-error'), error.message);
  } finally {
    $('update-check').disabled = false;
  }
}

async function applyUpdate() {
  $('update-apply').disabled = true;
  showError($('update-error'), '');
  try {
    renderUpdate(await api('/api/update/apply', { method: 'POST', body: {} }));
    startUpdatePolling();
  } catch (error) {
    showError($('update-error'), error.message);
    $('update-apply').disabled = false;
  }
}

// --------------------------------------------------------------------- boot

function switchTab(name) {
  document.querySelectorAll('.tab').forEach((tab) => {
    tab.classList.toggle('active', tab.dataset.tab === name);
  });
  document.querySelectorAll('.panel').forEach((panel) => {
    panel.classList.toggle('hidden', panel.id !== `tab-${name}`);
  });
  if (name === 'access') loadAccess();
  if (name === 'models') loadModels();
  if (name === 'connect') renderIdentity();
  history.replaceState(null, '', `#${name}`);
}

function boot() {
  document.querySelectorAll('.tab').forEach((tab) => {
    tab.addEventListener('click', () => switchTab(tab.dataset.tab));
  });
  $('access-save').addEventListener('click', saveAccess);
  $('models-refresh').addEventListener('click', loadModels);
  $('update-check').addEventListener('click', checkUpdate);
  $('update-apply').addEventListener('click', applyUpdate);
  $('reconnect').addEventListener('click', async () => {
    try {
      await api('/api/reconnect', { method: 'POST', body: {} });
      $('enroll-status').textContent = 'Переподключаю…';
      setTimeout(refreshStatus, 1500);
    } catch (error) {
      $('enroll-status').textContent = error.message;
    }
  });
  $('enroll-form').addEventListener('submit', (event) => {
    event.preventDefault();
    enroll(event.currentTarget);
  });
  $('load-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    try {
      await startJob('/api/models/load', loadPayload(event.currentTarget), 'Загрузка');
    } catch (error) {
      $('job-status').textContent = error.message;
    }
  });
  $('estimate').addEventListener('click', async () => {
    try {
      const payload = loadPayload($('load-form'));
      $('job-status').textContent = 'Считаю оценку…';
      const data = await api('/api/models/estimate', { method: 'POST', body: payload });
      $('job-status').textContent = 'Оценка готова';
      $('job-output').classList.remove('hidden');
      $('job-output').textContent = JSON.stringify(data, null, 2);
    } catch (error) {
      $('job-status').textContent = error.message;
    }
  });
  $('models-body').addEventListener('click', (event) => {
    const load = event.target.closest('[data-load]');
    if (load) {
      $('load-model').value = load.dataset.load;
      $('load-form').requestSubmit();
      return;
    }
    const unload = event.target.closest('[data-unload]');
    if (unload) {
      startJob('/api/models/unload', { model: unload.dataset.unload }, 'Выгрузка');
    }
  });

  refreshStatus();
  loadUpdate();
  setInterval(refreshStatus, 5000);
  const hash = location.hash.replace('#', '');
  if (['overview', 'access', 'models', 'connect'].includes(hash)) switchTab(hash);
}

boot();
