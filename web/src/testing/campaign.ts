// Shared by the tests of the campaign pages.
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { vi } from 'vitest'
import { createRouter, createWebHistory } from 'vue-router'
import type { Condition } from '../api/segment'
import App from '../App.vue'
import { routes } from '../router'

export const exampleBrief = 'İstanbul’da son 30 günde sepetini terk eden kullanıcılara yaz'

export const item = (text: string, reason = 'unknown_field', ignored = false) => ({
  text, reason, explanation: `Explains ${text}.`, ignored,
})

/** What POST and PUT return. */
export const draft = (changes = {}) => ({
  id: 7,
  brief: exampleBrief,
  as_of: '2026-12-26T12:00:00Z',
  description: ['Lives in İstanbul', 'Abandoned a cart in the last 30 days'],
  rule: {
    conditions: [
      { field: 'city', op: 'in', value: ['İstanbul'] }, { field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } },
    ] as Condition[],
  },
  rule_edited: false,
  channels: ['email'],
  channels_source: 'default',
  unsupported: [] as ReturnType<typeof item>[],
  ai_source: 'mock',
  status: 'draft',
  version: 1,
  created_at: '2026-12-26T12:00:01Z',
  texts: { sms: '', email: { subject: '', body: '' }, first_name_fallback: '' },
  problems: [{ field: 'body', message: 'There is no email text yet.', warning: false }],
  ...changes,
})

/** What GET returns. */
export const opened = (changes = {}) => ({
  ...draft(),
  audience: { total_users: 5000, matched_users: 1200, recipients: { sms: 600, email: 400 } },
  lengths: {
    sms: { limit: 160, recipients: 600, too_long: 0, longest: '' },
    sms_parts: 0,
    subject: { limit: 80, recipients: 400, too_long: 0, longest: '' },
  },
  review: review(),
  ...changes,
})

/** What to know before approving, for a draft without texts. */
export const review = (changes = {}) => ({
  fingerprint: 'f1',
  messages: { sms: 0, email: 400 },
  confirm: null as number | null,
  blockers: ['Email text: There is no email text yet.'],
  infos: [] as { message: string; campaign_id: number | null }[],
  ...changes,
})

export const reply = (status: number, body: unknown, headers = {}) =>
  new Response(JSON.stringify(body), { status, headers })

export interface Sent {
  call: string
  body: unknown
  signal: AbortSignal
}

/**
 * Replaces the server. It ignores the abort signal, so late answers really arrive. Every approved
 * campaign loads its messages, and the dashboard its consent list. Tests about something else get
 * empty lists, which aren't recorded.
 */
export function stubServer(
  answer: (call: string, body: unknown) => Response | Promise<Response>, answersLists = false,
): Sent[] {
  const sent: Sent[] = []
  liveStreams.length = 0
  vi.stubGlobal('EventSource', LiveStream)
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
    const call = `${init.method} ${url}`
    if (!answersLists && /^GET .*\/messages$/.test(call)) return reply(200, { messages: [], next: null })
    if (!answersLists && call === 'GET /api/people') return reply(200, { waiting: false, people: [], next: null })
    const body: unknown = init.body === undefined ? undefined : JSON.parse(String(init.body))
    sent.push({ call, body, signal: init.signal! })
    return answer(call, body)
  }))
  return sent
}

/** Every stream of live numbers that the page opened, in order. */
export const liveStreams: LiveStream[] = []

/** Replaces the browser's EventSource. The test sends the updates itself. */
class LiveStream extends EventTarget {
  closed = false
  constructor(readonly url: string) {
    super()
    liveStreams.push(this)
  }

  close() { this.closed = true }
  update(data: unknown) { return this.raw(JSON.stringify(data)) }
  raw(data: string) { this.dispatchEvent(new MessageEvent('update', { data })); return flushPromises() }
  fail() { this.dispatchEvent(new Event('error')); return flushPromises() }
}

/** How many messages of a channel have each status. */
export const counts = (changes = {}) => ({
  queued: 0, sent: 0, failed: 0, unknown: 0, skipped_consent: 0, skipped_address: 0, took_ms: null, average: null, ...changes,
})

export const progress = (sms = {}, email = {}, finished = false) => ({ finished, sms: counts(sms), email: counts(email) })

/** What a channel did so far, on the dashboard. `seconds` are the newest ones. */
export const activity = (
  { messages = {}, requests = {}, seconds = [], ...changes }: {
    messages?: object; requests?: object; seconds?: { requests: number; failed: number }[]; paused_ms?: number; retrying?: number
  } = {},
) => ({
  paused_ms: 0,
  retrying: 0,
  messages: { queued: 0, sent: 0, failed: 0, unknown: 0, skipped_consent: 0, skipped_address: 0, ...messages },
  requests: {
    accepted: 0, limited: 0, server_error: 0, timeout: 0, dropped: 0, no_connection: 0, refused: 0, unexpected: 0, ...requests,
  },
  seconds: [...Array.from({ length: 60 - seconds.length }, () => ({ requests: 0, failed: 0 })), ...seconds],
  ...changes,
})

/** One event of the live dashboard. */
export const overview = (changes = {}) => ({
  per_second: { sms: 0, email: 0 },
  limit: 100,
  sending: [],
  last_approved_at: '2026-12-29T10:00:00Z',
  channels: { sms: activity(), email: activity() },
  failures: [],
  ...changes,
})

/** A promise that the test settles itself. */
export function later() {
  let answer!: (response: Response) => void
  const promise = new Promise<Response>((resolve) => { answer = resolve })
  return { promise, answer }
}

/** What POST …/content returns. The test sends the events itself. */
export function eventStream() {
  let controller!: ReadableStreamDefaultController<Uint8Array>
  const body = new ReadableStream<Uint8Array>({ start: (c) => { controller = c } })
  const bytes = (name: string, data: unknown) =>
    new TextEncoder().encode(`event: ${name}\ndata: ${JSON.stringify(data)}\n\n`)
  /** Waits until the page has shown it. */
  const settle = async () => {
    for (let i = 0; i < 3; i++) await flushPromises()
  }
  return {
    response: new Response(body, { status: 200, headers: { 'Content-Type': 'text/event-stream' } }),
    bytes,
    raw: (piece: Uint8Array) => { controller.enqueue(piece); return settle() },
    send: (name: string, data: unknown) => { controller.enqueue(bytes(name, data)); return settle() },
    end: () => { controller.close(); return settle() },
    breakOff: () => { controller.error(new TypeError('network error')); return settle() },
  }
}

/** Opens the whole app at a path, with the real routes and browser history. */
export async function visit(path: string, state: unknown = null) {
  window.history.replaceState(state, '', path)
  const router = createRouter({ history: createWebHistory(), routes })
  const page = mount(App, { attachTo: document.body, global: { plugins: [router] } })
  await router.isReady()
  await flushPromises()
  return page
}

/** What is on screen, with a space between elements. `text()` puts them right after each other. */
export function words(part: { element: Node }): string {
  const texts = document.createTreeWalker(part.element, NodeFilter.SHOW_TEXT)
  const found: string[] = []
  while (texts.nextNode()) found.push(texts.currentNode.textContent!.trim())
  return found.filter((text) => text !== '').join(' ')
}

export const button = (page: VueWrapper, name: string) => page.findAll('button').find((b) => b.text() === name)!
export const path = () => window.location.pathname
