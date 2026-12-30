<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Overview } from '../api/dashboard'

const props = defineProps<{ channels: Overview['channels'] }>()

const showTable = ref(false)
// The newest first, because that is what somebody looks for.
const table = computed(() => props.channels.sms.seconds.map((sms, i, all) => ({
  ago: all.length + 1 - i, sms, email: props.channels.email.seconds[i],
})).reverse())
</script>

<template>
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
</template>

<style scoped>
summary { cursor: pointer; font-size: 0.875rem; }
.scroll { max-height: 16rem; overflow: auto; }
table { width: 100%; margin-top: 0.5rem; border-collapse: collapse; font-size: 0.875rem; font-variant-numeric: tabular-nums; }
th, td { padding: 0.25rem 0.5rem; text-align: right; border-top: 1px solid var(--line); }
</style>
