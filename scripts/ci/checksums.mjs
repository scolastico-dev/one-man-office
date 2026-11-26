import { readdir, readFile, writeFile, lstat } from 'node:fs/promises';
import { createHash } from 'node:crypto';
import { join } from 'node:path';

try {
  const [dist, ...extra] = process.argv.slice(2);
  if (!dist || extra.length) throw new Error('Usage: checksums.mjs DIST_DIR');
  const lines = [];
  for (const name of (await readdir(dist)).sort()) {
    const path = join(dist, name); const stat = await lstat(path);
    if (!stat.isFile()) throw new Error(`Expected regular artifact; flatten downloads first: ${name}`);
    if (name === 'SHA256SUMS' || name.endsWith('-SHA256SUMS')) continue;
    if (!/^[A-Za-z0-9][A-Za-z0-9._+-]*$/.test(name)) throw new Error(`Unsafe artifact name: ${name}`);
    if (!stat.size) throw new Error(`Expected nonempty regular artifact: ${name}`);
    lines.push(`${createHash('sha256').update(await readFile(path)).digest('hex')}  ${name}\n`);
  }
  if (!lines.length) throw new Error('No shipped artifacts found');
  await writeFile(join(dist, 'SHA256SUMS'), lines.join(''));
} catch (error) {
  console.error(error.message);
  process.exitCode = 1;
}
