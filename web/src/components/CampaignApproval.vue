<script setup lang="ts">
import { computed, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { approveCampaign, type OpenedCampaign } from '../api/campaign'
import { count } from '../campaign/format'

const props = defineProps<{
  /** Its review is undefined while it doesn't belong to what is on screen. */
  campaign: OpenedCampaign
  checking: boolean
  /** Why the campaign can't be approved right now, such as unsaved texts. */
  waiting?: string
}>()
const emit = defineEmits<{
  approved: [campaign: OpenedCampaign]
  /** The campaign may have changed, or may even be approved. */
  failed: []
}>()

const field = useTemplateRef<HTMLInputElement>('field')
const submitButton = useTemplateRef<HTMLButtonElement>('submitButton')
const page = new AbortController()
const approving = ref(false)
const problem = ref('')

const review = computed(() => props.campaign.review)
const confirm = computed(() => review.value?.confirm ?? null)
const messages = computed(() => (review.value ? review.value.messages.sms + review.value.messages.email : 0))

// The number belongs to what was on screen when it was typed, so a change empties the field.
const shown = computed(() => `${props.campaign.version} ${review.value?.fingerprint}`)
const input = ref({ text: '', shown: '' })
const typed = computed(() => (input.value.shown === shown.value ? input.value.text : ''))
// 7361, 7,361 and 7.361 are the same number to different people.
const confirmed = computed(() => {
  const digits = typed.value.replace(/[\s.,]/g, '')
  return /^\d+$/.test(digits) ? Number(digits) : null
})

/** Why the button is off, or empty. */
const reason = computed(() => {
  if (approving.value) return 'Approving…'
  if (props.waiting) return props.waiting
  if (props.checking) return 'Wait until the campaign is checked.'
  if (!review.value) return 'The campaign has to be checked first.'
  if (review.value.blockers.length > 0) return 'Fix what blocks the approval first.'
  if (confirm.value === null) return ''
  if (typed.value.trim() === '') return 'Type the number of messages first.'
  return confirmed.value === confirm.value ? '' : 'That is not the number of messages.'
})
const label = computed(() => {
  if (messages.value === 0) return 'Approve'
  return messages.value === 1 ? 'Approve 1 message' : `Approve ${count(messages.value)} messages`
})

async function approve() {
  if (reason.value || !review.value) return
  approving.value = true
  problem.value = ''
  const { id, version } = props.campaign
  const { fingerprint } = review.value
  const answer = await approveCampaign(
    id, { version, fingerprint, confirmed: confirm.value === null ? null : confirmed.value }, page.signal,
  )
  if (page.signal.aborted) return
  approving.value = false
  if (answer.status === 'ok') {
    emit('approved', answer.campaign)
    return
  }
  problem.value = answer.message
  // The new check removes the field for a moment, which would lose the focus.
  if (document.activeElement === field.value) submitButton.value?.focus({ preventScroll: true })
  emit('failed')
}

// Changing something else, such as the texts, can fix what the message is about.
watch(() => props.waiting, (now) => { if (now) problem.value = '' })

function type(text: string) {
  input.value = { text, shown: shown.value }
  problem.value = ''
}

onUnmounted(() => page.abort())
</script>

<template>
  <form novalidate :aria-busy="approving" @submit.prevent="approve">
    <template v-if="confirm !== null">
      <label for="confirm">Number of messages</label>
      <input
        id="confirm" ref="field" class="input" type="text" inputmode="numeric" autocomplete="off" :value="typed"
        :readonly="approving" aria-describedby="approve-reason"
        @input="type(($event.target as HTMLInputElement).value)"
      >
    </template>
    <div class="actions">
      <!-- Not disabled, because that would lose the focus. -->
      <button
        ref="submitButton" type="submit" class="button approve" :aria-disabled="reason !== ''"
        aria-describedby="approve-reason approve-note"
      >
        {{ label }}
      </button>
      <span id="approve-reason" role="status" data-test="approve-reason">{{ reason }}</span>
    </div>
    <p v-if="problem" class="problem" role="alert">{{ problem }}</p>
    <p id="approve-note" class="note">This is final. An approved campaign can’t be changed or taken back.</p>
  </form>
</template>

<style scoped>
form { margin-top: 1rem; padding-top: 1rem; border-top: 1px solid var(--line); }
.input { width: 12rem; margin: 0.25rem 0 0.75rem; }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.25rem 0.75rem; }
.approve[aria-disabled='false'] { color: var(--card); background: var(--accent); border-color: var(--accent); }
p { margin: 0.5rem 0 0; }
.note { font-size: 0.875rem; color: var(--muted); }
</style>
