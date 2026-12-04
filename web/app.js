'use strict';
const app = document.getElementById('app');
const tabs = ['Overview', 'Console', 'Settings', 'Mods', 'Backups', 'Activity'];
const desktopKey = new URLSearchParams(location.hash.slice(1)).get('desktop');
const isDesktop = Boolean(desktopKey) || typeof window.clxtchOpenLink === 'function';
if (desktopKey) history.replaceState(null,'',location.pathname + '#fleet');
const $ = (id) => document.getElementById(id);
const esc = (text = '') => String(text ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const state = {
  session: null, servers: [], catalog: [], route: null, detail: null,
  target: '', query: '', category: '', filter: false,
};
let toastTimer;
let navigation = 0;
let pollController;

async function request(path, options = {}) {
  const { body, ...init } = options;
  const headers = new Headers(init.headers);
  let data = body;
  if (body && !(body instanceof Blob)) {
    headers.set('Content-Type', 'application/json');
    data = JSON.stringify(body);
  }
  const response = await fetch('/api' + path, { ...init, headers, body: data });
  if (!response.ok) {
    const error = await response.json().catch(() => ({}));
    const failure = new Error(error.error || `Request failed (${response.status}).`);
    failure.status = response.status;
    throw failure;
  }
  return response.status === 204 || response.status === 202 ? null : response.json();
}

function readRoute() {
  const [view, id, tab] = location.hash.slice(1).split('/');
  if (view === 'server' && /^[a-f0-9]{16}$/.test(id ?? '')) {
    return { view, id, tab: tabs.find(name => name.toLowerCase() === tab) || 'Overview' };
  }
  return { view: view === 'catalog' ? 'catalog' : 'fleet', id: '', tab: '' };
}

const linkFor = (id, tab = 'overview') => '#server/' + id + '/' + tab.toLowerCase();
const endpoint = (id) => '/servers/' + id;

function html(id, content) {
  const el = $(id);
  if (el && el.dataset.content !== content) {
    el.innerHTML = content;
    el.dataset.content = content;
  }
}

function notice(message, danger = false) {
  const toast = $('message');
  if (!toast) return;
  clearTimeout(toastTimer);
  toast.textContent = message;
  toast.classList.toggle('form-error', danger);
  toast.setAttribute('role', danger ? 'alert' : 'status');
  toast.hidden = false;
  toastTimer = setTimeout(() => { toast.hidden = true; }, danger ? 9000 : 3600);
}

function signIn() {
  pollController?.abort();
  state.session = null;
  state.servers = [];
  state.detail = null;
  state.route = null;
  app.innerHTML = `<main class="login"><section class="panel" aria-labelledby="sign-in-title">
    <div id="login-brand"></div><h1 id="sign-in-title">Sign in</h1>
    <p class="muted">Enter the manager password shown in the launcher window.</p>
    <form id="login-form" class="form"><label>Manager password<input name="password" type="password" required autocomplete="current-password"></label>
      <p id="login-error" class="form-error" role="alert" hidden></p><button class="button primary" type="submit">Sign in</button>
    </form></section></main>`;
  $('login-brand').append($('brand').content.cloneNode(true));
}

function shell(session) {
  state.session = session;
  app.replaceChildren($('shell').content.cloneNode(true));
  $('rail-brand').append($('brand').content.cloneNode(true));
  $('build').textContent = 'Version ' + session.version;
  if (isDesktop) $('host-badge').textContent = 'Windows app';
  void navigate();
}

function updateRail() {
  html('instance-nav', state.servers.map(server => `<a href="${linkFor(server.id)}" ${state.route.id === server.id ? 'aria-current="location"' : ''}>
    <i class="dot ${server.running ? 'running' : server.lastError ? 'failed' : ''}" aria-hidden="true"></i>
    <span class="instance-name">${esc(server.name)}</span></a>`).join('') || '<span class="rail-label">No servers yet</span>');
  document.querySelectorAll('[data-nav]').forEach(a => {
    const active = a.dataset.nav === (state.route.view === 'server' ? 'fleet' : state.route.view);
    if (active) a.setAttribute('aria-current', 'page');
    else a.removeAttribute('aria-current');
  });
  $('crumb').textContent = state.route.view === 'server' ? state.detail?.server.name || 'Server'
    : state.route.view === 'catalog' ? 'Mod browser' : 'Server fleet';
}

function status(server) {
  const [label, kind] = server.busy ? [server.busy, 'working']
    : server.running ? (server.ready ? ['Ready', 'running'] : ['Loading world', 'working'])
    : server.lastError ? ['Needs attention', 'failed']
    : server.installed ? ['Stopped', ''] : ['Setup required', ''];
  return `<span class="status ${kind}"><i class="dot ${kind}" aria-hidden="true"></i>${esc(label)}</span>`;
}

function stat(label, value) {
  return `<article class="stat"><span>${esc(label)}</span><strong>${esc(value)}</strong></article>`;
}

function command(label, action, id, options = {}) {
  const { disabled, primary, danger, confirm, item } = options;
  return `<button type="button" class="button ${primary ? 'primary' : ''} ${danger ? 'danger' : ''}" data-action="${esc(action)}"
    data-server="${esc(id)}" ${disabled ? 'disabled' : ''} ${confirm ? `data-confirm="${esc(confirm)}"` : ''}
    ${item ? `data-item="${esc(item)}"` : ''}>${esc(label)}</button>`;
}

function fleet() {
  $('main').innerHTML = `<div class="layout"><section class="hero"><div><h1>Server fleet</h1><p>Run and look after your Sons of the Forest dedicated servers.</p></div><a class="button" href="#catalog">Browse mods</a></section>
    <section class="cards" id="fleet-stats" aria-label="Fleet health"></section>
    <section class="panel" aria-labelledby="fleet-title"><div class="panel-head"><div><h2 id="fleet-title">Dedicated servers</h2><p id="fleet-count"></p></div>
    <label><span class="sr">Search servers</span><input type="search" id="fleet-query" placeholder="Search servers"></label></div><div id="fleet-list"></div></section></div>`;
  updateFleet();
}

function updateFleet() {
  const all = state.servers;
  html('fleet-stats', [
    stat('Total servers', all.length), stat('Ready', all.filter(s => s.ready).length),
    stat('Working', all.filter(s => s.busy || (s.running && !s.ready)).length), stat('Needs attention', all.filter(s => s.lastError && !s.busy).length),
  ].join(''));
  const term = $('fleet-query').value.trim().toLowerCase();
  const rows = all.filter(server => server.name.toLowerCase().includes(term));
  $('fleet-count').textContent = `${rows.length} of ${all.length} servers`;
  if (!rows.length) {
    html('fleet-list', all.length ? '<div class="empty"><h3>No matching servers</h3></div>' :
      '<div class="empty"><h3>No servers yet</h3><p>Create an instance and let SteamCMD install the dedicated server.</p><button type="button" class="button primary" data-action="create">Create your first server</button></div>');
    return;
  }
  html('fleet-list', `<div class="table-wrap fleet-table"><table><thead><tr><th scope="col">Server</th><th scope="col">Status</th><th scope="col" class="secondary">Game port</th><th scope="col" class="secondary">RedLoader</th></tr></thead>
    <tbody>${rows.map(server => `<tr><td><a class="row-name" href="${linkFor(server.id)}">${esc(server.name)}</a>
    <small>${esc(server.mode)} · ${server.maxPlayers} slots</small></td><td>${status(server)}</td><td class="secondary"><code>${server.gamePort}/UDP</code></td>
    <td class="secondary">${server.loader ? 'Installed' : '—'}</td></tr>`).join('')}</tbody></table></div>`);
}

function serverPage() {
  const route = state.route;
  $('main').innerHTML = `<div class="layout"><div id="server-head"></div><div id="server-error" role="status"></div>
    <nav class="tabs" aria-label="Server pages">${tabs.map(tab => `<a href="${linkFor(route.id,tab)}" ${route.tab === tab ? 'aria-current="page"' : ''}>${tab}</a>`).join('')}</nav>
    <div id="server-tab" class="layout"></div></div>`;
  if (route.tab === 'Settings') settingsPage();
  if (route.tab === 'Console') $('server-tab').innerHTML = `<section class="panel console">
    <div class="panel-head"><div><h2>Server console</h2><p>Live output from SteamCMD and the game process.</p></div><div class="actions">
    <label><span class="sr">Filter logs</span><input type="search" id="log-query" placeholder="Filter logs"></label>
    <button type="button" class="button" data-action="download-log">Download logs</button></div></div><pre id="logs" tabindex="0" aria-label="Console output"></pre></section>`;
  if (route.tab === 'Mods') $('server-tab').innerHTML = `<section class="panel" id="loader-panel"></section><section class="panel" id="installed-panel"></section>
    <section class="panel"><div class="panel-head"><div><h2>Import mod ZIP</h2><p>Use a RedLoader package from an author you trust. Check dedicated-server support first.</p></div></div>
    <form id="mod-upload" class="form"><fieldset id="mod-fields"><div class="form-body"><label>Archive<input type="file" name="file" accept=".zip,application/zip" required></label>
    <label class="check"><input type="checkbox" required> I trust this package and have checked its dedicated server compatibility.</label>
    <div><button class="button primary" type="submit">Install ZIP</button></div></div></fieldset></form></section>`;
  if (route.tab === 'Backups') $('server-tab').innerHTML = '<section class="panel" id="backup-panel"></section>';
  if (route.tab === 'Activity') $('server-tab').innerHTML = '<section class="panel" id="activity-panel"></section>';
  updateServer();
}

function power(server) {
  const disabled = Boolean(server.busy);
  if (server.running) return [
    command('Restart', 'restart', server.id, { disabled, confirm: 'Restart after the next autosave? Players will be disconnected.' }),
    command('Stop', 'stop', server.id, { disabled, primary: true, confirm: 'Stop after the next autosave? Players will be disconnected.' }),
  ].join('');
  if (server.installed) return command('Start', 'start', server.id, { disabled, primary: true });
  return command('Install & start', 'install-start', server.id, { disabled, primary: true }) +
    command('Install only', 'install', server.id, { disabled });
}

function updateServer() {
  const {server,settings,mods,backups,activity} = state.detail;
  const offlineOnly = Boolean(server.running || server.busy);
  html('server-head', `<section class="hero"><div><h1>${esc(server.name)}</h1><p>${status(server)} · ${esc(server.mode)} · ${server.maxPlayers} slots</p></div>
    <div class="actions">${power(server)}</div></section>`);
  html('server-error', server.lastError ? `<p class="error-panel">${esc(server.lastError)}</p>` : '');
  if (state.route.tab === 'Overview') {
    html('server-tab', `<section class="cards" aria-label="Server settings overview">${[
      stat('Last autosave', server.lastSave ? formatTime(server.lastSave) : '—'), stat('Online since', server.startedAt ? formatTime(server.startedAt) : '—'), stat('Save slot', settings.SaveSlot), stat('Installed mods', mods.length),
    ].join('')}</section>
    <section class="panel"><div class="panel-head"><div><h2>Connection</h2><p>${settings.LanOnly ? 'Listed on the local network.' : 'Public listing depends on firewall and forwarding.'} These ports use UDP.</p></div></div>
      <div class="join-lines"><div><small>Game</small><strong>${settings.GamePort}</strong></div><div><small>Query</small><strong>${settings.QueryPort}</strong></div>
      <div><small>BlobSync</small><strong>${settings.BlobSyncPort}</strong></div></div></section>
    <section class="panel"><div class="panel-head"><div><h2>Maintenance</h2><p>Validate the Steam installation or open recent output.</p></div>
      <div class="actions"><a class="button" href="${linkFor(server.id,'console')}">Open console</a>
      ${command('Install or validate', 'install', server.id,{ disabled:offlineOnly })}
        ${isDesktop ? command('Open server folder','open-data',server.id) : ''}
        ${server.ready ? command('Back up & restart','backup-restart',server.id,{disabled:!!server.busy,confirm:'Stop the server, back up its saved worlds, then restart it? Connected players will be disconnected.'}) : ''}
      ${server.running ? command('Force stop','force-stop', server.id,{disabled:!!server.busy,danger:true,confirm:'Force stop the game process? Progress since the last autosave can be lost.'}) : ''}</div></div></section>`);
  }
  if (state.route.tab === 'Console') updateLog();
  if (state.route.tab === 'Settings') {
    $('settings-fields').disabled = offlineOnly;
    $('owners-fields').disabled = offlineOnly;
    $('settings-hint').textContent = offlineOnly ? 'Stop the server and wait for operations to finish before editing.' : 'Changes take effect the next time the server starts.';
  }
  if (state.route.tab === 'Mods') {
    html('loader-panel', `<div class="panel-head"><div><h2>RedLoader</h2><p>${server.loader ? 'Installed on this instance.' : `Install RedLoader ${esc(state.session.loaderVersion)} before adding server mods.`}</p></div>
    <div class="actions">${server.loader ? '' : command('Install RedLoader','loader',server.id,{primary:true,disabled:offlineOnly || !server.installed})}
    <a class="button" href="#catalog">Browse mods</a></div></div>`);
    html('installed-panel', `<div class="panel-head"><div><h2>Installed mods</h2><p>Packages installed through this manager.</p></div></div>
    ${mods.map(mod => `<div class="detail-row"><div><strong>${esc(mod.name)}</strong><small>${esc(mod.author)} · ${esc(mod.version)}</small></div>
      ${command('Remove','remove-mod',server.id,{item:mod.id,disabled:offlineOnly,danger:true,confirm:`Remove ${mod.name}? Check the author's save compatibility notes first.`})}</div>`).join('') ||
    '<div class="pad muted">No managed mods installed.</div>'}`);
    $('mod-fields').disabled = offlineOnly || !server.loader || !server.installed;
  }
  if (state.route.tab === 'Activity') {
    html('activity-panel', `<div class="panel-head"><div><h2>Operation history</h2><p>The latest 60 completed operations are kept across app restarts.</p></div></div>` +
      (activity.length ? `<div class="table-wrap"><table><thead><tr><th scope="col">Operation</th><th scope="col">Result</th><th scope="col">Time</th></tr></thead>
      <tbody>${activity.slice().reverse().map(item => `<tr><td><strong>${esc(item.operation)}</strong>${item.detail ? `<small>${esc(item.detail)}</small>` : ''}</td>
      <td><span class="status ${item.outcome === 'Failed' ? 'failed' : 'running'}">${esc(item.outcome)}</span></td>
      <td><time datetime="${esc(item.at)}">${esc(new Date(item.at).toLocaleString())}</time></td></tr>`).join('')}</tbody></table></div>`
      : '<div class="pad muted">No operations recorded yet.</div>'));
  }
  if (state.route.tab === 'Backups') {
    html('backup-panel', `<div class="panel-head"><div><h2>World backups</h2><p>Back up and restore saved worlds while the server is stopped.</p></div>
    ${command('Create backup','backup',server.id,{disabled:offlineOnly,primary:true})}</div>` +
    backups.map(backup => `<div class="detail-row"><div><strong>${esc(backup.name)}</strong><small>${formatSize(backup.bytes)}</small></div><div class="actions">
      <a class="button" href="/api/servers/${server.id}/backups/${encodeURIComponent(backup.name)}">Download</a>
      ${command('Restore','restore',server.id,{item:backup.name,disabled:offlineOnly,confirm:'Replace the current saved worlds with this backup? The current saves are backed up first.'})}</div></div>`).join('') +
    (backups.length ? '' : '<div class="pad muted">No backups yet.</div>'));
  }
}

function formatTime(value) {
  return new Date(value).toLocaleTimeString([], {hour:'numeric',minute:'2-digit'});
}

function formatSize(bytes) {
  return bytes >= 1<<20 ? (bytes / (1<<20)).toFixed(1) + ' MiB' : (bytes / 1024).toFixed(1) + ' KiB';
}

function displayedLogs() {
  const query = $('log-query')?.value.trim().toLowerCase() || '';
  return (state.detail?.lines || []).filter(line => line.toLowerCase().includes(query));
}

function updateLog() {
  const logs = $('logs');
  if (!logs) return;
  const follow = logs.scrollHeight - logs.scrollTop - logs.clientHeight < 32;
  const lines = displayedLogs();
  const text = lines.length ? lines.join('\n') : $('log-query').value ? 'No matching lines.' : 'Waiting for server output.';
  if (logs.textContent !== text) {
    logs.textContent = text;
    if (follow) logs.scrollTop = logs.scrollHeight;
  }
}

function settingsPage() {
  const {settings,owners,policy} = state.detail;
  const input = (name,label,min,max) => `<label>${label}<input name="${name}" type="number" value="${settings[name]}" min="${min}" max="${max}" required></label>`;
  const modes = ['Normal','Hard','HardSurvival','Peaceful','Creative','Custom'];
  $('server-tab').innerHTML = `<section class="panel"><div class="panel-head"><div><h2>Game settings</h2><p id="settings-hint"></p></div></div>
    <form id="settings-form" class="form"><fieldset id="settings-fields"><div class="form-body">
    <label>Server name<input name="ServerName" value="${esc(settings.ServerName)}" maxlength="80" required></label>
    <div class="field-grid">
      <label>Game mode<select name="GameMode">${modes.map(mode => `<option ${mode === settings.GameMode ? 'selected' : ''}>${mode}</option>`).join('')}</select></label>
      <label>Game password<input name="Password" type="password" autocomplete="new-password" value="${esc(settings.Password)}" maxlength="40"></label>
      ${input('MaxPlayers','Maximum players',1,8)} ${input('SaveSlot','Save slot',1,999999)}
      ${input('SaveInterval','Autosave interval (seconds)',60,86400)}
    </div>
    <div class="field-grid three">${input('GamePort','Game port',1024,65535)} ${input('QueryPort','Query port',1024,65535)}
      ${input('BlobSyncPort','BlobSync port',1024,65535)}</div>
    <label class="check"><input name="LanOnly" type="checkbox" ${settings.LanOnly ? 'checked' : ''}> LAN access only</label>
    <label class="check"><input name="SkipNetworkAccessibilityTest" type="checkbox" ${settings.SkipNetworkAccessibilityTest ? 'checked' : ''}> Skip the game's network accessibility test</label>
    <details><summary>Advanced rules</summary><div class="form-body pad">
      <label>Game settings JSON<textarea name="GameSettings">${esc(JSON.stringify(settings.GameSettings ?? {},null,2))}</textarea></label>
      <label>Custom game mode JSON<textarea name="CustomGameModeSettings">${esc(JSON.stringify(settings.CustomGameModeSettings ?? {},null,2))}</textarea></label>
    </div></details>
    <div><button class="button primary" type="submit">Save settings</button></div></div></fieldset></form></section>
    <section class="panel"><div class="panel-head"><div><h2>Server owners</h2><p>Add a SteamID64 on each line.</p></div></div>
    <form id="owners-form" class="form"><fieldset id="owners-fields"><div class="form-body"><label>SteamID64 list<textarea name="owners" spellcheck="false">${esc(owners)}</textarea></label>
    <div><button class="button" type="submit">Save owners</button></div></div></fieldset></form></section>
    <section class="panel"><div class="panel-head"><div><h2>Startup</h2><p>Autostart applies after the game has been installed.</p></div></div>
      <form id="policy-form" class="form"><label class="check"><input name="autoStart" type="checkbox" ${policy.autoStart ? 'checked' : ''}> Start this server when the manager opens</label>
      <div><button class="button" type="submit">Save startup settings</button></div></form></section>`;
}

function catalogPage() {
  $('main').innerHTML = `<div class="layout"><section class="hero"><div><h1>Mod browser</h1><p>Find RedLoader packages listed for dedicated servers and install them to an instance.</p></div>
    <a class="button" href="https://sotf-mods.com/mods" target="_blank" rel="noreferrer">Open SOTF Mods ↗</a></section>
    <section class="panel"><div class="catalog-tools">
      <label>Search mods<input type="search" id="mod-query" placeholder="Name, author or feature"></label>
      <label>Category<select id="mod-category"><option value="">All categories</option>
      ${[...new Set(state.catalog.map(item => item.category))].sort().map(category => `<option>${esc(category)}</option>`).join('')}</select></label>
      <label>Target server<select id="mod-target"></select></label></div>
      <div class="detail-row"><small id="catalog-state"></small><div class="actions"><label class="check">
        <input type="checkbox" id="mod-installed"> Installed only</label><a id="mod-manage" hidden>Manage installed mods ↗</a></div></div>
    </section><section id="catalog-list" class="mod-grid" aria-label="Mod packages"></section></div>`;
  $('mod-query').value = state.query;
  $('mod-category').value = state.category;
  $('mod-installed').checked = state.filter;
  updateCatalog();
}

function updateCatalog() {
  html('mod-target', state.servers.length
    ? state.servers.map(server => `<option value="${server.id}">${esc(server.name)}</option>`).join('')
    : '<option value="">No servers</option>');
  const server = state.servers.find(server => server.id === state.target);
  $('mod-target').value = state.target;
  $('mod-manage').hidden = !server;
  if (server) $('mod-manage').href = linkFor(server.id,'mods');
  $('catalog-state').textContent = !server ? 'Create a server to install mods.'
    : server.busy ? `${server.busy}…` : server.running ? 'Stop the server before installing mods.'
    : !server.installed ? 'Install the game server first.' : !server.loader ? 'Install RedLoader from the server’s Mods tab first.'
    : `Ready to install on ${server.name}.`;
  const installed = new Set((state.detail?.mods || []).map(mod => mod.id.toLowerCase()));
  const term = state.query.trim().toLowerCase();
  const visible = state.catalog.filter(item => [item.name,item.author,item.summary].join(' ').toLowerCase().includes(term)
    && (!state.category || item.category === state.category) && (!state.filter || installed.has(item.id.toLowerCase())));
  const paused = !server || !server.installed || !server.loader || server.running || !!server.busy;
  html('catalog-list', !visible.length ? '<div class="panel empty"><h3>No matching mods</h3></div>' : visible.map(item => {
    const added = installed.has(item.id.toLowerCase());
    return `<article class="panel mod"><div class="mod-head"><div><h2>${esc(item.name)}</h2><small>${esc(item.author)} · v${esc(item.version)}</small></div>
      <span class="label">${esc(item.category)}</span></div><p>${esc(item.summary)}</p><small>${esc(item.players)}</small>
      <div class="actions">${command(added ? 'Installed' : 'Install mod','catalog-install',state.target,{item:item.id,disabled:added || paused,
        primary:true,confirm:`Install ${item.name} ${item.version}? ${item.players === 'Every player' ? 'Everyone needs the same mod version.' : 'Only the host needs this package.'}`})}
        <a class="button" href="${esc(item.source)}" target="_blank" rel="noreferrer">Source ↗</a></div></article>`;
  }).join(''));
}

async function poll(reset = false) {
  if (!state.session || !state.route) return;
  pollController?.abort();
  const control = new AbortController();
  pollController = control;
  const options = {signal:control.signal};
  const route = state.route;
  try {
    const [servers, catalogList] = await Promise.all([
      request('/servers',options), route.view === 'catalog' && !state.catalog.length ? request('/catalog',options) : Promise.resolve(null),
    ]);
    if (control.signal.aborted) return;
    state.servers = servers;
    if (catalogList) state.catalog = catalogList;
    if (!servers.some(server => server.id === state.target)) state.target = servers[0]?.id || '';
    const id = route.view === 'server' ? route.id : route.view === 'catalog' ? state.target : '';
    const detail = id ? await request(endpoint(id),options) : null;
    if (control.signal.aborted) return;
    state.detail = detail;
    updateRail();
    if (route.view === 'catalog') reset || !$('catalog-list') ? catalogPage() : updateCatalog();
    else if (route.view === 'server') reset || !$('server-tab') ? serverPage() : updateServer();
    else reset || !$('fleet-list') ? fleet() : updateFleet();
  } catch (err) {
    if (control.signal.aborted) return;
    if (err.status === 401) { signIn(); return; }
    if (reset) $('main').innerHTML = `<section class="panel empty"><h2>Unable to load this page</h2><p>${esc(err.message)}</p><a href="#fleet">Back to server fleet</a></section>`;
    else notice(err.message,true);
  } finally {
    if (pollController === control) pollController = null;
  }
}

async function navigate() {
  if (!state.session) return;
  const turn = ++navigation;
  const next = readRoute();
  if (next.view === 'catalog' && state.route?.id) state.target = state.route.id;
  state.route = next;
  $('rail').classList.remove('open');
  app.querySelector('.menu').setAttribute('aria-expanded','false');
  await poll(true);
  if (turn === navigation) $('main')?.focus({preventScroll:true});
}

function createDialog() {
  const form = $('create-form');
  form.reset();
  $('create-error').hidden = true;
  const used = new Set(state.servers.flatMap(server => [server.gamePort,server.queryPort,server.blobPort]));
  for (let offset = 0; offset < 1024; offset++) {
    if ([8766,27016,9700].some(port => used.has(port + offset))) continue;
    for (const [name,port] of Object.entries({GamePort:8766,QueryPort:27016,BlobSyncPort:9700})) form.elements[name].value = port + offset;
    break;
  }
  $('create-dialog').showModal();
}

async function act(button) {
  const action = button.dataset.action;
  if (action === 'create') { createDialog(); return; }
  if (action === 'close-create') { $('create-dialog').close(); return; }
  if (action === 'open-data') { await window.clxtchOpenData(button.dataset.server || ''); return; }
  if (action === 'menu') { button.setAttribute('aria-expanded', String($('rail').classList.toggle('open'))); return; }
  if (action === 'signout') { await request('/session',{method:'DELETE'}); signIn(); return; }
  if (action === 'download-log') {
    const lines = displayedLogs();
    if (!lines.length) return;
    const url = URL.createObjectURL(new Blob([lines.join('\n')+'\n'],{type:'text/plain'}));
    const a = document.createElement('a');
    a.href = url;
    a.download = 'sotf-console.log';
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
    return;
  }
  if (button.dataset.confirm && !window.confirm(button.dataset.confirm)) return;

  const base = endpoint(button.dataset.server);
  const item = encodeURIComponent(button.dataset.item || '');
  const target = action === 'catalog-install' || action === 'remove-mod' ? base + '/mods/' + item
    : action === 'restore' ? base + '/backups/' + item + '/restore' : base + '/actions/' + action;
  button.disabled = true;
  try {
    await request(target,{method:action === 'remove-mod' ? 'DELETE' : 'POST'});
    notice('Operation started. Follow progress in Console.');
    await poll();
  } finally { if (button.isConnected) button.disabled = false; }
}

function values(form) {
  const result = {};
  for (const el of form.elements) {
    if (!el.name || el.type === 'submit') continue;
    if (el.type === 'number') result[el.name] = el.valueAsNumber;
    else if (el.type === 'checkbox') result[el.name] = el.checked;
    else if (el.name.endsWith('Settings')) {
      const rules = JSON.parse(el.value || '{}');
      if (!rules || Array.isArray(rules) || typeof rules !== 'object') throw new Error('Advanced rules must be JSON objects.');
      result[el.name] = rules;
    } else result[el.name] = el.value;
  }
  return result;
}

async function submit(form, button) {
  const action = form.id;
  button?.setAttribute('disabled','');
  try {
    if (action === 'login-form') {
      shell(await request('/session',{method:'POST',body:values(form)}));
      return;
    }
    const base = endpoint(state.route.id);
    if (action === 'create-form') {
      const created = await request('/servers',{method:'POST',body:values(form)});
      $('create-dialog').close();
      location.hash = linkFor(created.id,button?.value === 'yes' ? 'console' : 'overview');
      if (button?.value === 'yes') await request(endpoint(created.id)+'/actions/install-start',{method:'POST'});
    } else if (action === 'mod-upload') {
      const upload = form.elements.file.files[0];
      if (!upload) throw new Error('Select a ZIP archive.');
      await request(base+'/mods/upload',{method:'POST',body:upload});
      form.reset();
      notice('Mod import started.');
    } else if (action === 'settings-form' || action === 'owners-form' || action === 'policy-form') {
      const suffix = action === 'settings-form' ? '/settings' : action === 'policy-form' ? '/policy' : '/owners';
      await request(base+suffix,{method:'PUT',body:values(form)});
      notice('Changes saved.');
    }
    await poll();
  } catch (err) {
    const hint = action === 'login-form' ? $('login-error') : action === 'create-form' && $('create-dialog').open ? $('create-error') : null;
    if (hint) { hint.textContent = err.message; hint.hidden = false; }
    else notice(err.message,true);
  } finally { if (button?.isConnected) button.disabled = false; }
}

app.addEventListener('click', event => {
  const source = event.target.closest('a[target="_blank"]');
  if (source && isDesktop && typeof window.clxtchOpenLink === 'function') {
    event.preventDefault();
    void window.clxtchOpenLink(source.href).catch(err => notice(err.message || String(err),true));
    return;
  }
  const button = event.target.closest('[data-action]');
  if (button) void act(button).catch(err => notice(err.message,true));
});
app.addEventListener('submit', event => { event.preventDefault(); void submit(event.target,event.submitter); });
app.addEventListener('input', event => {
  if (event.target.id === 'fleet-query') updateFleet();
  if (event.target.id === 'log-query') updateLog();
  if (event.target.id === 'mod-query') { state.query = event.target.value; updateCatalog(); }
});
app.addEventListener('change', event => {
  if (event.target.id === 'mod-target') { state.target = event.target.value; state.detail = null; void poll(); }
  if (event.target.id === 'mod-category') { state.category = event.target.value; updateCatalog(); }
  if (event.target.id === 'mod-installed') { state.filter = event.target.checked; updateCatalog(); }
});
window.addEventListener('hashchange', () => { void navigate(); });
setInterval(() => { if (!document.hidden && !pollController) void poll(); }, 2200);
const session = desktopKey
  ? request('/desktop-session',{method:'POST',body:{key:desktopKey}})
  : request('/session');
session.then(shell, signIn);
