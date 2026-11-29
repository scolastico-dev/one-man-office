import { afterEach, expect, test, vi } from 'vitest'
import type { ApiClient } from '../../api/client'
import { navigatePluginResult } from './pluginNavigation'

afterEach(() => vi.restoreAllMocks())
function setup() {
  const tab = { opener: window, closed: false, location: { href: 'about:blank', replace: vi.fn() }, close: vi.fn() }
  const reserve = vi.spyOn(window, 'open').mockReturnValue(tab as unknown as Window)
  const send = vi.fn().mockResolvedValue({ data: { url: 'https://forward.example/_omo/proxy/bootstrap#grant' } })
  return { tab, reserve, send, client: { send } as unknown as ApiClient }
}

test('reserves before any hook/polling and only acquires a grant after the final result', async () => {
  const { client, tab, send, reserve } = setup()
  let finish!: (value: { forward_id: string; message: string }) => void
  const action = vi.fn(() => new Promise<{ forward_id: string; message: string }>((r) => { finish = r }))
  const pending = navigatePluginResult(client, action)
  expect(reserve).toHaveBeenCalledTimes(1)
  expect(tab.opener).toBeNull()
  expect(action).toHaveBeenCalledTimes(1)
  expect(send).not.toHaveBeenCalled()
  finish({ forward_id: '0123456789abcdef0123456789abcdef', message: 'Ready' })
  expect(await pending).toEqual({ forward_id: '0123456789abcdef0123456789abcdef', message: 'Ready' })
  expect(send).toHaveBeenCalledExactlyOnceWith('POST', '/api/proxy/forwards/0123456789abcdef0123456789abcdef/open', {})
  expect(tab.location.replace).toHaveBeenCalledExactlyOnceWith('https://forward.example/_omo/proxy/bootstrap#grant')
})

test('message-only answers and lost hook answers close the unused tab without rerunning', async () => {
  const { client, tab } = setup()
  await navigatePluginResult(client, async () => ({ message: 'Done' }))
  expect(tab.close).toHaveBeenCalledTimes(1)
  const action = vi.fn().mockRejectedValue(new TypeError('network lost'))
  await expect(navigatePluginResult(client, action)).rejects.toThrow('network lost')
  expect(action).toHaveBeenCalledTimes(1)
  expect(tab.close).toHaveBeenCalledTimes(2)
})

test.each(['javascript:alert(1)', 'https://user:pass@example.test/', 'https://example.test/\\evil'])('refuses unsafe destination %s', async (url) => {
  const { client, tab } = setup()
  await expect(navigatePluginResult(client, async () => ({ message: '', url }))).rejects.toThrow(/address/i)
  expect(tab.location.replace).not.toHaveBeenCalled()
  expect(tab.close).toHaveBeenCalledTimes(1)
})

test('keeps a safe URL byte-for-byte and does not close a user-navigated reservation on failure', async () => {
  const { client, tab } = setup()
  await navigatePluginResult(client, async () => ({ message: '', url: 'https://example.test/a%2Fb?q=%2F#L2' }))
  expect(tab.location.replace).toHaveBeenCalledWith('https://example.test/a%2Fb?q=%2F#L2')
  tab.location.href = 'https://user.example/'
  await expect(navigatePluginResult(client, async () => { throw new Error('failed') })).rejects.toThrow('failed')
  expect(tab.close).not.toHaveBeenCalled()
})

test('blocked popups still permit message-only hooks while refusing navigation without a duplicate hook', async () => {
  const { client, reserve } = setup()
  reserve.mockReturnValue(null)
  expect(await navigatePluginResult(client, async () => ({ message: 'done' }))).toEqual({ message: 'done' })
  const action = vi.fn().mockResolvedValue({ message: '', url: 'https://example.test/' })
  await expect(navigatePluginResult(client, action)).rejects.toThrow(/tabs/i)
  expect(action).toHaveBeenCalledTimes(1)
})

test.each([
  { result: { message: '', url: 'https://docs.example/page', hide_browser_controls: true }, registryHidden: false },
  { result: { message: '', forward_id: '0123456789abcdef0123456789abcdef' }, registryHidden: true },
])('native plugin navigation carries page and registered forward preferences', async ({ result, registryHidden }) => {
  const { client, tab, send } = setup()
  Object.defineProperty(window, '__OMO_NATIVE_UI__', { value: { browserControls: true }, configurable: true })
  try {
    send.mockResolvedValue({ data: { url: 'https://forward.example/start', hide_browser_controls: registryHidden } })
    await navigatePluginResult(client, async () => result)
    const request = new URL(tab.location.replace.mock.calls[0]![0])
    expect(request.searchParams.get('hide_browser_controls')).toBe('true')
    expect(request.searchParams.get('url')).toBe(result.url ?? 'https://forward.example/start')
  } finally { Reflect.deleteProperty(window, '__OMO_NATIVE_UI__') }
})

test.each([
  { result: { message: '', forward_id: '0123456789abcdef0123456789abcdef', focus_existing_window: true }, key: '0123456789abcdef0123456789abcdef' },
  { result: { message: '', url: 'https://docs.example/page', focus_existing_window: true }, key: 'https://docs.example/page' },
  { result: { message: '', forward_id: '0123456789abcdef0123456789abcdef' }, key: null },
  { result: { message: '', url: 'https://docs.example/page', focus_existing_window: false }, key: null },
])('native plugin navigation names the window to focus only when the plugin asks', async ({ result, key }) => {
  const { client, tab } = setup()
  Object.defineProperty(window, '__OMO_NATIVE_UI__', { value: { browserControls: true }, configurable: true })
  try {
    await navigatePluginResult(client, async () => result)
    const request = new URL(tab.location.replace.mock.calls[0]![0])
    expect(request.searchParams.get('focus_key')).toBe(key)
  } finally { Reflect.deleteProperty(window, '__OMO_NATIVE_UI__') }
})

test('a plugin that asks to focus an open window still opens the page in a browser tab', async () => {
  const { client, tab } = setup()
  await navigatePluginResult(client, async () => ({ message: '', url: 'https://docs.example/page', focus_existing_window: true }))
  expect(tab.location.replace).toHaveBeenCalledExactlyOnceWith('https://docs.example/page')
})

test('a forward that asks for window reuse makes the plugin result name it, whatever the answer says', async () => {
  const { client, tab, send } = setup()
  Object.defineProperty(window, '__OMO_NATIVE_UI__', { value: { browserControls: true }, configurable: true })
  try {
    send.mockResolvedValue({ data: { url: 'https://forward.example/start', focus_existing_window: true } })
    await navigatePluginResult(client, async () => ({ message: '', forward_id: '0123456789abcdef0123456789abcdef' }))
    const request = new URL(tab.location.replace.mock.calls[0]![0])
    expect(request.searchParams.get('focus_key')).toBe('0123456789abcdef0123456789abcdef')
  } finally { Reflect.deleteProperty(window, '__OMO_NATIVE_UI__') }
})
