<script setup lang="ts">
import { computed, useTemplateRef } from 'vue'
import type { Review } from '../api/campaign'

const props = defineProps<{
  /** Undefined while it doesn't belong to the campaign on screen, or could not be loaded. */
  review?: Review
  checking: boolean
  /** True while the AI writes the texts. */
  writing: boolean
}>()
const emit = defineEmits<{ reload: [] }>()
const title = useTemplateRef<HTMLHeadingElement>('title')

const status = computed(() => {
  if (props.writing) return 'The campaign is checked when the AI has finished writing.'
  if (props.checking) return 'Checking again…'
  if (!props.review) return 'The campaign could not be checked.'
  const { length } = props.review.blockers
  if (length === 0) return 'Nothing blocks the approval.'
  return length === 1 ? '1 thing blocks the approval.' : `${count(length)} things block the approval.`
})

const total = computed(() => {
  if (!props.review) return ''
  const { sms, email } = props.review.messages
  const parts: string[] = []
  if (sms > 0) parts.push(`${count(sms)} SMS`)
  if (email > 0) parts.push(email === 1 ? '1 email' : `${count(email)} emails`)
  if (parts.length < 2) return parts[0] ?? ''
  return `${count(sms + email)} messages: ${parts.join(' and ')}`
})
const count = (n: number) => n.toLocaleString('en')

function reload() {
  title.value?.focus() // The button that had the focus disappears.
  emit('reload')
}
</script>

<template>
  <section class="card" aria-labelledby="review-title" :aria-busy="checking || writing">
    <h2 id="review-title" ref="title" tabindex="-1">Before you approve</h2>
    <p role="status" data-test="review-status">{{ status }}</p>
    <button v-if="!review && !checking && !writing" type="button" class="button" @click="reload">Check again</button>
    <template v-if="review">
      <ul v-if="review.blockers.length > 0" data-test="blockers">
        <li v-for="blocker in review.blockers" :key="blocker" class="problem">{{ blocker }}</li>
      </ul>
      <p v-if="total" data-test="messages">This campaign would send {{ total }}.</p>
      <p v-if="review.confirm !== null" data-test="broad">
        More than half of all users match, so you will have to type the number of messages to approve it.
      </p>
      <template v-if="review.infos.length > 0">
        <h3>Good to know</h3>
        <ul data-test="infos">
          <li v-for="info in review.infos" :key="info.message">
            {{ info.message }}
            <RouterLink v-if="info.campaign_id !== null" :to="`/campaigns/${info.campaign_id}`">
              Open campaign {{ info.campaign_id }}
            </RouterLink>
          </li>
        </ul>
      </template>
      <p class="note">Only saved texts are checked.</p>
    </template>
  </section>
</template>

<style scoped>
section.card { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
h3 { margin: 0.75rem 0 0.25rem; font-size: 1rem; }
p { margin: 0 0 0.5rem; }
ul { margin: 0 0 0.5rem; padding-left: 1.25rem; }
li { overflow-wrap: anywhere; }
.note { margin: 0; font-size: 0.875rem; color: var(--muted); }
</style>
