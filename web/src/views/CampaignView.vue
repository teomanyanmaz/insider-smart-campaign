<script setup lang="ts">
import { computed, nextTick, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import {
  openCampaign, setIgnored, type Campaign, type OpenedCampaign, type OpenResult, type Reason, type Texts,
} from '../api/campaign'
import type { Condition, PreviewResult } from '../api/segment'
import { sameTexts } from '../campaign/text'
import { channelNames, turkishTime } from '../campaign/format'
import { usePageTitle } from '../router/title'
import { vInView } from '../scroll'
import { sameRule } from '../segment/draft'
import AudienceCounts from '../components/AudienceCounts.vue'
import AudienceEditor from '../components/AudienceEditor.vue'
import CampaignApproval from '../components/CampaignApproval.vue'
import CampaignMessages from '../components/CampaignMessages.vue'
import CampaignReview from '../components/CampaignReview.vue'
import CampaignTexts from '../components/CampaignTexts.vue'
import SendingProgress from '../components/SendingProgress.vue'
import UnsupportedPart from '../components/UnsupportedPart.vue'

const props = defineProps<{ id: string }>()
const router = useRouter()
const title = useTemplateRef<HTMLHeadingElement>('title')

const campaign = ref<OpenedCampaign>()
const failure = ref<Extract<OpenResult, { status: 'failed' }>>()
const saving = ref(new Set<number>())
const problems = ref(new Map<number, string>())
// The texts that the lengths in `campaign` belong to. Saving doesn't return new ones.
const measured = ref<Texts>()
// Likewise the rule that the counts belong to.
const counted = ref<Condition[]>()
const measuringFailed = ref(false)
const writeNow = ref(false)
const sendingFinished = ref(false)
let requests = new AbortController()
let measuring = new AbortController()
const isMeasuring = ref(false)
const textsState = ref<'writing' | 'saving' | 'unsaved'>()
const isWriting = computed(() => textsState.value === 'writing')
const editorOpen = ref(false)
// The audience that isn't saved, null while it is unfinished, or undefined when nothing was changed.
const audienceEdit = ref<Condition[] | null>()
const audienceSaved = ref(false)
const changeButton = useTemplateRef<HTMLButtonElement>('changeButton')

async function load() {
  requests.abort()
  measuring.abort()
  isMeasuring.value = false
  textsState.value = undefined
  editorOpen.value = false
  audienceSaved.value = false
  const mine = new AbortController()
  requests = mine
  campaign.value = undefined
  failure.value = undefined
  measuringFailed.value = false
  sendingFinished.value = false
  saving.value.clear()
  problems.value.clear()
  const answer = await openCampaign(props.id, mine.signal)
  if (mine.signal.aborted) return // Another campaign was opened, or the page is gone.
  if (answer.status === 'failed') {
    failure.value = answer
    return
  }
  writeNow.value = window.history.state?.write === true
  // Only once: a reload or the Back button must not start the AI again.
  if (writeNow.value) window.history.replaceState({ ...window.history.state, write: false }, '')
  measured.value = answer.campaign.texts
  counted.value = answer.campaign.rule.conditions
  campaign.value = answer.campaign
}

/** Reads the campaign again without hiding it, for a new review or changes from another tab. */
async function measure() {
  measuring.abort()
  const mine = new AbortController()
  measuring = mine
  isMeasuring.value = true
  measuringFailed.value = false
  const answer = await openCampaign(props.id, mine.signal)
  if (mine.signal.aborted || !campaign.value) return
  isMeasuring.value = false
  if (answer.status === 'failed') {
    measuringFailed.value = true
    return
  }
  measured.value = answer.campaign.texts
  counted.value = answer.campaign.rule.conditions
  const { audience, lengths } = answer.campaign
  campaign.value = isNewer(answer.campaign) ? answer.campaign : { ...campaign.value, audience, lengths }
}

// An older version is a late answer, and would undo a newer change on screen.
const isNewer = (answer: Campaign) => !!campaign.value && answer.version >= campaign.value.version

function show(answer: Campaign | OpenedCampaign) {
  if (!campaign.value || !isNewer(answer)) return
  // Another tab approved it. The counts on screen are the draft's, but this answer has the fixed ones.
  if (answer.status === 'approved' && 'audience' in answer) return showApproved(answer)
  const { audience, lengths } = campaign.value
  // Every change can change what blocks the approval, so the old review never stays.
  campaign.value = { ...answer, audience, lengths, review: undefined }
  void measure()
}

// While the AI writes, the review would still complain about the texts that are on their way.
const review = computed(() =>
  isMeasuring.value || isWriting.value || measuringFailed.value ? undefined : campaign.value?.review,
)

const waiting = computed(() => {
  if (isWriting.value) return 'Wait until the AI has finished writing.'
  if (textsState.value === 'saving' || saving.value.size > 0) return 'Wait until your changes are saved.'
  // Also without changes: the editor hides the saved audience, and another tab may have changed that.
  if (editorOpen.value) return 'Save or cancel your audience changes first.'
  return textsState.value === 'unsaved' ? 'Save or undo your text changes first.' : undefined
})

function showApproved(answer: OpenedCampaign) {
  measuring.abort() // Its answer would be about the draft.
  isMeasuring.value = false
  measuringFailed.value = false
  measured.value = answer.texts
  counted.value = answer.rule.conditions
  campaign.value = answer
}

function openEditor() {
  if (isWriting.value) return
  audienceEdit.value = undefined
  audienceSaved.value = false
  editorOpen.value = true
}

async function closeEditor() {
  editorOpen.value = false
  await nextTick()
  // The button that had the focus is gone. But someone may be typing in a text by the time a save is done.
  if (document.activeElement === document.body) changeButton.value?.focus()
}

function showSavedAudience(answer: Campaign) {
  audienceSaved.value = true
  show(answer)
  void closeEditor()
}

// Another tab approved the campaign first. A save whose answer got lost may have been in time.
const audienceLost = computed(() => {
  if (!approved.value || !editorOpen.value || audienceEdit.value === undefined || !campaign.value) return false
  return audienceEdit.value === null || !sameRule(audienceEdit.value, campaign.value.rule.conditions)
})

/** After a failed save. It may have worked when only its answer got lost, so the review may be old. */
function forgetReview() {
  if (!campaign.value) return
  campaign.value = { ...campaign.value, review: undefined }
  if (isMeasuring.value) void measure() // The running request may have been answered before the save.
}

// Saving a rule doesn't return its counts, so for a moment the ones on screen are those of the old rule.
const oldCounts = computed(() =>
  !!campaign.value && !!counted.value && !sameRule(campaign.value.rule.conditions, counted.value),
)

const lengths = computed(() =>
  campaign.value && measured.value && sameTexts(campaign.value.texts, measured.value) && !oldCounts.value
    ? campaign.value.lengths
    : undefined,
)

function retry() {
  // The button that had the focus disappears.
  title.value?.focus()
  void load()
}

async function choose(index: number, ignored: boolean) {
  if (!campaign.value || saving.value.has(index)) return
  const { signal } = requests
  saving.value.add(index)
  problems.value.delete(index)
  const answer = await setIgnored(campaign.value.id, index, ignored, signal)
  if (signal.aborted) return
  saving.value.delete(index)
  switch (answer.status) {
    case 'ok':
      show(answer.campaign)
      break
    case 'approved':
      problems.value.set(index, 'This campaign is already approved, so this choice was not saved.')
      void measure()
      break
    case 'failed':
      problems.value.set(index, answer.message)
      forgetReview()
  }
}

function editBrief() {
  void router.push({ path: '/campaigns/new', state: { brief: campaign.value?.brief } })
}

const counts = computed<PreviewResult | undefined>(() => {
  if (!campaign.value) return undefined
  if (oldCounts.value && measuringFailed.value) {
    return { status: 'failed', message: 'The audience is saved, but it could not be counted. Try again in a moment.' }
  }
  const { description, as_of, audience } = campaign.value
  return { status: 'ok', audience: { description, as_of, ...audience } }
})

const open = computed(() => campaign.value?.unsupported.filter((item) => !item.ignored).length ?? 0)

// These never were part of the audience rule, so the counts don't miss them.
const notAboutAudience: Reason[] = ['channel', 'timing', 'consent']
const leftOut = computed(() =>
  (campaign.value?.unsupported ?? [])
    .filter((item) => !notAboutAudience.includes(item.reason))
    .map((item) => `“${item.text}”`)
    .join(', '),
)

const channelsSourceNames = {
  brief: 'From the brief',
  default: 'Default, because the brief doesn’t ask for SMS or email',
  marketer: 'Chosen by you',
}
const sourceNames = { mock: 'Mock AI', claude: 'Claude' }

const approved = computed(() => campaign.value?.status === 'approved')
const heading = computed(() => {
  if (failure.value?.next === 'new') return 'Campaign not found'
  if (!campaign.value) return 'Campaign'
  return approved.value ? 'Approved campaign' : 'Campaign draft'
})
usePageTitle(() => `${heading.value} ${props.id}`)
watch(() => campaign.value?.status, (now, before) => {
  // Another tab approved it, so the button that had the focus disappeared.
  if (before === 'draft' && now === 'approved') title.value?.focus()
}, { flush: 'post' })

watch(() => props.id, load, { immediate: true })
onMounted(() => title.value?.focus()) // The button that led here is gone.
onUnmounted(() => {
  requests.abort()
  measuring.abort()
})
</script>

<template>
  <h1 ref="title" tabindex="-1">{{ heading }}</h1>
  <p v-if="approved" class="approval">
    <template v-if="campaign?.approved_at">
      Approved on <time :datetime="campaign.approved_at">{{ turkishTime(campaign.approved_at) }}</time> (Turkish time).
    </template>
    This campaign can’t be changed any more.
  </p>
  <div v-if="failure" role="alert">
    <p class="problem">{{ failure.message }}</p>
    <div class="actions">
      <button v-if="failure.next !== 'new'" type="button" class="button" @click="retry">Try again</button>
      <RouterLink v-if="failure.next !== 'retry'" to="/campaigns/new">Create a new campaign</RouterLink>
    </div>
  </div>
  <p v-else-if="!campaign" role="status">Loading the campaign…</p>
  <!-- A draft isn't a grid, because the review could then only stick inside its own row. -->
  <div v-else :class="approved ? 'approved' : 'draft'">
    <!-- First, because everything else is no longer changing. -->
    <SendingProgress
      v-if="approved" :key="campaign.id" class="wide" :campaign-id="campaign.id" @finished="sendingFinished = true"
    />

    <div :class="['content', { editing: editorOpen }]">
      <div class="column">
        <section class="card" aria-labelledby="brief-title">
          <h2 id="brief-title">Brief</h2>
          <p class="brief" data-test="brief">{{ campaign.brief }}</p>
          <dl>
            <div>
              <dt>Channels</dt>
              <dd data-test="channels">
                {{ campaign.channels.map((channel) => channelNames[channel]).join(' and ') }}
                <span class="note">{{ channelsSourceNames[campaign.channels_source] }}</span>
              </dd>
            </div>
            <div>
              <dt>Audience</dt>
              <dd data-test="rule-source">{{ campaign.rule_edited ? 'Changed by you' : 'From the brief' }}</dd>
            </div>
            <div>
              <dt>Read by</dt>
              <dd>
                <span data-test="source">{{ sourceNames[campaign.ai_source] }}</span>
                <p v-if="campaign.ai_fallback" class="note" data-test="fallback">{{ campaign.ai_fallback }}</p>
              </dd>
            </div>
            <div v-if="campaign.texts_source">
              <dt>Texts written by</dt>
              <dd>
                <span data-test="texts-source">{{ sourceNames[campaign.texts_source] }}</span>
                <p v-if="campaign.texts_fallback" class="note" data-test="texts-fallback">{{ campaign.texts_fallback }}</p>
              </dd>
            </div>
          </dl>
          <p v-if="campaign.ai_source === 'mock' && !approved" class="note" data-test="mock-note">
            {{ campaign.ai_fallback ? 'The mock AI' : 'The mock AI was used because no API key was set. It' }}
            can miss a description of people. Check the rule and the counts before you approve.
          </p>
          <div class="actions">
            <button type="button" class="button" aria-describedby="edit-note" @click="editBrief">Edit brief</button>
            <span id="edit-note" class="note">
              Makes a new draft. This one stays as it is.
              <template v-if="campaign.rule_edited">Your changes to the audience are not copied.</template>
            </span>
          </div>
        </section>

        <section v-if="campaign.unsupported.length > 0" :class="['card', { open: open > 0 }]" aria-labelledby="unsupported-title">
          <h2 id="unsupported-title">Parts of the brief that can’t be used</h2>
          <p role="status">
            {{ open > 0
              ? `${open} of ${campaign.unsupported.length} still open. Edit the brief, or continue without them.`
              : 'You chose to continue without all of them.' }}
          </p>
          <ul>
            <UnsupportedPart
              v-for="(item, index) in campaign.unsupported" :id="`part-${index}`" :key="index" :part="item"
              data-test="unsupported"
            >
              <div class="actions">
                <span v-if="item.ignored">Continuing without this.</span>
                <!-- Not disabled while saving, because that would lose the focus. -->
                <button
                  v-if="!approved" type="button" class="button" :aria-disabled="saving.has(index)" :aria-describedby="`part-${index}`"
                  @click="choose(index, !item.ignored)"
                >
                  {{ item.ignored ? 'Undo' : 'Continue without this' }}
                </button>
              </div>
              <p v-if="problems.has(index) && !approved" v-in-view class="problem" role="alert">{{ problems.get(index) }}</p>
            </UnsupportedPart>
          </ul>
        </section>

        <p v-if="audienceLost" class="card problem" role="alert" data-test="audience-lost">
          This campaign was approved before your changes to the audience were saved, so they are not part of it.
        </p>
      </div>

      <AudienceEditor
        v-if="editorOpen && !approved" :key="campaign.id" :campaign="campaign" @edit="audienceEdit = $event"
        @saved="showSavedAudience" @changed="show" @cancel="closeEditor" @reload="measure" @failed="forgetReview"
      />
      <AudienceCounts v-else :result="counts" :updating="oldCounts && !measuringFailed" @retry="measure">
        <template v-if="leftOut">
          <!-- The new rule may cover these parts, but only the marketer can tell. -->
          <p v-if="campaign.rule_edited" class="left-out" data-test="left-out">
            The AI couldn’t use: {{ leftOut }}. Check if your conditions cover this.
          </p>
          <p v-else class="left-out" data-test="left-out">Counted without: {{ leftOut }}</p>
        </template>
        <p v-if="approved" class="note">Counted when the campaign was approved. These numbers don’t change any more.</p>
        <p v-else class="note">New orders and consent changes can still change these numbers.</p>
        <template v-if="!approved" #actions>
          <div class="actions">
            <!-- Not disabled, because that would lose the focus. -->
            <button
              ref="changeButton" type="button" class="button" :aria-disabled="isWriting" aria-describedby="change-note"
              @click="openEditor"
            >
              Change audience
            </button>
            <span id="change-note" role="status" class="note" data-test="change-note">
              {{ isWriting ? 'Wait until the AI has finished writing.' : audienceSaved ? 'Audience saved.' : '' }}
            </span>
          </div>
        </template>
      </AudienceCounts>

      <CampaignTexts
        :key="campaign.id" class="wide" :campaign="campaign" :lengths="lengths" :measuring-failed="measuringFailed"
        :write-now="writeNow" :changing-audience="editorOpen" @changed="show" @reload="measure" @failed="forgetReview"
        @state="textsState = $event"
      />
    </div>

    <CampaignMessages
      v-if="approved" :key="`messages-${campaign.id}`" :campaign-id="campaign.id" :totals="campaign.audience.recipients"
      :finished="sendingFinished"
    />
    <!-- Last, but always in view on a wide screen. -->
    <CampaignReview
      v-else :review="review" :checking="isMeasuring" :writing="isWriting" @reload="measure"
    >
      <CampaignApproval
        :key="campaign.id" :campaign="{ ...campaign, review }" :checking="isMeasuring" :waiting="waiting"
        @approved="showApproved" @failed="measure"
      />
    </CampaignReview>
  </div>
</template>

<style scoped>
.draft > * + * { margin-top: 1.125rem; }
.approved, .content, .column { display: grid; grid-template-columns: minmax(0, 1fr); gap: 1.125rem; }
.column { grid-template-rows: 1fr; } /* The brief is as high as the audience next to it. */
.card.open { background: var(--warn-tint); border-color: var(--warn-line); }
@media (min-width: 60rem) {
  .approved, .content { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .wide, .editing > * { grid-column: 1 / -1; }
  /* The messages take the place next to the texts. */
  .approved .content { display: contents; }
  .approved .content .wide { grid-column: auto; }
}
p { margin: 0 0 0.5rem; }
p.card { margin: 0; }
p.approval { margin-bottom: 1.25rem; }
.brief { max-width: 62ch; font-size: 1.1875rem; white-space: pre-wrap; overflow-wrap: anywhere; }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.25rem 0.75rem; margin-top: 0.75rem; }
.left-out { overflow-wrap: anywhere; }
ul { margin: 0; padding: 0; list-style: none; }
dl { display: grid; gap: 0.125rem; margin: 0.75rem 0; font-size: 0.875rem; }
dl > div { display: grid; grid-template-columns: 7rem minmax(0, 1fr); gap: 0.75rem; }
dt { color: var(--muted); }
dd { margin: 0; }
p.note { margin: 0.25rem 0 0; }
</style>
