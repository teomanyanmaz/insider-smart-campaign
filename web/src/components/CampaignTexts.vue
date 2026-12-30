<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate } from 'vue-router'
import {
  openCampaign, saveTexts, writeTexts,
  type Campaign, type Channel, type OpenedCampaign, type TextField, type TextProblem, type Texts,
} from '../api/campaign'
import {
  cleanLine, cleanTexts, fill, hasText, lostEdits, MAX_SMS_LENGTH, MAX_SUBJECT_LENGTH, nameIn, readText, sameTexts,
  VARIABLE, withText,
} from '../campaign/text'
import { vInView } from '../scroll'
import CampaignTextField from './CampaignTextField.vue'
import ChannelChoice, { type ChannelProblem } from './ChannelChoice.vue'
import LostEdits from './LostEdits.vue'

type TextsState = 'writing' | 'saving' | 'unsaved'

const props = defineProps<{
  campaign: Campaign
  /** Measured with everyone's name. Undefined while they don't fit the saved texts. */
  lengths?: OpenedCampaign['lengths']
  /** True when the newest lengths and counts could not be loaded. */
  measuringFailed: boolean
  /** Write the missing texts right away, because the draft was just created. */
  writeNow: boolean
  /** The AI has to wait, because it writes for the saved audience. */
  changingAudience: boolean
}>()
const emit = defineEmits<{
  changed: [campaign: Campaign | OpenedCampaign]
  reload: []
  /** A save failed, or only its answer got lost. */
  failed: []
  /** What the campaign can't be approved with. Undefined when everything is saved. */
  state: [now: TextsState | undefined]
}>()
const title = useTemplateRef<HTMLHeadingElement>('title')
const page = new AbortController()

const approved = computed(() => props.campaign.status === 'approved')

// Another tab can approve the campaign while the AI is writing here.
const writer = new AbortController()
watch(approved, (now) => { if (now) writer.abort() })

// The fields show what the AI is writing, else the marketer's edits, else what is saved. An
// approved campaign always shows what is saved, and edits that came too late are listed apart.
const streamed = ref<Texts>()
const edited = ref<{ texts: Texts; from: Texts; version: number }>()
const lost = computed(() =>
  approved.value && edited.value ? lostEdits(edited.value.texts, edited.value.from, props.campaign.texts) : [],
)
// Edits that were undone don't count. Otherwise they would hide newer texts.
const edits = computed(() => {
  if (!edited.value || sameTexts(edited.value.texts, edited.value.from)) return undefined
  return approved.value && lost.value.length === 0 ? undefined : edited.value
})
const unsaved = computed(() => edits.value !== undefined)
const texts = computed(() =>
  approved.value ? props.campaign.texts : (streamed.value ?? edits.value?.texts ?? props.campaign.texts),
)

const writing = computed(() => streamed.value !== undefined && !approved.value)
const saving = ref(false)
const savingChannels = ref(false)
const channelProblem = ref<ChannelProblem>()
const busy = computed(() => writing.value || saving.value)
const locked = computed(() => busy.value || approved.value)
const state = computed(() => {
  if (writing.value) return 'writing'
  if (saving.value || savingChannels.value) return 'saving'
  return unsaved.value ? 'unsaved' : undefined
})
watch(state, (now) => emit('state', now))
const conflict = ref(false)
const problem = ref('')
const news = ref('')

const status = computed(() => {
  if (writing.value) return 'The AI is writing. You can edit the texts when it has finished.'
  if (saving.value) return 'Saving…'
  if (unsaved.value) return 'You have unsaved changes.'
  return news.value
})

function edit(field: TextField, value: string) {
  if (locked.value) return
  const { texts: saved, version } = props.campaign
  const current = edits.value ?? { texts: saved, from: saved, version }
  edited.value = { ...current, texts: withText(current.texts, field, value) }
  news.value = ''
}

// A failed save may have worked when only its answer got lost.
let maybeSaved: Texts | undefined

