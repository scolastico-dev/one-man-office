import test from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, readFile, readdir, rm } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve, sep } from 'node:path';
import { createHash } from 'node:crypto';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

// These exercise the release boundary: wrong tag, identity or bundle selection
// must fail before a release upload can publish an unusable installer.
import * as release from '../scripts/release.mjs';

async function cleanup(root) {
  const parent = resolve(tmpdir());
  assert.ok(root && resolve(root) === root && root.startsWith(parent + sep) && root !== parent);
  await rm(root, { recursive: true, force: true });
}

test('development channel SemVer supplies safe installer versions and a valid Android code', () => {
  for (const version of ['0.0.0-nightly.abc1234', '0.0.0-pr.42.abc1234', '0.0.0-nightly.g0012345']) {
    const config = release.releaseConfig(version);
    assert.equal(config.version, version);
    assert.equal(config.bundle.android.versionCode, 1);
  }
  for (const version of ['0.0.0-nightly.0012345', '0.0.0-pr.0.abc1234', '0.0.0-pr.01.abc1234',
    '0.0.0-nightly.bad', '0.0.0-pr.42.abc1234\nother=x', '1.2.3-nightly.abc1234']) {
    assert.throws(() => release.releaseConfig(version), /release tag/i);
  }
});

test('development Android command stages only its completed debug build without installation secrets', async () => {
  const root = await mkdtemp(join(tmpdir(), 'omo-ui-development-'));
  try {
    const apkDir = join(root, 'src-tauri/gen/android/app/build/outputs/apk/universal/debug');
    await mkdir(apkDir, { recursive: true });
    await writeFile(join(apkDir, 'stale.apk'), 'old artifact');
    const version = '0.0.0-nightly.abc1234';
    await release.androidDevelopment(version, { ANDROID_HOME: '/android', OMO_UI_ANDROID_KEYSTORE_PASSWORD: 'private' }, {
      root,
      async execute(command, args, options) {
        assert.equal(command, process.execPath);
        assert.deepEqual(args.slice(1, -1), ['android', 'build', '--ci', '--debug', '--target', 'aarch64', '--apk', '--config']);
        assert.equal(JSON.parse(args.at(-1)).version, version);
        assert.equal(options.env.ANDROID_HOME, '/android');
        assert.equal(options.env.OMO_UI_ANDROID_KEYSTORE_PASSWORD, undefined);
        assert.deepEqual(await readdir(apkDir), [], 'stale APKs removed before building');
        await writeFile(join(apkDir, 'app-debug.apk'), 'new debug APK');
      },
    });
    const name = 'omo-ui-0.0.0-nightly.abc1234-android-arm64.apk';
    assert.equal(await readFile(join(root, 'dist', name), 'utf8'), 'new debug APK');
    const digest = createHash('sha256').update('new debug APK').digest('hex');
    assert.equal(await readFile(join(root, 'dist', 'omo-ui-android-arm64-SHA256SUMS'), 'utf8'), `${digest}  ${name}\n`);
    await assert.rejects(release.androidDevelopment(version, {}, { root, execute() { throw new Error('build failed'); } }), /build failed/);
    await assert.rejects(release.androidDevelopment(version, {}, { root, execute() {} }), /exactly one development APK/);
    await assert.rejects(release.androidDevelopment(version, {}, { root, async execute() {
      await writeFile(join(apkDir, 'first.apk'), 'first');
      await writeFile(join(apkDir, 'second.apk'), 'second');
    } }), /exactly one development APK/);
  } finally { await cleanup(root); }
});

test('Android CLI routes development builds and requires installation identity for stable releases', () => {
  const helper = fileURLToPath(new URL('../scripts/release.mjs', import.meta.url));
  const development = spawnSync(process.execPath, [helper, 'android-development', 'malformed'], { encoding: 'utf8' });
  assert.notEqual(development.status, 0);
  assert.match(development.stderr, /release tag/i);
  const signed = spawnSync(process.execPath, [helper, 'android', 'v1.2.3'], { encoding: 'utf8', env: {} });
  assert.notEqual(signed.status, 0);
  assert.match(signed.stderr, /Missing OMO_UI_ANDROID_KEYSTORE_BASE64/);
});

test('desktop prerelease staging retains the channel and commit identity', async () => {
  const root = await mkdtemp(join(tmpdir(), 'omo-ui-development-desktop-'));
  try {
    await mkdir(join(root, 'bundle', 'deb'), { recursive: true });
    await writeFile(join(root, 'bundle', 'deb', 'installer.deb'), 'development installer');
    await release.stageDesktop(join(root, 'bundle'), join(root, 'out'), 'linux', 'amd64', '0.0.0-pr.42.abc1234');
    assert.equal(await readFile(join(root, 'out', 'omo-ui-0.0.0-pr.42.abc1234-linux-amd64.deb'), 'utf8'), 'development installer');
  } finally { await cleanup(root); }
});

