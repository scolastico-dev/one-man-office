import { expect, test, vi } from 'vitest'
import { loadingScreenHtml, readLoadingTokens, showLoadingScreen } from './loadingScreen'

function fakeWindow() {
  const writes: string[] = []
  const calls: string[] = []
  const win = {
    document: {
      open: () => { calls.push('open') },
      write: (s: string) => { writes.push(s) },
      close: () => { calls.push('close') },
    },
  }
  return { win: win as unknown as Window, writes, calls }
}

test('the loading screen has a spinner and a status text for assistive technology', () => {
  const html = loadingScreenHtml()
  expect(html).toContain('class="spinner"')
  expect(html).toContain('role="status"')
  expect(html).toContain('Loading')
})

test('the loading screen uses the board tokens it is given and honours reduced motion', () => {
  const html = loadingScreenHtml({ '--omo-bg': '#010203', '--omo-accent': '#040506' })
  expect(html).toContain('--omo-bg:#010203;--omo-accent:#040506')
  expect(html).toContain('prefers-reduced-motion')
})

test('tokens are read from the page and a value that could break out of the style is dropped', () => {
  const values: Record<string, string> = {
    '--omo-bg': ' #111111 ',
    '--omo-fg': 'red;}</style><script>x</script>',
    '--omo-line': '',
  }
  const spy = vi.spyOn(globalThis, 'getComputedStyle').mockReturnValue({
    getPropertyValue: (name: string) => values[name] ?? '',
  } as unknown as CSSStyleDeclaration)
  try {
    const tokens = readLoadingTokens(document.documentElement)
    expect(tokens).toEqual({ '--omo-bg': '#111111' })
    expect(readLoadingTokens(null)).toEqual({})
  } finally {
    spy.mockRestore()
  }
})

test('it writes the screen into a blank window', () => {
  const { win, writes, calls } = fakeWindow()
  showLoadingScreen(win)
  expect(calls).toEqual(['open', 'close'])
  expect(writes).toHaveLength(1)
  expect(writes[0]).toContain('class="spinner"')
})

test('a window that cannot be written, or none, is left alone', () => {
  expect(() => showLoadingScreen(null)).not.toThrow()
  expect(() => showLoadingScreen({} as Window)).not.toThrow()
  const refusing = { get document(): never { throw new Error('cross-origin') } } as unknown as Window
  expect(() => showLoadingScreen(refusing)).not.toThrow()
})
