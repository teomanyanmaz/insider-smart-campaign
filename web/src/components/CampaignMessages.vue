<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { openMessages, type Message } from '../api/campaign'
import { channelNames, count, countMessages, messageStatuses } from '../campaign/format'

const props = defineProps<{
  campaignId: number
  /** How many there are of each. */
  totals: { sms: number; email: number }
  /** Every message has its final status, so "Queued" on screen is old. */
  finished: boolean
}>()
const items = useTemplateRef<HTMLLIElement[]>('items')
const title = useTemplateRef<HTMLHeadingElement>('title')
const showMore = useTemplateRef<HTMLButtonElement>('showMore')
const tryAgain = useTemplateRef<HTMLButtonElement>('tryAgain')
const page = new AbortController()

const messages = ref<Message[]>([])
const next = ref<string | null>(null)
const loading = ref(false)
const problem = ref('')
const failedAgain = ref(false)

const status = computed(() => {
  if (loading.value) return 'Loading the messages…'
  if (problem.value) return ''
  if (messages.value.length === 0) return 'This campaign has no messages.'
  return `Showing ${count(messages.value.length)} of ${countMessages(props.totals)}.`
})

/** Loads one more page, or everything that is shown again. */
async function load(again = false) {
  if (loading.value) return
  loading.value = true
  problem.value = ''
  const shown = messages.value.length
  const list = again ? [] : [...messages.value]
  let place = again ? null : next.value
  do {
    const answer = await openMessages(props.campaignId, place, page.signal)
    if (page.signal.aborted) return
    if (answer.status === 'failed') {
      const focused = showMore.value !== null && document.activeElement === showMore.value
      loading.value = false
      problem.value = answer.message
      failedAgain.value = again
      if (shown === 0 || (again && !focused)) return
      await nextTick()
      tryAgain.value?.focus({ preventScroll: true }) // It replaces "Show more".
      return
    }
    list.push(...answer.messages)
    place = answer.next
  } while (again && place !== null && list.length < shown)
  loading.value = false
  messages.value = list
  next.value = place
  if (shown === 0 || again) return // Nobody asked for more, so the focus stays where it is.
  await nextTick()
  items.value?.[shown]?.focus({ preventScroll: true }) // "Show more" may be gone, and these are new.
}

function retry() {
  title.value?.focus({ preventScroll: true }) // The button that had the focus disappears.
  void load(failedAgain.value)
}

// Also when they were loaded just before the last one was sent.
const outdated = computed(() =>
  props.finished && !loading.value && !problem.value && messages.value.some(({ status }) => status === 'queued'))
watch(outdated, (now) => { if (now) void load(true) })

void load()
onUnmounted(() => page.abort())
</script>

<template>
  <section class="card" aria-labelledby="messages-title" :aria-busy="loading">
    <div class="line">
      <h2 id="messages-title" ref="title" tabindex="-1">Messages</h2>
      <button v-if="messages.length > 0" type="button" class="button" :aria-disabled="loading" @click="load(true)">Refresh</button>
    </div>
    <p role="status" data-test="messages-status">{{ status }}</p>
    <!-- Focusable, because a list of SMS has nothing else to scroll it from the keyboard. -->
    <div class="scroll" tabindex="0" role="region" aria-labelledby="messages-title">
      <ul v-if="messages.length > 0">
        <li v-for="message in messages" :key="message.id" ref="items" tabindex="-1" data-test="message">
          <div class="line">
            <span class="to">{{ channelNames[message.channel] }} to {{ message.address }}</span>
            <span :class="['badge', messageStatuses[message.status].look]">{{ messageStatuses[message.status].name }}</span>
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
        <button ref="tryAgain" type="button" class="button" @click="retry">Try again</button>
      </div>
      <button
        v-else-if="next !== null" ref="showMore" type="button" class="button" :aria-disabled="loading" @click="load()"
      >
        Show more
      </button>
    </div>
  </section>
</template>

<style scoped>
p { margin: 0 0 0.5rem; }
/* The list scrolls inside its card, so that the page stays short. On a phone it is part of the page. */
@media (min-width: 60rem) {
  section { align-self: start; }
  .scroll { max-height: 42rem; margin-inline: -1.25rem; padding-inline: 1.25rem; overflow-y: auto; }
  .scroll:focus-visible { outline-offset: -3px; }
}
ul { margin: 0 0 0.75rem; padding: 0; list-style: none; }
li { padding: 0.75rem 0; border-top: 1px solid var(--line); }
.line { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0.25rem 0.75rem; }
.to { font-size: 0.875rem; color: var(--muted); }
.to, summary { overflow-wrap: anywhere; }
summary { cursor: pointer; }
.text { margin: 0.25rem 0 0; white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
