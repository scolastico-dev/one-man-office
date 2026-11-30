// Structure guard for native ownership: dropping an active connection must first
// close preview windows, join forward listeners and release Windows profiles.
// The close_each and ForwardListener tests exercise shutdown behavior; this guard
// covers every shell retirement path without requiring OS WebViews in Node/CI.
import { readdirSync, readFileSync } from 'node:fs';
import { test } from 'node:test';
import assert from 'node:assert/strict';

const native = new URL('../src-tauri/src/', import.meta.url);
test('every active connection retirement explicitly closes desktop forwards before dropping ownership', () => {
  const violations = [];
  let retirements = 0;
  for (const name of readdirSync(native).filter(name => name.endsWith('.rs'))) {
    const source = readFileSync(new URL(name, native), 'utf8');
    for (const clear of source.matchAll(/\.active\s*=\s*None\s*;/g)) {
      retirements++;
      const owner = /\b(\w+)$/.exec(source.slice(0, clear.index))?.[1];
      const notAndroid = String.raw`#\[cfg\(not\(target_os\s*=\s*"android"\)\)\]\s*`;
      const onAndroid = String.raw`#\[cfg\(target_os\s*=\s*"android"\)\]\s*`;
      const desktopClose = (v) => String.raw`(?:crate::)?forwards::close_connection\([^,]+,\s*${v}\)\?;`;
      const androidClose = (v) => String.raw`(?:crate::)?android_browser::close\([^,]+,\s*${v}\)\?;`;
      const open = (v) => String.raw`if let Some\(${v}\)\s*=\s*${owner}\.active\.as_mut\(\)\s*\{\s*`;
      const close = String.raw`\s*\}\s*`;
      // Either one block that closes both the desktop forwards and the Android browser,
      // or one block for each platform; both resources must be closed before the drop.
      const cleanup = new RegExp(
        String.raw`(?:${open('(\\w+)')}${notAndroid}${desktopClose('\\1')}\s*${onAndroid}${androidClose('\\1')}${close}`
        + String.raw`|${notAndroid}${open('(\\w+)')}${desktopClose('\\2')}${close}${onAndroid}${open('(\\w+)')}${androidClose('\\3')}${close}`
        + String.raw`|${onAndroid}${open('(\\w+)')}${androidClose('\\4')}${close}${notAndroid}${open('(\\w+)')}${desktopClose('\\5')}${close})$`);
      if (!owner || !cleanup.test(source.slice(0, clear.index - owner.length))) {
        const line = source.slice(0, clear.index).split('\n').length;
        violations.push(`${name}:${line}: close_connection must precede ${owner ?? "connection"}.active = None`);
      }
    }
  }
  assert.ok(retirements >= 4, 'the disconnect, relay stop/start and sign-in-required retirement paths must be checked');
  assert.deepEqual(violations, []);
});
