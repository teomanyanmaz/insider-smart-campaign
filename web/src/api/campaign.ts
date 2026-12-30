// Types match campaign.go, rule.go, approval.go and stream.go in internal/httpapi, internal/content/check.go, and
// draft.go and suggestion.go in internal/campaign.
import { isBoolean, isCount, isListOf, isObject, isString, isTime, readBody } from './check'
import { readEvents } from './events'
import { failed, request, send } from './request'
import { isCondition, previewAt, type Condition } from './segment'

const channels = ['sms', 'email'] as const
const channelsSources = ['brief', 'default', 'marketer'] as const
const sources = ['mock', 'claude'] as const
const statuses = ['draft', 'approved'] as const
const messageStatuses = ['queued', 'sent', 'failed', 'unknown', 'skipped_consent', 'skipped_address'] as const
const textFields = ['sms', 'subject', 'body', 'first_name_fallback'] as const
const reasons = [
  'unknown_field', 'no_exact_value', 'either_or', 'separate_groups', 'channel', 'timing', 'consent', 'not_understood',
] as const

export type Channel = (typeof channels)[number]
export type ChannelsSource = (typeof channelsSources)[number]
export type Source = (typeof sources)[number]
export type Status = (typeof statuses)[number]
export type MessageStatus = (typeof messageStatuses)[number]
export type TextField = (typeof textFields)[number]
export type Reason = (typeof reasons)[number]

/** `text` is copied from the brief, `explanation` is written by our server. */
export interface Unsupported {
  text: string
  reason: Reason
  explanation: string
}

export interface UnsupportedItem extends Unsupported {
  ignored: boolean
}

/** Plain text, also the email. A text that isn't written yet is empty. */
export interface Texts {
  sms: string
  email: { subject: string; body: string }
  first_name_fallback: string
}

/** Blocks approval, unless it is only a warning. */
export interface TextProblem {
  field: TextField
  message: string
  warning: boolean
}

/** `longest` is the longest text that anyone gets, with the name filled in. */
export interface Length {
  limit: number
  recipients: number
  too_long: number
  longest: string
}

export interface Campaign {
  id: number
  brief: string
  as_of: string
  description: string[]
  rule: { conditions: Condition[] }
  /** True once the marketer changed the rule that the AI chose. */
  rule_edited: boolean
  channels: Channel[]
  channels_source: ChannelsSource
  unsupported: UnsupportedItem[]
  ai_source: Source
  /** Why the mock AI read the brief instead of Claude. Missing when it didn't take over. */
  ai_fallback?: string
  /** Missing when no AI wrote a text. */
  texts_source?: Source
  /** Like `ai_fallback`, for the texts. */
  texts_fallback?: string
  /** Only a draft can be changed. */
  status: Status
  version: number
  created_at: string
  texts: Texts
  problems: TextProblem[]
}

export interface OpenedCampaign extends Campaign {
  audience: {
    total_users: number
    matched_users: number
    recipients: { sms: number; email: number }
  }
  lengths: { sms: Length; sms_parts: number; subject: Length }
  /** Always there for a draft, and never once it is approved. */
  review?: Review
  /** Missing for a draft. */
  approved_at?: string
}

/** What the marketer saw when approving. `confirmed` is the number typed for a broad audience. */
export interface Approval {
  version: number
  fingerprint: string
  confirmed: number | null
}

/** One text for one person. The server hides most of the address. */
export interface Message {
  id: string
  channel: Channel
  address: string
  /** Empty for an SMS. */
  subject: string
  body: string
  status: MessageStatus
}

/** What to know before approving. Only an empty `blockers` lets the campaign be approved. */
export interface Review {
  fingerprint: string
  messages: { sms: number; email: number }
  /** The number to type for a broad audience. */
  confirm: number | null
  blockers: string[]
  infos: ReviewInfo[]
}

export interface ReviewInfo {
  message: string
  /** Another campaign that it is about. */
  campaign_id: number | null
}

export type CreateResult =
  | { status: 'ok'; campaign: Campaign }
  | { status: 'no_audience'; unsupported: Unsupported[]; fallback?: string }
  | { status: 'failed'; message: string }

