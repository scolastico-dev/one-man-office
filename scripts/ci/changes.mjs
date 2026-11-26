import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';

// Only known independent paths avoid native packaging. New paths fail open to
// every check. Include both sides of a rename, since removing a file can break
// its former consumers too.
export function classify(files, truncated = false) {
  if (truncated || !files.length) return { code: true, go: true, ui: true };
  const result = { code: false, go: false, ui: false };
  for (const entry of files) {
    const paths = typeof entry === 'string' ? [entry] : [entry.filename, entry.previous_filename].filter(Boolean);
    for (const file of paths) {
      if (/^(wiki\/|\.github\/assets\/)/.test(file) || ['CLAUDE.md', 'AGENTS.md'].includes(file)) continue;
      result.code = true;
      if (file.startsWith('web/') && !file.endsWith('.go')) continue;
      result.go = true;
      if (/^(docker\/|plugins\/|cmd\/omo-relay\/)/.test(file)) continue;
      result.ui = true;
    }
  }
  return result;
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  const pages = JSON.parse(readFileSync(0, 'utf8'));
  const files = pages.flat();
  for (const [key, value] of Object.entries(classify(files, files.length >= 3000))) console.log(`${key}=${value}`);
}
