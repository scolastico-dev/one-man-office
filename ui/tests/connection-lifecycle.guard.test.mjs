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
      const cleanup = new RegExp(String.raw`#\[cfg\(not\(target_os\s*=\s*"android"\)\)\]\s*if let Some\((\w+)\)\s*=\s*${owner}\.active\.as_mut\(\)\s*\{\s*(?:crate::)?forwards::close_connection\([^,]+,\s*\1\)\?;\s*\}\s*$`);
      if (!owner || !cleanup.test(source.slice(0, clear.index - owner.length))) {
        const line = source.slice(0, clear.index).split('\n').length;
        violations.push(`${name}:${line}: close_connection must precede ${owner ?? "connection"}.active = None`);
      }
    }
  }
  assert.ok(retirements >= 4, 'the disconnect, relay stop/start and sign-in-required retirement paths must be checked');
  assert.deepEqual(violations, []);
});