/** `next` says what can help: the same request again, a new campaign, or either. */
export type OpenResult =
  | { status: 'ok'; campaign: OpenedCampaign }
  | { status: 'failed'; message: string; next: 'retry' | 'new' | 'either' }

/** "approved" means that nothing was saved, because the campaign can't be changed any more. */
export type SaveResult =
  | { status: 'ok'; campaign: Campaign }
  | { status: 'approved' }
  | { status: 'failed'; message: string }

/** "changed" means that the campaign is no longer at the version that was sent. */
export type ChangeResult = SaveResult | { status: 'changed' }

/** `reload` is true when the campaign may have changed in a way that this page doesn't know. */
export type WriteResult =
  | { status: 'ok'; campaign: Campaign }
  | { status: 'failed'; message: string; reload: boolean }

export type ApproveResult =
  | { status: 'ok'; campaign: OpenedCampaign }
  | { status: 'failed'; message: string }

/** `next` is where the next page starts, or null on the last one. */
export type MessagesResult =
  | { status: 'ok'; messages: Message[]; next: string | null }
  | { status: 'failed'; message: string }

/** Shows the texts while the AI writes them. */
export interface WriteProgress {
  /** An attempt begins. What was shown before is no longer valid. */
  start: () => void
  text: (field: TextField, text: string) => void
}

// Longer than the server's own time limits, so that its answer arrives.
const CREATE_TIMEOUT_MS = 50_000
export const OPEN_TIMEOUT_MS = 15_000
const SAVE_TIMEOUT_MS = 10_000
const WRITE_TIMEOUT_MS = 80_000
const APPROVE_TIMEOUT_MS = 15_000

/** Never throws. An aborted request also returns "failed", so callers check their signal. */
export async function createCampaign(brief: string, signal: AbortSignal): Promise<CreateResult> {
  const answer = await request('POST', '/api/campaigns', { brief }, signal, CREATE_TIMEOUT_MS)
  // The draft may have been saved, so this doesn't say that it wasn't.
  if (!answer) return failed('The server did not answer. Check that it is running, then try again.')

  const { response, body } = answer
  if (response.status === 201 && isCampaign(body)) return { status: 'ok', campaign: body }
  switch (response.status) {
    case 413:
      return failed('This text is too large. Shorten it, then try again.')
    case 422:
      if (isObject(body) && isListOf(body.unsupported, isUnsupported) && isMissingOr(body.ai_fallback, isString)) {
        return { status: 'no_audience', unsupported: body.unsupported, fallback: body.ai_fallback }
      }
      return failed('The brief is empty or too long. Change it, then try again.')
    case 429:
      return failed(`Too many briefs are being read right now. Try again ${waitTime(response)}.`)
    case 502:
      if (isObject(body) && body.code === 'refused') {
        return failed('The AI refused this brief. Change it, then try again.')
      }
      return failed('The AI could not read the brief. Try again, or use other words.')
    case 503:
      return failed('The database took too long. Try again in a moment.')
    default:
      return failed('The server could not create the campaign. Try again.')
  }
}

/** Never throws, like createCampaign. */
export async function openCampaign(id: string, signal: AbortSignal): Promise<OpenResult> {
  const answer = await request('GET', campaignPath(id), undefined, signal, OPEN_TIMEOUT_MS)
  if (!answer) {
    return { ...failed('Could not reach the server. Check that it is running, then try again.'), next: 'retry' }
  }

  const { response, body } = answer
  if (response.status === 200 && isOpenedCampaign(body)) return { status: 'ok', campaign: body }
  switch (response.status) {
    case 404:
      return { ...failed('This campaign does not exist.'), next: 'new' }
    case 503:
      return { ...failed('The draft is saved, but counting its audience took too long. Try again in a moment.'), next: 'retry' }
    case 500:
      // Only the server's own message says whether the draft can still be used.
      if (isObject(body) && isString(body.error) && body.error !== '') {
        return { ...failed(sentence(body.error)), next: 'either' }
      }
  }
  return { ...failed('The server could not open the campaign. Try again.'), next: 'retry' }
}

