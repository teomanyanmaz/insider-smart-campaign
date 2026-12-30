<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, useTemplateRef, watch } from 'vue'
import { followOverview, openCampaigns, total, type CampaignSummary } from '../api/dashboard'
import { channelNames, count, turkishTime } from '../campaign/format'
import ChannelProgress from '../components/ChannelProgress.vue'
import RecentFailures from '../components/RecentFailures.vue'
import RequestTable from '../components/RequestTable.vue'
import SendingTotals from '../components/SendingTotals.vue'
import SendRate from '../components/SendRate.vue'
import { usePageTitle } from '../router/title'

usePageTitle(() => 'Dashboard')
const items = useTemplateRef<HTMLLIElement[]>('items')
const sendingTitle = useTemplateRef<HTMLHeadingElement>('sendingTitle')
const sendingSection = useTemplateRef<HTMLElement>('sendingSection')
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
    channels: c.channels.length === 2 ? 'SMS and email' : c.channels.map((channel) => channelNames[channel]).join(),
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
watch(sendingNow, async () => {
  const focused = document.activeElement
  if (!sendingSection.value?.contains(focused)) return
  await nextTick()
  // The campaign is finished, so its link is gone. The one to the consents goes with the last campaign.
  if (!focused?.isConnected) sendingTitle.value?.focus({ preventScroll: true })
})

// What to look at first in the details, so that they can stay closed.
const deliveryNote = computed(() => {
  if (!overview.value) return ''
  const { sms, email } = overview.value.channels
  const retrying = sms.retrying + email.retrying
  const unclear = sms.messages.unknown + email.messages.unknown
  return `${count(retrying)} waiting for a retry, ${count(sms.messages.failed + email.messages.failed)} failed` +
    (unclear > 0 ? `, ${count(unclear)} may have arrived` : '')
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
      <section ref="sendingSection" class="card" aria-labelledby="sending-title">
        <div class="head">
          <h2 id="sending-title" ref="sendingTitle" tabindex="-1">Being sent now</h2>
          <p role="status" data-test="rate-status">{{ sendingStatus }}</p>
          <RouterLink v-if="sendingNow.length > 0" to="/consent" class="button">Withdraw a consent</RouterLink>
        </div>
        <div v-for="c in sendingNow" :key="c.id" :class="['sending', { old: lost }]" data-test="sending">
          <RouterLink :to="`/campaigns/${c.id}`" class="brief" :title="c.brief">{{ c.brief }}</RouterLink>
          <ChannelProgress v-for="p in c.channels" :key="p.channel" :channel="p.channel" :counts="p.counts" />
        </div>
      </section>
      <section v-if="overview" class="card" aria-labelledby="rate-title">
        <div class="head">
          <h2 id="rate-title">Send rate</h2>
          <span class="note">All campaigns together</span>
        </div>
        <SendRate :overview="overview" :class="{ old: lost }" />
      </section>
    </div>

    <section class="card list" aria-labelledby="list-title" :aria-busy="loading">
      <div class="head">
        <h2 id="list-title" ref="listTitle" tabindex="-1">Campaigns</h2>
        <span v-if="rows.length > 0" class="note">Times are Turkish time</span>
      </div>
      <p v-if="listStatus" role="status" data-test="list-status">{{ listStatus }}</p>
      <RouterLink v-if="loaded && rows.length === 0" to="/campaigns/new">Create a campaign</RouterLink>
      <div class="scroll">
        <ul v-if="rows.length > 0">
          <li v-for="row in rows" :key="row.id" ref="items" data-test="campaign">
            <!-- The title has the rest of a brief that is cut off. -->
            <RouterLink :to="`/campaigns/${row.id}`" class="brief" :title="row.brief">{{ row.brief }}</RouterLink>
            <span class="state"><span :class="['badge', row.look]">{{ row.state }}</span></span>
            <span class="channels note">{{ row.channels }}</span>
            <span class="date note">{{ row.date }}</span>
            <span class="sent note">{{ row.sent }}</span>
          </li>
        </ul>
        <div v-if="problem" role="alert" class="end">
          <p class="problem">{{ problem }}</p>
          <button ref="tryAgain" type="button" class="button" @click="retry">Try again</button>
        </div>
        <div v-else-if="next !== null" class="end">
          <button ref="showMore" type="button" class="button" :aria-disabled="loading" @click="load(false)">Show more</button>
        </div>
      </div>
    </section>

    <details v-if="overview" class="card">
      <summary><h2>Delivery details</h2> <span class="note" data-test="delivery-note">{{ deliveryNote }}</span></summary>
      <div class="details">
        <section aria-labelledby="totals-title">
          <h3 id="totals-title">Totals</h3>
          <SendingTotals :channels="overview.channels" :class="{ old: lost }" />
        </section>
        <section aria-labelledby="failures-title">
          <h3 id="failures-title">Recent failures</h3>
          <RecentFailures :failures="overview.failures" :class="{ old: lost }" />
        </section>
        <RequestTable class="wide" :channels="overview.channels" />
      </div>
    </details>
  </div>
</template>

<style scoped>
.sections { display: grid; grid-template-columns: minmax(0, 1fr); gap: 1.125rem; }
.head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 0.25rem 0.75rem; margin-bottom: 0.25rem; }
.head h2 { margin: 0; }
.head p { flex: 1 1 14rem; margin: 0; }
.head .button { padding-block: 0.1875rem; font-size: 0.875rem; }
p { margin: 0 0 0.5rem; }
.old { opacity: 0.45; }

/* At most two columns, in line with the graphs below. */
.sending { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, max(18rem, 40%)), 1fr)); gap: 0 2.25rem; margin-top: 0.5rem; }
.sending .brief { grid-column: 1 / -1; margin-bottom: 0.25rem; font-size: 1.1875rem; }
/* The brief can be long, and its start is enough to recognise it. */
.brief { overflow: hidden; font-weight: 600; color: var(--text); text-overflow: ellipsis; white-space: nowrap; }
li .brief:not(:hover) { text-decoration: none; }

