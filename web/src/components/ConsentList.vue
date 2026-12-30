<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import type { Channel } from '../api/campaign'
import { openPeople, setConsent, type Person } from '../api/people'
import { channelNames, turkishClock } from '../campaign/format'

const props = defineProps<{
  /** Whether messages are in the queue. Undefined while nobody knows. */
  sending: boolean | undefined
}>()
const section = useTemplateRef<HTMLElement>('section')
const title = useTemplateRef<HTMLHeadingElement>('title')
const items = useTemplateRef<HTMLLIElement[]>('items')
const showMore = useTemplateRef<HTMLButtonElement>('showMore')
const tryAgain = useTemplateRef<HTMLButtonElement>('tryAgain')
const page = new AbortController()

const people = ref<Person[]>([])
const waiting = ref(false)
const next = ref<number | null>(null)
const loaded = ref(false)
const loadedAt = ref('')
const loading = ref(false)
const problem = ref('')
/** What "Try again" loads. */
const failedPlace = ref<number | null>(null)
/** The consent that is being saved, such as "7-sms". */
const saving = ref('')
const saveProblem = ref('')
let newest = 0
/** The last `sending` that was certain. It stays when the connection is lost. */
let known = props.sending
/** True until a button moves the focus to the title. Before that, the title only has it from the start. */
let untouched = true

/** Loads the people who wait for a message, or everybody after a person. 0 starts from the beginning. */
async function load(after: number | null) {
  const mine = ++newest
  loading.value = true
  problem.value = ''
  saveProblem.value = ''
  const answer = await openPeople(after, page.signal)
  if (page.signal.aborted || mine !== newest) return
  loading.value = false
  if (answer.status === 'failed') {
    const focused = showMore.value !== null && document.activeElement === showMore.value
    problem.value = answer.message
    failedPlace.value = after
    if (!focused) return
    await nextTick()
    tryAgain.value?.focus({ preventScroll: true }) // It replaces "Show more people".
    return
  }
  loaded.value = true
  loadedAt.value = new Date().toISOString()
  const shown = after ? people.value.length : 0
  people.value = shown > 0 ? [...people.value, ...answer.people] : answer.people
  waiting.value = answer.waiting
  next.value = answer.next
  if (shown === 0) return
  await nextTick()
  items.value?.[shown]?.focus({ preventScroll: true }) // "Show more" may be gone, and these are new.
}

const busy = computed(() => loading.value || saving.value !== '')

/** For the buttons that disappear, so that the focus doesn't get lost with them. */
function loadFromTitle(after: number | null) {
  if (busy.value) return
  untouched = false
  title.value?.focus({ preventScroll: true })
  void load(after)
}
const showAll = () => loadFromTitle(0)
const retry = () => loadFromTitle(failedPlace.value)

function refresh() {
  if (!busy.value) void load(null)
}

function more() {
  if (!busy.value) void load(next.value)
}

async function change(person: Person, channel: Channel) {
  if (busy.value) return
  saving.value = `${person.id}-${channel}`
  saveProblem.value = ''
  const answer = await setConsent(person.id, channel, !person[channel].allowed, page.signal)
  if (page.signal.aborted) return
  saving.value = ''
  if (answer.status === 'failed') {
    saveProblem.value = answer.message
    return
  }
  person.sms = answer.person.sms
  person.email = answer.person.email
}

// When sending starts, the list shows who can still be changed. Not while somebody is
// using it, because the row under the pointer or the focus would become another person.
watch(() => props.sending, (now) => {
  if (now === undefined) return
  const started = now && known === false
  known = now
  const focused = document.activeElement
  const inUse = section.value?.contains(focused) && !(untouched && focused === title.value)
  if (started && !saving.value && !inUse) void load(null)
})

// Says when, because a message can leave the queue right after the list was loaded.
const description = computed(() => {
  if (!waiting.value) return 'All users.'
  return props.sending === false
    ? 'These people were waiting for a message. Nothing is in the queue any more.'
    : `People whose message was in the queue at ${turkishClock(loadedAt.value)}, the last ones first. ` +
      'Without consent they don’t get it, unless it was sent since then. Click “Refresh” to see who is still waiting.'
})

void load(null)
onMounted(() => {
  // The link on the dashboard is gone. One in the menu keeps the focus.
  if (document.activeElement === document.body) title.value?.focus()
})
onUnmounted(() => page.abort())
</script>

<template>
  <section ref="section" aria-labelledby="consent-title" :aria-busy="busy">
    <div class="line">
      <h1 id="consent-title" ref="title" tabindex="-1">Consent</h1>
      <button v-if="loaded" type="button" class="button" :aria-disabled="busy" @click="refresh">Refresh</button>
    </div>
    <p class="note intro">Consent is checked again right before each message is sent.</p>
    <div class="card">
      <p v-if="!loaded && !problem" role="status">Loading the people…</p>
      <template v-if="loaded">
        <p role="status" data-test="consent-status">{{ people.length === 0 ? 'There are no users.' : description }}</p>
        <ul v-if="people.length > 0">
          <li v-for="person in people" :key="person.id" ref="items" tabindex="-1" data-test="person">
            <span class="name">{{ person.name }}</span>
            <div v-for="channel in (['sms', 'email'] as const)" :key="channel" class="line" :data-test="channel">
              <template v-if="person[channel].address">
                <span>
                  {{ channelNames[channel] }} to {{ person[channel].address }}
                  <span v-if="person[channel].waiting && sending !== false" class="badge active">Message in the queue</span>
                </span>
                <span class="line">
                  <span :class="['badge', person[channel].allowed ? 'ok' : 'unknown']">{{ person[channel].allowed ? 'Allowed' : 'Not allowed' }}</span>
                  <button type="button" class="button" :aria-disabled="busy" @click="change(person, channel)">
                    {{ person[channel].allowed ? 'Withdraw' : 'Allow' }}
                    <span class="visually-hidden">{{ channelNames[channel] }} for {{ person.name }}</span>
                  </button>
                </span>
              </template>
              <span v-else class="note">{{ channel === 'sms' ? 'No phone number' : 'No email address' }}</span>
            </div>
          </li>
        </ul>
      </template>
      <p v-if="saveProblem" role="alert" class="problem">{{ saveProblem }}</p>
      <div v-if="problem" role="alert">
        <p class="problem">{{ problem }}</p>
        <button ref="tryAgain" type="button" class="button" @click="retry">Try again</button>
      </div>
      <button v-else-if="waiting" type="button" class="button" :aria-disabled="busy" @click="showAll">Show all users</button>
      <button
        v-else-if="next !== null" ref="showMore" type="button" class="button" :aria-disabled="busy" @click="more"
      >
        Show more people
      </button>
    </div>
  </section>
</template>

<style scoped>
h1 { margin: 0; }
p { margin: 0 0 0.75rem; }
.intro { margin: 0.25rem 0 1rem; }
ul {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 26rem), 1fr));
  gap: 0 3rem;
  margin: 0 0 0.75rem;
  padding: 0;
  list-style: none;
}
li { display: grid; align-content: start; gap: 0.375rem; padding: 0.75rem 0; border-top: 1px solid var(--line); }
.name { font-weight: 600; }
.line { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.25rem 0.75rem; }
li .line { font-size: 0.875rem; }
li .button { min-width: 6rem; padding: 0.125rem 0.625rem; }
</style>
