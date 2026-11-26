import test from 'node:test';
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtemp, mkdir, writeFile, readFile, readdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve, sep } from 'node:path';
import { gunzipSync } from 'node:zlib';
import { fileURLToPath } from 'node:url';

const cli = (name, ...args) => spawnSync(process.execPath, [fileURLToPath(new URL(`./${name}.mjs`, import.meta.url)), ...args], { encoding: 'utf8' });
async function fixture(t) {
  const root = await mkdtemp(join(tmpdir(), 'omo-ci-release-test-'));
  t.after(async () => {
    assert.ok(root && resolve(root) === root && root.startsWith(resolve(tmpdir()) + sep) && root !== resolve(tmpdir()));
    await rm(root, { recursive: true, force: true });
  });
  return root;
}

test('version outputs preserve Go identity and provide valid installer SemVer', () => {
  for (const [args, expected] of [
    [['release', 'v1.2.3'], 'version=v1.2.3\nui-version=1.2.3\n'],
    [['nightly', 'abc123def456'], 'version=nightly-abc123def456\nui-version=0.0.0-nightly.abc123def456\n'],
    [['pr', 'abc123def456', '42'], 'version=pr-42-abc123def456\nui-version=0.0.0-pr.42.abc123def456\n'],
    [['nightly', '0012345'], 'version=nightly-0012345\nui-version=0.0.0-nightly.g0012345\n'],
  ]) {
    const result = cli('version', ...args);
    assert.equal(result.status, 0, result.stderr);
    assert.equal(result.stdout, expected);
  }
  for (const args of [['evil', 'abc1234'], ['release', 'v01.2.3'], ['release', '1.2.3\nevil=x'],
    ['release', '0.0.0-nightly.abc1234'], ['nightly', 'abc;echo'], ['nightly', '01'], ['pr', 'abc1234', '0'], ['pr', 'abc1234', '01'], ['release', 'v1.2.3', '3']]) {
    const result = cli('version', ...args);
    assert.notEqual(result.status, 0, args.join(' '));
    assert.equal(result.stdout, '');
  }
});

function untar(data) {
  const entries = {};
  for (let offset = 0; offset < data.length && data[offset];) {
    const header = data.subarray(offset, offset + 512);
    const recorded = parseInt(header.subarray(148, 154).toString(), 8);
    let checksum = 0;
    for (let i = 0; i < header.length; i++) checksum += i >= 148 && i < 156 ? 32 : header[i];
    assert.equal(recorded, checksum, 'TAR header checksum must permit extraction');
    const name = header.subarray(0, 100).toString().replace(/\0.*$/s, '');
    const size = parseInt(header.subarray(124, 136).toString().replace(/\0.*$/s, ''), 8);
    entries[name] = { data: data.subarray(offset + 512, offset + 512 + size).toString(), mode: parseInt(header.subarray(100, 108).toString(), 8) };
    offset += 512 + Math.ceil(size / 512) * 512;
  }
  return entries;
}
function unzip(data) {
  const entries = {}; const offsets = new Map(); let offset = 0;
  for (; data.readUInt32LE(offset) === 0x04034b50;) {
    assert.equal(data.readUInt16LE(offset + 8), 0, 'ZIP entry uses portable stored encoding');
    const size = data.readUInt32LE(offset + 18);
    const nameLength = data.readUInt16LE(offset + 26);
    const start = offset + 30 + nameLength + data.readUInt16LE(offset + 28);
    const name = data.subarray(offset + 30, offset + 30 + nameLength).toString();
    entries[name] = { data: data.subarray(start, start + size).toString(), crc: data.readUInt32LE(offset + 14) };
    offsets.set(name, offset);
    offset = start + size;
  }
  const end = data.length - 22;
  assert.equal(data.readUInt32LE(end), 0x06054b50, 'ZIP central directory terminator');
  assert.equal(data.readUInt32LE(end + 16), offset, 'ZIP central directory begins after file data');
  assert.equal(data.readUInt16LE(end + 10), Object.keys(entries).length);
  for (let index = 0; index < Object.keys(entries).length; index++) {
    assert.equal(data.readUInt32LE(offset), 0x02014b50);
    const nameLength = data.readUInt16LE(offset + 28);
    const name = data.subarray(offset + 46, offset + 46 + nameLength).toString();
    assert.equal(data.readUInt32LE(offset + 42), offsets.get(name), 'ZIP central directory points to matching executable/notice');
    assert.equal(data.readUInt32LE(offset + 16), entries[name].crc);
    offset += 46 + nameLength + data.readUInt16LE(offset + 30) + data.readUInt16LE(offset + 32);
  }
  assert.equal(offset, end);
  return entries;
}

