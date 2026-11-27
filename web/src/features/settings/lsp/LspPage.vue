<script setup lang="ts">
import { computed, nextTick, ref } from 'vue'
import type { LSPServer } from '../../../api/types'
import DurationField from '../../../components/ui/DurationField.vue'
import FormSection from '../../../components/ui/FormSection.vue'
import UiButton from '../../../components/ui/UiButton.vue'
import { useGeneralForm } from '../general/generalForms'
import SettingsPage from '../SettingsPage.vue'
import { sectionDef } from '../settingsSections'
import UnplacedErrors from '../UnplacedErrors.vue'
import { unplacedErrors } from '../unplacedErrors'
import LspProfileOverview from './LspProfileOverview.vue'
import LspServerEditor from './LspServerEditor.vue'
import LspSetup from './LspSetup.vue'

const def = sectionDef('lsp')
const form = useGeneralForm(['lsp'])
const draft = form.draft
const root = ref<HTMLElement>()
const errors = form.fieldErrors

const placed = computed(() => {
  const keys = ['lsp.debounce']
  draft.value?.lsp.servers.forEach((s, i) => {
    const prefix = `lsp.servers.${i}`
    for (const key of ['name', 'command', 'args', 'env', 'files', 'initialization_options', 'configuration']) keys.push(`${prefix}.${key}`)
    s.args.forEach((_, j) => keys.push(`${prefix}.args.${j}`))
    Object.keys(s.env).forEach((name) => keys.push(`${prefix}.env.${name}`))
    s.files.forEach((_, j) => keys.push(`${prefix}.files.${j}.pattern`, `${prefix}.files.${j}.language_id`))
  })
  return keys
})
const unplaced = computed(() => unplacedErrors(errors.value, placed.value))

// Keep editors (and invalid JSON text) attached to their registration on removal.
const keys = new WeakMap<LSPServer, number>()
let nextKey = 0
function serverKey(server: LSPServer): number {
  if (!keys.has(server)) keys.set(server, nextKey++)
  return keys.get(server)!
}
async function addServer() {
  if (!draft.value) return
  draft.value.lsp.servers.push({ name: '', enabled: false, command: '', args: [], env: {}, files: [{ pattern: '', language_id: '' }], initialization_options: {}, configuration: {} })
  await nextTick()
  root.value?.querySelector<HTMLInputElement>(`[data-lsp-server="${draft.value.lsp.servers.length - 1}"] input`)?.focus()
}
function addSetUp(added: LSPServer[]) {
  if (!draft.value) return
  draft.value.lsp.servers.push(...added)
}
</script>

<template>
  <SettingsPage :title="def.label" :description="def.description" :resource="form">
    <div v-if="draft" ref="root" class="lsp">
      <UnplacedErrors :errors="unplaced" />
      <FormSection legend="Set up language servers" description="Tick the languages you work in, or let omo autodetect the language servers installed on this computer. omo installs nothing: a language whose server is missing is added switched off, with the line that installs it.">
        <LspSetup :existing="draft.lsp.servers.map((server) => server.name)" @add="addSetUp" />
      </FormSection>
      <FormSection legend="Language servers" description="Registered language servers run in managed worktrees. Their working directory is always the worktree root. Install the executables yourself before enabling them; omo does not install servers.">
        <p v-if="!draft.lsp.servers.length" class="lsp__note">No language servers registered.</p>
        <LspServerEditor v-for="(server, i) in draft.lsp.servers" :key="serverKey(server)" v-model="draft.lsp.servers[i]!" :index="i" :errors="errors" @remove="draft.lsp.servers.splice(i, 1)" />
        <div><UiButton @click="addServer">Add custom language server</UiButton></div>
      </FormSection>
      <FormSection legend="Reporting issues">
        <DurationField v-model="draft.lsp.debounce" label="Debounce" hint="Quiet interval before reporting changed diagnostics. 0s disables the delay; maximum 1m." :examples="['0s', '500ms', '1s']" :error="errors['lsp.debounce']" data-field="lsp.debounce" />
        <FormSection legend="How issues reach each agent profile" :level="3" description="Automatic uses MCP while the agent listens for notifications and chat otherwise. Always chat types the issues into the terminal even while it listens; only MCP never types them. The choice is part of the agent profile (also on the Agents page) and applies as soon as you change it here, without Save.">
          <LspProfileOverview />
        </FormSection>
      </FormSection>
    </div>
  </SettingsPage>
</template>

<style scoped>
.lsp {
  display: grid;
  gap: calc(var(--omo-space) * 6);
  min-width: 0;
}
.lsp__note {
  margin: 0;
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
}
</style>
