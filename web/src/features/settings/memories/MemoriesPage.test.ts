import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import type { General, Memory } from '../../../api/types'
import { general, project } from '../../../testing/fakeOmo'
import { harness, mountWith, ok, refuse } from '../../create/dialogTesting'
import MemoriesPage from './MemoriesPage.vue'

let w: VueWrapper | null = null
let active: Awaited<ReturnType<typeof harness>> | null = null
afterEach(() => {
  w?.unmount()
  w = null
  active?.session.store.stop()
  active = null
})

const memory = (id: string, title: string, over: Partial<Memory> = {}): Memory => ({
  id, title, body: `${title} body`, global: true, projects: [],
  saved_by: { role: 'developer', name: 'logan', ticket: 12 }, created_at: '2026-11-15T09:00:00.000000000Z', ...over,
})

async function mountPage(mode: General['memory']['mode'] = 'provider', memories: Memory[] = []) {
  const stored = structuredClone(general)
  stored.memory = { mode, max_global: 5, max_per_project: 3 }
  const h = await harness((o) => {
    o.settings = stored
    o.projects = [project('alpha', 'Alpha'), project('beta', 'Beta')]
    o.memories = memories
  })
  active = h
  h.respond.write = (s) => {
    Object.assign(stored, structuredClone(s.body))
    return ok({ settings: stored, errors: [], revision: 'r2', home: '/h' })
  }
  w = await mountWith(h, MemoriesPage, {})
  await flushPromises()
  return { h, stored }
}
const button = (text: string) => w!.findAll('button').find((b) => b.text() === text)!
const field = (name: string) => w!.get(`[data-field="${name}"]`)
const mode = (m: string) => w!.get(`[data-memory-mode="${m}"]`)
const titles = () => w!.findAll('[data-memory]').map((e) => e.get('[data-memory-title]').text())
async function save() {
  await button('Save').trigger('click')
  await flushPromises()
}

test('offers the three modes, each with a line on what it means', async () => {
  await mountPage()
  expect(['provider', 'omo', 'off'].map((m) => (mode(m).element as HTMLInputElement).checked)).toEqual([true, false, false])
  const text = w!.text()
  expect(text).toContain('Provider specific')
  expect(text).toContain("their provider's memory features")
  expect(text).toContain('limited in number')
  expect(text).toContain('AGENTS.md or CLAUDE.md')
})

test('saves the chosen mode and both limits as the memory group', async () => {
  const { h, stored } = await mountPage()
  await mode('off').setValue(true)
  await field('memory.max_global').setValue('7')
  await field('memory.max_per_project').setValue('9')
  await save()
  expect(h.sent.filter((s) => s.path === '/api/settings')).toEqual([{ method: 'PATCH', path: '/api/settings', ifMatch: '0', body: { memory: { mode: 'off', max_global: 7, max_per_project: 9 } } }])
  expect(stored.memory).toEqual({ mode: 'off', max_global: 7, max_per_project: 9 })
})

test('shows the server field errors under the limits', async () => {
  const { h } = await mountPage()
  h.respond.write = () => refuse('validation', 'max_global must be 1 to 1000', { field: 'memory.max_global' })
  await field('memory.max_global').setValue('5000')
  await save()
  expect(w!.get('[data-field="memory.max_global"]').element.closest('.omo-field')!.textContent).toContain('max_global must be 1 to 1000')
})

test('lists no memories and asks for none while the mode is not omo', async () => {
  const { h } = await mountPage('provider', [memory('m1', 'Hidden')])
  expect(w!.find('[data-memory-list]').exists()).toBe(false)
  expect(h.omo.reads).not.toContain('/api/memories')
  await mode('omo').setValue(true)
  expect(w!.find('[data-memory-list]').exists()).toBe(false)
})

test('lists the stored memories with scope, author and time, and opens the body', async () => {
  await mountPage('omo', [
    memory('m1', 'Global note'),
    memory('m2', 'Two projects', { global: false, projects: ['alpha', 'beta'], saved_by: { role: 'user', name: '', ticket: 0 } }),
  ])
  expect(titles()).toEqual(['Global note', 'Two projects'])
  const rows = w!.findAll('[data-memory]')
  expect(rows[0]!.text()).toContain('Global')
  expect(rows[0]!.text()).toContain('logan')
  expect(rows[0]!.text()).toContain('#12')
  expect(rows[1]!.text()).toContain('Alpha')
  expect(rows[1]!.text()).toContain('Beta')
  expect(rows[1]!.text()).toContain('You')
  expect(rows[0]!.find('[data-memory-body]').exists()).toBe(false)
  await rows[0]!.get('[data-memory-toggle]').trigger('click')
  expect(rows[0]!.get('[data-memory-body]').text()).toBe('Global note body')
  await rows[0]!.get('[data-memory-toggle]').trigger('click')
  expect(rows[0]!.find('[data-memory-body]').exists()).toBe(false)
})

