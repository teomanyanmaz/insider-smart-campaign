import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { liveStreams, opened, progress, reply, stubServer, visit, words } from '../testing/campaign'

enableAutoUnmount(afterEach)
beforeEach(() => { vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] }) })
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const approved = (changes = {}) => opened({ status: 'approved', version: 3, review: undefined, ...changes })
const status = (page: VueWrapper) => page.get('[data-test=sending-status]').text()
const channels = (page: VueWrapper) => page.findAll('[data-test=sending-channel]')
const texts = (page: VueWrapper) => channels(page).map(words)

async function open() {
  stubServer(() => reply(200, approved()))
  return visit('/campaigns/7')
}

async function wait(ms: number) {
  vi.advanceTimersByTime(ms)
  await flushPromises()
}

test('shows the progress live until everything is sent', async () => {
  const page = await open()
  expect(status(page)).toBe('Loading the progress…')
  expect(liveStreams.map(({ url }) => url)).toEqual(['/api/campaigns/7/progress'])
  const stream = liveStreams[0]!

  await stream.update(progress({ queued: 2197, sent: 1200 }, { queued: 10 }))
  expect(status(page)).toBe('The messages are being sent.')
  expect(texts(page)).toEqual(['SMS 1,200 of 3,397 sent Queued 2,197', 'Email 0 of 10 sent Queued 10'])
  const bar = channels(page)[0]!.get('progress')
  expect([bar.attributes('value'), bar.attributes('max')]).toEqual(['1200', '3397'])

  await stream.update(progress(
    { sent: 3390, failed: 3, unknown: 1, skipped_consent: 2, skipped_address: 1, took_ms: 37_712, average: 90 },
    { sent: 10, took_ms: 240 }, true,
  ))
  expect(status(page)).toBe('Sending is finished.')
  expect(texts(page)).toEqual([
    'SMS 3,390 of 3,397 sent Failed 3 May have arrived 1 Skipped: no consent any more 2 Skipped: address changed 1 ' +
      'Took 37.7 seconds, on average 90 per second.',
    'Email 10 of 10 sent Took less than a second.',
  ])
  expect(channels(page)[0]!.get('progress').attributes('value')).toBe('3397')
  expect(stream.closed).toBe(true)
  await wait(60_000)
  expect(liveStreams).toHaveLength(1)
})

test('comes first on the page, and a draft has none', async () => {
  const page = await open()
  expect(page.get('main section').attributes('aria-labelledby')).toBe('sending-title')
  page.unmount()
  stubServer(() => reply(200, opened()))
  expect((await visit('/campaigns/7')).find('#sending-title').exists()).toBe(false)
  expect(liveStreams).toHaveLength(0)
})

test.each([
  ['the connection breaks', () => liveStreams[0]!.fail()],
  ['nothing arrives any more', () => wait(5000)],
  ['an update is broken', () => liveStreams[0]!.raw('{')],
  ['an update has the wrong shape', () => liveStreams[0]!.update({ finished: true })],
])('marks the numbers as old and connects again when %s', async (_, trouble) => {
  const page = await open()
  await liveStreams[0]!.update(progress({ queued: 5, sent: 5 }))
  await trouble()
  expect(status(page)).toBe('The connection was lost, so these numbers are old. Trying again…')
  expect(texts(page)).toEqual(['SMS 5 of 10 sent Queued 5'])
  expect(channels(page)[0]!.classes()).toContain('old')
  expect(liveStreams[0]!.closed).toBe(true)

  await wait(3000)
  expect(liveStreams).toHaveLength(2)
  await liveStreams[0]!.update(progress({ queued: 9 })) // Too late.
  expect(texts(page)).toEqual(['SMS 5 of 10 sent Queued 5'])
  await liveStreams[1]!.update(progress({ queued: 1, sent: 9 }))
  expect(status(page)).toBe('The messages are being sent.')
  expect(channels(page)[0]!.classes()).not.toContain('old')
})

test('keeps trying when the first connection fails', async () => {
  const page = await open()
  for (let i = 0; i < 3; i++) {
    await liveStreams[i]!.fail()
    expect(status(page)).toBe('The progress could not be loaded. Trying again…')
    await wait(3000)
  }
  await liveStreams[3]!.update(progress({ sent: 1, took_ms: 1000, average: 1 }, {}, true))
  expect(status(page)).toBe('Sending is finished.')
  expect(texts(page)).toEqual(['SMS 1 of 1 sent Took 1 second, on average 1 per second.'])
})

test('a hidden tab holds no connection', async () => {
  const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
  const page = await open()
  await liveStreams[0]!.update(progress({ queued: 5 }))
  hidden.mockReturnValue(true)
  document.dispatchEvent(new Event('visibilitychange'))
  expect(liveStreams[0]!.closed).toBe(true)
  await wait(60_000)
  expect(liveStreams).toHaveLength(1)

  hidden.mockReturnValue(false)
  document.dispatchEvent(new Event('visibilitychange'))
  expect(liveStreams).toHaveLength(2)
  await liveStreams[1]!.update(progress({ sent: 5 }, {}, true))
  expect(status(page)).toBe('Sending is finished.')
  document.dispatchEvent(new Event('visibilitychange'))
  expect(liveStreams).toHaveLength(2) // It is finished, so there is nothing to follow.
})

test('leaving the page closes the stream', async () => {
  const page = await open()
  page.unmount()
  expect(liveStreams[0]!.closed).toBe(true)
  document.dispatchEvent(new Event('visibilitychange'))
  await wait(60_000)
  expect(liveStreams).toHaveLength(1)
})

test('another campaign gets its own stream', async () => {
  stubServer((call) => reply(200, approved(call.endsWith('/8') ? { id: 8 } : {})))
  const page = await visit('/campaigns/7')
  await liveStreams[0]!.update(progress({ sent: 1 }, {}, true))
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  expect(liveStreams.map(({ url }) => url)).toEqual(['/api/campaigns/7/progress', '/api/campaigns/8/progress'])
  expect(status(page)).toBe('Loading the progress…')
})
