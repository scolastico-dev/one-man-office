import { readFile, writeFile, mkdir, lstat } from 'node:fs/promises';
import { join } from 'node:path';
import { gzipSync, crc32 } from 'node:zlib';

// Fixed timestamps/owners and explicit modes make archives reproducible across
// runner platforms. No host tar/zip program or staging directory is required.
function tar(entries) {
  const blocks = [];
  for (const { name, data, mode } of entries) {
    const header = Buffer.alloc(512);
    const octal = (value, offset, length) => header.write(value.toString(8).padStart(length - 1, '0') + '\0', offset, length, 'ascii');
    header.write(name); octal(mode, 100, 8); octal(0, 108, 8); octal(0, 116, 8);
    octal(data.length, 124, 12); octal(0, 136, 12);
    header.fill(32, 148, 156); header[156] = 48;
    header.write('ustar\0', 257); header.write('00', 263);
    const sum = header.reduce((total, byte) => total + byte, 0);
    header.write(sum.toString(8).padStart(6, '0') + '\0 ', 148, 8, 'ascii');
    blocks.push(header, data, Buffer.alloc((512 - data.length % 512) % 512));
  }
  blocks.push(Buffer.alloc(1024));
  return gzipSync(Buffer.concat(blocks));
}

function zip(entries) {
  const files = []; const directory = []; let offset = 0;
  for (const { name, data, mode } of entries) {
    if (data.length > 0xffffffff) throw new Error('Artifact exceeds ZIP32 size limit');
    const filename = Buffer.from(name);
    const crc = crc32(data);
    const header = Buffer.alloc(30);
    header.writeUInt32LE(0x04034b50); header.writeUInt16LE(20, 4);
    header.writeUInt16LE(0x21, 12); // 1980-01-01, the earliest ZIP date.
    header.writeUInt32LE(crc, 14); header.writeUInt32LE(data.length, 18); header.writeUInt32LE(data.length, 22);
    header.writeUInt16LE(filename.length, 26);
    files.push(header, filename, data);
    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50); central.writeUInt16LE(0x0314, 4); central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x21, 14); central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(data.length, 20); central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(filename.length, 28); central.writeUInt32LE(((0o100000 | mode) << 16) >>> 0, 38);
    central.writeUInt32LE(offset, 42); directory.push(central, filename);
    offset += header.length + filename.length + data.length;
  }
  const central = Buffer.concat(directory); const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50); end.writeUInt16LE(entries.length, 8); end.writeUInt16LE(entries.length, 10);
  end.writeUInt32LE(central.length, 12); end.writeUInt32LE(offset, 16);
  return Buffer.concat([...files, central, end]);
}

async function contents(path) {
  const stat = await lstat(path);
  if (!stat.isFile() || !stat.size) throw new Error(`Expected nonempty regular file: ${path}`);
  return readFile(path);
}

try {
  const [bin, dist, ...extra] = process.argv.slice(2);
  if (!bin || !dist || extra.length) throw new Error('Usage: package.mjs BIN_DIR DIST_DIR');
  const legal = await Promise.all(['LICENSE', 'NOTICE'].map(async name => ({ name, data: await contents(new URL(`../../${name}`, import.meta.url)), mode: 0o644 })));
  const plans = [];
  // Validate the complete build before writing any release artifacts.
  for (const program of ['omo', 'omo-relay']) {
    const notices = await contents(join(bin, program === 'omo' ? 'THIRD_PARTY_NOTICES' : 'RELAY_THIRD_PARTY_NOTICES'));
    for (const os of ['linux', 'darwin', 'windows']) for (const arch of ['amd64', 'arm64']) {
      const windows = os === 'windows';
      const data = await contents(join(bin, `${program}-${os}-${arch}${windows ? '.exe' : ''}`));
      const entries = [{ name: `${program}${windows ? '.exe' : ''}`, data, mode: 0o755 }, ...legal,
        { name: 'THIRD_PARTY_NOTICES', data: notices, mode: 0o644 }];
      plans.push({ name: `${program}-${os}-${arch}.${windows ? 'zip' : 'tar.gz'}`, entries, windows });
    }
  }
  await mkdir(dist, { recursive: true });
  for (const plan of plans) await writeFile(join(dist, plan.name), plan.windows ? zip(plan.entries) : tar(plan.entries));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
