const invoke = window.__TAURI__.core.invoke;
const form = document.querySelector('#connection');
const field = (name) => form.elements.namedItem(name);
const element = (id) => document.getElementById(id);
const STEPS = {
  local: ['choose', 'options'],
  direct: ['choose', 'server', 'secret', 'options'],
  relay: ['choose', 'server', 'secret', 'device', 'options', 'host-begin', 'accept'],
};
const TITLES = { choose: 'Option', server: 'Server', secret: 'Sign in', device: 'Device', options: 'Options', 'host-begin': 'Host', accept: 'Accept' };
const ALL_STEPS = ['choose', 'server', 'secret', 'device', 'host-begin', 'accept', 'options'];
const RELAY_STATUS = {sign_in_required:'Sign in again, then reconnect with saved trust. Your device keys and host acceptance are unchanged.',pairing:'Proving the host and this device…',awaiting_accept:'Accept on the host. The board opens automatically.',connecting:'Reconnecting with saved trust…',ready:'Relay connected.',reconnecting:'Connection lost. Reconnecting with saved trust…',unavailable:'Host or relay unavailable. Retrying saved trust only.',failed:'Pairing failed or expired. Reconnect saved trust, or explicitly start a new pairing.',cancelled:'Cancelled. Reconnect saved trust, or explicitly start a new pairing.'};
const PAIRING_PHASES = ['pairing', 'awaiting_accept', 'connecting', 'reconnecting', 'unavailable'];
let current;
let relayAuth;
let signingIn = false;
let busy = false;
let terminalState;
let terminalIdentity;
let terminalConfirmIdentity;
let terminalBusy = false;

