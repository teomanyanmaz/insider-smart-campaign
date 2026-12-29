<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useTemplateRef } from 'vue'
import { openMessages, type Message } from '../api/campaign'
import { count, countMessages } from '../campaign/format'

const props = defineProps<{
  campaignId: number
  /** How many there are of each. */
  totals: { sms: number; email: number }
}>()
const items = useTemplateRef<HTMLLIElement[]>('items')
const title = useTemplateRef<HTMLHeadingElement>('title')
const again = useTemplateRef<HTMLButtonElement>('again')
const page = new AbortController()

const messages = ref<Message[]>([])
const next = ref<string | null>(null)
const loading = ref(false)
const problem = ref('')

const status = computed(() => {
  if (loading.value) return 'Loading the messages…'
  if (problem.value) return ''
  if (messages.value.length === 0) return 'This campaign has no messages.'
  return `Showing ${count(messages.value.length)} of ${countMessages(props.totals)}.`
})

/** Loads the first page, or the one after what is shown. */
async function load() {
  if (loading.value) return
  loading.value = true
  problem.value = ''
  const shown = messages.value.length
  const answer = await openMessages(props.campaignId, next.value, page.signal)
  if (page.signal.aborted) return
  loading.value = false
  if (answer.status === 'failed') {
    problem.value = answer.message
    if (shown === 0) return
    await nextTick()
    again.value?.focus({ preventScroll: true }) // It replaces "Show more".
    return
  }
  messages.value.push(...answer.messages)
  next.value = answer.next
  if (shown === 0) return // Nobody asked for it, so the focus stays where it is.
  await nextTick()
  items.value?.[shown]?.focus({ preventScroll: true }) // "Show more" may be gone, and these are new.
}

function retry() {
  title.value?.focus({ preventScroll: true }) // The button that had the focus disappears.
  void load()
}

const channelNames = { sms: 'SMS', email: 'Email' }
const statuses = {
  queued: { name: 'Queued', look: 'unknown' },
  sent: { name: 'Sent', look: 'ok' },
  failed: { name: 'Failed', look: 'unavailable' },
  unknown: { name: 'May have arrived', look: 'unknown' },
  skipped_consent: { name: 'Skipped: no consent any more', look: 'unknown' },
  skipped_address: { name: 'Skipped: address changed', look: 'unknown' },
}

void load()
onUnmounted(() => page.abort())
</script>

<template>
  <section class="card" aria-labelledby="messages-title" :aria-busy="loading">
    <h2 id="messages-title" ref="title" tabindex="-1">Messages</h2>
    <p role="status" data-test="messages-status">{{ status }}</p>
    <ul v-if="messages.length > 0">
      <li v-for="message in messages" :key="message.id" ref="items" tabindex="-1" data-test="message">
        <div class="line">
          <span class="to">{{ channelNames[message.channel] }} to {{ message.address }}</span>
          <span :class="['badge', statuses[message.status].look]">{{ statuses[message.status].name }}</span>
        </div>
        <p v-if="message.channel === 'sms'" class="text">{{ message.body }}</p>
        <details v-else>
          <summary>{{ message.subject }}</summary>
          <p class="text">{{ message.body }}</p>
        </details>
      </li>
    </ul>
    <div v-if="problem" role="alert">
      <p class="problem">{{ problem }}</p>
      <button ref="again" type="button" class="button" @click="retry">Try again</button>
    </div>
    <button v-else-if="next !== null" type="button" class="button" :aria-disabled="loading" @click="load">Show more</button>
  </section>
</template>

<style scoped>
section.card { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
p { margin: 0 0 0.5rem; }
ul { margin: 0 0 0.75rem; padding: 0; list-style: none; }
li { padding: 0.75rem 0; border-top: 1px solid var(--line); }
.line { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0.25rem 0.75rem; }
.to { font-size: 0.875rem; color: var(--muted); }
.to, summary { overflow-wrap: anywhere; }
summary { cursor: pointer; }
.text { margin: 0.25rem 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
