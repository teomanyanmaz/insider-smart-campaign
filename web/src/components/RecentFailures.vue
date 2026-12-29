<script setup lang="ts">
import type { MessageStatus } from '../api/campaign'
import type { Failure } from '../api/dashboard'
import { channelNames, messageStatuses, requestResults, turkishClock } from '../campaign/format'

defineProps<{ failures: readonly Failure[] }>()

const now = (status: MessageStatus) =>
  status === 'queued' ? { name: 'Will be tried again', look: 'active' } : messageStatuses[status]
</script>

<template>
  <p v-if="failures.length === 0" data-test="no-failures">No failures so far, apart from requests that were too many for the provider.</p>
  <div v-else>
    <ul>
      <li v-for="failure in failures" :key="failure.id" data-test="failure">
        <span>
          <strong>{{ requestResults[failure.reason] }}</strong>
          <span class="note">
            {{ turkishClock(failure.at) }} · {{ channelNames[failure.channel] }} to {{ failure.address }} ·
            <RouterLink :to="`/campaigns/${failure.campaign_id}`">Campaign {{ failure.campaign_id }}</RouterLink>
          </span>
        </span>
        <span :class="['badge', now(failure.status).look]">{{ now(failure.status).name }}</span>
      </li>
    </ul>
    <p class="note">The label shows what became of the message. Times are Turkish time.</p>
  </div>
</template>

<style scoped>
p { margin: 0.5rem 0 0; }
.note { font-size: 0.875rem; color: var(--muted); }
ul { margin: 0; padding: 0; list-style: none; }
li { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 0.25rem 0.75rem; padding: 0.5rem 0; border-top: 1px solid var(--line); }
strong { display: block; font-weight: 600; }
.note { overflow-wrap: anywhere; }
</style>