test('release tag supplies the installer version and unsigned desktop config', () => {
  for (const tag of ['0.9.2', 'v0.9.2']) {
    const config = release.releaseConfig(tag);
    assert.equal(config.version, '0.9.2');
    assert.equal(config.bundle.android.versionCode, 9002);
    assert.equal(config.bundle.android.autoIncrementVersionCode, false);
    assert.equal(config.bundle.macOS.signingIdentity, null);
    assert.equal(config.bundle.windows.certificateThumbprint, null);
    assert.equal(config.bundle.windows.signCommand, null);
    assert.equal(config.bundle.createUpdaterArtifacts, false);
  }
  for (const tag of ['', 'latest', 'v1.2', '1.2.3/evil', '01.2.3', '1.1000.0', '0.0.0', '2100.0.1']) {
    assert.throws(() => release.releaseConfig(tag), /release tag/i, tag);
  }
});

test('Android signing requires every persistent identity input without leaking values', () => {
  const env = {
    OMO_UI_ANDROID_KEYSTORE_BASE64: Buffer.from('test keystore').toString('base64'),
    OMO_UI_ANDROID_KEYSTORE_PASSWORD: 'private-store-password',
    OMO_UI_ANDROID_KEY_ALIAS: 'private-alias',
    OMO_UI_ANDROID_KEY_PASSWORD: 'private-key-password',
    OMO_UI_ANDROID_CERT_SHA256: 'AB:'.repeat(31) + 'AB',
  };
  assert.equal(release.signingInputs(env).fingerprint, 'ab'.repeat(32));
  for (const name of Object.keys(env)) {
    const missing = { ...env, [name]: '' };
    assert.throws(() => release.signingInputs(missing), error => {
      assert.match(error.message, new RegExp(name));
      assert.doesNotMatch(error.message, /private-|test keystore/);
      return true;
    });
  }
  assert.throws(() => release.signingInputs({ ...env, OMO_UI_ANDROID_KEYSTORE_BASE64: '!bad' }), /base64/i);
  assert.throws(() => release.signingInputs({ ...env, OMO_UI_ANDROID_CERT_SHA256: 'abcd' }), /SHA256/);
});

test('desktop collection selects one installer and writes an independent verifiable checksum', async () => {
  const root = await mkdtemp(join(tmpdir(), 'omo-ui-release-test-'));
  try {
    const bundle = join(root, 'bundle');
    const out = join(root, 'dist');
    await mkdir(join(bundle, 'deb'), { recursive: true });
    await writeFile(join(bundle, 'deb', 'omo ui_0.9.2_amd64.deb'), 'installer');
    await writeFile(join(bundle, 'ignored.key'), 'private');
    await release.stageDesktop(bundle, out, 'linux', 'amd64', 'v0.9.2');
    const name = 'omo-ui-0.9.2-linux-amd64.deb';
    assert.equal(await readFile(join(out, name), 'utf8'), 'installer');
    const digest = createHash('sha256').update('installer').digest('hex');
    assert.equal(await readFile(join(out, 'omo-ui-linux-amd64-SHA256SUMS'), 'utf8'), `${digest}  ${name}\n`);
    assert.deepEqual((await readdir(out)).sort(), [name, 'omo-ui-linux-amd64-SHA256SUMS'].sort());
    await writeFile(join(bundle, 'deb', 'stale.deb'), 'old');
    await assert.rejects(release.stageDesktop(bundle, out, 'linux', 'amd64', '0.9.2'), /exactly one/i);
    await assert.rejects(release.stageDesktop(bundle, out, '../bad', 'amd64', '0.9.2'), /platform/i);
    await assert.rejects(release.stageDesktop(bundle, out, 'linux', '../bad', '0.9.2'), /architecture/i);
  } finally {
    await cleanup(root);
  }
});

test('APK verification must report the pinned single signer before staging', () => {
  const pin = 'ab'.repeat(32);
  assert.doesNotThrow(() => release.verifyCertificate(`Signer #1 certificate SHA-256 digest: ${pin}\n`, pin));
  assert.throws(() => release.verifyCertificate('', pin), /certificate/i);
  assert.throws(() => release.verifyCertificate(`Signer #1 certificate SHA-256 digest: ${'cd'.repeat(32)}`, pin), /certificate/i);
  assert.throws(() => release.verifyCertificate(`Signer #1 certificate SHA-256 digest: ${pin}\nSigner #2 certificate SHA-256 digest: ${pin}`, pin), /certificate/i);
});

test('each desktop architecture stages the documented installer format', async () => {
  const root = await mkdtemp(join(tmpdir(), 'omo-ui-release-formats-'));
  try {
    const cases = [
      ['linux', 'arm64', 'deb', 'arm64.deb', 'omo-ui-0.9.2-linux-arm64.deb'],
      ['windows', 'amd64', 'nsis', 'x64-setup.exe', 'omo-ui-0.9.2-windows-amd64.exe'],
      ['windows', 'arm64', 'nsis', 'arm64-setup.exe', 'omo-ui-0.9.2-windows-arm64.exe'],
      ['darwin', 'amd64', 'dmg', 'x64.dmg', 'omo-ui-0.9.2-darwin-amd64.dmg'],
      ['darwin', 'arm64', 'dmg', 'aarch64.dmg', 'omo-ui-0.9.2-darwin-arm64.dmg'],
    ];
    for (const [platform, arch, folder, source, expected] of cases) {
      const bundle = join(root, platform, arch, 'bundle');
      const out = join(root, platform, arch, 'out');
      await mkdir(join(bundle, folder), { recursive: true });
      await writeFile(join(bundle, folder, source), 'package');
      await release.stageDesktop(bundle, out, platform, arch, '0.9.2');
      assert.equal(await readFile(join(out, expected), 'utf8'), 'package');
    }
  } finally {
    await cleanup(root);
  }
});