let position = 0;
const relayOrigin = () => field('relay_origin').value.trim().replace(/\/+$/, '');
const relayAuthMatches = () => relayAuth?.origin === relayOrigin() && relayAuth.allowHttp === field('relay_allow_loopback_http').checked;
const mode = () => field('mode').value || '';
const steps = () => STEPS[mode()] || STEPS.direct.slice(0, 1);
const step = () => steps()[Math.min(position, steps().length - 1)];
function sameRelay(config) {
  return config?.mode === 'relay' && config.origin === field('relay_origin').value.trim().replace(/\/+$/, '') && config.host_id === field('host_id').value.trim();
}
function show() {
  const list = steps();
  position = Math.min(position, list.length - 1);
  const now = list[position];
  for (const name of ALL_STEPS) element('step-' + name).hidden = name !== now;
  element('progress').replaceChildren();
  list.forEach((name, index) => {
    const item = document.createElement('li');
    item.textContent = TITLES[name];
    item.className = index < position ? 'done' : index === position ? 'current' : '';
    element('progress').append(item);
  });
  const auth = field('auth').value;
  element('server-direct').hidden = mode() !== 'direct';
  element('server-relay').hidden = mode() !== 'relay';
  element('secret-direct').hidden = mode() !== 'direct';
  const admissionMode = relayAuthMatches() ? relayAuth.mode : '';
  element('relay-manual').hidden = mode() !== 'relay' || admissionMode !== 'client-id';
  element('secret-relay').hidden = mode() !== 'relay' || admissionMode !== 'client-id';
  element('relay-oidc').hidden = mode() !== 'relay' || admissionMode !== 'oidc';
  element('relay-sign-in-cancel').hidden = !signingIn;
  element('token-help').hidden = auth !== 'token';
  element('username-label').hidden = auth !== 'basic';
  element('secret-label').hidden = auth === 'none';
  element('remember-label').hidden = auth === 'none';
  element('secret-title').textContent = auth === 'basic' ? 'Password' : 'Login token';
  const last = position === list.length - 1;
  const connecting = ['local', 'direct'].includes(mode()) && now === 'options';
  element('back').hidden = position === 0 || now === 'accept';
  element('next').hidden = (now === 'secret' && mode() === 'relay' && admissionMode === 'oidc' && !relayAuth.host_id) || now === 'accept' && !['failed', 'cancelled', 'sign_in_required'].includes(current?.relay?.phase);
  element('next').textContent = now === 'accept' && current?.relay?.phase === 'sign_in_required' ? 'Sign in again' : connecting ? 'Connect' : now === 'host-begin' ? 'Start pairing' : now === 'accept' ? 'Start a new pairing' : 'Next';
  element('reconnect').hidden = !(now === 'host-begin' && sameRelay(current?.config));
  element('reconnect-hint').hidden = element('reconnect').hidden;
  if (last && now === 'accept') element('back').hidden = !['failed', 'cancelled', 'sign_in_required'].includes(current?.relay?.phase);
}
function render(state, load = false) {
  if (!state.connected || current?.forward_generation !== state.forward_generation) {
    element('forward-app').replaceChildren();
    showExposures([]);
    for (const id of ['preview-forward','expose-forward']) element(id).disabled = true;
    if (state.connected) element('forward-exposure-status').textContent = 'Refresh apps and status to see active previews and exposures.';
  }
  const first = current === undefined;
  current = state;
  if (load && state.config) {
    field('mode').value = state.config.mode;
    for (const name of ['origin','auth','username','notification_mode']) field(name).value = state.config[name];
    field('relay_origin').value = state.config.mode === 'relay' ? state.config.origin : '';
    field('host_id').value = state.config.host_id || '';
    field('relay_allow_loopback_http').checked = !!state.config.relay_allow_loopback_http;
    for (const name of ['remember','notifications','stop_with_window']) field(name).checked = state.config[name];
    field('auto_connect').checked = state.config.auto_connect ?? true;
  }
  if (load && !field('device_name').value) field('device_name').value = state.config?.device_name || state.device_name || '';
  if (state.android) {
    element('option-local').hidden = true;
    if (mode() === 'local') field('mode').value = 'direct';
    element('stop-with-window-label').hidden = true;
    element('close-hint').hidden = true;
    field('stop_with_window').checked = false;
    // Android's default is the foreground mode, until the user saved another choice.
    if (load && !state.config) field('notification_mode').value = 'foreground';
  } else {
    element('option-local').hidden = false;
  }
  const relay = state.relay;
  const info = relay?.phase === 'awaiting_accept' ? relay.pairing : null;
  element('pair-info').hidden = !info;
  element('pair-pin').textContent = info?.pin || '';
  element('pair-command').textContent = info ? `omo relay pair accept ${info.pin}` : '';
  element('pair-public-key').textContent = info?.public_key || '';
  element('pair-key-command').textContent = info ? `omo relay pair accept --public-key ${info.public_key} -- ${info.aid}` : '';
  element('relay-status').textContent = RELAY_STATUS[relay?.phase] || '';
  // A pairing in progress, from this window or an earlier one, belongs on its own step.
  if (mode() === 'relay' && PAIRING_PHASES.includes(relay?.phase)) position = steps().indexOf('accept');
  else if (first && state.connected && mode()) position = steps().length - 1;
  element('disconnect').hidden = !state.connected && !PAIRING_PHASES.includes(relay?.phase);
  element('notification-mode-label').hidden = !state.android;
  element('saved-hint').hidden = !(state.connected || state.config?.remember);
  element('recovery').hidden = !state.recovery;
  element('status').textContent = state.connected ? (state.error ? 'Connected. Notification status needs attention.' : state.polling ? 'Connected. System notifications are active.' : 'Connected. Native notification polling is off or unavailable on this server.') : 'Choose how to reach your omo.';
  element('problem').textContent = state.error;
  element('problem').hidden = !state.error;
  showLinkHosts(state.link_hosts ?? []);
  element('forwards').hidden = state.android || !state.connected || !(state.forward_tunnel || state.browser_tunnel);
  element('proxy-browser').hidden = !state.connected || !state.browser_tunnel;
  showPorts(state);
  showTerminal(state);
  show();
}
async function action(fn) {
  if (busy) return;
  busy = true;
  hideTerminalConfirmation();
  if (current) showTerminal(current);
  for (const button of form.querySelectorAll('button')) button.disabled = true;
  element('problem').hidden = true;
  try { await fn(); } catch (error) {
    element('problem').textContent = typeof error === 'string' ? error : 'The connection could not be updated.';
    element('problem').hidden = false;
  } finally {
    busy = false;
    for (const button of form.querySelectorAll('button')) button.disabled = false;
    if (current) showTerminal(current);
  }
}
function missing() {
  const now = step();
  if (now === 'choose' && !mode()) return 'Pick one of the options.';
  if (now === 'server' && mode() === 'direct' && !field('origin').value.trim()) return 'Enter the board address.';
  if (now === 'server' && mode() === 'relay' && !field('relay_origin').value.trim()) return 'Enter the relay address.';
  if (now === 'secret' && mode() === 'relay') {
    if (!relayAuthMatches()) return 'Discover this relay before continuing.';
    if (relayAuth.mode === 'client-id' && !field('host_id').value.trim()) return 'Enter the host client id.';
    if (relayAuth.mode === 'oidc' && !relayAuth.host_id) return 'Sign in with a configured provider.';
  }
  if (now === 'secret' && mode() === 'direct' && field('auth').value === 'basic' && !field('username').value.trim()) return 'Enter the username.';
  if (now === 'device' && !field('device_name').value.trim()) return 'Give this device a name.';
  return '';
}
function problem(text) {
  element('problem').textContent = text;
  element('problem').hidden = !text;
}
async function finish() {
  if (mode() === 'local') {
    const settings = Object.fromEntries(['notifications','remember','stop_with_window','auto_connect'].map(name => [name, field(name).checked]));
    render(await invoke('local_connect', { settings }), true);
    return;
  }
  const settings = Object.fromEntries(['mode','origin','auth','username','secret','notification_mode'].map(name => [name, field(name).value]));
  for (const name of ['notifications','remember','reset_identity','stop_with_window','auto_connect']) settings[name] = field(name).checked;
  const state = await invoke('connect', { settings });
  field('secret').value = '';
  field('reset_identity').checked = false;
  render(state, true);
}
form.addEventListener('change', () => { if (current) show(); });
form.addEventListener('submit', (event) => { event.preventDefault(); void advance(); });
element('next').addEventListener('click', () => void advance());
element('back').addEventListener('click', () => { position = Math.max(0, position - 1); problem(''); show(); });
async function advance() {
  const now = step();
  const wrong = missing();
  if (wrong) { problem(wrong); return; }
  problem('');
  if (now === 'server' && mode() === 'relay') {
    await action(async () => {
      relayAuth = null; show();
      const view = await invoke('relay_discover', {origin:relayOrigin(),allowLoopbackHttp:field('relay_allow_loopback_http').checked});
      setRelayAuth(view); position += 1; show();
    }); return;
  }
  if (now === 'accept') { position = steps().indexOf(current?.relay?.phase === 'sign_in_required' ? 'server' : 'host-begin'); show(); return; }
  if (now === 'host-begin') { await action(() => relayAction(true)); return; }
  if (now === 'options' && mode() !== 'relay') { await action(finish); return; }
  position += 1;
  show();
}
element('reconnect').addEventListener('click', () => void action(() => relayAction(false)));
element('disconnect').addEventListener('click', () => void action(async () => render(await invoke('disconnect'))));
for (const [id,replay] of [['replay',true],['baseline',false]]) element(id).addEventListener('click', () => void action(async () => render(await invoke('recover',{replay}))));
window.addEventListener('focus', () => { if (!busy) void invoke('get_setup').then(state => render(state)).catch(() => {}); });
void action(async () => render(await invoke('get_setup'), true));

