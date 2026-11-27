import { flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import type { PluginInfo, PluginSettings, PluginsResponse } from '../../../api/types'
import { harness, mountWith, ok } from '../../create/dialogTesting'
import PluginsPage from './PluginsPage.vue'

let mounted: VueWrapper | null = null
afterEach(() => {
  mounted?.unmount()
  mounted = null
})

const plugin: PluginInfo = { name: 'log', version: '1', description: '', state: 'ready', message: '', commit: 'abc', last_event: '', last_run_at: null, hooks: [], buttons: [], frontend: {}, config_fields: [], content_id: '' }
const stored: PluginSettings = { name: 'log', source: '/home/me/log', subpath: '', ref: '', enabled: true, config: {}, revision: 'rev1' }

test('the open plugin stays open, and says it is gone, when the last plugin is removed elsewhere', async () => {
  const h = await harness()
  const read = { value: { plugins: [plugin], settings: [stored], errors: [] } as PluginsResponse }
  const client = h.session.client
  const baseGet = client.get.bind(client)
  client.get = ((path: string, q?: never) => {
    if (path === '/api/plugins') return Promise.resolve(ok(read.value))
    if (path === '/api/plugins/log/log') return Promise.resolve(ok([]))
    return baseGet(path, q)
  }) as typeof client.get
  const w = await mountWith(h, PluginsPage, {})
  mounted = w
  await flushPromises()
  await w.get('[data-plugin="log"] [data-plugin-toggle]').trigger('click')
  await flushPromises()
  expect(w.get('[data-plugin="log"]').find('[data-plugin-detail]').exists()).toBe(true)

  read.value = { plugins: [], settings: [], errors: [] }
  h.omo.emit('settings.changed', { section: 'plugins', name: 'log' })
  await flushPromises()
  await flushPromises()
  expect(w.find('[data-no-plugins]').exists()).toBe(false)
  expect(w.get('[data-plugin-gone]').text()).toContain('The plugin log no longer exists.')
})
