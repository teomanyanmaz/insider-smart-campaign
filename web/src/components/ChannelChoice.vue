<script lang="ts">
/** The channel is the one that was clicked, so that the message can be shown there. */
export type ChannelProblem = { channel: Channel; message: string }
</script>

<script setup lang="ts">
import { onUnmounted, ref, watch } from 'vue'
import { setChannels, type Campaign, type Channel } from '../api/campaign'

const props = defineProps<{
  campaign: Campaign
  channel: Channel
  /** True while the texts are written or saved, or the other channel is, because all of these change the campaign. */
  locked: boolean
}>()
const emit = defineEmits<{ changed: [campaign: Campaign]; reload: []; failed: []; saving: [now: boolean] }>()
/** Why the last choice was not saved. Both channels share it, because each can fix what the other one says. */
const problem = defineModel<ChannelProblem | undefined>('problem', { required: true })

const labels: Record<Channel, string> = { sms: 'Send SMS', email: 'Send email' }
const saving = ref(false)
watch(saving, (now) => emit('saving', now))
const page = new AbortController()

async function toggle() {
  if (saving.value || props.locked) return
  const { id, version, channels } = props.campaign
  const { channel } = props
  const chosen = channels.includes(channel) ? channels.filter((c) => c !== channel) : [...channels, channel]
  const refuse = (message: string) => { problem.value = { channel, message } }
  if (chosen.length === 0) {
    refuse('A campaign needs at least one channel. Choose the other one first.')
    return
  }
  saving.value = true
  problem.value = undefined
  const answer = await setChannels(id, version, chosen, page.signal)
  if (page.signal.aborted) return
  saving.value = false
  switch (answer.status) {
    case 'ok':
      emit('changed', answer.campaign)
      break
    case 'changed':
      refuse('The campaign was changed in the meantime, so this choice was not saved. Check the channels, then choose again.')
      emit('reload')
      break
    case 'approved':
      refuse('This campaign is already approved, so this choice was not saved.')
      emit('reload')
      break
    case 'failed':
      refuse(answer.message)
      emit('failed')
  }
}

onUnmounted(() => page.abort())
</script>

<template>
  <fieldset :aria-busy="saving">
    <legend class="visually-hidden">Send as</legend>
    <!-- Shows what is saved: the click only asks, and the answer moves the tick. -->
    <label>
      <input
        type="checkbox" :checked="campaign.channels.includes(channel)" :aria-disabled="saving || locked"
        @click.prevent="toggle"
      >
      {{ labels[channel] }}
    </label>
  </fieldset>
</template>

<style scoped>
fieldset { margin: 0; padding: 0; border: 0; }
label { font-size: 1rem; }
</style>
