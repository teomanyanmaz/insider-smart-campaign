<script setup lang="ts">
import { computed, ref } from 'vue'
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

const showTable = ref(false)
// The newest first, because that is what somebody looks for.
const table = computed(() => props.overview.channels.sms.seconds.map((sms, i, all) => ({
  ago: all.length + 1 - i, sms, email: props.overview.channels.email.seconds[i],
})).reverse())
</script>

<template>
  <div>
    <div class="channels">
      <div v-for="channel in channels" :key="channel" :class="['channel', `channel-${channel}`]">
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
    <p v-else class="legend note">
      Requests per second:
      <span><i class="key sms" /><i class="key email" /> Accepted</span>
      <span><i class="key failed" /> Failed</span>
    </p>
    <!-- Also when it is quiet, so that an open table doesn't close by itself. -->
    <details @toggle="showTable = ($event.target as HTMLDetailsElement).open">
      <summary>Show the graphs as a table</summary>
      <div v-if="showTable" class="scroll" tabindex="0" role="region" aria-label="Requests per second as a table">
        <table>
          <thead>
            <tr><th scope="col">Seconds ago</th><th scope="col">SMS</th><th scope="col">SMS failed</th><th scope="col">Email</th><th scope="col">Email failed</th></tr>
          </thead>
          <tbody>
            <tr v-for="row in table" :key="row.ago">
              <th scope="row">{{ row.ago }}</th>
              <td>{{ row.sms.requests }}</td><td>{{ row.sms.failed }}</td>
              <td>{{ row.email?.requests }}</td><td>{{ row.email?.failed }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </details>
  </div>
</template>

<style scoped>
.channels { display: grid; grid-template-columns: repeat(auto-fit, minmax(16rem, 1fr)); gap: 1.25rem 2rem; margin: 0.75rem 0; }
.channel { min-width: 0; }
dl { margin: 0; }
dt { font-weight: 600; }
dd { margin: 0; }
.rate { font-size: 2rem; font-weight: 650; line-height: 1.2; }
.numbers { display: flex; align-items: flex-start; justify-content: space-between; gap: 0.75rem; }
dl { flex: none; }
.legend { display: flex; flex-wrap: wrap; gap: 0.25rem 1rem; margin: 0 0 0.5rem; }
.key { display: inline-block; width: 0.625rem; height: 0.625rem; }
.key.sms { background: var(--sms); }
.key.email { background: var(--email); }
.key.failed { background: var(--failed); }
summary { cursor: pointer; font-size: 0.875rem; }
.scroll { max-height: 16rem; overflow: auto; }
table { width: 100%; margin-top: 0.5rem; border-collapse: collapse; font-size: 0.875rem; font-variant-numeric: tabular-nums; }
th, td { padding: 0.25rem 0.5rem; text-align: right; border-top: 1px solid var(--line); }
</style>
