<script setup lang="ts">
import { computed, useId } from 'vue'
import type { Channel } from '../api/campaign'
import { total, type Counts } from '../api/dashboard'
import { channelNames, count } from '../campaign/format'

const props = defineProps<{ channel: Channel; counts: Counts }>()
const id = useId()
const all = computed(() => total(props.counts))
</script>

<template>
  <div :class="`channel-${channel}`">
    <div class="line">
      <label :for="id">{{ channelNames[channel] }}</label>
      <span>{{ count(counts.sent) }} of {{ count(all) }} sent</span>
    </div>
    <progress :id="id" :value="all - counts.queued" :max="all" />
  </div>
</template>

<style scoped>
.line { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0.25rem 0.75rem; font-variant-numeric: tabular-nums; }
label { font-size: inherit; font-weight: 600; }
progress { display: block; width: 100%; height: 0.625rem; margin: 0.25rem 0 0.5rem; overflow: hidden; appearance: none; background: var(--sand); border: 0; border-radius: 1rem; }
/* The browsers don't share one name for the two parts of the bar. */
progress::-webkit-progress-bar { background: var(--sand); }
progress::-webkit-progress-value { background: var(--channel); }
progress::-moz-progress-bar { background: var(--channel); }
</style>