async function relayAction(newPair) {
  const settings = {origin:relayOrigin(),host_id:field('host_id').value,admission:relayAuthMatches() && relayAuth.mode === 'oidc' ? null : field('admission').value || null,new_pair:newPair,relay_allow_loopback_http:field('relay_allow_loopback_http').checked,notifications:field('notifications').checked,notification_mode:field('notification_mode').value,stop_with_window:field('stop_with_window').checked,auto_connect:field('auto_connect').checked,device_name:field('device_name').value.trim()};
  try { render(await invoke('relay_connect',{settings}),true); } finally { field('admission').value=''; }
}
function setRelayAuth(view) {
  if (view.origin) field('relay_origin').value = view.origin;
  relayAuth = {...view,origin:relayOrigin(),allowHttp:field('relay_allow_loopback_http').checked};
  if (view.mode === 'oidc') { field('host_id').value = view.host_id || ''; field('admission').value = ''; }
  element('relay-providers').replaceChildren();
  for (const provider of view.providers) {
    const button = document.createElement('button'); button.type = 'button'; button.textContent = provider.name;
    button.addEventListener('click', () => void action(async () => {
      signingIn = true; relayAuth.host_id = null; field('host_id').value = ''; show();
      element('relay-sign-in-status').textContent = 'Complete sign-in in your browser, then return here.';
      element('relay-sign-in-cancel').disabled = false;
      try {
        const result = await invoke('relay_sign_in', {provider:provider.id});
        setRelayAuth(result); position = steps().indexOf('device');
      } catch (error) {
        element('relay-sign-in-status').textContent = 'Sign-in ended. Choose a provider to try again.';
        throw error;
      } finally {
        signingIn = false; show();
      }
    }));
    element('relay-providers').append(button);
  }
  element('relay-sign-in-status').textContent = view.host_id ? 'Signed in. Your host route is selected.' : '';
}
element('relay-sign-in-cancel').addEventListener('click', () => {
  element('relay-sign-in-cancel').disabled = true;
  void invoke('relay_sign_in_cancel').catch(error => problem(typeof error === 'string' ? error : 'Cannot cancel sign-in.'));
});
window.__TAURI__.event?.listen('relay-state', event=>render(event.payload));
let forwardBusy = false;
function showExposures(exposures) {
  element('forward-exposures').replaceChildren();
  element('forward-exposure-status').textContent = exposures.length ? `${exposures.length} active` : 'No previews or local exposures are active.';
  for (const exposure of exposures) {
    const item = document.createElement('li');
    const text = document.createElement('p');
    text.textContent = `${exposure.name}: ${exposure.address} — ${exposure.error || (exposure.preview ? 'Preview available' : 'Listening')}`;
    const stop = document.createElement('button');
    stop.type = 'button'; stop.textContent = exposure.preview ? 'Close preview' : 'End exposure';
    stop.addEventListener('click', () => void forwardAction(async () => showExposures(await invoke('stop_forward', {id:exposure.id}))));
    item.append(text, stop); element('forward-exposures').append(item);
  }
}
async function forwardAction(fn) {
  if (forwardBusy || element('forwards').hidden) return;
  forwardBusy = true;
  element('forward-problem').hidden = true;
  for (const button of element('forwards').querySelectorAll('button')) button.disabled = true;
  try { await fn(); } catch (error) {
    element('forward-problem').textContent = typeof error === 'string' ? error : 'Cannot update app forwarding.';
    element('forward-problem').hidden = false;
  } finally {
    forwardBusy = false;
    for (const button of element('forwards').querySelectorAll('button')) button.disabled = false;
    for (const id of ['preview-forward','expose-forward']) element(id).disabled = !element('forward-app').value;
  }
}
async function refreshForwards() {
  const view = await invoke('get_forwards');
  const select = element('forward-app');
  const selected = select.value;
  select.replaceChildren();
  for (const app of view.forwards) {
    const option = document.createElement('option'); option.value = app.id;
    option.textContent = `${app.name || 'App'}${app.ticket ? ` · Ticket ${app.ticket}` : ''} · ${app.id.slice(0,8)}`;
    select.append(option);
  }
  if (view.forwards.some(app => app.id === selected)) select.value = selected;
  element('forward-status').textContent = view.forwards.length ? 'Apps open at their root address.' : 'No apps are registered. Refresh after starting an app.';
  showExposures(view.exposures);
  if (view.error) {
    element('forward-problem').textContent=view.error;
    element('forward-problem').hidden=false;
  }
}
element('refresh-forwards').addEventListener('click', () => void forwardAction(refreshForwards));
element('open-proxy-browser').addEventListener('click', () => {
  if (element('proxy-browser').hidden) return;
  void action(async () => {
    const exposures = await invoke('open_proxy_browser', {address:element('browser-address').value});
    if (!current.android) showExposures(exposures);
  });
});
element('preview-forward').addEventListener('click', () => void forwardAction(async () => showExposures(await invoke('preview_forward', {id:element('forward-app').value}))));
element('expose-forward').addEventListener('click', () => void forwardAction(async () => showExposures(await invoke('expose_forward', {id:element('forward-app').value,port:element('forward-port').value}))));

