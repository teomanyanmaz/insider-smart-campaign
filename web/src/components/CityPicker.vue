<script setup lang="ts">
import { computed, ref, useId, useTemplateRef } from 'vue'

const props = defineProps<{ cities: string[] }>()
const chosen = defineModel<string[]>({ required: true })

const id = useId()
const search = ref('')
const searchInput = useTemplateRef<HTMLInputElement>('searchInput')

const found = computed(() => {
  const wanted = simplify(search.value.trim())
  return props.cities.filter((city) => simplify(city).includes(wanted))
})

/** Makes "İstanbul", "ISTANBUL" and "istanbul" equal, and "Şanlıurfa" equal to "sanliurfa". */
function simplify(text: string): string {
  return text.normalize('NFD').replace(/\p{M}/gu, '').toLowerCase().replaceAll('ı', 'i')
}

function remove(city: string) {
  chosen.value = chosen.value.filter((c) => c !== city)
  // The button that had the focus is gone.
  searchInput.value?.focus()
}
</script>

<template>
  <div class="picker">
    <ul v-if="chosen.length > 0" class="chosen" aria-label="Chosen cities">
      <li v-for="city in chosen" :key="city">
        {{ city }}
        <button type="button" :aria-label="`Remove ${city}`" @click="remove(city)">×</button>
      </li>
    </ul>
    <label :for="`${id}-search`">Search cities</label>
    <input
      :id="`${id}-search`" ref="searchInput" v-model="search" class="input" type="search" autocomplete="off"
    >
    <fieldset class="list">
      <legend class="visually-hidden">Cities</legend>
      <label v-for="city in found" :key="city" class="city">
        <input v-model="chosen" type="checkbox" :value="city">
        {{ city }}
      </label>
      <p v-if="found.length === 0">No city matches “{{ search }}”.</p>
    </fieldset>
  </div>
</template>

<style scoped>
.picker { flex: 1 1 100%; }

.chosen {
  display: flex;
  flex-wrap: wrap;
  gap: 0.375rem;
  margin: 0 0 0.75rem;
  padding: 0;
  list-style: none;
}
.chosen li {
  padding: 0.125rem 0.25rem 0.125rem 0.75rem;
  background: var(--page);
  border: 1px solid var(--line);
  border-radius: 1rem;
}
.chosen button {
  width: 1.5rem;
  height: 1.5rem;
  padding: 0;
  font: inherit;
  color: var(--muted);
  background: none;
  border: 0;
  cursor: pointer;
}
.chosen button:hover { color: var(--text); }

.list {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(10rem, 1fr));
  gap: 0 1rem;
  max-height: 11rem;
  margin: 0.5rem 0 0;
  padding: 0.5rem 0.75rem;
  overflow-y: auto;
  border: 1px solid var(--line);
  border-radius: 0.25rem;
}
.list p { grid-column: 1 / -1; margin: 0; color: var(--muted); }
.city { padding: 0.125rem 0; }
</style>
