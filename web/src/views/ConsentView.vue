<script setup lang="ts">
import { computed } from 'vue'
import { followOverview } from '../api/dashboard'
import ConsentList from '../components/ConsentList.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Consent')
const { latest: overview, lost } = followOverview()
// Unknown without a connection, because the old number may be wrong by now.
const sending = computed(() => (overview.value && !lost.value ? overview.value.sending.length > 0 : undefined))
</script>

<template>
  <ConsentList :sending="sending" />
</template>
