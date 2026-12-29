<script setup lang="ts">
import { computed } from 'vue'
import type { MessageStatus } from '../api/campaign'
import type { Overview, RequestResult } from '../api/dashboard'
import { count, messageStatuses, requestResults } from '../campaign/format'

const props = defineProps<{ channels: Overview['channels'] }>()

const messages = computed(() => {
  const { sms, email } = props.channels
  const rows = (Object.keys(messageStatuses) as MessageStatus[]).map((status) => (
    { name: messageStatuses[status].name, sms: sms.messages[status], email: email.messages[status], part: false }
  ))
  // Right after the queued ones, because it is a part of them.
  rows.splice(1, 0, { name: 'of these, waiting for a retry', sms: sms.retrying, email: email.retrying, part: true })
  return rows
})
const requests = computed(() => {
  const { sms, email } = props.channels
  return (Object.keys(requestResults) as RequestResult[])
    .map((result) => ({ name: requestResults[result], sms: sms.requests[result], email: email.requests[result], part: false }))
})
const tables = computed(() => [
  { title: 'Messages', rows: messages.value },
  { title: 'Requests to the provider', rows: requests.value },
])
</script>

<template>
  <div class="tables">
    <table v-for="{ title, rows } in tables" :key="title" :data-test="title">
      <caption>{{ title }}</caption>
      <thead>
        <tr><td /><th scope="col">SMS</th><th scope="col">Email</th></tr>
      </thead>
      <tbody>
        <tr v-for="row in rows" :key="row.name" :class="{ part: row.part }">
          <th scope="row">{{ row.name }}</th>
          <td>{{ count(row.sms) }}</td>
          <td>{{ count(row.email) }}</td>
        </tr>
      </tbody>
    </table>
  </div>
</template>

<style scoped>
.tables { display: grid; grid-template-columns: repeat(auto-fit, minmax(16rem, 1fr)); gap: 1rem 2rem; align-items: start; }
table { width: 100%; border-collapse: collapse; font-size: 0.875rem; }
caption { padding-bottom: 0.25rem; font-weight: 600; text-align: left; }
th, td { padding: 0.25rem 0 0.25rem 0.75rem; text-align: right; font-weight: 400; }
thead th { color: var(--muted); }
tbody th { padding-left: 0; text-align: left; }
tbody tr { border-top: 1px solid var(--line); }
tbody tr.part { border-top: 0; color: var(--muted); }
.part th { padding-left: 1rem; }
td { font-variant-numeric: tabular-nums; }
</style>
