<script setup lang="ts">
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Page not found')
</script>

<template>
  <h1>Page not found</h1>
  <p><RouterLink to="/">Go to the start page</RouterLink></p>
</template>
