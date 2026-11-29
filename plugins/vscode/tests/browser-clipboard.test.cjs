'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const {installClipboardFallback} = require('../browser-clipboard.cjs');

// A document with just what the fallback uses; every handler runs when the
// test calls it, so nothing here waits for time.
function page({native, copyResult = true} = {}) {
  const log = [];
  let shown; const dialogShown = new Promise(resolve => { shown = resolve; });
  function element(tag) {
    const handlers = {};
    return {tag, style: {}, children: [], handlers, attrs: {},
      setAttribute(name, value) { this.attrs[name] = value; },
      appendChild(child) { this.children.push(child); },
      addEventListener(name, handler) { handlers[name] = handler; },
      focus() { log.push('focus ' + tag); }, select() { log.push('select'); },
      remove() { log.push('remove ' + tag); }};
  }
  const document = {
    activeElement: {focus() { log.push('restore'); }},
    body: Object.assign(element('body'), {appendChild(child) { this.children.push(child); if (child.tag === 'div') shown(); }}),
    createElement: element,
    execCommand(name) { log.push('exec ' + name); return copyResult; },
  };
  const navigator = {};
  if (native) navigator.clipboard = native;
  return {scope: {navigator, document}, document, navigator, log, dialogShown};
}
function dialogField(document) {
  const frame = document.body.children.at(-1);
  return frame.children[0].children[1];
}

test('a missing clipboard gets one, and reading asks for a paste into a field', async () => {
  const p = page();
  installClipboardFallback(p.scope);
  const reading = p.navigator.clipboard.readText();
  const field = dialogField(p.document);
  field.handlers.paste({clipboardData: {getData: type => (type === 'text/plain' ? 'pasted text' : '')}, preventDefault() {}});
  assert.equal(await reading, 'pasted text');
  assert.ok(p.log.includes('remove div') && p.log.includes('restore'));
});

test('Escape and leaving the field answer with an empty text, never an error', async () => {
  for (const close of [field => field.handlers.keydown({key: 'Escape', preventDefault() {}}), field => field.handlers.blur()]) {
    const p = page();
    installClipboardFallback(p.scope);
    const reading = p.navigator.clipboard.readText();
    close(dialogField(p.document));
    assert.equal(await reading, '');
  }
});

test('a refused native read falls back to the field, a working one is used as it is', async () => {
  const refusing = page({native: {readText: async () => { throw new Error('denied'); }, writeText: async () => {}}});
  installClipboardFallback(refusing.scope);
  const reading = refusing.navigator.clipboard.readText();
  await refusing.dialogShown;
  dialogField(refusing.document).handlers.paste({clipboardData: {getData: () => 'second'}, preventDefault() {}});
  assert.equal(await reading, 'second');

  const working = page({native: {readText: async () => 'native', writeText: async () => {}}});
  installClipboardFallback(working.scope);
  assert.equal(await working.navigator.clipboard.readText(), 'native');
  assert.equal(working.document.body.children.length, 0);
});

test('writing uses the copy command when there is no clipboard or it refuses', async () => {
  for (const native of [undefined, {readText: async () => '', writeText: async () => { throw new Error('denied'); }}]) {
    const p = page({native});
    installClipboardFallback(p.scope);
    await p.navigator.clipboard.writeText('copied');
    assert.ok(p.log.includes('exec copy'));
    assert.ok(p.log.includes('remove textarea'));
  }
  const failing = page({copyResult: false});
  installClipboardFallback(failing.scope);
  await assert.rejects(failing.navigator.clipboard.writeText('x'), /refused/);
  assert.ok(failing.log.includes('remove textarea'));
});

test('writing with a working clipboard does not touch the copy command', async () => {
  let written;
  const p = page({native: {readText: async () => '', writeText: async text => { written = text; }}});
  installClipboardFallback(p.scope);
  await p.navigator.clipboard.writeText('direct');
  assert.equal(written, 'direct');
  assert.ok(!p.log.includes('exec copy'));
});

test('the returned function restores what was there', () => {
  const native = {readText: async () => 'a', writeText: async () => {}};
  const original = {...native};
  const p = page({native});
  const restore = installClipboardFallback(p.scope);
  restore();
  assert.equal(native.readText, original.readText);
  assert.equal(native.writeText, original.writeText);
  const none = page();
  installClipboardFallback(none.scope)();
  assert.equal(none.navigator.clipboard, undefined);
});

function items(...types) {
  return [{types: Object.keys(types[0]), getType: async type => ({text: async () => types[0][type]})}];
}

test('a refused text read with an image in the clipboard pastes nothing and shows no dialog', async () => {
  const p = page({native: {
    readText: async () => { throw new Error('no text in the clipboard'); },
    read: async () => [{types: ['image/png'], getType: async () => ({text: async () => ''})}],
    writeText: async () => {},
  }});
  installClipboardFallback(p.scope);
  assert.equal(await p.navigator.clipboard.readText(), '');
  assert.equal(p.document.body.children.length, 0);
});

test('a refused text read still gets the text the clipboard items hold', async () => {
  const p = page({native: {
    readText: async () => { throw new Error('refused'); },
    read: async () => items({'text/plain': 'from items', 'image/png': ''}),
    writeText: async () => {},
  }});
  installClipboardFallback(p.scope);
  assert.equal(await p.navigator.clipboard.readText(), 'from items');
  assert.equal(p.document.body.children.length, 0);
});
