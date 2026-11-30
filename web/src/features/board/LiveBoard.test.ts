import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, describe, expect, test, vi } from 'vitest'
import { defineComponent, h } from 'vue'
import { createMemoryHistory, type Router } from 'vue-router'
import { COLUMNS } from '../../api/types'
import { createAppRouter } from '../../router'
import { SESSION } from '../../session'
import { provideBoard } from '../../store'
import { general } from '../../testing/fakeOmo'
import { ok, panelHarness, type PanelHarness } from '../ticket/panelTesting'
import LiveBoard from './LiveBoard.vue'
import { ticket } from './testing'

let mounted: VueWrapper | null = null
let harness: PanelHarness | null = null

afterEach(() => {
  mounted?.unmount()
  mounted = null
  harness?.session.store.stop()
  harness = null
  vi.unstubAllGlobals()
})

async function board(asPage: boolean) {
  vi.stubGlobal('matchMedia', (media: string) => ({
    media,
    matches: media.includes('max-width: 767.98px'),
    addEventListener() {},
    removeEventListener() {},
  }))
  harness = await panelHarness((omo) => {
    omo.settings = { ...general, ui: { ...general.ui, open_tickets_as_page: asPage } }
    omo.tickets = COLUMNS.map((column, i) => ticket({
      number: i + 1,
      column,
      ...(column === 'done' ? { resolution: 'completed', closed_at: '2026-11-15T10:00:00Z' } : {}),
    }))
  })
  const session = harness.session
  const get = session.client.get
  session.client.get = ((path, query) => path === '/api/notifications'
    ? Promise.resolve(ok({ mentions: [], seen_through: 0, unread: 0 }))
    : get(path, query)) as typeof get
  const router = createAppRouter({ history: createMemoryHistory() })
  await router.push('/')
  const Host = defineComponent({
    setup() {
      provideBoard(session.store)
      return () => h(LiveBoard)
    },
  })
  mounted = mount(Host, { attachTo: document.body, global: { plugins: [router], provide: { [SESSION as symbol]: session } } })
  await flushPromises()
  return { wrapper: mounted, router }
}

/** Waits for the navigation itself, including browser Back, which returns no promise. */
async function navigate(router: Router, action: () => unknown) {
  const completed = new Promise<void>((resolve) => {
    const stop = router.afterEach(() => {
      stop()
      resolve()
    })
  })
  await action()
  await completed
  await flushPromises()
}

describe.each([false, true])('mobile board with open_tickets_as_page=%s', (asPage) => {
  test.each(['ready', 'in_progress', 'review', 'done'] as const)('returns to the last selected column, %s, after a ticket closes', async (column) => {
    const { wrapper, router } = await board(asPage)
    expect(wrapper.get('[role="tab"][aria-selected="true"]').attributes('data-drop-column')).toBe('planning')

    // Choose another column first: the most recent selection must win.
    await wrapper.get(`[role="tab"][data-drop-column="${column === 'review' ? 'ready' : 'review'}"]`).trigger('click')
    await wrapper.get(`[role="tab"][data-drop-column="${column}"]`).trigger('click')
    const n = COLUMNS.indexOf(column) + 1
    await navigate(router, () => wrapper.get(`[data-ticket="${n}"] [data-card-link]`).trigger('click'))
    expect(router.currentRoute.value.name).toBe(asPage ? 'ticket-page' : 'ticket')
    await navigate(router, () => wrapper.get(asPage ? '[data-back-to-board]' : '[data-close-panel]').trigger('click'))

    expect(router.currentRoute.value.name).toBe('board')
    expect(wrapper.get('[role="tab"][aria-selected="true"]').attributes('data-drop-column')).toBe(column)
    expect(wrapper.get('[data-board] .column--active').attributes('data-drop-column')).toBe(column)

    // A later selection must also survive the browser's Back action.
    const next = column === 'review' ? 'ready' : 'review'
    await wrapper.get(`[role="tab"][data-drop-column="${next}"]`).trigger('click')
    const nextNumber = COLUMNS.indexOf(next) + 1
    await navigate(router, () => wrapper.get(`[data-ticket="${nextNumber}"] [data-card-link]`).trigger('click'))
    await navigate(router, () => router.back())
    expect(router.currentRoute.value.name).toBe('board')
    expect(wrapper.get('[role="tab"][aria-selected="true"]').attributes('data-drop-column')).toBe(next)
    expect(wrapper.get('[data-board] .column--active').attributes('data-drop-column')).toBe(next)
  })
})
