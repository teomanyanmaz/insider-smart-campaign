<script setup lang="ts">
import { computed, useTemplateRef } from 'vue'
import type { PreviewResult } from '../api/segment'

const props = defineProps<{
  /** Why nothing is being counted, such as an unfinished condition. */
  waiting?: string
  /** The last result. While updating it belongs to the rule before the last edit. */
  result?: PreviewResult
  updating: boolean
}>()
const emit = defineEmits<{ retry: [] }>()
const title = useTemplateRef<HTMLHeadingElement>('title')

const audience = computed(() => (props.result?.status === 'ok' ? props.result.audience : undefined))
const ruleProblems = computed(() =>
  props.result?.status === 'invalid' ? props.result.problems.filter((p) => p.condition === null) : [],
)

const status = computed(() => {
  if (props.waiting !== undefined) return props.waiting
  if (props.updating) return audience.value ? 'Updating…' : 'Counting…'
  if (props.result?.status === 'invalid') return 'Fix the problems in the rule to see counts.'
  if (!audience.value) return ''
  const { matched_users, total_users } = audience.value
  if (matched_users === 0) return 'No users match.'
  return `${count(matched_users)} of ${count(total_users)} users match.`
})

// Always Turkish time, like the calendar periods in the rule.
const dateTime = new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'Europe/Istanbul' })
const asOf = computed(() => (audience.value ? dateTime.format(new Date(audience.value.as_of)) : ''))

function retry() {
  // The button that had the focus disappears.
  title.value?.focus()
  emit('retry')
}

function count(n: number): string {
  return n.toLocaleString('en')
}
</script>

<template>
  <section class="card counts" aria-labelledby="counts-title" :aria-busy="updating">
    <h2 id="counts-title" ref="title" tabindex="-1">Who it reaches</h2>
    <p class="status" role="status">{{ status }}</p>

    <ul v-if="ruleProblems.length > 0" class="problem" role="alert">
      <li v-for="problem in ruleProblems" :key="problem.message">{{ problem.message }}</li>
    </ul>

    <div v-if="result?.status === 'failed'" role="alert">
      <p class="problem">{{ result.message }}</p>
      <button type="button" class="button" @click="retry">Try again</button>
    </div>

    <div v-if="audience" data-test="audience" :class="{ old: updating }">
      <h3>Users who match all of these</h3>
      <ul class="description">
        <li v-for="line in audience.description" :key="line">{{ line }}</li>
      </ul>
      <dl>
        <div><dt>Total users</dt><dd>{{ count(audience.total_users) }}</dd></div>
        <div><dt>Matched users</dt><dd>{{ count(audience.matched_users) }}</dd></div>
        <div><dt>SMS recipients</dt><dd>{{ count(audience.recipients.sms) }}</dd></div>
        <div><dt>Email recipients</dt><dd>{{ count(audience.recipients.email) }}</dd></div>
      </dl>
      <slot />
      <p class="note">Recipients are matched users who gave consent and have a phone number or email address.</p>
      <p class="note">Data as of <time :datetime="audience.as_of">{{ asOf }}</time> (Turkish time)</p>
    </div>
  </section>
</template>

<style scoped>
.counts { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
h3 { margin: 1rem 0 0.25rem; font-size: 0.875rem; }
.status { min-height: 1.5rem; margin: 0; }
.old { opacity: 0.45; }
.description { margin: 0; padding-left: 1.25rem; overflow-wrap: anywhere; }

dl {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(9rem, 1fr));
  gap: 0.75rem;
  margin: 1rem 0;
}
dl > div { padding: 0.75rem; background: var(--page); border-radius: 0.375rem; }
dt { font-size: 0.875rem; color: var(--muted); }
dd { margin: 0; font-size: 1.5rem; font-weight: 650; }
.note { margin: 0.25rem 0 0; font-size: 0.875rem; color: var(--muted); }
</style>
