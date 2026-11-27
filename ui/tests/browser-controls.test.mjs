import {readFileSync} from 'node:fs';
import vm from 'node:vm';
import {test} from 'node:test';
import assert from 'node:assert/strict';
const source = () => readFileSync(new URL('../setup/browser.js', import.meta.url), 'utf8');
function load() {
  const controls = new Map(['address', 'back', 'forward', 'reload', 'navigate'].map(id => [id, {
    value: '', listeners: {}, addEventListener(type, callback) {this.listeners[type] = callback;},
  }]));
  const body = {hidden: true};
  const window = {location: {href: ''}};
  vm.runInNewContext(source(), {window, URL, document: {body,getElementById(id) {return controls.get(id);}}});
  return {window, controls, body, activate(id, event = {preventDefault() {}}) {controls.get(id).listeners[id === 'navigate' ? 'submit' : 'click'](event);}};
}
test('toolbar back, forward and reload send distinct native requests', () => {
  const page = load();
  for (const command of ['back', 'forward', 'reload']) {
    page.activate(command);
    const url = new URL(page.window.location.href);
    assert.equal(url.protocol, 'omo-ui:');
    assert.equal(url.pathname, 'browser');
    assert.equal(url.searchParams.get('action'), command);
  }
});
test('address submission preserves URL bytes and state updates reflect redirects without replacing an edit', () => {
  const page = load();
  const address = page.controls.get('address');
  page.window.updateBrowserAddress('http://debug.omo/start');
  assert.equal(address.value, 'http://debug.omo/start');
  address.listeners.focus();
  address.value = 'http://debug.omo/next?q=%2F#part';
  page.window.updateBrowserAddress('http://debug.omo/redirect');
  assert.equal(address.value, 'http://debug.omo/next?q=%2F#part');
  page.activate('navigate');
  assert.equal(new URL(page.window.location.href).searchParams.get('url'), 'http://debug.omo/next?q=%2F#part');
  address.listeners.blur();
  assert.equal(address.value, 'http://debug.omo/redirect');
});

test('mobile reservations retain a blank address and pass native page options through navigation', () => {
  const moved=[];
  const window={location:{href:'https://board.example/',assign(url){moved.push(url);}}};
  vm.runInNewContext(readFileSync(new URL('../src-tauri/src/mobile-navigation.js',import.meta.url),'utf8'), {window,URL,document:{addEventListener(){}}});
  const tab=window.open('about:blank');
  assert.equal(tab.location.href,'about:blank');
  const request='omo-ui:open?url=https%3A%2F%2Fdocs.example%2F&hide_browser_controls=true';
  tab.location.replace(request);
  assert.deepEqual(moved,[request]);
  window.open('file:///etc/passwd');
  assert.deepEqual(moved,[request]);
});

test('same-document navigation reports the current page without changing history results or touching frames', () => {
  const source=readFileSync(new URL('../src-tauri/src/browser-location.js',import.meta.url),'utf8');
  const events=new Map(); const moved=[]; const calls=[];
  const history={pushState(...args){calls.push(args);return 42;},replaceState(...args){calls.push(args);return 23;}};
  const window={location:{set href(url){moved.push(url);}},addEventListener(name,callback){events.set(name,callback);}};
  window.top=window;
  vm.runInNewContext(source,{window,history});
  assert.equal(history.pushState(null,'','/next'),42);
  assert.equal(history.replaceState(null,'','/redirect'),23);
  events.get('popstate')(); events.get('hashchange')();
  assert.deepEqual(calls,[[null,'','/next'],[null,'','/redirect']]);
  assert.deepEqual(moved,Array(4).fill('omo-ui:location'));
  window.top={}; events.clear();
  vm.runInNewContext(source,{window,history});
  assert.equal(events.size,0);
});

test('clicking Go keeps the typed destination when focus leaves the address field before submit', () => {
  const page=load();
  const address=page.controls.get('address');
  page.window.updateBrowserAddress('http://debug.omo/start');
  address.listeners.focus();
  address.value='http://debug.omo/next';
  address.listeners.blur();
  page.activate('navigate');
  assert.equal(new URL(page.window.location.href).searchParams.get('url'),'http://debug.omo/next');
});


test('page visibility policy hides the toolbar document as well as its native view', () => {
  const page=load();
  page.window.setBrowserControlsVisible(true);
  assert.equal(page.body.hidden,false);
  page.window.setBrowserControlsVisible(false);
  assert.equal(page.body.hidden,true);
});
