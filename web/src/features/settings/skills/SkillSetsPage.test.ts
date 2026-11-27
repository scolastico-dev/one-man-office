import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import type { SkillSet } from '../../../api/types'
import { harness, mountWith, ok } from '../../create/dialogTesting'
import SkillSetsPage from './SkillSetsPage.vue'

let mounted: VueWrapper | null = null
afterEach(() => {
  mounted?.unmount()
  mounted = null
})

test('a recommended set that is saved: its form opens in a row of its own at the end, and stays in that row, with what the user sees, once it is saved', async () => {
  const h = await harness()
  h.respond.write = ({ body }) => {
    const stored = { ...(body as SkillSet), revision: 'rev1' }
    h.respond.skillSets = { skill_sets: [stored], states: [], errors: [] }
    return ok(stored)
  }
  const w = await mountWith(h, SkillSetsPage, {})
  mounted = w
  await flushPromises()
  expect(w.find('[data-no-skillsets]').exists()).toBe(true)

  await w.get('[data-add-recommended]').trigger('click')
  await flushPromises()
  // Nothing stored yet: the form sits in a row of its own.
  expect(w.find('[data-skillset-editor]').exists()).toBe(true)
  expect(w.find('[data-no-skillsets]').exists()).toBe(false)
  const name = w.get('[data-skillset-editor]').attributes('data-skillset-editor')!

  await w.get('[role="region"]').findAll('button').find((b) => b.text() === 'Save')!.trigger('click')
  await flushPromises()
  // The list reads the stored set (a change event from the server does this in the app).
  await w.findComponent({ name: 'SkillSetsPage' }).vm.$nextTick()
  h.omo.emit('settings.changed', { section: 'skillsets', name })
  await flushPromises()
  await flushPromises()

  const row = w.get(`[data-skillset="${name}"]`)
  expect(row.find('[data-skillset-editor]').exists()).toBe(true)
  expect(row.get('[data-skillset-toggle]').attributes('aria-expanded')).toBe('true')
  expect(w.findAll('[data-skillset-editor]')).toHaveLength(1)
  expect(row.get('[role="region"]').text()).toContain('Saved')
})
