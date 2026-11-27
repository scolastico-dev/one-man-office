import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { expect, test } from 'vitest'

// A window omo closes goes through `closeWindow`: in the omo ui a bare `close()` destroys only the page and
// leaves an empty window behind.
const root = join(__dirname)
const CLOSE = /\b(win|tab|w|window|e\.win|opener)\.close\(\)/
function sources(dir: string): string[] {
  return readdirSync(dir).flatMap((name) => {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) return sources(p)
    return /\.(ts|vue)$/.test(name) && !/\.test\.ts$/.test(name) ? [p] : []
  })
}

test('no source closes a window directly', () => {
  const offenders = sources(root)
    .filter((p) => !p.endsWith(join('components', 'ui', 'closeWindow.ts')))
    .filter((p) => CLOSE.test(readFileSync(p, 'utf8')))
    .map((p) => relative(root, p))
  expect(offenders).toEqual([])
})
