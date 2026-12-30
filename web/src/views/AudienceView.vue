<script setup lang="ts">
import { useTemplateRef } from 'vue'
import { previewAudience } from '../api/segment'
import RuleEditor from '../components/RuleEditor.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Audience')
const title = useTemplateRef<HTMLHeadingElement>('title')
</script>

<template>
  <h1 ref="title" tabindex="-1">Audience</h1>
  <RuleEditor :preview="previewAudience" @reload="title?.focus()" />
</template>