window.addEventListener('omo-forwards-changed', () => void forwardAction(refreshForwards));

function showLinkHosts(hosts) {
  element('link-hosts').replaceChildren();
  element('link-hosts-empty').hidden = hosts.length > 0;
  for (const host of hosts) {
    const item = document.createElement('li');
    const text = document.createElement('code');
    text.textContent = host;
    const remove = document.createElement('button');
    remove.type = 'button'; remove.textContent = 'Remove';
    remove.setAttribute?.('aria-label', `Remove ${host}`);
    remove.addEventListener('click', () => void action(async () => render(await invoke('set_link_hosts', { hosts: hosts.filter(h => h !== host) }))));
    item.append(text, remove); element('link-hosts').append(item);
  }
}
async function addLinkHost() {
  const host = element('link-host').value.trim();
  if (!host) return;
  const hosts = current?.link_hosts ?? [];
  render(await invoke('set_link_hosts', { hosts: hosts.includes(host) ? hosts : [...hosts, host] }));
  element('link-host').value = '';
}
element('add-link-host').addEventListener('click', () => void action(addLinkHost));
element('link-host').addEventListener('keydown', (event) => { if (event.key === 'Enter') { event.preventDefault(); void action(addLinkHost); } });

// Ports of this computer: only an external host on desktop, never Android or a local server.
let portsLoaded;
const portText = (target) => target.host === '127.0.0.1' ? String(target.port) : target.host.includes(':') ? `[${target.host}]:${target.port}` : `${target.host}:${target.port}`;
function showPorts(state) {
  const external = !state.android && state.connected && !!state.config && state.config.mode !== 'local';
  element('ports').hidden = !external;
  showApprovals(state.device_approvals ?? []);
  if (!external) { portsLoaded = undefined; return; }
  const saved = state.config.ports ?? {mode:'off',targets:[]};
  const key = state.config.id + JSON.stringify(saved);
  if (key !== portsLoaded) {
    portsLoaded = key;
    element('ports-mode').value = saved.mode;
    element('ports-targets').value = saved.targets.map(portText).join('\n');
  }
  const supported = !!state.device_ports;
  const status = state.device_status;
  element('ports-status').textContent = !supported ? 'This omo host does not offer access to ports of this computer.'
    : saved.mode === 'off' ? 'Off: nothing of this computer is shared.'
    : status?.error ? `Not available: ${status.error}`
    : status?.connected ? (saved.mode === 'manual' ? 'On: your omo reaches the listed targets.' : 'On: agents can reach ports of this computer.')
    : 'Connecting to your omo…';
  for (const id of ['ports-mode','ports-targets','save-ports']) element(id).disabled = !supported;
}
let portsBusy = false;
async function portsAction(fn) {
  if (busy || portsBusy || element('ports').hidden) return;
  portsBusy = true;
  element('ports-problem').hidden = true;
  for (const button of element('ports').querySelectorAll('button')) button.disabled = true;
  try { await fn(); } catch (error) {
    element('ports-problem').textContent = typeof error === 'string' ? error : 'Cannot save the port settings.';
    element('ports-problem').hidden = false;
  } finally {
    portsBusy = false;
    for (const button of element('ports').querySelectorAll('button')) button.disabled = false;
  }
}
element('save-ports').addEventListener('click', () => void portsAction(async () => {
  const targets = element('ports-targets').value.split(/\r?\n/).map(line => line.trim()).filter(Boolean);
  render(await invoke('set_ports', {connection:current.config.id, settings:{mode:element('ports-mode').value, targets}}));
}));
function showApprovals(prompts) {
  element('device-approvals').hidden = prompts.length === 0;
  element('device-approval-list').replaceChildren();
  for (const prompt of prompts) {
    const item = document.createElement('li');
    const text = document.createElement('p');
    text.textContent = `${prompt.owner ? `${prompt.owner} on ` : ''}${prompt.host} asks to reach ${prompt.target} from this computer.`;
    item.append(text);
    for (const [label, allow] of [['Allow', true], ['Deny', false]]) {
      const button = document.createElement('button');
      button.type = 'button'; button.textContent = label;
      button.setAttribute?.('aria-label', `${label} ${prompt.target}`);
      button.addEventListener('click', () => void answerApproval(prompt.id, allow));
      item.append(button);
    }
    element('device-approval-list').append(item);
  }
}
async function answerApproval(id, allow) {
  try { render(await invoke('answer_device_approval', {id, allow})); } catch (error) {
    // The question is gone (answered elsewhere, or the host stopped waiting): read the state again.
    void invoke('get_setup').then(state => render(state)).catch(() => {});
  }
}
window.__TAURI__.event?.listen('device-state', event => render(event.payload));
window.__TAURI__.event?.listen('omo-device-approvals', event => showApprovals(event.payload ?? []));