/** Never throws, like createCampaign. Saving the same choice twice is safe. */
export async function setIgnored(
  id: number, index: number, ignored: boolean, signal: AbortSignal,
): Promise<SaveResult> {
  const answer = await request('PUT', `${campaignPath(id)}/unsupported/${index}`, { ignored }, signal, SAVE_TIMEOUT_MS)
  if (!answer) return failed('The server did not answer, so this choice may not be saved. Try again.')
  if (answer.response.status === 200 && isCampaign(answer.body)) return { status: 'ok', campaign: answer.body }
  if (answer.response.status === 409 && saysApproved(answer.body)) return { status: 'approved' }
  return failed('This choice could not be saved. Try again.')
}

/** Never throws, like createCampaign. Saving the same texts twice is safe. */
export async function saveTexts(
  id: number, version: number, texts: Texts, signal: AbortSignal,
): Promise<ChangeResult> {
  const answer = await request('PUT', `${campaignPath(id)}/content`, { version, texts }, signal, SAVE_TIMEOUT_MS)
  if (!answer) return failed('The server did not answer, so your changes may not be saved. Try again.')
  const { response, body } = answer
  if (response.status === 200 && isCampaign(body)) return { status: 'ok', campaign: body }
  switch (response.status) {
    case 409:
      return { status: saysApproved(body) ? 'approved' : 'changed' }
    case 413:
    case 422:
      return failed('A text is too long to save. Each one can have at most 5,000 characters.')
    default:
      return failed('Your changes could not be saved. Try again.')
  }
}

/** Never throws, like createCampaign. Saving the same choice twice is safe. */
export async function setChannels(
  id: number, version: number, chosen: Channel[], signal: AbortSignal,
): Promise<ChangeResult> {
  const input = { version, channels: chosen }
  const answer = await request('PUT', `${campaignPath(id)}/channels`, input, signal, SAVE_TIMEOUT_MS)
  if (!answer) return failed('The server did not answer, so this choice may not be saved. Try again.')
  if (answer.response.status === 200 && isCampaign(answer.body)) return { status: 'ok', campaign: answer.body }
  if (answer.response.status === 409) return { status: saysApproved(answer.body) ? 'approved' : 'changed' }
  return failed('This choice could not be saved. Try again.')
}

/** Never throws, like createCampaign. Saving the same rule twice is safe. After "invalid" nothing was saved. */
export async function setRule(
  id: number, version: number, conditions: Condition[], signal: AbortSignal,
): Promise<ChangeResult | { status: 'invalid' }> {
  const input = { version, rule: { conditions } }
  const answer = await request('PUT', `${campaignPath(id)}/rule`, input, signal, SAVE_TIMEOUT_MS)
  if (!answer) return failed('The server did not answer, so your audience may not be saved. Try again.')
  const { response, body } = answer
  if (response.status === 200 && isCampaign(body)) return { status: 'ok', campaign: body }
  switch (response.status) {
    case 409:
      return { status: saysApproved(body) ? 'approved' : 'changed' }
    case 422:
      return { status: 'invalid' }
    default:
      return failed('Your audience could not be saved. Try again.')
  }
}

/** Counts a rule that isn't saved yet, from the date of the brief. Never throws, like createCampaign. */
export const previewRule = (id: number, conditions: Condition[], signal: AbortSignal) =>
  previewAt(`${campaignPath(id)}/audience`, conditions, signal)

/**
 * Never throws, like createCampaign. Approving the same version twice is safe. After "failed" the
 * campaign may still be approved, when only the answer got lost, so callers open it again.
 */
