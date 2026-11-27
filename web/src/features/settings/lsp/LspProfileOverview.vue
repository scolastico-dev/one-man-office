<script setup lang="ts">
// How language-server issues reach the agents of each profile: one row per
// agent profile, custom ones too, with the choice that is stored on the
// profile itself. A change here writes that profile (the Agents page shows
// it too); this page keeps no setting of its own for it.
import { ref } from 'vue'
import { getProfiles, putProfile } from '../../../api/endpoints'
import { failureText } from '../../../api/lostAnswer'
import type { ApiEvent, LSPDelivery, Profile, SettingsChangedData } from '../../../api/types'
import Callout from '../../../components/ui/Callout.vue'
import SelectField from '../../../components/ui/SelectField.vue'
import UiButton from '../../../components/ui/UiButton.vue'
import { visibleText } from '../../../components/ui/visibleText'
import { useSession } from '../../../session'
import { useBoard } from '../../../store'
import { liveRead } from '../../../store/liveRead'
import { cliLabel, LSP_DELIVERY_OPTIONS } from '../agents/profileForm'

const session = useSession()
const store = useBoard()
const profiles = ref<Profile[]>([])
const loaded = ref(false)
const loadError = ref('')
/** The refusal of the last change, by profile name. */
const errors = ref<Record<string, string>>({})
const saving = ref<Set<string>>(new Set())

const live = liveRead({
  store,
  read: async () => (await getProfiles(session.client)).data,
  apply(data) {
    profiles.value = data.profiles
    loadError.value = ''
    loaded.value = true
  },
  failed(e) {
    loadError.value = failureText(e, { lost: 'The answer was lost; try again.', refused: 'The profiles could not be read.' })
    loaded.value = true
  },
  watches: (ev: ApiEvent) => ev.kind === 'settings.changed' && (ev.data as Partial<SettingsChangedData> | null)?.section === 'profiles',
})

async function change(p: Profile, value: string) {
  const way = value as LSPDelivery
  if (way === p.lsp_delivery) return
  const name = p.name
  saving.value = new Set(saving.value).add(name)
  const { [name]: _gone, ...rest } = errors.value
  errors.value = rest
  try {
    const stored = (await putProfile(session.client, { ...p, lsp_delivery: way, revision: undefined }, p.revision ?? '')).data
    live.newer()
    profiles.value = profiles.value.map((x) => (x.name === name ? stored : x))
  } catch (e) {
    errors.value = { ...errors.value, [name]: failureText(e, { lost: 'The answer was lost; the change may or may not have been saved.', refused: 'The profile could not be saved.' }) }
    // A stale revision or a hand edit: show what the file says now.
    void live.reload()
  } finally {
    const next = new Set(saving.value)
    next.delete(name)
    saving.value = next
  }
}
</script>

<template>
  <div class="overview" data-lsp-profiles>
    <Callout v-if="loadError" tone="danger" live="assertive" data-lsp-profiles-error>
      <p>{{ loadError }}</p>
      <template #actions><UiButton size="sm" @click="live.reload()">Try again</UiButton></template>
    </Callout>
    <p v-if="!loaded" class="overview__note">Reading the agent profiles…</p>
    <p v-else-if="profiles.length === 0 && !loadError" class="overview__note" data-lsp-no-profiles>No agent profile yet. Create one on the Agents page.</p>
    <div v-for="p in profiles" :key="p.name" class="overview__row" :data-lsp-profile="p.name">
      <SelectField
        :label="`${visibleText(p.name)} (${visibleText(cliLabel(p.cli))})`"
        :model-value="p.lsp_delivery ?? ''"
        :options="LSP_DELIVERY_OPTIONS"
        :disabled="saving.has(p.name)"
        :error="errors[p.name]"
        :data-lsp-delivery="p.name"
        @update:model-value="change(p, $event)"
      />
    </div>
  </div>
</template>

<style scoped>
.overview {
  display: grid;
  gap: calc(var(--omo-space) * 3);
  min-width: 0;
}
.overview__note {
  margin: 0;
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
}
</style>
