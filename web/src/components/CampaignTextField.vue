<script setup lang="ts">
import { computed } from 'vue'
import type { TextProblem } from '../api/campaign'
import { cleanLine, cleanText, countFilled, VARIABLE } from '../campaign/text'

const props = defineProps<{
  id: string
  label: string
  modelValue: string
  readonly: boolean
  problems: TextProblem[]
  /** The height of a longer text. Without it, the text is a single line. */
  rows?: number
  /** Counted with `name` filled in. */
  limit?: number
  name?: string
}>()
defineEmits<{ 'update:modelValue': [value: string] }>()

const cleaned = computed(() => (props.rows ? cleanText(props.modelValue) : cleanLine(props.modelValue)))
const length = computed(() => countFilled(cleaned.value, props.name ?? ''))
const tooMany = computed(() => (props.limit === undefined ? 0 : Math.max(0, length.value - props.limit)))
const withName = computed(() => props.name && props.modelValue.includes(VARIABLE))
</script>

<template>
  <div class="field">
    <label :for="id">{{ label }}</label>
    <textarea
      v-if="rows" :id="id" class="input" :rows="rows" :value="modelValue" :readonly="readonly"
      :aria-invalid="tooMany > 0" :aria-describedby="`${id}-notes`"
      @input="$emit('update:modelValue', ($event.target as HTMLTextAreaElement).value)"
    />
    <input
      v-else :id="id" class="input" type="text" autocomplete="off" :value="modelValue" :readonly="readonly"
      :aria-invalid="tooMany > 0" :aria-describedby="`${id}-notes`"
      @input="$emit('update:modelValue', ($event.target as HTMLInputElement).value)"
    >
    <!-- Only a picture of the count below it. -->
    <div v-if="limit !== undefined" class="meter" aria-hidden="true">
      <div :class="{ over: tooMany > 0 }" :style="{ width: `${Math.min(100, (length / limit) * 100)}%` }" />
    </div>
    <div :id="`${id}-notes`">
      <p v-if="limit !== undefined" :class="['length', { problem: tooMany > 0 }]" :data-test="`${id}-length`">
        {{ length }} / {{ limit }} characters<template v-if="withName"> with “{{ name }}”</template><template v-if="tooMany > 0">, {{ tooMany }} too many</template>
      </p>
      <ul v-if="problems.length > 0" :data-test="`${id}-problems`">
        <li v-for="problem in problems" :key="problem.message" :class="{ problem: !problem.warning }">
          {{ problem.warning ? 'Warning' : 'To fix' }}: {{ problem.message }}
        </li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.field { margin-top: 0.75rem; }
.input { width: 100%; margin-top: 0.25rem; }
/* Grows with its text. Browsers that can't do that use the rows instead. */
textarea { field-sizing: content; min-height: 6rem; max-height: 30rem; resize: vertical; }
.input:read-only { color: var(--muted); }
.meter { height: 0.25rem; margin-top: 0.375rem; background: var(--line); }
.meter div { height: 100%; background: var(--channel, var(--accent)); }
.meter .over { background: var(--danger); }
p, ul { margin: 0.25rem 0 0; font-size: 0.875rem; }
ul { padding: 0; list-style: none; overflow-wrap: anywhere; }
.length:not(.problem) { color: var(--muted); }
</style>
