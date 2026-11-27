/**
 * The page a window omo opens shows until its real content answers: a window reserved during a click
 * (a forward that is still starting, a terminal's window) would otherwise be blank and look broken.
 * It is built into the blank document with plain DOM calls, never with `document.open()`: a document
 * opened by another document takes that document's address, and the callers recognise a reservation
 * they still own by `about:blank`. So the address stays `about:blank` until the navigation to the real
 * content commits, and the page stays on screen for as long as that takes.
 * The colours and the font are the board's own tokens, read from the page that opens the window, so
 * the screen follows the board's theme. The windows of the omo ui have their own copy of the page in
 * `ui/src-tauri/src/loading-screen.js`.
 */
const TOKENS = ['--omo-bg', '--omo-fg', '--omo-line', '--omo-accent', '--omo-font'] as const

/** The token values as strings; a missing value is left out and the page falls back to the browser's colours. */
export type LoadingTokens = Partial<Record<(typeof TOKENS)[number], string>>

export function readLoadingTokens(root: Element | null = typeof document === 'undefined' ? null : document.documentElement): LoadingTokens {
  const out: LoadingTokens = {}
  if (!root || typeof getComputedStyle !== 'function') return out
  try {
    const style = getComputedStyle(root)
    for (const name of TOKENS) {
      const value = style.getPropertyValue(name).trim()
      if (value !== '' && !/[;{}<>]/.test(value)) out[name] = value
    }
  } catch { /* No styles to read: the page keeps the browser's defaults. */ }
  return out
}

/** The marker on the page's root element; a window that has it is not written again (the omo ui's own script may have run first). */
export const LOADING_MARKER = 'data-omo-loading'

/** The style rules of the page, with the board's tokens (when given) as custom properties. */
export function loadingScreenCss(tokens: LoadingTokens = {}): string {
  const vars = TOKENS.filter((n) => tokens[n] !== undefined).map((n) => `${n}:${tokens[n]}`).join(';')
  return `:root{color-scheme:light dark;${vars}}`
    + 'html,body{height:100%;margin:0}'
    + 'body{display:flex;flex-direction:column;align-items:center;justify-content:center;gap:16px;'
    + 'background:var(--omo-bg,Canvas);color:var(--omo-fg,CanvasText);font-size:16px;font-family:var(--omo-font)}'
    + '.spinner{width:40px;height:40px;box-sizing:border-box;border:4px solid var(--omo-line,GrayText);'
    + 'border-top-color:var(--omo-accent,Highlight);animation:spin 0.9s linear infinite}'
    + '@keyframes spin{to{transform:rotate(360deg)}}'
    + '@media (prefers-reduced-motion: reduce){.spinner{animation-duration:3s}}'
}

/** Builds the loading page into a blank window; a window that refuses (or none) stays as it is. */
export function showLoadingScreen(win: Window | null): void {
  if (!win) return
  try {
    const doc = win.document
    const root = doc.documentElement
    if (!root || root.hasAttribute(LOADING_MARKER) || !doc.body) return
    root.setAttribute(LOADING_MARKER, '')
    root.setAttribute('lang', 'en')
    doc.title = 'Loading…'
    const style = doc.createElement('style')
    style.textContent = loadingScreenCss(readLoadingTokens())
    const spinner = doc.createElement('div')
    spinner.className = 'spinner'
    spinner.setAttribute('aria-hidden', 'true')
    const status = doc.createElement('p')
    status.setAttribute('role', 'status')
    status.setAttribute('aria-live', 'polite')
    status.textContent = 'Loading…'
    doc.head.append(style)
    doc.body.replaceChildren(spinner, status)
  } catch { /* Not writable (another origin, already closed): the window keeps what it has. */ }
}
