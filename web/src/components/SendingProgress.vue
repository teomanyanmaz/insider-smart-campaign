<script setup lang="ts">
import { computed, watch } from 'vue'
import type { MessageStatus } from '../api/campaign'
import { followProgress, total, type Counts } from '../api/dashboard'
import { count, duration, messageStatuses } from '../campaign/format'
import ChannelProgress from './ChannelProgress.vue'

const props = defineProps<{ campaignId: number }>()
const emit = defineEmits<{ finished: [] }>()

const { latest: progress, lost } = followProgress(props.campaignId)
watch(() => progress.value?.finished, (now) => { if (now) emit('finished') })

const status = computed(() => {
  if (!progress.value) return lost.value ? 'The progress could not be loaded. Trying again…' : 'Loading the progress…'
  if (lost.value) return 'The connection was lost, so these numbers are old. Trying again…'
  return progress.value.finished ? 'Sending is finished.' : 'The messages are being sent.'
})

const others = Object.keys(messageStatuses).filter((name) => name !== 'sent') as MessageStatus[]

function describe(counts: Counts) {
  return {
    counts,
    others: others.filter((name) => counts[name] > 0).map((name) => ({ name: messageStatuses[name].name, count: count(counts[name]) })),
    time: counts.took_ms === null ? '' :
      `Took ${duration(counts.took_ms)}${counts.average === null ? '' : `, on average ${count(counts.average)} per second`}.`,
  }
}

const channels = computed(() => {
  const { value } = progress
  if (!value) return []
  return (['sms', 'email'] as const)
    .map((channel) => ({ channel, ...describe(value[channel]) }))
    .filter(({ counts }) => total(counts) > 0)
})
</script>

<template>
  <section class="card" aria-labelledby="sending-title">
    <h2 id="sending-title">Sending</h2>
    <p role="status" data-test="sending-status">{{ status }}</p>
    <div class="channels">
      <div v-for="item in channels" :key="item.channel" :class="{ old: lost }" data-test="sending-channel">
        <ChannelProgress :channel="item.channel" :counts="item.counts" />
        <dl v-if="item.others.length > 0">
          <div v-for="other in item.others" :key="other.name"><dt>{{ other.name }}</dt><dd>{{ other.count }}</dd></div>
        </dl>
        <p v-if="item.time" class="note">{{ item.time }}</p>
      </div>
    </div>
  </section>
</template>

<style scoped>
p { margin: 0; }
.channels { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 18rem), 1fr)); gap: 0.75rem 2.25rem; margin-top: 0.5rem; }
.old { opacity: 0.45; }
dl { display: flex; flex-wrap: wrap; gap: 0.25rem 1.25rem; margin: 0; font-size: 0.875rem; font-variant-numeric: tabular-nums; }
dl > div { display: flex; gap: 0.375rem; }
dt { color: var(--muted); }
dd { margin: 0; font-weight: 600; }
</style>
