<script setup lang="ts">
// The guided setup of language servers: the common languages as a list of
// checkboxes. "Autodetect" ticks the languages whose server program is on
// the PATH of omo's computer; the user can tick or untick any language, then
// adds the ticked ones. omo installs nothing: a language whose program is
// missing is added switched off, with the line that installs it shown.
import { onMounted, ref } from 'vue'
import { detectLspServers } from '../../../api/endpoints'
import { failureText } from '../../../api/lostAnswer'
import type { LSPCatalogLanguage, LSPServer } from '../../../api/types'
import Callout from '../../../components/ui/Callout.vue'
import UiButton from '../../../components/ui/UiButton.vue'
import { visibleText } from '../../../components/ui/visibleText'
import { useSession } from '../../../session'

const props = defineProps<{
  /** The names of the registrations that exist, so a language already set up cannot be added twice. */
  existing: readonly string[]
}>()
const emit = defineEmits<{ add: [servers: LSPServer[]] }>()

const session = useSession()
const languages = ref<LSPCatalogLanguage[]>([])
const chosen = ref<Set<string>>(new Set())
const loading = ref(true)
const error = ref('')
const note = ref('')

const taken = (l: LSPCatalogLanguage) => props.existing.includes(l.server.name)

async function load(): Promise<void> {
  loading.value = true
  error.value = ''
  try {
    languages.value = (await detectLspServers(session.client)).data.languages
  } catch (e) {
    error.value = failureText(e, { lost: 'The answer was lost; try again.', refused: 'The language servers could not be looked up.' })
  } finally {
    loading.value = false
  }
}
onMounted(load)

/** Ticks exactly the detected languages that are not set up yet; looks again first. */
async function autodetect() {
  note.value = ''
  await load()
  if (error.value !== '') return
  const found = languages.value.filter((l) => l.detected && !taken(l))
  chosen.value = new Set(found.map((l) => l.id))
  note.value = found.length === 0 ? 'No language server that is not set up yet was found on the PATH.' : `Found ${found.length} on the PATH: ${found.map((l) => visibleText(l.name)).join(', ')}.`
}

function toggle(l: LSPCatalogLanguage, on: boolean) {
  const next = new Set(chosen.value)
  if (on) next.add(l.id)
  else next.delete(l.id)
  chosen.value = next
}

function addChosen() {
  const picked = languages.value.filter((l) => chosen.value.has(l.id) && !taken(l))
  if (picked.length === 0) return
  emit('add', picked.map((l) => ({ ...(JSON.parse(JSON.stringify(l.server)) as LSPServer), enabled: l.detected })))
  const missing = picked.filter((l) => !l.detected).map((l) => visibleText(l.name))
  note.value = missing.length === 0 ? `Added ${picked.length}. Save to apply.` : `Added ${picked.length}, switched off for the missing program of: ${missing.join(', ')}. Install it, switch the server on and save.`
  chosen.value = new Set()
}
</script>

<template>
  <div class="setup" data-lsp-setup>
    <Callout v-if="error" tone="danger" live="assertive" data-lsp-setup-error>
      <p>{{ error }}</p>
      <template #actions><UiButton size="sm" @click="load()">Try again</UiButton></template>
    </Callout>
    <p v-if="loading" class="setup__note">Looking for language servers…</p>
    <ul v-else class="setup__list" aria-label="Common languages">
      <li v-for="l in languages" :key="l.id" class="setup__item" :data-lsp-language="l.id">
        <label class="setup__label">
          <input type="checkbox" :checked="chosen.has(l.id) || taken(l)" :disabled="taken(l)" :data-lsp-choose="l.id" @change="toggle(l, ($event.target as HTMLInputElement).checked)" />
          <span class="setup__name">{{ visibleText(l.name) }}</span>
        </label>
        <span class="setup__state" :data-lsp-state="taken(l) ? 'added' : l.detected ? 'found' : 'missing'">
          <template v-if="taken(l)">Already added</template>
          <template v-else-if="l.detected">Found: {{ visibleText(l.path) }}</template>
          <template v-else>Not found. {{ visibleText(l.install) }}</template>
        </span>
      </li>
    </ul>
    <p v-if="note" class="setup__note" role="status" data-lsp-setup-note>{{ note }}</p>
    <div class="setup__actions">
      <UiButton :disabled="loading" data-lsp-autodetect @click="autodetect">Autodetect</UiButton>
      <UiButton variant="primary" :disabled="loading || chosen.size === 0" data-lsp-add-chosen @click="addChosen">Add selected</UiButton>
    </div>
  </div>
</template>

<style scoped>
.setup {
  display: grid;
  gap: calc(var(--omo-space) * 3);
  min-width: 0;
}
.setup__list {
  display: grid;
  gap: calc(var(--omo-space) * 2);
  margin: 0;
  padding: 0;
  list-style: none;
}
.setup__item {
  display: grid;
  gap: var(--omo-space);
  min-width: 0;
}
.setup__label {
  display: inline-flex;
  align-items: center;
  gap: calc(var(--omo-space) * 2);
  font-weight: 500;
}
.setup__state {
  margin-left: calc(var(--omo-space) * 6);
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
  overflow-wrap: anywhere;
}
.setup__note {
  margin: 0;
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
}
.setup__actions {
  display: flex;
  flex-wrap: wrap;
  gap: calc(var(--omo-space) * 2);
}
</style>
