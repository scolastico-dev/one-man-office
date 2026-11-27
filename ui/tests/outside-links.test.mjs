import { readFileSync } from 'node:fs';
import vm from 'node:vm';
import { test } from 'node:test';
import assert from 'node:assert/strict';
const source = readFileSync(new URL('../src-tauri/src/outside-links.js', import.meta.url), 'utf8');
// Run the real script against a document that records its capture listener.
function run({ top = true, href = 'http://127.0.0.1:8090/157' } = {}) {
  let listener; let capture;
  const opened = [];
  const window = { location: new URL(href), open: (url) => opened.push(url) };
  window.top = top ? window : {};
  const document = { addEventListener: (name, fn, useCapture) => { assert.equal(name, 'click'); listener = fn; capture = useCapture; } };
  vm.runInNewContext(source, { window, document, URL });
  const click = ({ href: target, target: frame = '', isTrusted = true, button = 0, defaultPrevented = false, protocol } = {}) => {
    const link = target === undefined ? null : { href: target, target: frame };
    const event = { isTrusted, button, defaultPrevented, target: { closest: () => link }, prevented: false, preventDefault() { this.prevented = true; } };
    listener?.(event);
    return event;
  };
  return { click, opened, capture: () => capture, installed: () => Boolean(listener) };
}
test('a trusted click on a link to another origin becomes a window request instead of navigating', () => {
  const page = run();
  assert.equal(page.capture(), true);
  for (const href of ['https://example.com/a?b#c', 'http://127.0.0.1:5173/', 'https://127.0.0.2:8090/']) {
    const event = page.click({ href });
    assert.equal(event.prevented, true, href);
    assert.equal(page.opened.at(-1), href);
  }
});
test('links of the same origin, other targets, other schemes, untrusted and non-primary clicks are left alone', () => {
  const page = run();
  const left = [
    { href: 'http://127.0.0.1:8090/proxy/a/' },
    { href: 'https://example.com/', target: '_blank' },
    { href: 'mailto:a@example.com' },
    { href: 'javascript:void(0)' },
    { href: 'https://example.com/', isTrusted: false },
    { href: 'https://example.com/', button: 1 },
    { href: 'https://example.com/', defaultPrevented: true },
    {},
  ];
  for (const options of left) assert.equal(page.click(options).prevented, false, JSON.stringify(options));
  assert.deepEqual(page.opened, []);
});
test('a frame installs nothing: only the top document turns clicks into window requests', () => {
  assert.equal(run({ top: false }).installed(), false);
});
