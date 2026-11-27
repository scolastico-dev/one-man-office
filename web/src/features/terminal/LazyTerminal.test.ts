import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { defineComponent, h, provide, ref } from 'vue'
import { BOARD_SUSPENDED } from '../../components/ui/dialogHost'
import { whileBoardShown } from './LazyTerminal'
import { resetPopouts, usePopouts } from './popout'
import { resetTerminalViewers } from './viewers'

afterEach(() => {
  vi.restoreAllMocks()
  resetPopouts()
  resetTerminalViewers()
})

const Fake = defineComponent({
  props: { src: { type: String, required: true }, label: { type: String, required: true }, takeOverWhenHeld: { type: Boolean, default: false } },
  setup: (p) => () => h('p', { 'data-fake-terminal': p.src, 'data-take-over': p.takeOverWhenHeld ? '' : undefined }, p.label),
})
const Wrapped = whileBoardShown(Fake, 'Wrapped')

test('the terminal is not rendered (its connection closes) while the board is suspended, and comes back after', async () => {
  const suspended = ref(false)
  const Host = defineComponent({
    setup() {
      provide(BOARD_SUSPENDED, suspended)
      return () => h(Wrapped, { src: '/api/terminals/x/socket', label: 'Terminal x' })
    },
  })
  const w = mount(Host)
  await flushPromises()
  expect(w.get('[data-fake-terminal]').attributes('data-fake-terminal')).toBe('/api/terminals/x/socket')
  suspended.value = true
  await flushPromises()
  expect(w.find('[data-fake-terminal]').exists()).toBe(false)
  suspended.value = false
  await flushPromises()
  expect(w.find('[data-fake-terminal]').text()).toBe('Terminal x')
  w.unmount()
})

test('while the terminal is open in its own window a placeholder stands in its place, with no terminal (no connection) mounted', async () => {
  const win = { closed: false, focus: vi.fn(), close: vi.fn(() => (win.closed = true)) }
  vi.spyOn(window, 'open').mockReturnValue(win as unknown as Window)
  const Host = defineComponent({
    setup() {
      provide(BOARD_SUSPENDED, ref(false))
      return () => [h(Wrapped, { src: '/api/agents/t1/terminal', label: 'Terminal of the CEO', fill: '' }), h(Wrapped, { src: '/api/terminals/s1/socket', label: 'Terminal Home' })]
    },
  })
  const w = mount(Host, { attachTo: document.body })
  await flushPromises()
  expect(w.findAll('[data-fake-terminal]')).toHaveLength(2)

  usePopouts().open({ kind: 'agent', id: 't1' }, 'ceo')
  await flushPromises()
  expect(w.findAll('[data-fake-terminal]').map((x) => x.attributes('data-fake-terminal'))).toEqual(['/api/terminals/s1/socket'])
  const out = w.get('[data-terminal-out]')
  expect(out.attributes('aria-label')).toBe('Terminal of the CEO')
  expect(out.classes()).toContain('tvo--fill')
  expect(out.text()).toContain('This terminal is open in its own window.')

  win.focus.mockClear()
  await out.get('[data-terminal-show-window]').trigger('click')
  expect(win.focus).toHaveBeenCalledTimes(1)
  await out.get('[data-terminal-bring-back]').trigger('click')
  await flushPromises()
  expect(win.close).toHaveBeenCalled()
  expect(w.find('[data-terminal-out]').exists()).toBe(false)
  expect(w.findAll('[data-fake-terminal]')).toHaveLength(2)
  // The window's own connection may still hold the terminal on the server: the view that comes back takes control itself; the other one never left.
  const back = w.findAll('[data-fake-terminal]')
  expect(back.map((x) => x.attributes('data-take-over') !== undefined)).toEqual([true, false])
  w.unmount()
})

test('the terminal window itself (popout: false) never shows the placeholder', async () => {
  vi.spyOn(window, 'open').mockReturnValue({ closed: false, focus: vi.fn(), close: vi.fn() } as unknown as Window)
  usePopouts().open({ kind: 'user', id: 's1' }, 'user')
  const w = mount(defineComponent({ setup: () => () => h(Wrapped, { src: '/api/terminals/s1/socket', label: 'Terminal Home', popout: false }) }))
  await flushPromises()
  expect(w.find('[data-fake-terminal]').exists()).toBe(true)
  w.unmount()
})

test('two views of one terminal in the window: the one opened last is live, the other says where it is; closing the live one gives it back', async () => {
  const second = ref(false)
  const Host = defineComponent({
    setup() {
      provide(BOARD_SUSPENDED, ref(false))
      return () =>
        h('div', [
          h('aside', { 'data-sidebar': '' }, [h(Wrapped, { src: '/api/agents/t1/terminal', label: 'Terminal of the developer', fill: '' })]),
          second.value ? h('dialog', { 'data-ticket-panel': '', open: true }, [h(Wrapped, { src: '/api/agents/t1/terminal', label: 'Terminal of the developer' })]) : null,
          h(Wrapped, { src: '/api/terminals/s1/socket', label: 'Terminal Home' }),
        ])
    },
  })
  const w = mount(Host, { attachTo: document.body })
  await flushPromises()
  expect(w.findAll('[data-fake-terminal]')).toHaveLength(2)

  second.value = true
  await flushPromises()
  // The panel's view is live; the sidebar's is a placeholder that holds no terminal.
  expect(w.find('[data-ticket-panel] [data-fake-terminal]').exists()).toBe(true)
  const out = w.get('[data-sidebar] [data-terminal-elsewhere]')
  expect(out.text()).toContain("This terminal is shown in the ticket's panel.")
  expect(out.attributes('aria-label')).toBe('Terminal of the developer')
  expect(w.find('[data-sidebar] [data-fake-terminal]').exists()).toBe(false)
  // Another terminal is not touched.
  expect(w.findAll('[data-fake-terminal]').map((x) => x.attributes('data-fake-terminal'))).toContain('/api/terminals/s1/socket')

  // "Show it here" takes it back to the sidebar.
  await out.get('[data-terminal-show-here]').trigger('click')
  await flushPromises()
  expect(w.find('[data-sidebar] [data-fake-terminal]').exists()).toBe(true)
  expect(w.get('[data-ticket-panel] [data-terminal-elsewhere]').text()).toContain('This terminal is shown in the sidebar.')

  // Back to the panel, then the panel closes: the sidebar is live again.
  await w.get('[data-ticket-panel] [data-terminal-show-here]').trigger('click')
  await flushPromises()
  expect(w.find('[data-sidebar] [data-terminal-elsewhere]').exists()).toBe(true)
  second.value = false
  await flushPromises()
  expect(w.find('[data-terminal-elsewhere]').exists()).toBe(false)
  expect(w.findAll('[data-fake-terminal]')).toHaveLength(2)
  w.unmount()
})
