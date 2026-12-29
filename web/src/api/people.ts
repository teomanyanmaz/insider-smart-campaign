// Types match internal/httpapi/people.go.
import type { Channel } from './campaign'
import { isBoolean, isCount, isListOf, isObject, isString } from './check'
import { failed, request } from './request'

const TIMEOUT_MS = 10_000

export interface Consent {
  /** The server hides most of it. Empty when unknown. */
  address: string
  allowed: boolean
  /** A message on this channel is still in the queue. */
  waiting: boolean
}

export interface Person {
  id: number
  name: string
  sms: Consent
  email: Consent
}

/** `next` is where the next page starts, or null on the last one. */
export type PeopleResult =
  | { status: 'ok'; waiting: boolean; people: Person[]; next: number | null }
  | { status: 'failed'; message: string }

/**
 * Without `after`, the people whose message is still in the queue, or everybody when there are none.
 * With it, everybody after this person. 0 is the start. Never throws, and an aborted request also
 * returns "failed", so callers check their signal.
 */
export async function openPeople(after: number | null, signal: AbortSignal): Promise<PeopleResult> {
  const place = after === null ? '' : `?after=${after}`
  const answer = await request('GET', `/api/people${place}`, undefined, signal, TIMEOUT_MS)
  const body = answer?.body
  if (answer?.response.status === 200 && isObject(body) && isBoolean(body.waiting) &&
    isListOf(body.people, isPerson) && (body.next === null || isCount(body.next))) {
    return { status: 'ok', waiting: body.waiting, people: body.people, next: body.next }
  }
  return failed('The people could not be loaded. Check that the server is running, then try again.')
}

export type ConsentResult = { status: 'ok'; person: Person } | { status: 'failed'; message: string }

/** Never throws, like `openPeople`. */
export async function setConsent(
  id: number, channel: Channel, allowed: boolean, signal: AbortSignal,
): Promise<ConsentResult> {
  const answer = await request('PUT', `/api/people/${id}/consent/${channel}`, { allowed }, signal, TIMEOUT_MS)
  if (answer?.response.status === 200 && isPerson(answer.body)) return { status: 'ok', person: answer.body }
  // Without an answer nobody knows.
  return failed('The change may not have been saved. Click "Refresh" to see how it is now.')
}

function isConsent(value: unknown): value is Consent {
  return isObject(value) && isString(value.address) && isBoolean(value.allowed) && isBoolean(value.waiting)
}

function isPerson(value: unknown): value is Person {
  return isObject(value) && isCount(value.id) && isString(value.name) && isConsent(value.sms) && isConsent(value.email)
}
