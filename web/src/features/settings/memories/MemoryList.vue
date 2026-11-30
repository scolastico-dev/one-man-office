<script setup lang="ts">
// The memories of omo's memory store (mode omo): a project filter and a search
// over title and body above the list, the counts against the limits, and each
// entry's body when it is opened. The list is read in full and narrowed here;
// it follows memory.added / memory.removed and is read again after every
// snapshot (start, reconnect, resync). Texts of agents are shown as text.
import { computed, onBeforeUnmount, ref } from 'vue'
import { ApiError } from '../../../api/client'
import { listMemories } from '../../../api/endpoints'
import type { Memory } from '../../../api/types'
import RelativeTime from '../../../components/ui/RelativeTime.vue'
import SearchPicker from '../../../components/ui/SearchPicker.vue'
import { filterPicks, type PickItem } from '../../../components/ui/searchPick'
import { visibleLines, visibleText } from '../../../components/ui/visibleText'
import { useSession } from '../../../session'
import { useBoard } from '../../../store'

const props = defineProps<{ maxGlobal: number; maxPerProject: number }>()

const ALL = '*all'
const GLOBAL = '*global'

const { client } = useSession()
const store = useBoard()

const memories = ref<Memory[]>([])
const loaded = ref(false)
const problem = ref('')
const project = ref(ALL)
const query = ref('')
const open = ref(new Set<string>())

let seq = 0
async function load() {
  const mine = ++seq
  try {
    const { data } = await listMemories(client)
    if (mine !== seq) return
    memories.value = data.memories
    problem.value = ''
  } catch (e) {
    if (mine !== seq) return
    problem.value = e instanceof ApiError ? e.message : 'The memories could not be read.'
  }
  loaded.value = true
}
void load()
const offs = [store.onEvent('memory.added', () => void load()), store.onEvent('memory.removed', () => void load()), store.onSnapshot(() => void load())]
onBeforeUnmount(() => {
  seq++
  for (const off of offs) off()
})

const projectName = (id: string) => visibleText(store.state.projects.get(id)?.name ?? id)

const picks = computed<PickItem[]>(() => [
  { id: ALL, label: 'All projects', always: true },
  { id: GLOBAL, label: 'Global memories', always: true },
  ...[...store.state.projects.values()]
    .sort((a, b) => a.name.localeCompare(b.name) || a.id.localeCompare(b.id))
    .map((p) => ({ id: p.id, label: visibleText(p.name), detail: p.path })),
])
const projectShown = computed(() => picks.value.find((p) => p.id === project.value)?.label ?? visibleText(project.value))

const shown = computed(() => {
  const inScope = memories.value.filter((m) => (project.value === ALL ? true : project.value === GLOBAL ? m.global : m.projects.includes(project.value)))
  const items = inScope.map((m) => ({ id: m.id, label: m.title, detail: m.body, memory: m }))
  return filterPicks(items, query.value).map((i) => i.memory)
})

const counts = computed(() => {
  const global = memories.value.filter((m) => m.global).length
  if (project.value === GLOBAL || project.value === ALL) return `Global: ${global} of ${props.maxGlobal}`
  const n = memories.value.filter((m) => m.projects.includes(project.value)).length
  return `${projectShown.value}: ${n} of ${props.maxPerProject}`
})

const scope = (m: Memory) => (m.global ? ['Global'] : m.projects.map(projectName))
function author(m: Memory): string {
  const by = m.saved_by
  const who = by.role === 'user' ? 'You' : by.name !== '' ? `${visibleText(by.name)} (${by.role})` : by.role
  return by.ticket > 0 ? `${who} on #${by.ticket}` : who
}
function toggle(id: string) {
  const next = new Set(open.value)
  if (!next.delete(id)) next.add(id)
  open.value = next
}
</script>

<template>
  <div class="mlist" data-memory-list>
    <p v-if="problem" class="mlist__note" role="alert">{{ problem }}</p>
    <template v-else-if="loaded">
      <div class="mlist__bar">
        <div class="mlist__filter" data-memory-project>
          <SearchPicker
            :label="projectShown"
            :button-name="`Project: ${projectShown}`"
            search-label="Search projects"
            :items="picks"
            size="sm"
            empty="No project matches."
            @select="(id) => (project = id)"
          />
        </div>
        <input v-model="query" class="omo-input omo-input--sm mlist__search" type="search" aria-label="Search memories" placeholder="Search title and text" data-memory-search />
      </div>
      <p class="mlist__counts" data-memory-counts>{{ counts }}</p>
      <p v-if="!memories.length" class="mlist__note">No memories stored yet.</p>
      <p v-else-if="!shown.length" class="mlist__note">No memory matches.</p>
      <ul v-else class="mlist__items">
        <li v-for="m in shown" :key="m.id" class="mlist__item" data-memory>
          <button type="button" class="mlist__toggle" :aria-expanded="open.has(m.id)" data-memory-toggle @click="toggle(m.id)">
            <span class="mlist__title" data-memory-title>{{ visibleText(m.title) }}</span>
            <span class="mlist__meta">
              <span class="mlist__scope">{{ scope(m).join(', ') }}</span>
              <span>{{ author(m) }}</span>
              <RelativeTime :at="m.created_at" />
            </span>
          </button>
          <p v-if="open.has(m.id)" class="mlist__body" data-memory-body>{{ visibleLines(m.body) }}</p>
        </li>
      </ul>
    </template>
  </div>
</template>

<style scoped>
.mlist {
  display: grid;
  gap: calc(var(--omo-space) * 3);
  min-width: 0;
}
.mlist__bar {
  display: flex;
  flex-wrap: wrap;
  gap: calc(var(--omo-space) * 2);
  align-items: center;
}
.mlist__search {
  flex: 1 1 12rem;
  min-width: 0;
}
.mlist__counts,
.mlist__note {
  margin: 0;
  color: var(--omo-muted);
  font-size: var(--omo-text-sm);
  line-height: var(--omo-text-sm-lh);
}
.mlist__items {
  display: grid;
  gap: calc(var(--omo-space) * 2);
  margin: 0;
  padding: 0;
  list-style: none;
}
.mlist__item {
  min-width: 0;
  border: var(--omo-border) solid var(--omo-line);
}
.mlist__toggle {
  display: grid;
  gap: var(--omo-space);
  width: 100%;
  padding: calc(var(--omo-space) * 2) calc(var(--omo-space) * 3);
  border: 0;
  background: transparent;
  color: inherit;
  font: inherit;
  text-align: left;
  cursor: pointer;
}
.mlist__title {
  overflow-wrap: anywhere;
  font-size: var(--omo-text-sm);
  line-height: var(--omo-text-sm-lh);
}
.mlist__meta {
  display: flex;
  flex-wrap: wrap;
  gap: calc(var(--omo-space) * 3);
  color: var(--omo-muted);
  font-size: var(--omo-text-xs);
  line-height: var(--omo-text-xs-lh);
  overflow-wrap: anywhere;
}
.mlist__body {
  margin: 0;
  padding: 0 calc(var(--omo-space) * 3) calc(var(--omo-space) * 3);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
  font-size: var(--omo-text-sm);
  line-height: var(--omo-text-sm-lh);
}
</style>
