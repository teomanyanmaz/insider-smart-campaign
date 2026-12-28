// Shared by the tests of the campaign pages.
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { vi } from 'vitest'
import { createRouter, createWebHistory } from 'vue-router'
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
  ...changes,
})

export const reply = (status: number, body: unknown, headers = {}) =>
  new Response(JSON.stringify(body), { status, headers })

export interface Sent {
  call: string
  body: unknown
  signal: AbortSignal
}

/** Replaces the server. It ignores the abort signal, so late answers really arrive. */
export function stubServer(answer: (call: string, body: unknown) => Response | Promise<Response>): Sent[] {
  const sent: Sent[] = []
  vi.stubGlobal('fetch', vi.fn(async (url: string, init: RequestInit) => {
    const call = `${init.method} ${url}`
    const body: unknown = init.body === undefined ? undefined : JSON.parse(String(init.body))
    sent.push({ call, body, signal: init.signal! })
    return answer(call, body)
  }))
  return sent
}

/** A promise that the test settles itself. */
export function later() {
  let answer!: (response: Response) => void
  const promise = new Promise<Response>((resolve) => { answer = resolve })
  return { promise, answer }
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

export const button = (page: VueWrapper, name: string) => page.findAll('button').find((b) => b.text() === name)!
export const path = () => window.location.pathname
