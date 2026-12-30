<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Second } from '../api/dashboard'
import { count } from '../campaign/format'

const props = defineProps<{
  /** The oldest first. The newest one is 2 seconds old. */
  seconds: readonly Second[]
  limit: number
  /** What the graph is about, such as "SMS". */
  name: string
}>()

const WIDTH = 4 // Of one second, with the gap to the next one.
const HEIGHT = 100

// Always up to the limit, so that both channels can be compared. The rest keeps the line away from the edge.
const top = computed(() => Math.max(props.limit * 1.25, ...props.seconds.map(({ requests }) => requests)))
const y = (requests: number) => HEIGHT - (requests / top.value) * HEIGHT

const bars = computed(() => props.seconds.map(({ requests, failed }, i) => {
  const gap = failed > 0 && requests > failed ? 1 : 0 // Separates the two colours.
  return {
    x: i * WIDTH,
    // The failed ones are at the bottom, where a few of them can be compared.
    failed: { y: y(failed), height: HEIGHT - y(failed) },
    accepted: { y: y(requests), height: Math.max(0, y(failed) - y(requests) - gap) },
  }
}))

const pointed = ref<number | null>(null)
const requestsText = (requests: number, failed: number) =>
  `${requests === 1 ? '1 request' : `${count(requests)} requests`}, ${count(failed)} failed`
const lastMinute = computed(() => requestsText(
  props.seconds.reduce((sum, { requests }) => sum + requests, 0),
  props.seconds.reduce((sum, { failed }) => sum + failed, 0),
))
const readout = computed(() => {
  const second = pointed.value === null ? undefined : props.seconds[pointed.value]
  if (!second) return `Last minute: ${lastMinute.value}`
  return `${props.seconds.length + 1 - pointed.value!} seconds ago: ${requestsText(second.requests, second.failed)}`
})
</script>

<template>
  <figure>
    <svg
      :viewBox="`0 0 ${seconds.length * WIDTH} ${HEIGHT}`" preserveAspectRatio="none" role="img"
      :aria-label="`${name} requests per second. Last minute: ${lastMinute}`" @pointerleave="pointed = null"
    >
      <g v-for="(bar, i) in bars" :key="i" :class="{ pointed: pointed === i }" @pointerenter="pointed = i">
        <!-- The whole height reacts, because most bars are thin or short. -->
        <rect class="target" :x="bar.x" y="0" :width="WIDTH" :height="HEIGHT" />
        <rect class="accepted" :x="bar.x" :width="WIDTH - 1" v-bind="bar.accepted" />
        <rect class="failed" :x="bar.x" :width="WIDTH - 1" v-bind="bar.failed" />
      </g>
      <line class="limit" x1="0" :x2="seconds.length * WIDTH" :y1="y(limit)" :y2="y(limit)" />
    </svg>
    <span class="axis" aria-hidden="true">1 minute ago</span>
    <figcaption data-test="readout">{{ readout }}</figcaption>
    <span class="axis" aria-hidden="true">Now</span>
  </figure>
</template>

<style scoped>
/* The numbers are between the two ends of the axis. */
figure { display: grid; grid-template-columns: auto 1fr auto; gap: 0.25rem 0.75rem; align-items: baseline; margin: 0.25rem 0 0; font-size: 0.875rem; }
svg { display: block; grid-column: 1 / -1; width: 100%; height: 4rem; border-bottom: 1px solid var(--control); }
.target { fill: transparent; }
.pointed .target { fill: var(--line); }
.accepted { fill: var(--channel); }
.failed { fill: var(--failed); }
.limit { stroke: var(--muted); stroke-width: 1.5; stroke-dasharray: 6 4; vector-effect: non-scaling-stroke; pointer-events: none; }
.axis { font-size: 0.75rem; color: var(--muted); }
figcaption { text-align: center; font-variant-numeric: tabular-nums; }
</style>
