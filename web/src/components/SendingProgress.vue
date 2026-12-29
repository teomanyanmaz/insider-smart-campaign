<script setup lang="ts">
import { computed, watch } from 'vue'
import type { MessageStatus } from '../api/campaign'
import { followProgress, total, type Counts } from '../api/dashboard'
import { channelNames, count, duration, messageStatuses } from '../campaign/format'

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
  const all = total(counts)
  return {
    all,
    done: all - counts.queued,
    sent: `${count(counts.sent)} of ${count(all)} sent`,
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
    .filter(({ all }) => all > 0)
})
</script>

<template>
  <section class="card" aria-labelledby="sending-title">
    <h2 id="sending-title">Sending</h2>
    <p role="status" data-test="sending-status">{{ status }}</p>
    <div v-for="item in channels" :key="item.channel" :class="['channel', { old: lost }]" data-test="sending-channel">
      <div class="line">
        <label :for="`sending-${item.channel}`">{{ channelNames[item.channel] }}</label>
        <span>{{ item.sent }}</span>
      </div>
      <progress :id="`sending-${item.channel}`" :value="item.done" :max="item.all" />
      <dl v-if="item.others.length > 0">
        <div v-for="other in item.others" :key="other.name"><dt>{{ other.name }}</dt><dd>{{ other.count }}</dd></div>
      </dl>
      <p v-if="item.time" class="note">{{ item.time }}</p>
    </div>
  </section>
</template>

<style scoped>
section.card { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
p { margin: 0; }
.channel { margin-top: 1rem; }
.old { opacity: 0.45; }
.line { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0.25rem 0.75rem; font-variant-numeric: tabular-nums; }
.line label { font-size: inherit; font-weight: 600; }
progress { display: block; width: 100%; height: 0.5rem; margin: 0.25rem 0 0.5rem; accent-color: var(--accent); }
dl { display: flex; flex-wrap: wrap; gap: 0.25rem 1.25rem; margin: 0; font-size: 0.875rem; font-variant-numeric: tabular-nums; }
dl > div { display: flex; gap: 0.375rem; }
dt { color: var(--muted); }
dd { margin: 0; font-weight: 600; }
.note { font-size: 0.875rem; color: var(--muted); }
</style>