// Shell access is a separate, explicit grant, available only in bundled desktop setup.
function hideTerminalConfirmation() {
  terminalConfirmIdentity = undefined;
  const dialog = element('terminal-confirm');
  dialog.hidden = true;
  if (dialog.open) dialog.close();
}
function showTerminal(state) {
  const external = !state.android && state.connected && !!state.config && state.config.mode !== 'local';
  const identity = external ? JSON.stringify([state.config.id, state.config.mode, state.config.origin, state.config.host_id]) : undefined;
  if (identity !== terminalIdentity || !external) {
    hideTerminalConfirmation();
  }
  terminalIdentity = identity;
  terminalState = state;
  element('terminal').hidden = !external;
  const enabled = !!state.config?.terminal;
  const supported = !!state.device_ports;
  element('terminal-toggle').textContent = enabled ? 'Turn off' : 'Turn on';
  element('terminal-toggle').disabled = busy || terminalBusy || !supported;
  element('terminal-status').textContent = !supported ? 'This omo host does not offer access to a terminal on this computer.'
    : !enabled ? 'Off: agents cannot use a terminal on this computer.'
    : state.device_status?.error ? `Not available: ${state.device_status.error}`
    : state.device_status?.connected ? 'On: agents on your omo can run commands on this computer.'
    : 'Connecting to your omo…';
}
async function saveTerminal(enabled) {
  if (busy || terminalBusy || element('terminal').hidden || !terminalState?.device_ports) return;
  terminalBusy = true;
  element('terminal-problem').hidden = true;
  for (const button of element('terminal').querySelectorAll('button')) button.disabled = true;
  try { render(await invoke('set_terminal', {connection:terminalState.config.id, enabled})); } catch (error) {
    element('terminal-problem').textContent = typeof error === 'string' ? error : 'Cannot save the terminal setting.';
    element('terminal-problem').hidden = false;
  } finally {
    terminalBusy = false;
    for (const button of element('terminal').querySelectorAll('button')) button.disabled = false;
    showTerminal(terminalState);
  }
}
element('terminal-toggle').addEventListener('click', () => {
  if (busy || terminalBusy || element('terminal').hidden || !terminalState?.device_ports) return;
  if (terminalState.config?.terminal) return void saveTerminal(false);
  terminalConfirmIdentity = terminalIdentity;
  const config = terminalState.config;
  element('terminal-host').textContent = config.mode === 'relay' ? `Host: ${config.host_id} via relay ${config.origin}` : `Host: ${config.origin}`;
  element('terminal-confirm').hidden = false;
  element('terminal-confirm').showModal();
  element('terminal-cancel').focus?.();
});
element('terminal-cancel').addEventListener('click', hideTerminalConfirmation);
element('terminal-confirm').addEventListener('cancel', hideTerminalConfirmation);
element('terminal-confirm').addEventListener('close', hideTerminalConfirmation);
element('terminal-allow').addEventListener('click', () => {
  if (!terminalConfirmIdentity || terminalConfirmIdentity !== terminalIdentity) return;
  hideTerminalConfirmation();
  void saveTerminal(true);
});
