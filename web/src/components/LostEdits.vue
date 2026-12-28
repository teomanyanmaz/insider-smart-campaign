<script setup lang="ts">
import type { TextField, Texts } from '../api/campaign'
import { readText } from '../campaign/text'

defineProps<{ texts: Texts; fields: TextField[] }>()
defineEmits<{ discard: [] }>()

const labels: Record<TextField, string> = {
  sms: 'Your SMS text',
  subject: 'Your subject',
  body: 'Your email text',
  first_name_fallback: 'Your replacement for a missing first name',
}
</script>

<template>
  <div role="alert" data-test="lost-edits">
    <p class="problem">
      This campaign was approved before your changes were saved, so they are not part of it. Copy what you want to keep.
    </p>
    <dl>
      <div v-for="field in fields" :key="field">
        <dt>{{ labels[field] }}</dt>
        <dd>{{ readText(texts, field) || '(empty)' }}</dd>
      </div>
    </dl>
    <button type="button" class="button" @click="$emit('discard')">Discard my changes</button>
  </div>
</template>

<style scoped>
div[role='alert'] { margin-top: 0.75rem; }
p { margin: 0; }
dl { display: grid; gap: 0.75rem; margin: 0.5rem 0 0.75rem; }
dt { font-size: 0.875rem; color: var(--muted); }
dd { margin: 0; padding: 0.75rem; white-space: pre-wrap; overflow-wrap: anywhere; background: var(--page); border-radius: 0.375rem; }
</style>
