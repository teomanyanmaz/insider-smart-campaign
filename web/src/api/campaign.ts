// Types match internal/httpapi/campaign.go, internal/content/check.go, and draft.go and suggestion.go
// in internal/campaign.
import { isBoolean, isCount, isListOf, isObject, isString, isTime, readBody } from './check'

const channels = ['sms', 'email'] as const
const channelsSources = ['brief', 'default', 'marketer'] as const
const sources = ['mock', 'claude'] as const
const textFields = ['sms', 'subject', 'body', 'first_name_fallback'] as const
const reasons = [
  'unknown_field', 'no_exact_value', 'either_or', 'separate_groups', 'channel', 'timing', 'consent', 'not_understood',
] as const

export type Channel = (typeof channels)[number]
export type ChannelsSource = (typeof channelsSources)[number]
export type Source = (typeof sources)[number]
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
  channels: Channel[]
  channels_source: ChannelsSource
  unsupported: UnsupportedItem[]
  ai_source: Source
  status: string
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
}

export type CreateResult =
  | { status: 'ok'; campaign: Campaign }
  | { status: 'no_audience'; unsupported: Unsupported[] }
  | { status: 'failed'; message: string }

/** `next` says what can help: the same request again, a new campaign, or either. */
export type OpenResult =
  | { status: 'ok'; campaign: OpenedCampaign }
  | { status: 'failed'; message: string; next: 'retry' | 'new' | 'either' }

export type SaveResult = { status: 'ok'; campaign: Campaign } | { status: 'failed'; message: string }

// Longer than the server's own time limits, so that its answer arrives.
const CREATE_TIMEOUT_MS = 50_000
const OPEN_TIMEOUT_MS = 15_000
const SAVE_TIMEOUT_MS = 10_000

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
      if (isObject(body) && isListOf(body.unsupported, isUnsupported)) {
        return { status: 'no_audience', unsupported: body.unsupported }
      }
      return failed('The brief is empty or too long. Change it, then try again.')
    case 429:
      return failed(`Too many briefs are being read right now. Try again ${waitTime(response)}.`)
    case 502:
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
  return failed('This choice could not be saved. Try again.')
}

/** Undefined when no complete answer arrived. */
async function request(method: string, url: string, input: unknown, signal: AbortSignal, timeout: number) {
  try {
    const response = await fetch(url, {
      method,
      ...(input !== undefined && {
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(input),
      }),
      signal: AbortSignal.any([signal, AbortSignal.timeout(timeout)]),
    })
    return { response, body: await readBody(response) }
  } catch {
    return undefined
  }
}

const campaignPath = (id: string | number) => `/api/campaigns/${encodeURIComponent(id)}`

function failed(message: string): { status: 'failed'; message: string } {
  return { status: 'failed', message }
}

function sentence(text: string): string {
  return `${text.charAt(0).toUpperCase()}${text.slice(1)}.`
}

function waitTime(response: Response): string {
  const seconds = Number(response.headers.get('Retry-After'))
  if (!Number.isInteger(seconds) || seconds <= 0) return 'in a moment'
  return seconds === 1 ? 'in 1 second' : `in ${seconds} seconds`
}

function isOneOf<T extends string>(options: readonly T[]) {
  return (value: unknown): value is T => options.some((option) => option === value)
}

const isChannel = isOneOf(channels)
const isChannelsSource = isOneOf(channelsSources)
const isSource = isOneOf(sources)
const isReason = isOneOf(reasons)
const isTextField = isOneOf(textFields)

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
    isListOf(value.channels, isChannel) &&
    value.channels.length > 0 &&
    isChannelsSource(value.channels_source) &&
    isListOf(value.unsupported, isUnsupportedItem) &&
    isSource(value.ai_source) &&
    isString(value.status) &&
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
    isLength(value.lengths.subject)
  )
}
