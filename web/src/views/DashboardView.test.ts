import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import {
  activity, button, later, liveStreams, overview, path, progress, reply, stubServer, visit, words,
} from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const created = '2026-12-28T21:30:00Z' // Already the 29th in Turkey.
const approvedAt = '2026-12-29T10:00:00Z'
const draft = (id: number, changes = {}) =>
  ({ id, brief: `Brief ${id}`, channels: ['email'], created_at: created, approved_at: null, progress: null, ...changes })
const approved = (id: number, sent: ReturnType<typeof progress>, changes = {}) =>
  draft(id, { channels: ['sms', 'email'], approved_at: approvedAt, progress: sent, ...changes })

/** Answers the list with these pages, in order. The last one stays. */
function server(...pages: (() => Response | Promise<Response>)[]) {
  const sent = stubServer(() => (pages.length > 1 ? pages.shift()! : pages[0]!)())
  return () => sent.map(({ call }) => call)
}
const list = (campaigns: unknown[], next: number | null = null) => () => reply(200, { campaigns, next })
const rows = (page: VueWrapper) => page.findAll('[data-test=campaign]').map(words)
const rate = (page: VueWrapper, channel: string) => words(page.get(`[data-test=rate-${channel}]`))
const status = (page: VueWrapper) => page.get('[data-test=rate-status]').text()

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

test('shows the rate per channel and all campaigns', async () => {
  server(list([
    approved(9, progress({ queued: 2197, sent: 1200 }, { sent: 3 })), draft(8),
    approved(7, progress({ sent: 9, failed: 1 }, {}, true), { channels: ['sms'] }),
  ]))
  const page = await visit('/campaigns')
  expect(page.get('h1').text()).toBe('Dashboard')
  expect(status(page)).toBe('Loading the live numbers…')
  await liveStreams[0]!.update(overview({
    per_second: { sms: 88, email: 0 }, sending: [{ campaign_id: 9, progress: progress({ queued: 2197, sent: 1200 }, { sent: 3 }) }],
  }))
  expect(liveStreams[0]!.url).toBe('/api/dashboard/events')
  expect(status(page)).toBe('1 campaign is being sent.')
  expect(rate(page, 'sms')).toBe('SMS 88 per second Limit 100')
  expect(rate(page, 'email')).toBe('Email 0 per second Limit 100')
  expect(rows(page)).toEqual([
    expect.stringMatching(/^Brief 9 Sending SMS and email Approved 29 Dec 2026,? 13:00 1,203 of 3,400 sent$/),
    expect.stringMatching(/^Brief 8 Draft Email Created 29 Dec 2026,? 00:30$/),
    expect.stringMatching(/^Brief 7 Finished SMS Approved 29 Dec 2026,? 13:00 9 of 10 sent$/),
  ])
})

test('shows first what is being sent, with the progress of each channel', async () => {
  server(list([approved(9, progress({ queued: 6, sent: 4 }, { queued: 1 }))]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview({
    sending: [
      { campaign_id: 9, progress: progress({ queued: 5, sent: 4, failed: 1 }, { sent: 1 }) },
      { campaign_id: 2, progress: progress({ queued: 3 }) }, // Too old for the first page of the list.
    ],
  }))
  expect(page.findAll('h2').map((h) => h.text()).slice(0, 3)).toEqual(['Being sent now', 'Send rate', 'Campaigns'])
  const sending = page.findAll('[data-test=sending]')
  expect(sending.map(words)).toEqual(['Brief 9 SMS 4 of 10 sent Email 1 of 1 sent', 'Campaign 2 SMS 0 of 3 sent'])
  expect(sending[0]!.get('a').attributes('href')).toBe('/campaigns/9')
  const bar = sending[0]!.get('progress')
  expect([bar.attributes('value'), bar.attributes('max')]).toEqual(['5', '10'])

  ;(sending[0]!.get('a').element as HTMLElement).focus()
  await liveStreams[0]!.update(overview())
  expect(page.find('[data-test=sending]').exists()).toBe(false)
  expect(document.activeElement?.textContent).toBe('Being sent now') // The link that had the focus is gone.
})

test('leads to the consents only while something is being sent', async () => {
  server(list([approved(9, progress({ queued: 6 }))]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 6 }) }] }))
  const link = page.get<HTMLElement>('main a[href="/consent"]')
  expect(link.text()).toBe('Withdraw a consent')
  link.element.focus()
  await liveStreams[0]!.update(overview())
  expect(page.find('main a[href="/consent"]').exists()).toBe(false)
  expect(document.activeElement?.textContent).toBe('Being sent now')
})

test('the menu has the button for a new campaign, and a cut off brief can be read in full', async () => {
  server(list([draft(1)]))
  const page = await visit('/campaigns')
  expect(page.get('nav a[href="/campaigns/new"]').text()).toBe('New campaign')
  expect(page.get('[data-test=campaign] a').attributes('title')).toBe('Brief 1')
})

