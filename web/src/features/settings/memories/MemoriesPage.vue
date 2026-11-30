<script setup lang="ts">
// The Memories section of the settings: how agents keep memories (with their
// provider's features, in omo's memory store, or not at all), how many omo
// keeps, and, in mode omo, the memories stored. The mode and the limits are
// the `memory` group of the general settings; the server checks them and names
// the field it refuses.
import { computed } from 'vue'
import FormSection from '../../../components/ui/FormSection.vue'
import NumberField from '../../../components/ui/NumberField.vue'
import type { MemoryMode } from '../../../api/types'
import { useGeneralForm } from '../general/generalForms'
import SettingsPage from '../SettingsPage.vue'
import { sectionDef } from '../settingsSections'
import UnplacedErrors from '../UnplacedErrors.vue'
import { unplacedErrors } from '../unplacedErrors'
import MemoryList from './MemoryList.vue'

const def = sectionDef('memories')
const form = useGeneralForm(['memory'])
const draft = form.draft
const err = (field: string) => form.fieldErrors.value[field]
const unplaced = computed(() => unplacedErrors(form.fieldErrors.value, ['memory.mode', 'memory.max_global', 'memory.max_per_project']))

const MODES: { id: MemoryMode; label: string; text: string }[] = [
  { id: 'provider', label: 'Provider specific', text: "Agents use their provider's memory features as today; omo adds nothing." },
  { id: 'omo', label: 'omo', text: 'Agents store memories in omo, limited in number, and read them at every start.' },
  { id: 'off', label: 'Off', text: 'Agents store no memories; at most they edit an existing AGENTS.md or CLAUDE.md.' },
]

/** The list shows what is stored: it follows the saved mode, not the draft. */
const stored = computed(() => form.value.value?.memory ?? null)
</script>

<template>
  <SettingsPage :title="def.label" :description="def.description" :resource="form">
    <div v-if="draft" class="memories">
      <UnplacedErrors :errors="unplaced" />
      <FormSection legend="Mode" description="What agents do with memories. The choice applies to agents started after you save.">
        <div class="memories__modes" role="radiogroup" aria-label="Memory mode">
          <label v-for="m in MODES" :key="m.id" class="memories__mode">
            <input v-model="draft.memory.mode" type="radio" name="memory-mode" :value="m.id" :data-memory-mode="m.id" />
            <span class="memories__mode-text">
              <span class="memories__mode-label">{{ m.label }}</span>
              <span class="memories__mode-line">{{ m.text }}</span>
            </span>
          </label>
        </div>
        <p v-if="err('memory.mode')" class="omo-field__error">{{ err('memory.mode') }}</p>
      </FormSection>
      <FormSection legend="Limits" description="Used in mode omo. Lowering a limit deletes no memory; it only refuses new ones until the count is below it.">
        <NumberField
          v-model="draft.memory.max_global"
          label="Global memories"
          :min="1"
          :max="1000"
          required
          :error="err('memory.max_global')"
          data-field="memory.max_global"
          hint="How many memories that belong to no project omo keeps. 1 to 1000."
        />
        <NumberField
          v-model="draft.memory.max_per_project"
          label="Memories per project"
          :min="1"
          :max="1000"
          required
          :error="err('memory.max_per_project')"
          data-field="memory.max_per_project"
          hint="A memory of several projects counts for each of them. 1 to 1000."
        />
      </FormSection>
      <FormSection v-if="stored?.mode === 'omo'" legend="Stored memories">
        <MemoryList :max-global="stored.max_global" :max-per-project="stored.max_per_project" />
      </FormSection>
    </div>
  </SettingsPage>
</template>

<style scoped>
.memories {
  display: grid;
  gap: calc(var(--omo-space) * 6);
  min-width: 0;
}
.memories__modes {
  display: grid;
  gap: calc(var(--omo-space) * 3);
}
.memories__mode {
  display: flex;
  align-items: flex-start;
  gap: calc(var(--omo-space) * 2);
  cursor: pointer;
}
.memories__mode input {
  margin-top: var(--omo-space);
  accent-color: var(--omo-accent);
}
.memories__mode-text {
  display: grid;
  min-width: 0;
}
.memories__mode-label {
  font-size: var(--omo-text-sm);
  line-height: var(--omo-text-sm-lh);
}
.memories__mode-line {
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
  line-height: var(--omo-text-sm-lh);
}
</style>