// Tauri's bundler captures the output of the platform packagers (bundle_dmg.sh,
// NSIS, dpkg) and prints it only in verbose mode; without it a failing
// installer step reports just "failed to run <script>" and no cause.
test('every desktop installer build logs the bundler subprocess output', async () => {
  const workflow = await readFile(new URL('../../.github/workflows/ui-desktop.yml', import.meta.url), 'utf8');
  const builds = workflow.split('\n').filter(line => /\bnpm run build\b/.test(line));
  assert.equal(builds.length, 1, 'expected exactly one installer build command');
  assert.match(builds[0], /\bnpm run build -- (?:\S+ )*--verbose\b/);
});

test('the macOS disk image is packed from a folder, never from a mounted writable image', async () => {
  assert.deepEqual(release.diskImageArguments('omo ui', '/src', '/out/omo ui.dmg'),
    ['create', '-volname', 'omo ui', '-srcfolder', '/src', '-fs', 'HFS+', '-format', 'UDZO', '-ov', '/out/omo ui.dmg']);
  const root = await mkdtemp(join(tmpdir(), 'omo-ui-release-dmg-'));
  try {
    await mkdir(join(root, 'macos'), { recursive: true });
    await assert.rejects(release.buildDiskImage(root), /exactly one \.app/i);
  } finally {
    await cleanup(root);
  }
  const workflow = await readFile(new URL('../../.github/workflows/ui-desktop.yml', import.meta.url), 'utf8');
  for (const line of workflow.split('\n').filter(line => /platform: darwin/.test(line))) {
    assert.match(line, /bundle: app\b/, 'Tauri must build only the app; the disk image is packed by release.mjs diskimage');
  }
  assert.match(workflow, /release\.mjs diskimage/);
});

// services.gradle.org timed out on a runner (the wrapper reads with a 10 s limit),
// so the wrapper takes the same zip from Gradle's GitHub release, which the
// runners reach as reliably as the rest of the job, and checks its digest.
test('the Gradle wrapper downloads the pinned distribution from GitHub and verifies it', async () => {
  const text = await readFile(new URL('../src-tauri/gen/android/gradle/wrapper/gradle-wrapper.properties', import.meta.url), 'utf8');
  const properties = Object.fromEntries(text.split('\n').filter(line => /^[A-Za-z0-9]+=/.test(line)).map(line => line.split(/=(.*)/s).slice(0, 2)));
  const version = /gradle-(\d+\.\d+(?:\.\d+)?)-bin\.zip$/.exec(properties.distributionUrl)?.[1];
  assert.ok(version, 'distributionUrl must name a gradle-<version>-bin.zip');
  assert.equal(properties.distributionUrl,
    `https\\://github.com/gradle/gradle-distributions/releases/download/v${version}/gradle-${version}-bin.zip`);
  assert.match(properties.distributionSha256Sum, /^[a-f0-9]{64}$/);
});

test('the Android unit tests run Robolectric offline on jars Gradle resolved', async () => {
  // Robolectric downloads the Android jar of each tested SDK from Maven when it
  // is not told otherwise, which made the tests depend on the network.
  const plugin = new URL('../notifications/android/', import.meta.url);
  const build = await readFile(new URL('build.gradle.kts', plugin), 'utf8');
  assert.match(build, /systemProperty\("robolectric\.offline",\s*"true"\)/);
  assert.match(build, /systemProperty\("robolectric\.dependency\.dir",/);
  assert.match(build, /dependsOn\(stageRobolectricSdks\)/);

  // The artifact Robolectric 4.16 uses for each SDK; a test that names another
  // SDK must add it here and to the build file.
  const artifacts = {
    27: '8.1.0-robolectric-4611349-i7',
    35: '15-robolectric-13954326-i7',
  };
  const root = new URL('src/test/java/dev/scolastico/omo/notifications/', plugin);
  const used = new Set();
  for (const name of await readdir(root)) {
    const source = await readFile(new URL(name, root), 'utf8');
    for (const [, list] of source.matchAll(/sdk\s*=\s*\[([^\]]*)\]/g)) {
      for (const sdk of list.split(',').map(value => value.trim()).filter(Boolean)) used.add(sdk);
    }
  }
  assert.ok(used.size > 0, 'no @Config(sdk = ...) found');
  for (const sdk of used) {
    assert.ok(artifacts[sdk], `SDK ${sdk} has no known Robolectric artifact`);
    assert.ok(
      build.includes(`"${sdk}" to "${artifacts[sdk]}"`),
      `SDK ${sdk} is not staged in build.gradle.kts`,
    );
  }
});
