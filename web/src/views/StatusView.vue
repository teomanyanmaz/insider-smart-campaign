<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { fetchHealth, type Health, type State } from '../api/health'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'System status')
const REFRESH_MS = 5000
const labels: Record<State, string> = {
  ok: 'Working',
  unavailable: 'Unavailable',
  unknown: 'Unknown',
}

const health = ref<Health>()
let timer: ReturnType<typeof setTimeout> | undefined
let active = true

async function refresh() {
  const result = await fetchHealth()
  if (!active) return
  health.value = result
  timer = setTimeout(refresh, REFRESH_MS)
}

onMounted(refresh)
onUnmounted(() => {
  active = false
  clearTimeout(timer)
})
</script>

<template>
  <h1>System status</h1>
  <p v-if="!health" role="status">Checking…</p>
  <dl v-else class="sheet status-list">
    <div>
      <dt>API</dt>
      <dd data-test="api" :class="['badge', health.api]">{{ labels[health.api] }}</dd>
    </div>
    <div>
      <dt>Database</dt>
      <dd data-test="database" :class="['badge', health.database]">{{ labels[health.database] }}</dd>
    </div>
  </dl>
</template>