.list { padding-bottom: 0; overflow: hidden; }
.list .head { margin-bottom: 0.75rem; }
.scroll { margin-inline: -1.25rem; }
ul { margin: 0; padding: 0; list-style: none; }
li, .end { padding: 0.625rem 1.25rem; border-top: 1px solid var(--line); }
li {
  display: grid;
  grid-template: 'brief state' auto 'channels sent' auto 'date date' auto / minmax(0, 1fr) auto;
  gap: 0.125rem 1rem;
  align-items: center;
}
li:hover { background: color-mix(in srgb, var(--sand) 35%, transparent); }
li .brief { grid-area: brief; }
.state { grid-area: state; }
.channels { grid-area: channels; }
.date { grid-area: date; }
.sent { grid-area: sent; font-variant-numeric: tabular-nums; }

summary { cursor: pointer; }
summary h2 { display: inline; margin: 0 0.5rem 0 0.25rem; }
.details { display: grid; gap: 1.5rem 2.25rem; margin-top: 1rem; }
h3 { margin: 0 0 0.5rem; font-size: 1rem; }

@media (min-width: 60rem) {
  /* Ten campaigns, and the rest by scrolling. On a phone one scrolling list inside another is hard to use. */
  .scroll { max-height: 27.5rem; overflow-y: auto; border-top: 1px solid var(--line); }
  li { grid-template: 'brief channels date sent state' 2.75rem / minmax(0, 1fr) 7rem 14.5rem 10rem 5rem; padding-block: 0; }
  li + li, .end { border-top: 0; box-shadow: inset 0 1px 0 var(--line); }
  li:first-child { border-top: 0; }
  .details { grid-template-columns: 3fr 2fr; }
  .wide { grid-column: 1 / -1; }
}
</style>
