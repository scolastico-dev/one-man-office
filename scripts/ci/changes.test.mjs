import { test } from 'node:test';
import assert from 'node:assert/strict';
import { classify } from './changes.mjs';

test('documentation skips checks and native installers', () => {
  assert.deepEqual(classify(['wiki/running.md', 'AGENTS.md']), { code: false, go: false, ui: false });
});
test('board changes retain Go and browser checks without rebuilding independent native packages', () => {
  assert.deepEqual(classify(['web/src/App.vue']), { code: true, go: false, ui: false });
  assert.deepEqual(classify(['web/e2e/fixture.go']), { code: true, go: true, ui: true });
});
test('native, server protocol, dependency and shared tooling changes rebuild native packages', () => {
  for (const file of ['ui/src/main.js', 'internal/server/ui.go', 'internal/relayserver/server.go', 'go.mod', 'Makefile', '.github/workflows/cycle.yml', 'scripts/ci/version.mjs', 'new-unclassified-file']) {
    assert.deepEqual(classify([file]), { code: true, go: true, ui: true }, file);
  }
});
test('isolated relay executable, plugin and container changes retain all existing checks without rebuilding native packages', () => {
  for (const file of ['cmd/omo-relay/main.go', 'docker/relay/Dockerfile', 'plugins/index.yaml']) {
    assert.deepEqual(classify([file]), { code: true, go: true, ui: false }, file);
  }
});
test('unknown or potentially truncated file lists run every check', () => {
  assert.deepEqual(classify([]), { code: true, go: true, ui: true });
  assert.deepEqual(classify(['wiki/a.md'], true), { code: true, go: true, ui: true });
});
test('renamed files include their former path', () => {
  assert.deepEqual(classify([{ filename: 'wiki/a.md', previous_filename: 'ui/main.js' }]), { code: true, go: true, ui: true });
});

test('GitHub paginated JSON produces workflow outputs', async () => {
  const { spawnSync } = await import('node:child_process');
  const result = spawnSync(process.execPath, [new URL('./changes.mjs', import.meta.url).pathname], {
    input: JSON.stringify([[{ filename: 'wiki/a.md', previous_filename: 'ui/old.js' }]]), encoding: 'utf8',
  });
  assert.equal(result.status, 0, result.stderr);
  assert.equal(result.stdout, 'code=true\ngo=true\nui=true\n');
});