export async function approveCampaign(id: number, approval: Approval, signal: AbortSignal): Promise<ApproveResult> {
  const answer = await request('POST', `${campaignPath(id)}/approval`, approval, signal, APPROVE_TIMEOUT_MS)
  if (!answer) return failed('The server did not answer. If this campaign is still a draft, try again.')
  const { response, body } = answer
  if (response.status === 200 && isOpenedCampaign(body)) return { status: 'ok', campaign: body }
  if (response.status === 503) {
    return failed('The database took too long. If this campaign is still a draft, try again.')
  }
  switch (isObject(body) ? body.code : undefined) {
    case 'changed':
      return failed('This campaign was changed in another tab, so nothing was approved. Check it again, then approve it.')
    case 'review_changed':
      return failed('The audience or a warning changed, so nothing was approved. Check the numbers again, then approve it.')
    case 'blocked':
      return failed('Something blocks the approval, so nothing was approved.')
    case 'confirm':
      return failed('That is not the number of messages, so nothing was approved.')
    case 'approved':
      return failed('This campaign was already approved in another tab.')
  }
  return failed('This campaign could not be approved. Try again.')
}

/** Never throws, like createCampaign. `after` is the `next` of the page before. */
export async function openMessages(id: number, after: string | null, signal: AbortSignal): Promise<MessagesResult> {
  const place = after === null ? '' : `?after=${encodeURIComponent(after)}`
  const answer = await request('GET', `${campaignPath(id)}/messages${place}`, undefined, signal, OPEN_TIMEOUT_MS)
  const body = answer?.body
  if (answer?.response.status === 200 && isObject(body) && isListOf(body.messages, isMessage) &&
    (body.next === null || isString(body.next))) {
    return { status: 'ok', messages: body.messages, next: body.next }
  }
  return failed('The messages could not be loaded. They are saved, so try again.')
}

/**
 * Lets the AI write the texts of these channels. Never throws. Nothing is shown any more once the
 * signal is aborted, which also stops the AI.
 */
export async function writeTexts(
  id: number, wanted: Channel[], progress: WriteProgress, signal: AbortSignal,
): Promise<WriteResult> {
  // The answer can get lost after the texts were saved, so the campaign has to be read again.
  const lost: WriteResult = {
    ...failed('The connection was lost while the AI was writing. If the texts don’t appear, try again.'), reload: true,
  }
  try {
    const response = await send('POST', `${campaignPath(id)}/content`, { channels: wanted }, signal, WRITE_TIMEOUT_MS)
    if (response.status !== 200 || !response.body) return await explainRefusal(response)
    for await (const { name, data } of readEvents(response.body)) {
      if (signal.aborted) return lost
      if (name === 'start') progress.start()
      else if (name === 'text' && isObject(data) && isTextField(data.field) && isString(data.text)) {
        progress.text(data.field, data.text)
      } else if (name === 'done' && isCampaign(data)) return { status: 'ok', campaign: data }
      else if (name === 'error' && isObject(data) && isString(data.error) && data.error !== '') {
        return { ...failed(sentence(data.error)), reload: saysApproved(data) }
      } else return { ...failed('The server sent something unexpected. Try again.'), reload: true }
    }
  } catch {
    // Handled like a stream that ends too early.
  }
  return lost
}

/** All conflicts have the same status, so only the code says what happened. */
const saysApproved = (body: unknown) => isObject(body) && body.code === 'approved'

/** For an answer that came before the AI started. */
async function explainRefusal(response: Response): Promise<WriteResult> {
  const body = await readBody(response)
  switch (response.status) {
    case 404:
      return { ...failed('This campaign does not exist.'), reload: false }
    case 409:
      // Only the server's own message says whether the texts are there or still being written.
      if (isObject(body) && isString(body.error) && body.error !== '') {
        return { ...failed(sentence(body.error)), reload: true }
      }
      break
    case 429:
      return { ...failed(`The AI is busy right now. Try again ${waitTime(response)}.`), reload: false }
    case 503:
      return { ...failed('The database took too long. Try again in a moment.'), reload: false }
  }
  return { ...failed('The AI could not start writing. Try again.'), reload: false }
}

export const campaignPath = (id: string | number) => `/api/campaigns/${encodeURIComponent(id)}`