test('shows text of agents as text, never as markup', async () => {
  await mountPage('omo', [memory('m1', '<img src=x onerror=alert(1)>', { body: '<b>bold</b>‮evil' })])
  expect(w!.find('[data-memory-list] img').exists()).toBe(false)
  await w!.get('[data-memory-toggle]').trigger('click')
  expect(w!.find('[data-memory-list] b').exists()).toBe(false)
  expect(w!.get('[data-memory-body]').text()).toContain('<b>bold</b>')
  expect(w!.get('[data-memory-body]').text()).not.toContain('‮')
})

async function pickProject(label: string) {
  await w!.get('[data-memory-project] button').trigger('click')
  await flushPromises()
  const option = w!.findAll('[role="option"]').find((o) => o.text().startsWith(label))
  await option!.trigger('click')
  await flushPromises()
}

test('the project filter narrows the list to global memories or one project', async () => {
  await mountPage('omo', [
    memory('m1', 'Global note'),
    memory('m2', 'Alpha only', { global: false, projects: ['alpha'] }),
    memory('m3', 'Both', { global: false, projects: ['alpha', 'beta'] }),
  ])
  await pickProject('Alpha')
  expect(titles()).toEqual(['Alpha only', 'Both'])
  await pickProject('Beta')
  expect(titles()).toEqual(['Both'])
  await pickProject('Global')
  expect(titles()).toEqual(['Global note'])
  await pickProject('All projects')
  expect(titles()).toEqual(['Global note', 'Alpha only', 'Both'])
})

test('the search finds words of the title and of the body, with every word needed', async () => {
  await mountPage('omo', [
    memory('m1', 'Build setup', { body: 'run make check before a hand-in' }),
    memory('m2', 'Style', { body: 'prefer small functions' }),
  ])
  await w!.get('[data-memory-search]').setValue('SETUP')
  expect(titles()).toEqual(['Build setup'])
  await w!.get('[data-memory-search]').setValue('small functions')
  expect(titles()).toEqual(['Style'])
  await w!.get('[data-memory-search]').setValue('small build')
  expect(titles()).toEqual([])
  expect(w!.text()).toContain('No memory matches')
})

test('shows the counts against the limits, for global memories and for the filtered project', async () => {
  await mountPage('omo', [
    memory('m1', 'G1'), memory('m2', 'G2'),
    memory('m3', 'A1', { global: false, projects: ['alpha'] }),
    memory('m4', 'AB', { global: false, projects: ['alpha', 'beta'] }),
    memory('m5', 'B1', { global: false, projects: ['beta'] }),
  ])
  const counts = () => w!.get('[data-memory-counts]').text()
  expect(counts()).toContain('Global: 2 of 5')
  await pickProject('Alpha')
  expect(counts()).toContain('Alpha: 2 of 3')
  await pickProject('Beta')
  expect(counts()).toContain('Beta: 2 of 3')
})

test('follows memory.added and memory.removed and reloads after a resync', async () => {
  const { h } = await mountPage('omo', [memory('m1', 'First')])
  h.omo.memories = [memory('m2', 'Second'), memory('m1', 'First')]
  h.omo.emit('memory.added', { id: 'm2', title: 'Second', global: true, projects: [] })
  await flushPromises()
  expect(titles()).toEqual(['Second', 'First'])
  h.omo.memories = [memory('m2', 'Second')]
  h.omo.emit('memory.removed', { id: 'm1', title: 'First', global: true, projects: [] })
  await flushPromises()
  expect(titles()).toEqual(['Second'])
  h.omo.memories = [memory('m3', 'Third')]
  h.omo.stream!.onResync(h.omo.eventId + 1)
  await flushPromises()
  expect(titles()).toEqual(['Third'])
})

test('says when no memory is stored yet', async () => {
  await mountPage('omo', [])
  expect(w!.get('[data-memory-list]').text()).toContain('No memories stored yet')
})
