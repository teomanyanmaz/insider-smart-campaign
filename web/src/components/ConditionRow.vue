<script setup lang="ts">
import { computed, useId } from 'vue'
import type { Field, Period } from '../api/segment'
import { isExclusive, type Draft } from '../segment/draft'
import CityPicker from './CityPicker.vue'

const props = defineProps<{
  fields: Field[]
  cities: string[]
  periods: Period[]
  position: number
  /** Whether this is the only condition in the rule. */
  alone: boolean
  problem?: string
}>()
const emit = defineEmits<{ remove: [] }>()
const draft = defineModel<Draft>({ required: true })

const id = useId()
const field = computed(() => props.fields.find((f) => f.name === draft.value.field))
const kind = computed(() => field.value?.operators.find((o) => o.name === draft.value.op)?.kind)
const hasNumber = computed(() => kind.value === 'days_ago' || kind.value === 'number')

const periodGroups = computed(() =>
  [...new Set(props.periods.map((p) => p.group))].map((name) => ({
    name,
    periods: props.periods.filter((p) => p.group === name),
  })),
)

const hint = computed(() => {
  if (!field.value) return 'Choose what to filter on.'
  switch (kind.value) {
    case 'cities':
      return 'Choose at least one city.'
    case 'period':
      return 'Choose a period. Its exact dates appear with the counts.'
    case 'true':
      return 'Matches every user, so it can’t be combined with other conditions.'
    default: {
      const { min, max, unit } = field.value
      return `Enter ${min.toLocaleString('en')} to ${max.toLocaleString('en')} ${unit}.`
    }
  }
})

const fieldName = computed({
  get: () => draft.value.field,
  set: (name) => {
    const op = props.fields.find((f) => f.name === name)?.operators[0]?.name ?? ''
    change({ field: name, op, cities: [], number: '', period: '' })
  },
})
const op = computed({ get: () => draft.value.op, set: (op) => change({ op }) })
const chosenCities = computed({ get: () => draft.value.cities, set: (cities) => change({ cities }) })
const number = computed({ get: () => draft.value.number, set: (number) => change({ number }) })
const period = computed({ get: () => draft.value.period, set: (period) => change({ period }) })

function change(part: Partial<Draft>) {
  draft.value = { ...draft.value, ...part }
}
</script>

<template>
  <fieldset class="card row">
    <legend class="visually-hidden">Condition {{ position }}</legend>
    <div class="parts">
      <span class="position" aria-hidden="true">{{ position }}</span>
      <div>
        <label :for="`${id}-field`">Field</label>
        <select :id="`${id}-field`" v-model="fieldName" class="input" :aria-describedby="`${id}-hint`">
          <option value="" disabled>Choose a field</option>
          <option v-for="f in fields" :key="f.name" :value="f.name" :disabled="isExclusive(f) && !alone">
            {{ f.label }}{{ isExclusive(f) && !alone ? ' (only on its own)' : '' }}
          </option>
        </select>
      </div>

      <div v-if="field && field.operators.length > 1">
        <label :for="`${id}-op`">Comparison</label>
        <select :id="`${id}-op`" v-model="op" class="input">
          <option v-for="o in field.operators" :key="o.name" :value="o.name">{{ o.label }}</option>
        </select>
      </div>
      <span v-else-if="field && hasNumber" class="word">{{ field.operators[0]?.label }}</span>

      <template v-if="field && hasNumber">
        <div>
          <label :for="`${id}-number`">Value</label>
          <input
            :id="`${id}-number`" v-model.number="number" class="input number" type="number"
            :min="field.min" :max="field.max" step="1"
            :aria-invalid="problem !== undefined" :aria-describedby="`${id}-hint ${id}-problem`"
          >
        </div>
        <span class="word">{{ field.unit }}</span>
      </template>

      <div v-if="kind === 'period'">
        <label :for="`${id}-period`">Period</label>
        <select
          :id="`${id}-period`" v-model="period" class="input"
          :aria-invalid="problem !== undefined" :aria-describedby="`${id}-hint ${id}-problem`"
        >
          <option value="" disabled>Choose a period</option>
          <optgroup v-for="group in periodGroups" :key="group.name" :label="group.name">
            <option v-for="p in group.periods" :key="p.name" :value="p.name">{{ p.label }}</option>
          </optgroup>
        </select>
      </div>

      <button type="button" class="button remove" :aria-label="`Remove condition ${position}`" @click="emit('remove')">
        Remove
      </button>

      <CityPicker v-if="kind === 'cities'" v-model="chosenCities" :cities="cities" />
    </div>
    <p :id="`${id}-hint`" class="hint">{{ hint }}</p>
    <p v-if="problem !== undefined" :id="`${id}-problem`" class="problem" role="alert">Problem: {{ problem }}</p>
  </fieldset>
</template>

<style scoped>
.row { min-width: 0; margin: 0; padding: 1rem; }
.parts { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 0.75rem; }
.position, .word { padding: 0.4375rem 0; }
.position { min-width: 1rem; font-weight: 600; color: var(--muted); }
.number { width: 8rem; }
.remove { margin-left: auto; }
.hint { margin: 0.5rem 0 0; font-size: 0.875rem; color: var(--muted); }
.problem { margin: 0.25rem 0 0; }
</style>
