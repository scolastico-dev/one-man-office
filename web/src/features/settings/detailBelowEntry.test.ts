import { mount } from '@vue/test-utils'
import { h } from 'vue'
import { FakeMcp } from '../../testing/fakeOmo'
import { expect, test } from 'vitest'
import type { MCPServer, PluginInfo, Profile, SkillSet, UsageScriptInfo } from '../../api/types'
import ProfileList from './agents/ProfileList.vue'
import McpServerList from './mcp/McpServerList.vue'
import PluginList from './plugins/PluginList.vue'
import SkillSetList from './skills/SkillSetList.vue'
import ScriptList from './usage/ScriptList.vue'

// The details of an open entry sit directly below that entry, never after the
// last one. Each list gives the open entry's details its own slot.

const detail = { detail: () => h('p', { 'data-detail': '' }, 'details') }
/** The name of the list row that holds the details, and how many there are. */
function placed(w: ReturnType<typeof mount>, row: string, attr: string) {
  const details = w.findAll('[data-detail]')
  const inside = w.findAll(`[${attr}]`).filter((li) => li.find('[data-detail]').exists())
  return { count: details.length, rows: inside.map((li) => li.attributes(attr)), row }
}

const plugin = (name: string): PluginInfo => ({ name, version: '1', description: '', state: 'ready', message: '', commit: 'a', last_event: '', last_run_at: null, hooks: [], buttons: [], frontend: {}, config_fields: [], content_id: '' })
test('plugins: the open plugin shows its details in its own row', () => {
  const w = mount(PluginList, { props: { plugins: [plugin('a'), plugin('b'), plugin('c')], settings: [], selected: 'b' }, slots: detail })
  expect(placed(w, 'b', 'data-plugin')).toMatchObject({ count: 1, rows: ['b'] })
})
test('plugins: an open name that is not stored yet gets a last row of its own, which holds the details', () => {
  const w = mount(PluginList, { props: { plugins: [plugin('a')], settings: [], selected: 'new' }, slots: detail })
  expect(placed(w, 'new', 'data-plugin')).toMatchObject({ count: 1, rows: ['new'] })
})
test('plugins: nothing open, no details', () => {
  const w = mount(PluginList, { props: { plugins: [plugin('a')], settings: [], selected: null }, slots: detail })
  expect(w.findAll('[data-detail]')).toHaveLength(0)
})

const server = (name: string): MCPServer => FakeMcp.server({ name })
test('MCP: the open server shows its details in its own row', () => {
  const w = mount(McpServerList, { props: { servers: [server('a'), server('b')], states: [], selected: 'a' }, slots: detail })
  expect(placed(w, 'a', 'data-mcp-server')).toMatchObject({ count: 1, rows: ['a'] })
})

const set = (name: string): SkillSet => ({ name, enabled: true, update: 'manual', ref: '', roles: [], paths: [] }) as unknown as SkillSet
test('skill sets: the open set shows its details in its own row', () => {
  const w = mount(SkillSetList, { props: { sets: [set('a'), set('b')], states: [], selected: 'a' }, slots: detail })
  expect(placed(w, 'a', 'data-skillset')).toMatchObject({ count: 1, rows: ['a'] })
})

const script = (name: string): UsageScriptInfo => ({ name, has_default: false, customized: false, used_by: [] }) as unknown as UsageScriptInfo
test('usage scripts: the open script shows its details in its own row', () => {
  const w = mount(ScriptList, { props: { scripts: [script('a'), script('b')], selected: 'a' }, slots: detail })
  expect(placed(w, 'a', 'data-script')).toMatchObject({ count: 1, rows: ['a'] })
})

const profile = (name: string): Profile => ({ name, cli: 'claude', command: 'claude', models: {} }) as unknown as Profile
test('profiles: the open profile shows its details in its own row', () => {
  const w = mount(ProfileList, { props: { profiles: [profile('a'), profile('b')], selected: 'a' }, slots: detail })
  const li = w.findAll('li').filter((l) => l.find('[data-detail]').exists())
  expect(li).toHaveLength(1)
  expect(li[0]!.find('[data-profile]').attributes('data-profile')).toBe('a')
})