test('a click opens the campaign', async () => {
  server(list([draft(8)]))
  const page = await visit('/campaigns')
  expect(page.get('nav .router-link-active').text()).toBe('Dashboard')
  await page.get('[data-test=campaign] a').trigger('click')
  await flushPromises()
  await vi.waitFor(() => expect(path()).toBe('/campaigns/8'))
  expect(liveStreams[0]!.closed).toBe(true)
})

test('the numbers in the list follow the stream', async () => {
  const calls = server(
    list([approved(9, progress({ queued: 10 }))]), list([approved(9, progress({ queued: 10 }))]),
    list([approved(9, progress({ sent: 10 }, {}, true))]),
  )
  const page = await visit('/campaigns')
  const sending = (sent: number) =>
    overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 10 - sent, sent }) }] })
  await liveStreams[0]!.update(sending(4))
  expect(rows(page)[0]).toContain('4 of 10 sent')
  await liveStreams[0]!.update(sending(7))
  expect(rows(page)[0]).toContain('7 of 10 sent')
  expect(calls()).toHaveLength(2) // The first update shows that nothing was missed.
  // The stream leaves out finished campaigns, so the list has to say how it ended.
  await liveStreams[0]!.update(overview())
  expect(calls()).toHaveLength(3)
  expect(rows(page)[0]).toMatch(/Finished.*10 of 10 sent/)
  await liveStreams[0]!.update(overview())
  expect(calls()).toHaveLength(3)
  expect(status(page)).toBe('Nothing is being sent right now.')
})

test('the last live numbers stay while the final ones are loading, and when that fails', async () => {
  const final = later()
  const old = list([approved(9, progress({ queued: 10 }))], 9)
  server(old, old, () => final.promise, list([approved(9, progress({ sent: 10 }, {}, true))]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 3, sent: 7 }) }] }))
  ;(button(page, 'Show more').element as HTMLButtonElement).focus()
  await liveStreams[0]!.update(overview())
  expect(rows(page)[0]).toContain('7 of 10 sent')
  final.answer(reply(503, { error: '' }))
  await flushPromises()
  expect(rows(page)[0]).toContain('7 of 10 sent')
  expect(document.activeElement).toBe(button(page, 'Try again').element) // It replaced "Show more".
  await click(page, 'Try again')
  expect(rows(page)[0]).toMatch(/Finished.*10 of 10 sent/)
})

test('a draft in the stream was approved, even when the last approval is an older one', async () => {
  const calls = server(list([draft(8)]), list([draft(8)]), list([approved(8, progress({ queued: 10 }))]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview())
  expect(calls()).toHaveLength(2)
  const now = overview({ sending: [{ campaign_id: 8, progress: progress({ queued: 6, sent: 4 }) }] })
  await liveStreams[0]!.update(now)
  await liveStreams[0]!.update(now)
  expect(calls()).toHaveLength(3)
  expect(rows(page)[0]).toMatch(/Sending.*Approved.*4 of 10 sent/)
})

test('a campaign that is approved meanwhile appears, even when it was never in the stream', async () => {
  const answers = [list([draft(8)]), list([draft(8)]), list([approved(8, progress({}, { sent: 1 }, true))])]
  server(...answers)
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview({ last_approved_at: null }))
  expect(rows(page)[0]).toContain('Draft')
  await liveStreams[0]!.update(overview({ last_approved_at: '2026-12-29T10:05:00Z' }))
  expect(rows(page)[0]).toMatch(/Finished.*1 of 1 sent/)
})

test('shows more campaigns, and loads all of them again', async () => {
  const more = later()
  const calls = server(
    list([draft(9)], 9), list([draft(9)], 9), () => more.promise,
    list([draft(10), draft(9)], 9), list([draft(8)]),
  )
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview())
  await click(page, 'Show more')
  await click(page, 'Show more') // Still loading.
  more.answer(reply(200, { campaigns: [draft(8)], next: null }))
  await flushPromises()
  expect(calls().slice(2)).toEqual(['GET /api/dashboard?before=9'])
  expect(page.findAll('[data-test=campaign] a').map((a) => a.text())).toEqual(['Brief 9', 'Brief 8'])
  expect(document.activeElement?.textContent).toBe('Brief 8')
  expect(button(page, 'Show more')).toBeUndefined()

  await liveStreams[0]!.update(overview({ last_approved_at: '2026-12-29T10:05:00Z' }))
  expect(rows(page)).toHaveLength(2) // As many as before. The rest is behind "Show more".
  expect(button(page, 'Show more')).toBeDefined()
})

test('says when there are none', async () => {
  server(list([]))
  const page = await visit('/campaigns')
  expect(page.get('[data-test=list-status]').text()).toBe('There are no campaigns yet.')
  expect(page.findAll('main a').map((a) => a.text())).toEqual(['Create a campaign'])
})

