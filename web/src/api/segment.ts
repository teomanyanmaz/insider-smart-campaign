// Types match internal/httpapi/segment.go, and fields.go and periods.go in internal/segment.
import { isCount, isListOf, isObject, isString, isTime, readBody } from './check'

const kinds = ['cities', 'days_ago', 'period', 'number', 'true'] as const

/** `kind` says what the value looks like. A field can have operators of different kinds. */
export interface Operator {
  name: string
  label: string
  kind: (typeof kinds)[number]
}

export interface Field {
  name: string
  label: string
  unit: string
  operators: Operator[]
  min: number
  max: number
}

export interface Period {
  name: string
  label: string
  group: string
}

export interface SegmentFields {
  fields: Field[]
  cities: string[]
  periods: Period[]
  max_conditions: number
}

export interface Condition {
  field: string
  op: string
  value: string[] | { days_ago: number } | { period: string } | number | true
}

export interface Audience {
  description: string[]
  as_of: string
  total_users: number
  matched_users: number
  recipients: { sms: number; email: number }
}

/** `condition` is the position in the rule, or null when it is about the whole rule. */
export interface Problem {
  condition: number | null
  message: string
}

export type PreviewResult =
  | { status: 'ok'; audience: Audience }
  | { status: 'invalid'; problems: Problem[] }
  | { status: 'failed'; message: string }

const FIELDS_TIMEOUT_MS = 5000
const PREVIEW_TIMEOUT_MS = 15_000 // Longer than the server's own time limits.

/** Throws when the list can't be loaded or doesn't have the expected shape. */
export async function fetchSegmentFields(): Promise<SegmentFields> {
  const response = await fetch('/api/segment/fields', { signal: AbortSignal.timeout(FIELDS_TIMEOUT_MS) })
  if (!response.ok) throw new Error(`unexpected status ${response.status}`)
  const body: unknown = await response.json()
  if (!isSegmentFields(body)) throw new Error('unexpected response')
  return body
}

/** Never throws. An aborted request also returns "failed", so callers check their signal. */
export const previewAudience = (conditions: Condition[], signal: AbortSignal) =>
  previewAt('/api/segment/preview', conditions, signal)

/** Like previewAudience, for any address that counts a rule. */
export async function previewAt(url: string, conditions: Condition[], signal: AbortSignal): Promise<PreviewResult> {
  let response: Response
  let body: unknown
  try {
    response = await fetch(url, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ conditions }),
      signal: AbortSignal.any([signal, AbortSignal.timeout(PREVIEW_TIMEOUT_MS)]),
    })
    body = await readBody(response)
  } catch {
    return failed('Could not reach the server. Check that it is running, then try again.')
  }

  if (response.status === 200 && isAudience(body)) return { status: 'ok', audience: body }
  if (response.status === 422 && hasProblems(body)) return { status: 'invalid', problems: body.problems }
  switch (response.status) {
    case 400:
      return failed('The server could not read this rule. Try again, or change the last condition you edited.')
    case 409: // Only for the audience of a campaign.
      return failed('This campaign is already approved, so its audience can’t be changed any more.')
    case 413:
      return failed('This rule is too large. Remove some conditions or cities.')
    case 503:
      return failed('Counting took too long. Try again in a moment.')
    default:
      return failed('The server could not count the audience. Try again.')
  }
}

function failed(message: string): PreviewResult {
  return { status: 'failed', message }
}

export function isCondition(value: unknown): value is Condition {
  return isObject(value) && isString(value.field) && isString(value.op) && isConditionValue(value.value)
}

function isConditionValue(value: unknown): value is Condition['value'] {
  if (value === true || isCount(value) || isListOf(value, isString)) return true
  return isObject(value) && (isCount(value.days_ago) || isString(value.period))
}

function isOperator(value: unknown): value is Operator {
  return (
    isObject(value) && isString(value.name) && isString(value.label) && kinds.some((kind) => kind === value.kind)
  )
}

function isPeriod(value: unknown): value is Period {
  return isObject(value) && isString(value.name) && isString(value.label) && isString(value.group)
}

function isField(value: unknown): value is Field {
  return (
    isObject(value) &&
    isString(value.name) &&
    isString(value.label) &&
    isString(value.unit) &&
    isListOf(value.operators, isOperator) &&
    value.operators.length > 0 &&
    isCount(value.min) &&
    isCount(value.max)
  )
}

function isSegmentFields(value: unknown): value is SegmentFields {
  return (
    isObject(value) &&
    isListOf(value.fields, isField) &&
    value.fields.length > 0 &&
    isListOf(value.cities, isString) &&
    isListOf(value.periods, isPeriod) &&
    isCount(value.max_conditions)
  )
}

function isAudience(value: unknown): value is Audience {
  return (
    isObject(value) &&
    isListOf(value.description, isString) &&
    isTime(value.as_of) &&
    isCount(value.total_users) &&
    isCount(value.matched_users) &&
    isObject(value.recipients) &&
    isCount(value.recipients.sms) &&
    isCount(value.recipients.email)
  )
}

function isProblem(value: unknown): value is Problem {
  return isObject(value) && (value.condition === null || isCount(value.condition)) && isString(value.message)
}

function hasProblems(value: unknown): value is { problems: Problem[] } {
  return isObject(value) && isListOf(value.problems, isProblem) && value.problems.length > 0
}
