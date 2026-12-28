<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { setChannels, type Campaign, type Channel } from '../api/campaign'

const props = defineProps<{
  campaign: Campaign
  /** True while the texts are written or saved, because both change the campaign. */
  locked: boolean
}>()
const emit = defineEmits<{ changed: [campaign: Campaign]; reload: []; failed: []; saving: [now: boolean] }>()

const options: { channel: Channel; label: string }[] = [
  { channel: 'sms', label: 'SMS' },
  { channel: 'email', label: 'Email' },
]
const saving = ref(false)
watch(saving, (now) => emit('saving', now))
const problem = ref('')
const page = new AbortController()

async function toggle(channel: Channel) {
  if (saving.value || props.locked) return
  const { id, version, channels } = props.campaign
  const chosen = channels.includes(channel) ? channels.filter((c) => c !== channel) : [...channels, channel]
  if (chosen.length === 0) {
    problem.value = 'A campaign needs at least one channel. Choose the other one first.'
    return
  }
  saving.value = true
  problem.value = ''
  const answer = await setChannels(id, version, chosen, page.signal)
  if (page.signal.aborted) return
  saving.value = false
  switch (answer.status) {
    case 'ok':
      emit('changed', answer.campaign)
      break
    case 'changed':
      problem.value = 'The campaign was changed in the meantime, so this choice was not saved. Check the channels, then choose again.'
      emit('reload')
      break
    case 'approved':
      problem.value = 'This campaign is already approved, so this choice was not saved.'
      emit('reload')
      break
    case 'failed':
      problem.value = answer.message
      emit('failed')
  }
}

onUnmounted(() => page.abort())
</script>

<template>
  <fieldset :aria-busy="saving">
    <legend>Send as</legend>
    <!-- Shows what is saved: the click only asks, and the answer moves the tick. -->
    <label v-for="{ channel, label } in options" :key="channel">
      <input
        type="checkbox" :checked="campaign.channels.includes(channel)" :aria-disabled="saving || locked"
        @click.prevent="toggle(channel)"
      >
      {{ label }}
    </label>
    <p v-if="problem" class="problem" role="alert">{{ problem }}</p>
  </fieldset>
</template>

<style scoped>
fieldset { display: flex; flex-wrap: wrap; gap: 0.25rem 1.25rem; margin: 0; padding: 0; border: 0; }
legend { padding: 0; font-size: 0.875rem; color: var(--muted); }
label { font-size: 1rem; }
p { width: 100%; margin: 0; }
</style>
