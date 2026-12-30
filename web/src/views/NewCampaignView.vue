<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useTemplateRef } from 'vue'
import { useRouter } from 'vue-router'
import { createCampaign, type CreateResult } from '../api/campaign'
import { countBrief, MAX_BRIEF_LENGTH } from '../campaign/brief'
import UnsupportedPart from '../components/UnsupportedPart.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'New campaign')
const router = useRouter()
const input = useTemplateRef<HTMLTextAreaElement>('input')

// "Edit brief" puts the text into the browser history, so it survives a reload.
const passed: unknown = window.history.state?.brief
const brief = ref(typeof passed === 'string' ? passed : '')
const length = computed(() => countBrief(brief.value))
const tooLong = computed(() => length.value > MAX_BRIEF_LENGTH)

const waiting = ref(false)
const result = ref<CreateResult>()
const page = new AbortController()

async function submit() {
  if (waiting.value) return // A second request would make a second draft.
  if (length.value === 0 || tooLong.value) {
    const message = tooLong.value
      ? `The brief is too long. Shorten it to ${MAX_BRIEF_LENGTH} characters.`
      : 'Write a brief first.'
    result.value = { status: 'failed', message }
    input.value?.focus()
    return
  }

  waiting.value = true
  result.value = undefined
  const answer = await createCampaign(brief.value, page.signal)
  if (page.signal.aborted) return
  if (answer.status === 'ok') {
    // Still waiting, so the button stays disabled until the page changes.
    await router.push({ path: `/campaigns/${answer.campaign.id}`, state: { write: true } })
    return
  }
  result.value = answer
  waiting.value = false
  // The disabled button lost the focus.
  await nextTick()
  input.value?.focus()
}

const examples = [
  {
    brief: 'Son 30 günde sepetine ürün ekleyip alışveriş yapmayan İstanbul’daki kullanıcılara %30 indirim hatırlatması gönder. Samimi ama kısa olsun.',
    lang: 'tr',
    shows: 'A small audience, sent in seconds',
  },
  {
    brief: 'Send an SMS and email to all users about our new year sale, 20% off.',
    lang: 'en',
    shows: 'Everyone, so you can watch the sending for about a minute',
  },
  {
    brief: 'Email women over 30 in Ankara about our sale, 10% off.',
    lang: 'en',
    shows: 'Has a part that can’t be used',
  },
]

function use(example: string) {
  const own = brief.value.trim() !== '' && !examples.some((e) => e.brief === brief.value)
  if (own && !window.confirm('Replace the brief you wrote with this example?')) return
  brief.value = example
  result.value = undefined // It was about the text from before.
  input.value?.focus()
}

onUnmounted(() => page.abort())
</script>

<template>
  <div class="narrow">
    <h1>New campaign</h1>
    <form class="card" novalidate @submit.prevent="submit">
      <label for="brief">Describe who should get the campaign and what it is about.</label>
      <textarea
        id="brief" ref="input" v-model="brief" class="input" rows="5" :readonly="waiting"
        :aria-invalid="tooLong" aria-describedby="brief-length brief-note"
      />
      <div class="line">
        <button type="submit" class="button main" :disabled="waiting">Create draft</button>
        <p id="brief-length" :class="tooLong ? 'problem' : 'note'">
          {{ length }} / {{ MAX_BRIEF_LENGTH }} characters<template v-if="tooLong">, {{ length - MAX_BRIEF_LENGTH }} too many</template>
        </p>
      </div>
      <p role="status">{{ waiting ? 'Reading the brief… This can take up to 40 seconds.' : '' }}</p>
      <p id="brief-note" class="note">
        You get a draft with an audience and texts. Nothing is sent until you approve it.
      </p>
      <p v-if="result?.status === 'failed'" class="problem" role="alert">{{ result.message }}</p>
    </form>

    <section v-if="result?.status === 'no_audience'" class="card" role="alert">
      <h2>No audience found, so nothing was saved</h2>
      <p v-if="result.fallback">{{ result.fallback }}</p>
      <p v-if="result.unsupported.length === 0">
        The brief doesn’t say who to reach. Add it above, such as “customers in İzmir” or “all users”, then try again.
      </p>
      <template v-else>
        <p>These parts of the brief can’t be used. Change them above, then try again.</p>
        <ul>
          <UnsupportedPart v-for="(part, index) in result.unsupported" :key="index" :part="part" />
        </ul>
      </template>
    </section>

    <section class="examples" aria-labelledby="examples-title">
      <h2 id="examples-title">Start from an example</h2>
      <button
        v-for="example in examples" :key="example.brief" type="button" class="example" :disabled="waiting"
        @click="use(example.brief)"
      >
        <span :lang="example.lang">{{ example.brief }}</span>
        <span class="note">{{ example.shows }}</span>
      </button>
    </section>
  </div>
</template>

<style scoped>
.narrow { max-width: 58rem; }
label { font-weight: 600; }
textarea { width: 100%; margin-top: 0.5rem; font-size: 1.1875rem; resize: vertical; }
textarea:read-only { color: var(--muted); }
.line { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.5rem 1rem; margin-top: 0.75rem; }
form p { margin: 0.75rem 0 0; }
form .line p, form p:empty { margin: 0; }
section { margin-top: 1rem; }
section p { margin: 0 0 0.5rem; }
ul { margin: 0; padding: 0; list-style: none; }
.examples { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 16rem), 1fr)); gap: 0.875rem; margin-top: 1.75rem; }
.examples h2 { grid-column: 1 / -1; margin: 0; }
.example {
  display: flex;
  flex-direction: column;
  justify-content: space-between;
  gap: 0.75rem;
  padding: 0.875rem 1rem;
  font: inherit;
  color: inherit;
  text-align: left;
  background: var(--card);
  border: 1px solid var(--line);
  border-radius: 0.75rem;
  cursor: pointer;
}
.example:hover { border-color: var(--accent); }
.example:disabled { color: var(--muted); border-color: var(--line); cursor: not-allowed; }
</style>
