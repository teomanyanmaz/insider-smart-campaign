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

onUnmounted(() => page.abort())
</script>

<template>
  <h1>New campaign</h1>
  <form novalidate @submit.prevent="submit">
    <label for="brief">Describe who should get the campaign and what it is about.</label>
    <textarea
      id="brief" ref="input" v-model="brief" class="input" rows="6" :readonly="waiting"
      :aria-invalid="tooLong" aria-describedby="brief-length"
    />
    <p id="brief-length" :class="['length', { problem: tooLong }]">
      {{ length }} / {{ MAX_BRIEF_LENGTH }} characters<template v-if="tooLong">, {{ length - MAX_BRIEF_LENGTH }} too many</template>
    </p>
    <button type="submit" class="button main" :disabled="waiting">Create draft</button>
    <p role="status">{{ waiting ? 'Reading the brief… This can take up to 40 seconds.' : '' }}</p>
  </form>

  <p v-if="result?.status === 'failed'" class="problem" role="alert">{{ result.message }}</p>
  <section v-else-if="result?.status === 'no_audience'" class="card" role="alert">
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
</template>

<style scoped>
textarea { width: 100%; margin-top: 0.25rem; resize: vertical; }
textarea:read-only { color: var(--muted); }
.length { margin: 0.25rem 0 0.75rem; font-size: 0.875rem; }
.length:not(.problem) { color: var(--muted); }
ul { margin: 0; padding: 0; list-style: none; }
</style>
