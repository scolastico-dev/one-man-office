/** The address the omo ui shell closes a window for (see `omo_ui_core::is_close_request`). */
const SHELL_CLOSE = 'omo-ui:close'

/**
 * Closes a window omo opened or is shown in. In the omo ui the webview destroys only the page on `close()` and
 * leaves an empty window behind, so there the shell is asked to close the window; a browser closes it itself.
 */
export function closeWindow(win: Window): void {
  const native = (globalThis as { __OMO_NATIVE_UI__?: { closeWindow?: boolean } }).__OMO_NATIVE_UI__
  if (native?.closeWindow === true) {
    win.location.href = SHELL_CLOSE
    return
  }
  win.close()
}
