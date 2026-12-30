<script setup lang="ts">
import { computed } from 'vue'
import type { Overview } from '../api/dashboard'
import { channelNames, count } from '../campaign/format'
import RequestGraph from './RequestGraph.vue'

const props = defineProps<{ overview: Overview }>()
const channels = ['sms', 'email'] as const

/** Rounded up, so that it never says 0 while the channel is still paused. */
function pause(ms: number): string {
  const seconds = Math.ceil(ms / 1000)
  return seconds === 1 ? '1 more second' : `${count(seconds)} more seconds`
}

/** Nothing happened in the last minute, so the graphs would be empty. */
const quiet = computed(() => channels.every((channel) =>
  // The rate is a bit newer than the graph.
  props.overview.per_second[channel] === 0 &&
  props.overview.channels[channel].seconds.every(({ requests }) => requests === 0)))
</script>

<template>
  <div>
    <div class="channels">
      <div v-for="channel in channels" :key="channel" :class="`channel-${channel}`">
        <!-- Next to each other, so that a short pause doesn't move the graph. -->
        <div class="numbers">
          <dl :data-test="`rate-${channel}`">
            <dt class="channel-name">{{ channelNames[channel] }}</dt>
            <dd><span class="rate">{{ count(overview.per_second[channel]) }}</span> per second</dd>
            <dd class="note">Limit {{ count(overview.limit) }}</dd>
          </dl>
          <p v-if="overview.channels[channel].paused_ms > 0" class="badge unavailable" :data-test="`pause-${channel}`">
            Paused by the provider for {{ pause(overview.channels[channel].paused_ms) }}
          </p>
        </div>
        <RequestGraph
          v-if="!quiet" :seconds="overview.channels[channel].seconds" :limit="overview.limit" :name="channelNames[channel]"
          :data-test="`graph-${channel}`"
        />
      </div>
    </div>
    <p v-if="quiet" class="note" data-test="quiet">There were no requests in the last minute.</p>
    <p v-else class="note"><i class="key" />Failed requests, which count toward the limit (dashed line) too</p>
  </div>
</template>

<style scoped>
.channels { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 18rem), 1fr)); gap: 1rem 2.25rem; }
.channels > * { min-width: 0; }
.numbers { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0 0.75rem; min-height: 2rem; }
dl { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 0.75rem; margin: 0; }
dt { font-weight: 600; }
dd { margin: 0; }
.rate { font-size: 1.375rem; font-weight: 650; font-variant-numeric: tabular-nums; }
p.note { margin: 0.5rem 0 0; }
.key { display: inline-block; width: 0.625rem; height: 0.625rem; margin-right: 0.375rem; background: var(--failed); }
</style>
