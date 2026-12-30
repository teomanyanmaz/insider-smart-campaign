<script setup lang="ts">
import { computed } from 'vue'
import { followOverview } from '../api/dashboard'
import ConsentList from '../components/ConsentList.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Consent')
const { latest: overview } = followOverview()
const sending = computed(() => overview.value && overview.value.sending.length > 0)
</script>

<template>
  <ConsentList :sending="sending" />
</template>
