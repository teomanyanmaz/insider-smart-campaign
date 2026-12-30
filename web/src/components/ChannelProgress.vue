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
progress { display: block; width: 100%; height: 0.75rem; margin: 0.25rem 0 0.5rem; accent-color: var(--channel); }
</style>