test('packaging ships both executables for six targets with their own notices at archive root', async t => {
  const root = await fixture(t);
  const bin = join(root, 'bin'); const dist = join(root, 'dist');
  await mkdir(bin);
  await writeFile(join(bin, 'THIRD_PARTY_NOTICES'), 'main dependencies');
  await writeFile(join(bin, 'RELAY_THIRD_PARTY_NOTICES'), 'relay dependencies');
  for (const program of ['omo', 'omo-relay']) for (const os of ['linux', 'darwin', 'windows']) for (const arch of ['amd64', 'arm64']) {
    const extension = os === 'windows' ? '.exe' : '';
    await writeFile(join(bin, `${program}-${os}-${arch}${extension}`), `${program}/${os}/${arch}`);
  }
  const result = cli('package', bin, dist);
  assert.equal(result.status, 0, result.stderr);
  assert.equal((await readdir(dist)).length, 12);
  for (const program of ['omo', 'omo-relay']) for (const os of ['linux', 'darwin', 'windows']) for (const arch of ['amd64', 'arm64']) {
    const windows = os === 'windows';
    const bytes = await readFile(join(dist, `${program}-${os}-${arch}.${windows ? 'zip' : 'tar.gz'}`));
    const entries = windows ? unzip(bytes) : untar(gunzipSync(bytes));
    const executable = `${program}${windows ? '.exe' : ''}`;
    assert.deepEqual(Object.keys(entries).sort(), ['LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES', executable].sort());
    assert.equal(entries[executable].data, `${program}/${os}/${arch}`);
    if (!windows) assert.equal(entries[executable].mode, 0o755);
    assert.equal(entries.THIRD_PARTY_NOTICES.data, program === 'omo' ? 'main dependencies' : 'relay dependencies');
    assert.equal(entries.LICENSE.data, await readFile(new URL('../../LICENSE', import.meta.url), 'utf8'));
    assert.equal(entries.NOTICE.data, await readFile(new URL('../../NOTICE', import.meta.url), 'utf8'));
  }
});

test('packaging refuses a partial build instead of shipping an incomplete target set', async t => {
  const root = await fixture(t); await mkdir(join(root, 'bin'));
  const result = cli('package', join(root, 'bin'), join(root, 'dist'));
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /missing|ENOENT/i);
});

test('final checksums include every artifact once and replace previous checksum manifests', async t => {
  const root = await fixture(t);
  await writeFile(join(root, 'omo-linux-amd64.tar.gz'), 'abc');
  await writeFile(join(root, 'omo-ui-nightly.apk'), '');
  assert.notEqual(cli('checksums', root).status, 0, 'empty artifacts must fail');
  await writeFile(join(root, 'omo-ui-nightly.apk'), 'hello');
  await writeFile(join(root, 'omo-ui-android-arm64-SHA256SUMS'), 'old platform checksum');
  await writeFile(join(root, 'SHA256SUMS'), 'old manifest');
  const result = cli('checksums', root);
  assert.equal(result.status, 0, result.stderr);
  assert.equal(await readFile(join(root, 'SHA256SUMS'), 'utf8'),
    'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  omo-linux-amd64.tar.gz\n' +
    '2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824  omo-ui-nightly.apk\n');
  await mkdir(join(root, 'nested'));
  assert.notEqual(cli('checksums', root).status, 0, 'nested downloads could hide duplicate basenames');
});

test('final checksums refuse a directory with no shipped artifacts', async t => {
  const root = await fixture(t);
  const result = cli('checksums', root);
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /no shipped artifacts/i);
});

test('checksum-like directory names cannot conceal nested artifact downloads', async t => {
  const root = await fixture(t);
  await writeFile(join(root, 'installer.apk'), 'abc');
  await mkdir(join(root, 'nested-SHA256SUMS'));
  const result = cli('checksums', root);
  assert.notEqual(result.status, 0);
  assert.match(result.stderr, /regular artifact/i);
});