test.each([
  ['the database is slow', async () => reply(503, { error: '' })],
  ['there is no connection', async () => { throw new TypeError('network error') }],
  ['a campaign has the wrong shape', async () => reply(200, { campaigns: [draft(1, { progress: {} })], next: null })],
  ['the place of the next page is missing', async () => reply(200, { campaigns: [draft(1)] })],
])('can try again when %s', async (_, failure) => {
  server(failure, list([draft(1)]))
  const page = await visit('/campaigns')
  expect(page.get('[role=alert]').text()).toContain('The campaigns could not be loaded.')
  await liveStreams[0]!.update(overview()) // The rate doesn't depend on the list.
  expect(status(page)).toBe('Nothing is being sent right now.')
  expect(rows(page)).toEqual([])
  await click(page, 'Try again')
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(rows(page)).toHaveLength(1)
})

test('says when the live numbers are old, and keeps the list', async () => {
  server(list([draft(1)]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.fail()
  expect(status(page)).toBe('The live numbers could not be loaded. Trying again…')
  expect(rows(page)).toHaveLength(1)
})

test('says what went wrong while the details are closed', async () => {
  server(list([]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview())
  const note = () => page.get('[data-test=delivery-note]').text()
  expect(note()).toBe('0 waiting for a retry, 0 failed')
  await liveStreams[0]!.update(overview({
    channels: {
      sms: activity({ retrying: 1000, messages: { failed: 1, unknown: 2 } }),
      email: activity({ retrying: 200, messages: { failed: 3, unknown: 1 } }),
    },
  }))
  expect(note()).toBe('1,200 waiting for a retry, 4 failed, 3 may have arrived')
})

test('shows pauses, retries, totals and failures', async () => {
  server(list([]))
  const page = await visit('/campaigns')
  expect(page.text()).not.toContain('Recent failures') // Nobody knows them yet.
  const failure = { id: 5, at: approvedAt, campaign_id: 7, channel: 'email', address: 'a•••@example.com', reason: 'timeout', status: 'queued' }
  await liveStreams[0]!.update(overview({
    channels: {
      sms: activity({ paused_ms: 2400, seconds: [{ requests: 90, failed: 4 }, { requests: 1, failed: 1 }] }),
      email: activity({ retrying: 1204, messages: { queued: 1300, sent: 20, skipped_consent: 1 }, requests: { accepted: 20, timeout: 3 } }),
    },
    failures: [failure, { ...failure, id: 4, channel: 'sms', address: '••• 2233', reason: 'refused', status: 'failed' }],
  }))
  expect(page.get('[data-test=pause-sms]').text()).toBe('Paused by the provider for 3 more seconds')
  expect(page.find('[data-test=pause-email]').exists()).toBe(false)
  expect(words(page.get('[data-test=graph-sms] figcaption'))).toBe('Last minute: 91 requests, 5 failed')

  const table = (title: string) => page.get(`[data-test="${title}"]`).findAll('tbody tr').map(words)
  expect(table('Messages')).toEqual([
    'Queued 0 1,300', 'of these, waiting for a retry 0 1,204', 'Sent 0 20', 'Failed 0 0', 'May have arrived 0 0',
    'Skipped: no consent any more 0 1', 'Skipped: address changed 0 0',
  ])
  expect(table('Requests to the provider')).toContain('No answer in time 0 3')
  expect(page.findAll('[data-test=failure]').map(words)).toEqual([
    'No answer in time 13:00:00 · Email to a•••@example.com · Campaign 7 Will be tried again',
    'Refused for good 13:00:00 · SMS to ••• 2233 · Campaign 7 Failed',
  ])
  expect(page.get('[data-test=failure] a').attributes('href')).toBe('/campaigns/7')

  await liveStreams[0]!.update(overview())
  expect(page.find('[data-test=pause-sms]').exists()).toBe(false)
  expect(page.get('[data-test=no-failures]').text()).toBe('No failures so far, apart from requests that were too many for the provider.')
})

test.each([
  ['a channel is missing', { channels: { sms: activity() } }],
  ['a result is missing', { channels: { sms: activity(), email: activity({ requests: { timeout: undefined } }) } }],
  ['a failure has an unknown reason', { failures: [{ id: 1, at: approvedAt, campaign_id: 7, channel: 'sms', address: '', reason: 'magic', status: 'sent' }] }],
])('does not show live numbers when %s', async (_, changes) => {
  server(list([]))
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview(changes))
  expect(status(page)).toBe('The live numbers could not be loaded. Trying again…')
})

test('shows a brief as plain text', async () => {
  server(list([draft(1, { brief: '<img src=x onerror=alert(1)>' })]))
  const page = await visit('/campaigns')
  expect(page.find('img').exists()).toBe(false)
  expect(rows(page)[0]).toContain('<img src=x')
})