async function save() {
  if (!edits.value || locked.value) return
  const { texts: mine, from, version } = edits.value
  const { id } = props.campaign
  saving.value = true
  conflict.value = false
  problem.value = ''
  // A newer version is only safe to use when it has the texts these edits started from, or
  // ones saved here. Otherwise saving would overwrite what somebody wrote in another tab.
  const usable = ({ texts: saved }: Campaign) =>
    sameTexts(saved, from) || (maybeSaved !== undefined && sameTexts(saved, maybeSaved))
  let answer = await saveTexts(id, usable(props.campaign) ? props.campaign.version : version, mine, page.signal)
  if (page.signal.aborted) return
  if (answer.status === 'changed') {
    const latest = await openCampaign(String(id), page.signal)
    if (page.signal.aborted) return
    if (latest.status === 'ok') {
      emit('changed', latest.campaign)
      if (latest.campaign.status === 'approved') {
        saving.value = false
        return // The page now shows the approved campaign, with these edits next to it.
      }
      // Only something else changed, such as the channels.
      if (usable(latest.campaign)) answer = await saveTexts(id, latest.campaign.version, mine, page.signal)
      if (page.signal.aborted) return
    } else {
      // Nobody knows yet whether the texts were changed, so this must not blame another tab.
      answer = { status: 'failed', message: 'Your changes could not be saved. Try again.' }
    }
  }
  saving.value = false
  switch (answer.status) {
    case 'ok':
      emit('changed', answer.campaign)
      edited.value = undefined
      maybeSaved = undefined
      news.value = 'Saved.'
      break
    case 'changed':
      conflict.value = true
      break
    case 'approved':
      // Only visible when the approved campaign can't be loaded.
      problem.value = 'This campaign is already approved, so your changes were not saved.'
      emit('reload')
      break
    case 'failed':
      maybeSaved = cleanTexts(mine)
      problem.value = answer.message
      emit('failed')
  }
}

function reloadNumbers() {
  title.value?.focus() // The button that had the focus disappears.
  emit('reload')
}

function discard() {
  title.value?.focus() // The button that had the focus disappears.
  edited.value = undefined
  maybeSaved = undefined
  conflict.value = false
  emit('reload')
}

const both: Channel[] = ['sms', 'email']
// When the brief names no channel, both texts are written but only email is selected.
const relevant = computed(() => (props.campaign.channels_source === 'default' ? both : props.campaign.channels))
const missing = computed(() => both.filter((c) => relevant.value.includes(c) && !hasText(props.campaign.texts, c)))
const hasOther = computed(() => missing.value.length === 1 && both.some((c) => hasText(props.campaign.texts, c)))
const writeLabel = computed(() => {
  if (missing.value.length === 2) return 'Write the SMS and email texts'
  return missing.value[0] === 'sms' ? 'Write the SMS text' : 'Write the email text'
})

// A removed channel keeps its text, so it stays visible, also while that text is being retyped.
const shown = (channel: Channel) =>
  relevant.value.includes(channel) || hasText(props.campaign.texts, channel) || hasText(texts.value, channel)
const selected = (channel: Channel) => props.campaign.channels.includes(channel)

async function write() {
  if (locked.value || unsaved.value || missing.value.length === 0) return
  const wanted = missing.value
  const second = hasOther.value
  const before = props.campaign.texts
  // Everything else the AI sends is ignored here and refused by the server.
  const expected = (field: TextField) => {
    if (field === 'first_name_fallback') return before.first_name_fallback === ''
    return wanted.includes(field === 'sms' ? 'sms' : 'email')
  }
  problem.value = ''
  news.value = ''
  streamed.value = before
  const answer = await writeTexts(props.campaign.id, wanted, {
    start: () => { streamed.value = before },
    text: (field, text) => {
      if (!streamed.value || !expected(field)) return
      streamed.value = withText(streamed.value, field, readText(streamed.value, field) + text)
    },
  }, AbortSignal.any([page.signal, writer.signal]))
  if (page.signal.aborted) return
  streamed.value = undefined
  if (writer.signal.aborted) return // The approved campaign is already on screen.
  if (answer.status === 'ok') {
    emit('changed', answer.campaign)
    news.value = second
      ? 'The AI has finished. It doesn’t know your other text, so compare the two.'
      : 'The AI has finished. Read the texts and change what you like.'
    return
  }
  problem.value = answer.message
  if (answer.reload) emit('reload')
}

