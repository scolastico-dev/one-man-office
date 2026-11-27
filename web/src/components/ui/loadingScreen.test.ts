import { Window as HappyWindow } from 'happy-dom'
import { expect, test, vi } from 'vitest'
import { loadingScreenCss, readLoadingTokens, showLoadingScreen } from './loadingScreen'

/** A real blank document, as a reserved window has before its content is there. */
function blankWindow(): { win: Window; remove: () => void } {
  const win = new HappyWindow({ url: 'about:blank' })
  return { win: win as unknown as Window, remove: () => { void win.happyDOM.close() } }
}

test('the screen has a spinner and a status text for assistive technology', () => {
  const { win, remove } = blankWindow()
  showLoadingScreen(win)
  const doc = win.document
  expect(doc.querySelector('.spinner')).not.toBeNull()
  expect(doc.querySelector('p[role="status"]')?.textContent).toBe('Loading…')
  expect(doc.title).toBe('Loading…')
  remove()
})

test('the window keeps the address about:blank, which the reservation checks rely on', () => {
  const { win, remove } = blankWindow()
  expect(win.location.href).toBe('about:blank')
  showLoadingScreen(win)
  expect(win.location.href).toBe('about:blank')
  remove()
})

test('a window that already has the screen is not written again', () => {
  const { win, remove } = blankWindow()
  showLoadingScreen(win)
  showLoadingScreen(win)
  expect(win.document.querySelectorAll('.spinner')).toHaveLength(1)
  expect(win.document.querySelectorAll('style')).toHaveLength(1)
  remove()
})

test('the css uses the tokens it is given and honours reduced motion', () => {
  const css = loadingScreenCss({ '--omo-bg': '#010203', '--omo-accent': '#040506' })
  expect(css).toContain('--omo-bg:#010203;--omo-accent:#040506')
  expect(css).toContain('prefers-reduced-motion')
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
    expect(readLoadingTokens(document.documentElement)).toEqual({ '--omo-bg': '#111111' })
    expect(readLoadingTokens(null)).toEqual({})
  } finally {
    spy.mockRestore()
  }
})

test('a window that cannot be written, or none, is left alone', () => {
  expect(() => showLoadingScreen(null)).not.toThrow()
  expect(() => showLoadingScreen({} as Window)).not.toThrow()
  const refusing = { get document(): never { throw new Error('cross-origin') } } as unknown as Window
  expect(() => showLoadingScreen(refusing)).not.toThrow()
})