function sentence(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}.`
}

function waitTime(response: Response): string {
  const seconds = Number(response.headers.get('Retry-After'))
  if (!Number.isInteger(seconds) || seconds <= 0) return 'in a moment'
  return seconds === 1 ? 'in 1 second' : `in ${seconds} seconds`
}

export function isOneOf<T extends string>(options: readonly T[]) {
  return (value: unknown): value is T => options.some((option) => option === value)
}

export const isChannel = isOneOf(channels)
const isChannelsSource = isOneOf(channelsSources)
const isSource = isOneOf(sources)
const isStatus = isOneOf(statuses)
export const isMessageStatus = isOneOf(messageStatuses)
const isReason = isOneOf(reasons)
const isTextField = isOneOf(textFields)

const isMissingOr = <T>(value: unknown, check: (value: unknown) => value is T): value is T | undefined =>
  value === undefined || check(value)

function isUnsupported(value: unknown): value is Unsupported {
  return isObject(value) && isString(value.text) && isReason(value.reason) && isString(value.explanation)
}

function isUnsupportedItem(value: unknown): value is UnsupportedItem {
  return isUnsupported(value) && 'ignored' in value && isBoolean(value.ignored)
}

function isTexts(value: unknown): value is Texts {
  return (
    isObject(value) &&
    isString(value.sms) &&
    isObject(value.email) &&
    isString(value.email.subject) &&
    isString(value.email.body) &&
    isString(value.first_name_fallback)
  )
}

function isTextProblem(value: unknown): value is TextProblem {
  return isObject(value) && isTextField(value.field) && isString(value.message) && isBoolean(value.warning)
}

function isLength(value: unknown): value is Length {
  return (
    isObject(value) &&
    isCount(value.limit) &&
    isCount(value.recipients) &&
    isCount(value.too_long) &&
    isString(value.longest)
  )
}

function isCampaign(value: unknown): value is Campaign {
  return (
    isObject(value) &&
    isCount(value.id) &&
    isString(value.brief) &&
    isTime(value.as_of) &&
    isListOf(value.description, isString) &&
    isObject(value.rule) &&
    isListOf(value.rule.conditions, isCondition) &&
    value.rule.conditions.length > 0 &&
    isBoolean(value.rule_edited) &&
    isListOf(value.channels, isChannel) &&
    value.channels.length > 0 &&
    isChannelsSource(value.channels_source) &&
    isListOf(value.unsupported, isUnsupportedItem) &&
    isSource(value.ai_source) &&
    isMissingOr(value.ai_fallback, isString) &&
    isMissingOr(value.texts_source, isSource) &&
    isMissingOr(value.texts_fallback, isString) &&
    isStatus(value.status) &&
    isCount(value.version) &&
    isTime(value.created_at) &&
    isTexts(value.texts) &&
    isListOf(value.problems, isTextProblem)
  )
}

function isOpenedCampaign(value: unknown): value is OpenedCampaign {
  return (
    isCampaign(value) &&
    'audience' in value &&
    isObject(value.audience) &&
    isCount(value.audience.total_users) &&
    isCount(value.audience.matched_users) &&
    isObject(value.audience.recipients) &&
    isCount(value.audience.recipients.sms) &&
    isCount(value.audience.recipients.email) &&
    'lengths' in value &&
    isObject(value.lengths) &&
    isLength(value.lengths.sms) &&
    isCount(value.lengths.sms_parts) &&
    isLength(value.lengths.subject) &&
    ('review' in value ? isReview(value.review) : value.status === 'approved') &&
    (!('approved_at' in value) || isTime(value.approved_at))
  )
}

function isMessage(value: unknown): value is Message {
  return (
    isObject(value) &&
    isString(value.id) &&
    isChannel(value.channel) &&
    isString(value.address) &&
    isString(value.subject) &&
    isString(value.body) &&
    isMessageStatus(value.status)
  )
}

function isReview(value: unknown): value is Review {
  return (
    isObject(value) &&
    isString(value.fingerprint) &&
    isObject(value.messages) &&
    isCount(value.messages.sms) &&
    isCount(value.messages.email) &&
    (value.confirm === null || isCount(value.confirm)) &&
    isListOf(value.blockers, isString) &&
    isListOf(value.infos, isReviewInfo)
  )
}

function isReviewInfo(value: unknown): value is ReviewInfo {
  return (
    isObject(value) && isString(value.message) && (value.campaign_id === null || isCount(value.campaign_id))
  )
}
