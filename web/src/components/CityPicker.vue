<script setup lang="ts">
import { computed, ref, useId, useTemplateRef, watch } from 'vue'

const props = defineProps<{ cities: string[] }>()
const chosen = defineModel<string[]>({ required: true })

const id = useId()
const search = ref('')
const searchInput = useTemplateRef<HTMLInputElement>('searchInput')
const list = useTemplateRef<HTMLElement>('list')
const open = ref(false)
watch(open, (isOpen) => {
  // The list could open below the window or behind the approval. Tests have no layout, so they can't scroll.
  if (isOpen && 'scrollIntoView' in HTMLElement.prototype) list.value?.scrollIntoView({ block: 'nearest' })
}, { flush: 'post' })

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
  close()
}

/** Closes the list when the focus leaves it, but not when it moves between the search and a city. */
function focusLeft(event: FocusEvent) {
  const area = event.currentTarget as HTMLElement
  open.value = event.relatedTarget instanceof Node && area.contains(event.relatedTarget)
}

/** The focus goes to the search first, because a city in a closed list can't have it. That opens the list. */
function close() {
  searchInput.value?.focus()
  open.value = false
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
    <div class="search" @focusin="open = true" @focusout="focusLeft" @keydown.esc="close">
      <input
        :id="`${id}-search`" ref="searchInput" v-model="search" class="input" type="search" autocomplete="off"
        placeholder="Type or choose…" @input="open = true" @click="open = true"
      >
      <!-- Pressing the mouse here keeps the focus. Otherwise the list would close before the click counts. -->
      <fieldset ref="list" :class="['list', { open }]" @mousedown.prevent>
        <legend class="visually-hidden">Cities</legend>
        <label v-for="city in found" :key="city" class="city">
          <input v-model="chosen" type="checkbox" :value="city">
          {{ city }}
        </label>
        <p v-if="found.length === 0">No city matches “{{ search }}”.</p>
      </fieldset>
    </div>
  </div>
</template>

<style scoped>
.picker { flex: 1 1 100%; }
.search { position: relative; }
.input { width: 16rem; }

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
  background: var(--sand);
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

/* Over the page and not in it. Otherwise closing it would move the button that somebody is about to click. */
.list {
  position: absolute;
  z-index: 1;
  display: none;
  grid-template-columns: repeat(auto-fill, minmax(9.5rem, 1fr));
  gap: 0 1rem;
  width: min(100%, 36rem);
  max-height: 14rem;
  margin: 0.25rem 0 0;
  padding: 0.5rem 0.75rem;
  overflow-y: auto;
  background: var(--card);
  border: 1px solid var(--control);
  border-radius: 0.5rem;
  box-shadow: 0 0.5rem 1.5rem rgb(31 46 41 / 0.18);
}
.list.open { display: grid; }
.list p { grid-column: 1 / -1; margin: 0; color: var(--muted); }
.city { padding: 0.125rem 0; }
</style>
