<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { useRouter } from 'vue-router'
import { openCampaign, setIgnored, type OpenedCampaign, type OpenResult, type Reason } from '../api/campaign'
import type { PreviewResult } from '../api/segment'
import AudienceCounts from '../components/AudienceCounts.vue'
import UnsupportedPart from '../components/UnsupportedPart.vue'

const props = defineProps<{ id: string }>()
const router = useRouter()
const title = useTemplateRef<HTMLHeadingElement>('title')

const campaign = ref<OpenedCampaign>()
const failure = ref<Extract<OpenResult, { status: 'failed' }>>()
const saving = ref(new Set<number>())
const problems = ref(new Map<number, string>())
let requests = new AbortController()

async function load() {
  requests.abort()
  const mine = new AbortController()
  requests = mine
  campaign.value = undefined
  failure.value = undefined
  saving.value.clear()
  problems.value.clear()
  const answer = await openCampaign(props.id, mine.signal)
  if (mine.signal.aborted) return // Another campaign was opened, or the page is gone.
  if (answer.status === 'ok') campaign.value = answer.campaign
  else failure.value = answer
}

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
  if (answer.status === 'failed') {
    problems.value.set(index, answer.message)
  } else if (answer.campaign.version >= campaign.value.version) {
    // An older version is a late answer, and would undo a newer choice on screen.
    campaign.value = { ...campaign.value, ...answer.campaign }
  }
}

function editBrief() {
  void router.push({ path: '/campaigns/new', state: { brief: campaign.value?.brief } })
}

const counts = computed<PreviewResult | undefined>(() => {
  if (!campaign.value) return undefined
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

const channelNames = { sms: 'SMS', email: 'Email' }
const channelsSourceNames = {
  brief: 'From the brief',
  default: 'Default, because the brief doesn’t ask for SMS or email',
  marketer: 'Chosen by you',
}
const sourceNames = { mock: 'Mock AI', claude: 'Claude' }

watch(() => props.id, load, { immediate: true })
onMounted(() => title.value?.focus()) // The button that led here is gone.
onUnmounted(() => requests.abort())
</script>

<template>
  <h1 ref="title" tabindex="-1">Campaign draft</h1>
  <div v-if="failure" role="alert">
    <p class="problem">{{ failure.message }}</p>
    <div class="actions">
      <button v-if="failure.next !== 'new'" type="button" class="button" @click="retry">Try again</button>
      <RouterLink v-if="failure.next !== 'retry'" to="/campaigns/new">Create a new campaign</RouterLink>
    </div>
  </div>
  <p v-else-if="!campaign" role="status">Loading the campaign…</p>
  <div v-else class="sections">
    <section class="card" aria-labelledby="brief-title">
      <h2 id="brief-title">Brief</h2>
      <p class="brief" data-test="brief">{{ campaign.brief }}</p>
      <div class="actions">
        <button type="button" class="button" aria-describedby="edit-note" @click="editBrief">Edit brief</button>
        <span id="edit-note" class="note">Makes a new draft. This one stays as it is.</span>
      </div>
      <dl>
        <div>
          <dt>Channels</dt>
          <dd data-test="channels">
            {{ campaign.channels.map((channel) => channelNames[channel]).join(' and ') }}
            <span class="note">{{ channelsSourceNames[campaign.channels_source] }}</span>
          </dd>
        </div>
        <div>
          <dt>Read by</dt>
          <dd><span class="badge unknown" data-test="source">{{ sourceNames[campaign.ai_source] }}</span></dd>
        </div>
      </dl>
    </section>

    <section v-if="campaign.unsupported.length > 0" class="card" aria-labelledby="unsupported-title">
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
              type="button" class="button" :aria-disabled="saving.has(index)" :aria-describedby="`part-${index}`"
              @click="choose(index, !item.ignored)"
            >
              {{ item.ignored ? 'Undo' : 'Continue without this' }}
            </button>
          </div>
          <p v-if="problems.has(index)" class="problem" role="alert">{{ problems.get(index) }}</p>
        </UnsupportedPart>
      </ul>
    </section>

    <AudienceCounts :result="counts" :updating="false">
      <p v-if="leftOut" class="left-out" data-test="left-out">Counted without: {{ leftOut }}</p>
      <p class="note">New orders and consent changes can still change these numbers.</p>
    </AudienceCounts>
  </div>
</template>

<style scoped>
.sections { display: grid; gap: 1rem; }
section.card { padding: 1rem; }
h2 { margin: 0 0 0.25rem; font-size: 1.125rem; }
p { margin: 0 0 0.5rem; }
.brief { white-space: pre-wrap; overflow-wrap: anywhere; }
.actions { display: flex; flex-wrap: wrap; align-items: center; gap: 0.25rem 0.75rem; margin-top: 0.5rem; }
.note { font-size: 0.875rem; color: var(--muted); }
.left-out { overflow-wrap: anywhere; }
ul { margin: 0; padding: 0; list-style: none; }
dl { display: grid; gap: 0.75rem; margin: 1rem 0 0; }
dt { font-size: 0.875rem; color: var(--muted); }
dd { margin: 0; }
p.note { margin: 0.25rem 0 0; }
</style>