function startWriting() {
  if (busy.value || unsaved.value || props.changingAudience) return
  title.value?.focus() // The button that had the focus disappears.
  void write()
}

// The longest text the server measured holds a real name. It is empty when that text has the
// replacement instead, and undefined when no name is known.
const names = computed(() => {
  const { texts: saved } = props.campaign
  const found = (text: string, longest?: string) => {
    const name = longest === undefined ? undefined : nameIn(text, longest)
    return name === saved.first_name_fallback ? '' : name
  }
  const sms = found(saved.sms, props.lengths?.sms.longest)
  const email = found(saved.email.subject, props.lengths?.subject.longest)
  return { sms: sms ?? email, email: email ?? sms }
})
// Not the saved replacement, because it may have been edited since.
const fallback = computed(() => cleanLine(texts.value.first_name_fallback))
const smsName = computed(() => names.value.sms || fallback.value)
const emailName = computed(() => names.value.email || fallback.value)
// Only for the previews. The lengths always count the longest name.
const withoutName = ref(false)
// Stays while the names load again after a save, because it may have the focus.
const canSwitch = computed(() => {
  if (approved.value) return false // The messages below show what each person gets.
  if (props.lengths) return !!(names.value.sms || names.value.email)
  const { sms, email } = props.campaign.texts
  return [sms, email.subject, email.body].some((text) => text.includes(VARIABLE))
})
const previewNames = computed(() => (withoutName.value ? { sms: '', email: '' } : names.value))
const preview = computed(() => {
  const { sms, email } = texts.value
  const emailTo = previewNames.value.email || fallback.value
  return {
    sms: fill(sms, previewNames.value.sms || fallback.value),
    subject: fill(email.subject, emailTo),
    body: fill(email.body, emailTo),
  }
})
const previewTitle = (name?: string) => (name ? `Preview for “${name}”` : 'Preview without a first name')

function problemsOf(field: TextField): TextProblem[] {
  if (approved.value) return [] // Nothing can be fixed any more.
  if (writing.value) return [] // They belong to the texts from before.
  const found = props.campaign.problems.filter((p) => p.field === field)
  // Like the server's problems, only for channels that are sent.
  const length =
    field === 'sms' && selected('sms') ? props.lengths?.sms
    : field === 'subject' && selected('email') ? props.lengths?.subject
    : undefined
  if (length && length.too_long > 0 && !unsaved.value) {
    const { too_long, recipients, limit } = length
    const message = `${count(too_long)} of ${count(recipients)} recipients would get more than ${limit} characters.`
    found.push({ field, message, warning: false })
  }
  return found
}
const count = (n: number) => n.toLocaleString('en')

const smsParts = computed(() => (busy.value || unsaved.value ? 0 : (props.lengths?.sms_parts ?? 0)))

const mayLeave = () => !unsaved.value || window.confirm('Your changes to the texts are not saved. Leave without saving?')
onBeforeRouteLeave(mayLeave)
onBeforeRouteUpdate(mayLeave)

function warnBeforeClosing(event: BeforeUnloadEvent) {
  if (unsaved.value) event.preventDefault()
}

onMounted(() => {
  window.addEventListener('beforeunload', warnBeforeClosing)
  if (props.writeNow) void write()
})
onUnmounted(() => {
  window.removeEventListener('beforeunload', warnBeforeClosing)
  page.abort() // Also stops the AI.
})
</script>

