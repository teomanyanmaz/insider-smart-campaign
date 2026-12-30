<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { followOverview, openCampaigns, total, type CampaignSummary } from '../api/dashboard'
import { channelNames, count, turkishTime } from '../campaign/format'
import ChannelProgress from '../components/ChannelProgress.vue'
import ConsentList from '../components/ConsentList.vue'
import RecentFailures from '../components/RecentFailures.vue'
import SendingTotals from '../components/SendingTotals.vue'
import SendRate from '../components/SendRate.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Dashboard')
const items = useTemplateRef<HTMLLIElement[]>('items')
const sendingTitle = useTemplateRef<HTMLHeadingElement>('sendingTitle')
const listTitle = useTemplateRef<HTMLHeadingElement>('listTitle')
const showMore = useTemplateRef<HTMLButtonElement>('showMore')
const tryAgain = useTemplateRef<HTMLButtonElement>('tryAgain')
const page = new AbortController()

const { latest: overview, lost } = followOverview()
const sending = computed(() => new Map(overview.value?.sending.map((c) => [c.campaign_id, c.progress])))

const sendingStatus = computed(() => {
  if (!overview.value) return lost.value ? 'The live numbers could not be loaded. Trying again…' : 'Loading the live numbers…'
  if (lost.value) return 'The connection was lost, so these numbers are old. Trying again…'
  const campaigns = overview.value.sending.length
  if (campaigns === 0) return 'Nothing is being sent right now.'
  return campaigns === 1 ? '1 campaign is being sent.' : `${count(campaigns)} campaigns are being sent.`
})

const campaigns = ref<CampaignSummary[]>([])
const next = ref<number | null>(null)
const loaded = ref(false)
const loading = ref(false)
const problem = ref('')
const failedAgain = ref(false)
// The last approval that the list surely knows about.
let listedApproval: string | null | undefined

/** Keeps the newest numbers, so they don't jump back when the stream leaves a campaign out. */
function addLiveNumbers(list: CampaignSummary[]) {
  for (const c of list) {
    if (!c.progress?.finished) c.progress = sending.value.get(c.id) ?? c.progress
  }
}

/** Loads one more page, or everything that is shown again. */
async function load(again: boolean) {
  if (loading.value) return
  loading.value = true
  problem.value = ''
  if (again) listedApproval = overview.value?.last_approved_at
  const shown = campaigns.value.length
  const list = again ? [] : [...campaigns.value]
  let place = again ? null : next.value
  do {
    const answer = await openCampaigns(place, page.signal)
    if (page.signal.aborted) return
    if (answer.status === 'failed') {
      const focused = showMore.value !== null && document.activeElement === showMore.value
      loading.value = false
      problem.value = answer.message
      failedAgain.value = again
      if (again && !focused) return
      await nextTick()
      tryAgain.value?.focus({ preventScroll: true }) // It replaces "Show more".
      return
    }
    list.push(...answer.campaigns)
    place = answer.next
  } while (again && place !== null && list.length < shown)
  loading.value = false
  loaded.value = true
  addLiveNumbers(list)
  campaigns.value = list
  next.value = place
  if (again) return
  await nextTick()
  items.value?.[shown]?.querySelector('a')?.focus({ preventScroll: true }) // "Show more" may be gone.
}

function retry() {
  listTitle.value?.focus({ preventScroll: true }) // The button that had the focus disappears.
  void load(failedAgain.value)
}

// The stream only has what is being sent. When a campaign was approved or is
// finished, the list has the rest. A short one may never have been in the stream.
watch(overview, (now) => {
  addLiveNumbers(campaigns.value)
  if (!now || !loaded.value || problem.value) return
  const finished = campaigns.value.some((c) => c.progress && !c.progress.finished && !sending.value.has(c.id))
  // The time of the last approval stays the same when an earlier one takes longer.
  const approved = campaigns.value.some((c) => c.approved_at === null && sending.value.has(c.id))
  if (finished || approved || now.last_approved_at !== listedApproval) void load(true)
})

const rows = computed(() => campaigns.value.map((c) => {
  const row = {
    id: c.id,
    brief: c.brief,
    channels: c.channels.map((channel) => channelNames[channel]).join(' and '),
    date: c.approved_at === null ? `Created ${turkishTime(c.created_at)}` : `Approved ${turkishTime(c.approved_at)}`,
  }
  if (!c.progress) return { ...row, state: 'Draft', look: 'unknown', sent: '' }
  const { finished, sms, email } = c.progress
  return {
    ...row,
    ...(finished ? { state: 'Finished', look: 'ok' } : { state: 'Sending', look: 'active' }),
    sent: `${count(sms.sent + email.sent)} of ${count(total(sms) + total(email))} sent`,
  }
}))

