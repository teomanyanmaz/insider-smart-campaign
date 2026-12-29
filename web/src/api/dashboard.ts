// Types match internal/httpapi/live.go.
import { campaignPath, isChannel, OPEN_TIMEOUT_MS, type Channel, type MessageStatus } from './campaign'
import { isBoolean, isCount, isListOf, isObject, isString, isTime } from './check'
import { followLive } from './live'
import { failed, request } from './request'

/** How many messages of a channel have each status. */
export interface Counts extends Record<MessageStatus, number> {
  /** Null until the channel is finished, or when nothing was tried. */
  took_ms: number | null
  /** Messages per second. Null when it would mean nothing. */
  average: number | null
}

export interface Progress {
  finished: boolean
  sms: Counts
  email: Counts
}

export interface CampaignSummary {
  id: number
  brief: string
  channels: Channel[]
  created_at: string
  /** Null for a draft, like `progress`. */
  approved_at: string | null
  progress: Progress | null
}

export interface Overview {
  /** For all campaigns together, because they share the limit. */
  per_second: { sms: number; email: number }
  limit: number
  sending: { campaign_id: number; progress: Progress }[]
  last_approved_at: string | null
}

/** `next` is where the next page starts, or null on the last one. */
export type CampaignsResult =
  | { status: 'ok'; campaigns: CampaignSummary[]; next: number | null }
  | { status: 'failed'; message: string }

/** Never throws. An aborted request also returns "failed", so callers check their signal. */
export async function openCampaigns(before: number | null, signal: AbortSignal): Promise<CampaignsResult> {
  const place = before === null ? '' : `?before=${before}`
  const answer = await request('GET', `/api/dashboard${place}`, undefined, signal, OPEN_TIMEOUT_MS)
  const body = answer?.body
  if (answer?.response.status === 200 && isObject(body) && isListOf(body.campaigns, isSummary) &&
    (body.next === null || isCount(body.next))) {
    return { status: 'ok', campaigns: body.campaigns, next: body.next }
  }
  return failed('The campaigns could not be loaded. Check that the server is running, then try again.')
}

export const followOverview = () => followLive('/api/dashboard/events', isOverview)

/** Ends by itself when every message has its final status. */
export const followProgress = (campaignId: number) =>
  followLive(`${campaignPath(campaignId)}/progress`, isProgress, (progress) => progress.finished)

export const total = (counts: Counts) =>
  counts.queued + counts.sent + counts.failed + counts.unknown + counts.skipped_consent + counts.skipped_address

function isCounts(value: unknown): value is Counts {
  return (
    isObject(value) &&
    isCount(value.queued) &&
    isCount(value.sent) &&
    isCount(value.failed) &&
    isCount(value.unknown) &&
    isCount(value.skipped_consent) &&
    isCount(value.skipped_address) &&
    (value.took_ms === null || isCount(value.took_ms)) &&
    (value.average === null || isCount(value.average))
  )
}

function isProgress(value: unknown): value is Progress {
  return isObject(value) && isBoolean(value.finished) && isCounts(value.sms) && isCounts(value.email)
}

function isSummary(value: unknown): value is CampaignSummary {
  return (
    isObject(value) &&
    isCount(value.id) &&
    isString(value.brief) &&
    isListOf(value.channels, isChannel) &&
    isTime(value.created_at) &&
    (value.approved_at === null || isTime(value.approved_at)) &&
    (value.progress === null || isProgress(value.progress))
  )
}

function isSending(value: unknown): value is Overview['sending'][number] {
  return isObject(value) && isCount(value.campaign_id) && isProgress(value.progress)
}

function isOverview(value: unknown): value is Overview {
  return (
    isObject(value) &&
    isObject(value.per_second) &&
    isCount(value.per_second.sms) &&
    isCount(value.per_second.email) &&
    isCount(value.limit) &&
    isListOf(value.sending, isSending) &&
    (value.last_approved_at === null || isTime(value.last_approved_at))
  )
}