<template>
  <section class="texts" aria-labelledby="texts-title" :aria-busy="busy">
    <div class="head">
      <h2 id="texts-title" ref="title" tabindex="-1">Texts</h2>
      <label v-if="canSwitch">
        <input v-model="withoutName" type="checkbox">
        Preview for someone without a first name
      </label>
    </div>
    <LostEdits v-if="lost.length > 0 && edited" class="card" :texts="edited.texts" :fields="lost" @discard="discard" />

    <div v-if="missing.length > 0 && !writing && !approved" class="actions">
      <button
        type="button" class="button" :aria-disabled="busy || unsaved || changingAudience" aria-describedby="write-note"
        @click="startWriting"
      >
        {{ writeLabel }}
      </button>
      <span id="write-note" class="note">
        <template v-if="unsaved">Save your changes first.</template>
        <template v-else-if="changingAudience">Save or cancel your audience changes first.</template>
        <template v-else-if="hasOther">The AI only reads the brief, not your other text.</template>
        <template v-else>Or type them yourself.</template>
      </span>
    </div>

    <form novalidate @submit.prevent="save">
      <div class="messages">
        <section
          v-if="!approved || shown('sms')" :class="['card', 'channel-sms', { unsent: !selected('sms'), empty: !shown('sms') }]"
          aria-labelledby="sms-title"
        >
          <header>
            <h3 id="sms-title" class="channel-name">SMS</h3>
            <ChannelChoice
              v-if="!approved" v-model:problem="channelProblem" channel="sms" :campaign="campaign"
              :locked="busy || savingChannels" @changed="emit('changed', $event)" @reload="emit('reload')"
              @failed="emit('failed')" @saving="savingChannels = $event"
            />
          </header>
          <p v-if="channelProblem?.channel === 'sms' && !approved" v-in-view class="problem" role="alert">
            {{ channelProblem.message }}
          </p>
          <template v-if="shown('sms')">
            <p v-if="!selected('sms')" class="note">Not selected, so this text is kept but not sent.</p>
            <CampaignTextField
              id="sms" label="SMS text" :rows="4" :limit="MAX_SMS_LENGTH" :name="smsName"
              :model-value="texts.sms" :readonly="locked" :problems="problemsOf('sms')"
              @update:model-value="edit('sms', $event)"
            />
            <p v-if="smsParts > 1" class="note" data-test="sms-parts">
              Costs up to {{ smsParts }} SMS per person. Letters such as “ş” and “ğ” raise this number.
            </p>
            <div v-if="texts.sms && !writing && !approved" class="preview" data-test="sms-preview">
              <h4>{{ previewTitle(previewNames.sms) }}</h4>
              <p class="bubble">{{ preview.sms }}</p>
            </div>
          </template>
          <p v-else class="note">This campaign has no SMS.</p>
        </section>

        <section
          v-if="!approved || shown('email')" :class="['card', 'channel-email', { unsent: !selected('email'), empty: !shown('email') }]"
          aria-labelledby="email-title"
        >
          <header>
            <h3 id="email-title" class="channel-name">Email</h3>
            <ChannelChoice
              v-if="!approved" v-model:problem="channelProblem" channel="email" :campaign="campaign"
              :locked="busy || savingChannels" @changed="emit('changed', $event)" @reload="emit('reload')"
              @failed="emit('failed')" @saving="savingChannels = $event"
            />
          </header>
          <p v-if="channelProblem?.channel === 'email' && !approved" v-in-view class="problem" role="alert">
            {{ channelProblem.message }}
          </p>
          <template v-if="shown('email')">
            <p v-if="!selected('email')" class="note">Not selected, so this text is kept but not sent.</p>
            <CampaignTextField
              id="subject" label="Subject" :limit="MAX_SUBJECT_LENGTH" :name="emailName"
              :model-value="texts.email.subject" :readonly="locked" :problems="problemsOf('subject')"
              @update:model-value="edit('subject', $event)"
            />
            <CampaignTextField
              id="body" label="Email text" :rows="9"
              :model-value="texts.email.body" :readonly="locked" :problems="problemsOf('body')"
              @update:model-value="edit('body', $event)"
            />
            <div v-if="hasText(texts, 'email') && !writing && !approved" class="preview" data-test="email-preview">
              <h4>{{ previewTitle(previewNames.email) }}</h4>
              <div class="mail">
                <p class="subject">{{ preview.subject }}</p>
                <p>{{ preview.body }}</p>
              </div>
            </div>
          </template>
          <p v-else class="note">This campaign has no email.</p>
        </section>
      </div>

      <div class="card save">
        <CampaignTextField
          id="fallback" class="fallback" label="Replacement for a missing first name"
          :model-value="texts.first_name_fallback" :readonly="locked" :problems="problemsOf('first_name_fallback')"
          @update:model-value="edit('first_name_fallback', $event)"
        />
        <div v-if="!approved" class="actions">
          <button type="submit" class="button" :aria-disabled="busy || !unsaved">Save texts</button>
          <span role="status" data-test="texts-status">{{ status }}</span>
        </div>
        <p v-if="unsaved && !approved && campaign.problems.length > 0" class="note">
          Problems are checked again when you save.
        </p>
      </div>
    </form>

    <p v-if="problem && !approved" v-in-view class="problem" role="alert">{{ problem }}</p>
    <div v-if="conflict && unsaved && !approved" v-in-view role="alert">
      <p class="problem">
        These texts were changed in another tab, so yours are not saved. Copy what you want to keep, then load the
        newest texts.
      </p>
      <button type="button" class="button" @click="discard">Discard mine and load the newest texts</button>
    </div>
    <div v-if="measuringFailed" role="alert">
      <p class="problem">The newest numbers for this campaign could not be loaded. Saved texts are safe.</p>
      <button type="button" class="button" @click="reloadNumbers">Try again</button>
    </div>
  </section>