const sendingNow = computed(() => (overview.value?.sending ?? []).map(({ campaign_id: id, progress }) => ({
  id,
  // An older campaign may not be in the list yet.
  brief: campaigns.value.find((c) => c.id === id)?.brief ?? `Campaign ${id}`,
  channels: (['sms', 'email'] as const)
    .map((channel) => ({ channel, counts: progress[channel] }))
    .filter(({ counts }) => total(counts) > 0),
})))
watch(sendingNow, (now) => {
  const focused = document.activeElement instanceof HTMLElement ? document.activeElement.dataset.sending : undefined
  // It is finished, so its link disappears.
  if (focused && !now.some((c) => String(c.id) === focused)) sendingTitle.value?.focus({ preventScroll: true })
})

const listStatus = computed(() => {
  if (!loaded.value) return problem.value ? '' : 'Loading the campaigns…'
  return campaigns.value.length === 0 ? 'There are no campaigns yet.' : ''
})

void load(true)
onUnmounted(() => page.abort())
</script>

<template>
  <h1>Dashboard</h1>
  <div class="sections">
    <div class="sheet">
      <section class="card" aria-labelledby="sending-title">
        <h2 id="sending-title" ref="sendingTitle" tabindex="-1">Being sent now</h2>
        <p role="status" data-test="rate-status">{{ sendingStatus }}</p>
        <div v-for="c in sendingNow" :key="c.id" :class="['sending', { old: lost }]" data-test="sending">
          <RouterLink :to="`/campaigns/${c.id}`" class="brief" :data-sending="c.id">{{ c.brief }}</RouterLink>
          <ChannelProgress v-for="p in c.channels" :key="p.channel" :channel="p.channel" :counts="p.counts" />
        </div>
      </section>
      <section v-if="overview" class="card" aria-labelledby="rate-title">
        <h2 id="rate-title">Send rate</h2>
        <SendRate :overview="overview" :class="{ old: lost }" />
        <p class="note">
          For all campaigns together. The big number is what was sent. Sending stays a bit below the limit on purpose.
        </p>
      </section>
    </div>

    <section class="card" aria-labelledby="list-title" :aria-busy="loading">
      <div class="line head">
        <h2 id="list-title" ref="listTitle" tabindex="-1">Campaigns</h2>
        <RouterLink v-if="rows.length > 0" to="/campaigns/new" class="button main">New campaign</RouterLink>
      </div>
      <p v-if="listStatus" role="status" data-test="list-status">{{ listStatus }}</p>
      <RouterLink v-if="loaded && rows.length === 0" to="/campaigns/new">Create a campaign</RouterLink>
      <ul v-if="rows.length > 0">
        <li v-for="row in rows" :key="row.id" ref="items" data-test="campaign">
          <div class="line">
            <RouterLink :to="`/campaigns/${row.id}`" class="brief">{{ row.brief }}</RouterLink>
            <span :class="['badge', row.look]">{{ row.state }}</span>
          </div>
          <div class="line note">
            <span>{{ row.channels }} · {{ row.date }}</span>
            <span class="sent">{{ row.sent }}</span>
          </div>
        </li>
      </ul>
      <div v-if="problem" role="alert">
        <p class="problem">{{ problem }}</p>
        <button ref="tryAgain" type="button" class="button" @click="retry">Try again</button>
      </div>
      <button
        v-else-if="next !== null" ref="showMore" type="button" class="button" :aria-disabled="loading"
        @click="load(false)"
      >
        Show more
      </button>
      <p v-if="rows.length > 0" class="note">Times are Turkish time.</p>
    </section>

    <ConsentList :sending="overview && overview.sending.length > 0" />

    <div v-if="overview" class="sheet split">
      <section class="card" aria-labelledby="totals-title">
        <h2 id="totals-title">Totals</h2>
        <SendingTotals :channels="overview.channels" :class="{ old: lost }" />
      </section>
      <section class="card" aria-labelledby="failures-title">
        <h2 id="failures-title">Recent failures</h2>
        <RecentFailures :failures="overview.failures" :class="{ old: lost }" />
      </section>
    </div>
  </div>
</template>

<style scoped>
.sections { display: grid; grid-template-columns: minmax(0, 1fr); gap: 1.5rem; }
.sending { margin-top: 1rem; }
.line.head { align-items: center; margin-bottom: 0.75rem; }
.head h2 { margin: 0; }
@media (min-width: 60rem) {
  .split { display: grid; grid-template-columns: 3fr 2fr; }
  .split > .card + .card { border-top: 0; border-left: 1px solid var(--line); }
}
p { margin: 0 0 0.5rem; }
p.note { margin: 0.5rem 0 0; }
.old { opacity: 0.45; }
ul { margin: 0 0 0.75rem; padding: 0; list-style: none; }
li { padding: 0.75rem 0; border-top: 1px solid var(--line); }
.line { display: flex; justify-content: space-between; align-items: baseline; gap: 0.25rem 0.75rem; }
.line.note { flex-wrap: wrap; }
/* The brief can be long, and its start is enough to recognise it. */
.brief { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.sending .brief { display: -webkit-box; margin-bottom: 0.5rem; font-size: 1.1875rem; font-weight: 600; white-space: normal; overflow-wrap: anywhere; -webkit-box-orient: vertical; -webkit-line-clamp: 2; }
.badge { flex: none; }
.sent { font-variant-numeric: tabular-nums; }
</style>
