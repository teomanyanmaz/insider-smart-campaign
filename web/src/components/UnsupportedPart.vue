<script setup lang="ts">
import type { Unsupported } from '../api/campaign'

defineProps<{ part: Unsupported }>()
</script>

<template>
  <li>
    <p class="words">“{{ part.text }}”</p>
    <p>{{ part.explanation }}</p>
    <slot />
  </li>
</template>

<style scoped>
li { padding: 0.75rem 0; border-top: 1px solid var(--line); }
p { margin: 0; }
.words { font-weight: 600; overflow-wrap: anywhere; }
</style>