</template>

<style scoped>
h2 { margin: 0; }
h3 { margin: 0; font-size: 1.0625rem; }
h4 { margin: 0 0 0.25rem; font-size: 0.875rem; font-weight: 400; color: var(--muted); }
.head, header { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.25rem 1rem; }
.texts > .card, .texts > .actions { margin-top: 0.75rem; }
/* One card per channel, next to each other when there is room for both. */
.messages { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 24rem), 1fr)); gap: 1.125rem; margin-top: 0.75rem; }
.messages .card { padding-top: 0; overflow: hidden; }
header { margin: 0 -1.25rem 0.75rem; padding: 0.75rem 1.25rem; background: var(--tint); border-bottom: 1px solid var(--line); }
.unsent header { background: var(--sand); }
.empty { align-self: start; }
.save { display: flex; flex-wrap: wrap; align-items: end; justify-content: space-between; gap: 0.75rem 1.5rem; margin-top: 1.125rem; }
.save .note { flex-basis: 100%; margin: 0; }
.fallback { flex: 0 1 22rem; margin: 0; }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.25rem 0.75rem; }
.note { margin: 0.25rem 0 0; }
.preview { margin-top: 0.75rem; }
.preview p { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
/* Only messages have round shapes, so that they stand out as what people get. */
.bubble, .mail { background: var(--tint); }
.bubble { width: fit-content; max-width: 21rem; padding: 0.75rem 1rem; border-radius: 1.25rem 1.25rem 1.25rem 0.25rem; }
.mail { padding: 0.875rem 1rem; border-radius: 0.75rem; }
.mail .subject { margin-bottom: 0.625rem; padding-bottom: 0.625rem; font-weight: 650; border-bottom: 1px solid var(--line); }
.unsent .bubble, .unsent .mail { background: none; box-shadow: inset 0 0 0 1px var(--control); }
.problem { margin: 0.75rem 0 0.5rem; }
</style>
