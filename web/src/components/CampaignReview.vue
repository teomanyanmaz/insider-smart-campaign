<script setup lang="ts">
import { computed, useTemplateRef } from 'vue'
import type { Review } from '../api/campaign'
import { count, countMessages } from '../campaign/format'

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
  const { blockers: { length }, infos } = props.review
  if (length === 0) {
    if (infos.length === 0) return 'Nothing blocks the approval.'
    return `Nothing blocks the approval, but there ${infos.length === 1 ? 'is 1 thing' : `are ${count(infos.length)} things`} to know.`
  }
  return length === 1 ? '1 thing blocks the approval.' : `${count(length)} things block the approval.`
})

const total = computed(() => (props.review ? countMessages(props.review.messages) : ''))

function reload() {
  title.value?.focus() // The button that had the focus disappears.
  emit('reload')
}
</script>

<template>
  <section class="card" aria-labelledby="review-title" :aria-busy="checking || writing">
    <!-- Focusable, because a long list has nothing else to scroll it from the keyboard. -->
    <div class="review" tabindex="0" role="group" aria-labelledby="review-title">
      <h2 id="review-title" ref="title" tabindex="-1">Before you approve</h2>
      <p v-if="total" class="total" data-test="messages">Sends {{ total }}</p>
      <p role="status" data-test="review-status">{{ status }}</p>
      <p v-if="review" class="note">Only saved texts are checked.</p>
      <button v-if="!review && !checking && !writing" type="button" class="button" @click="reload">Check again</button>
      <template v-if="review">
        <ul v-if="review.blockers.length > 0" data-test="blockers">
          <li v-for="blocker in review.blockers" :key="blocker" class="problem">{{ blocker }}</li>
        </ul>
        <p v-if="review.confirm !== null" class="broad" data-test="broad">
          More than half of all users match, so you have to type the number of messages to approve it.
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
      </template>
    </div>
    <slot />
  </section>
</template>

<style scoped>
section { display: grid; gap: 1rem 2rem; border-color: var(--accent); }
.review { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0.125rem 1rem; }
h2, h3, ul, .broad { flex-basis: 100%; }
h2 { margin: 0; font-size: 0.875rem; color: var(--muted); }
h3 { margin: 0.25rem 0 0; font-size: 0.875rem; }
p { margin: 0; }
.total { font-size: 1.1875rem; font-weight: 650; }
ul { margin: 0; padding-left: 1.25rem; }
li { overflow-wrap: anywhere; }

/* In view next to a long draft. It has room for the usual warnings, and only a very long list scrolls. */
@media (min-width: 70rem) and (min-height: 40rem) {
  section {
    position: sticky;
    bottom: 1rem;
    z-index: 2; /* Above the open list of cities. */
    grid-template-columns: minmax(0, 1fr) fit-content(45%);
    align-items: center;
    padding-block: 0.875rem;
    box-shadow: 0 0.5rem 1.5rem rgb(31 46 41 / 0.18);
  }
  .review { max-height: 35vh; overflow-y: auto; }
}
</style>

<style>
/* What gets the focus or is being typed in stays above the sticky part. */
@media (min-width: 70rem) and (min-height: 40rem) {
  html:has(#review-title) { scroll-padding-bottom: calc(35vh + 4rem); }
}
</style>
