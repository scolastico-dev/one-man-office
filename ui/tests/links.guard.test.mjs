// Structure guard: every way a ui window can end up on a page goes through the link policy
// (omo_ui_core::links), so a link that is not omo's never shows inside the ui. The policy's own
// behaviour is tested in core/tests/links.rs and the Android LinkPolicyTest.
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import assert from 'node:assert/strict';
const read = (path) => readFileSync(new URL(path, import.meta.url), 'utf8');
const rustDir = new URL('../src-tauri/src/', import.meta.url);
const rust = readdirSync(rustDir).filter((name) => name.endsWith('.rs')).map((name) => [name, read(`../src-tauri/src/${name}`)]);
const count = (text, needle) => text.split(needle).length - 1;
// The body of every top-level function of a Rust source (functions start at column 0).
function functions(source) {
  const parts = source.split(/^(?=(?:pub(?:\([a-z]+\))? )?(?:async )?fn )/m);
  return parts.filter((part) => /^(?:pub(?:\([a-z]+\))? )?(?:async )?fn /.test(part));
}
test('no window may be created without a navigation and new-window gate on the link policy', () => {
  let builders = 0;
  for (const [name, source] of rust) {
    for (const body of functions(source)) {
      const made = count(body, 'WebviewWindowBuilder::');
      if (!made) continue;
      builders += made;
      const title = body.split('\n', 1)[0];
      const navigation = count(body, '.on_navigation(');
      assert.equal(navigation, made, `${name}: ${title} must set one on_navigation per window`);
      const gates = count(body, 'links::');
      assert.ok(gates >= navigation, `${name}: ${title} must send foreign navigation through links::`);
      const windows = count(body, '.on_new_window(');
      assert.ok(windows >= 1 || /on_new_window/.test(body) || name === 'windows.rs' && /create_setup/.test(title), `${name}: ${title} must gate new windows`);
    }
  }
  assert.ok(builders >= 3, 'the board, preview and setup windows must be found');
});
test('every new-window handler sends a foreign address to the browser or refuses it', () => {
  for (const [name, source] of rust) {
    assert.equal(count(source, 'NewWindowResponse::Allow'), 0, `${name}: a new window must never be allowed by default`);
    const handlers = source.split('.on_new_window(').slice(1);
    for (const handler of handlers) {
      const body = handler.slice(0, handler.indexOf('NewWindowResponse::Deny'));
      assert.match(handler.slice(0, 1200), /links::(gate|open_outside)/, `${name}: on_new_window must use the link policy`);
      assert.ok(body.length > 0, `${name}: on_new_window must be able to deny`);
    }
  }
});
test('no navigation handler accepts a web address only because of its scheme', () => {
  for (const [name, source] of rust) {
    assert.doesNotMatch(source, /matches!\(\s*url\.scheme\(\)\s*,\s*"http"\s*\|\s*"https"\s*\)\s*\|\|/, `${name}: http(s) alone must not open inside`);
  }
});
test('the browser opener hands over only what outside_target allows', () => {
  const links = read('../src-tauri/src/links.rs');
  assert.match(links, /outside_target\(url\)/);
  assert.equal(count(links, 'Command::new('), 1, 'one launcher, fed by outside_target only');
});
test('the Android board view decides every navigation by the link policy', () => {
  const board = read('../notifications/android/src/main/java/dev/scolastico/omo/notifications/RemoteBoard.kt');
  const handler = board.slice(board.indexOf('shouldOverrideUrlLoading'));
  assert.match(handler.slice(0, 700), /policy\.opensInside\(url\)/);
  assert.match(handler.slice(0, 700), /isForMainFrame\) openOutside\(url\)/);
  assert.doesNotMatch(board, /setSupportMultipleWindows\(true\)|onCreateWindow/, 'extra windows would bypass the policy');
  for (const file of readdirSync(new URL('../notifications/android/src/main/java/dev/scolastico/omo/notifications/', import.meta.url))) {
    const source = read(`../notifications/android/src/main/java/dev/scolastico/omo/notifications/${file}`);
    if (file !== 'RemoteBoard.kt') assert.doesNotMatch(source, /WebViewClient\(\)/, `${file}: another WebViewClient needs the link policy too`);
  }
});
test('window.open on mobile can only reach the policy through a navigation', () => {
  const script = read('../src-tauri/src/mobile-navigation.js');
  assert.doesNotMatch(script, /document\.write|\.src\s*=|iframe/, 'a script must not show a page without a navigation');
  assert.match(script, /window\.location\.assign/, 'a page opened by script is navigated in the board view, where the policy decides');
});
