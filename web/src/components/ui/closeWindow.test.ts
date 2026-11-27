import { afterEach, expect, test, vi } from 'vitest'
import { closeWindow } from './closeWindow'

afterEach(() => vi.unstubAllGlobals())
const fake = () => ({ close: vi.fn(), location: { href: 'about:blank' } })

test('a browser closes the window itself', () => {
  const w = fake()
  closeWindow(w as unknown as Window)
  expect(w.close).toHaveBeenCalledTimes(1)
  expect(w.location.href).toBe('about:blank')
})

test('the omo ui shell is asked to close the window, because the webview alone leaves an empty one behind', () => {
  vi.stubGlobal('__OMO_NATIVE_UI__', { notifications: false, closeWindow: true })
  const w = fake()
  closeWindow(w as unknown as Window)
  expect(w.location.href).toBe('omo-ui:close')
  expect(w.close).not.toHaveBeenCalled()
})
