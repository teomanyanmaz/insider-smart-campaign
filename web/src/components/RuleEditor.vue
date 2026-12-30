<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { fetchSegmentFields, type Condition, type PreviewResult, type SegmentFields } from '../api/segment'
import { emptyDraft, fromCondition, isExclusive, toCondition } from '../segment/draft'
import AudienceCounts from './AudienceCounts.vue'
import ConditionRow from './ConditionRow.vue'

const EDIT_PAUSE_MS = 400

const props = defineProps<{
  /** The rule to begin with. Only read once, so that a newer one can't replace what is being edited. */
  start?: Condition[]
  /** Counts who a rule reaches. It never throws. */
  preview: (conditions: Condition[], signal: AbortSignal) => Promise<PreviewResult>
}>()
const emit = defineEmits<{
  /** Undefined while a condition is unfinished, or when there is none. */
  change: [rule: Condition[] | undefined]
  /** The fields are loaded again. The button that had the focus disappears, so the page has to move it. */
  reload: []
}>()

const options = ref<SegmentFields>()
const loadFailed = ref(false)
let active = true

async function loadFields() {
  loadFailed.value = false
  try {
    const loaded = await fetchSegmentFields()
    if (active) options.value = loaded
  } catch {
    if (active) loadFailed.value = true
  }
}

function reloadFields() {
  emit('reload')
  void loadFields()
}

let nextId = 0
const drafts = ref(
  props.start?.length ? props.start.map((condition) => fromCondition(nextId++, condition)) : [emptyDraft(nextId++)],
)
const addButton = useTemplateRef<HTMLButtonElement>('addButton')

function add() {
  drafts.value.push(emptyDraft(nextId++))
}

async function remove(id: number) {
  drafts.value = drafts.value.filter((draft) => draft.id !== id)
  // The button that had the focus is gone.
  await nextTick()
  addButton.value?.focus()
}

const conditions = computed(() => drafts.value.map((draft) => toCondition(draft, options.value?.fields ?? [])))

const waiting = computed(() => {
  if (conditions.value.length === 0) return 'Add a condition to see who it reaches.'
  const unfinished = conditions.value.indexOf(undefined)
  return unfinished < 0 ? undefined : `Finish condition ${unfinished + 1} to see counts.`
})

// Undefined until every condition is finished. Counting only the finished ones
// would show a larger audience than the rule on screen.
const rule = computed(() =>
  waiting.value === undefined ? conditions.value.filter((c): c is Condition => c !== undefined) : undefined,
)

const cannotAdd = computed(() => {
  const max = options.value?.max_conditions ?? 0
  if (drafts.value.length >= max) return `A rule can have at most ${max} conditions.`
  const exclusive = options.value?.fields.find((f) => isExclusive(f) && drafts.value.some((d) => d.field === f.name))
  return exclusive ? `“${exclusive.label}” can’t be combined with other conditions.` : undefined
})

const result = ref<PreviewResult>()
const updating = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined

function cancel() {
  clearTimeout(timer)
  request?.abort()
  updating.value = false
}

async function count(conditions: Condition[]) {
  const mine = new AbortController()
  request = mine
  const answer = await props.preview(conditions, mine.signal)
  if (mine.signal.aborted) return // A newer edit replaced this request, or the page is gone.
  result.value = answer
  updating.value = false
}

function retry() {
  if (!rule.value) return
  cancel()
  result.value = undefined
  updating.value = true
  void count(rule.value)
}

// Compared as text, so only a change in the rule itself starts a new count.
watch(() => JSON.stringify(rule.value), () => {
  cancel()
  const edited = rule.value
  emit('change', edited)
  // Old counts stay visible while new ones load. Old problems and errors don't,
  // because they may already be fixed.
  if (!edited || result.value?.status !== 'ok') result.value = undefined
  if (!edited) return
  updating.value = true
  timer = setTimeout(() => void count(edited), EDIT_PAUSE_MS)
})

function problemAt(index: number): string | undefined {
  if (result.value?.status !== 'invalid') return undefined
  return result.value.problems.find((p) => p.condition === index)?.message
}

onMounted(loadFields)
onUnmounted(() => {
  active = false
  cancel()
})
</script>

<template>
  <div v-if="loadFailed" role="alert">
    <p class="problem">
      Could not load the list of fields, so a rule can’t be built yet. Check that the server is running, then try again.
    </p>
    <button type="button" class="button" @click="reloadFields">Try again</button>
  </div>
  <p v-else-if="!options" role="status">Loading fields…</p>
  <template v-else>
    <p>Choose who should get the campaign. Users must match every condition.</p>
    <div class="editor">
      <div class="conditions">
        <ConditionRow
          v-for="(draft, index) in drafts" :key="draft.id" v-model="drafts[index]!"
          :fields="options.fields" :cities="options.cities" :periods="options.periods" :position="index + 1"
          :alone="drafts.length === 1" :problem="problemAt(index)" @remove="remove(draft.id)"
        />
        <div class="add">
          <button
            ref="addButton" type="button" class="button" :disabled="cannotAdd !== undefined"
            aria-describedby="cannot-add" @click="add"
          >
            Add condition
          </button>
          <span id="cannot-add">{{ cannotAdd }}</span>
        </div>
      </div>
      <AudienceCounts class="result" :waiting="waiting" :result="result" :updating="updating" @retry="retry" />
    </div>
  </template>
</template>

<style scoped>
p { margin: 0 0 1rem; }
.editor { display: grid; grid-template-columns: minmax(0, 1fr); gap: 1.125rem; align-items: start; }
.conditions { display: grid; grid-template-columns: minmax(0, 1fr); gap: 0.75rem; }
.add { display: flex; flex-wrap: wrap; align-items: center; gap: 0.75rem; }
/* The counts stay next to the condition that changes them. */
@media (min-width: 70rem) {
  .editor { grid-template-columns: minmax(0, 1fr) 24rem; }
  .result { position: sticky; top: 1.75rem; }
}
.add span { color: var(--muted); }
</style>
