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
      assert.match(handler.slice(0, 1200), /links::(new_window_allowed|open_outside)/, `${name}: on_new_window must use the link policy`);
      assert.ok(body.length > 0, `${name}: on_new_window must be able to deny`);
    }
  }
});
test('no navigation handler accepts a web address only because of its scheme', () => {
  for (const [name, source] of rust) {
    assert.doesNotMatch(source, /matches!\(\s*url\.scheme\(\)\s*,\s*"http"\s*\|\s*"https"\s*\)\s*\|\|/, `${name}: http(s) alone must not open inside`);
  }
});
test('a navigation callback never starts the browser: it cannot tell a frame from the top document', () => {
  let handlers = 0;
  for (const [name, source] of rust) {
    for (const part of source.split('.on_navigation(').slice(1)) {
      handlers++;
      const end = [...part.matchAll(/\n\s*\.on_|\n\s*\.build\(|\);\n/g)][0]?.index ?? part.length;
      const body = part.slice(0, end);
      assert.ok(body.length > 20, `${name}: on_navigation body not found`);
      assert.doesNotMatch(body, /open_outside|new_window_allowed|launch|Command::new/, `${name}: on_navigation must only refuse, never open the browser`);
    }
  }
  assert.ok(handlers >= 3, 'the board, preview and setup navigation handlers must be found');
});
test('windows that show host content carry the click handler that turns a foreign link into a window request', () => {
  const windows = read('../src-tauri/src/windows.rs');
  assert.equal(count(windows, 'include_str!("outside-links.js")'), 2, 'board and preview windows');
  assert.doesNotMatch(read('../src-tauri/src/mobile-navigation.js'), /outside-links/);
});
test('proxy browser windows leave ordinary cross-origin links in the current window', () => {
  const preview = functions(read('../src-tauri/src/windows.rs')).find((body) => body.startsWith('pub fn open_preview('));
  assert.ok(preview, 'the preview window builder must be found');
  const sharedScript = preview.match(/\.initialization_script\(concat!\(([\s\S]*?)\)\)/)?.[1];
  assert.ok(sharedScript, 'the shared preview scripts must be found');
  assert.doesNotMatch(sharedScript, /outside-links\.js/, 'the cross-origin click handler must not run in proxy browsers');
  assert.match(preview, /if !proxy_browser \{\s*builder = builder\.initialization_script\(include_str!\("outside-links\.js"\)\);\s*\}/, 'normal previews must retain the click handler');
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
    if (file === 'ProxyBrowserActivity.kt') {
      // This browser intentionally admits all web origins, in an isolated proxy process.
      assert.match(source, /!ready \|\| LinkPolicy\.outsideTarget\(request\.url\.toString\(\)\)\s*==null/);
      assert.match(source, /ProcessGlobalConfig\(\)\.setDataDirectorySuffix\(this,"proxy-browser"\)/);
      assert.doesNotMatch(source, /addJavascriptInterface|addDocumentStartJavaScript|app\.tauri|addDirect\(/);
      const manifest = read('../notifications/android/src/main/AndroidManifest.xml');
      assert.match(manifest, /android:name="\.ProxyBrowserActivity" android:exported="false"[\s\S]*?android:process=":proxy_browser"/);
    } else if (file !== 'RemoteBoard.kt') assert.doesNotMatch(source, /WebViewClient\(\)/, `${file}: another WebViewClient needs the link policy too`);
  }
});
test('window.open on mobile can only reach the policy through a navigation', () => {
  const script = read('../src-tauri/src/mobile-navigation.js');
  assert.doesNotMatch(script, /document\.write|\.src\s*=|iframe/, 'a script must not show a page without a navigation');
  assert.match(script, /window\.location\.assign/, 'a page opened by script is navigated in the board view, where the policy decides');
});
