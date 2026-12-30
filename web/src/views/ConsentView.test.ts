import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, liveStreams, overview, progress, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const consent = { address: '••• 2233', allowed: true, waiting: true }
const list = (id: number, waiting: boolean) =>
  reply(200, { waiting, people: [{ id, name: `Person ${id}`, sms: consent, email: consent }], next: null })

test('shows who is waiting as soon as a campaign is being sent', async () => {
  const answers = [list(1, false), list(9, true)]
  const calls = stubServer(() => answers.shift()!, true)
  const page = await visit('/consent')
  expect(page.get('h1').text()).toBe('Consent')
  expect(page.get('nav .router-link-active').text()).toBe('Consent')
  await liveStreams[0]!.update(overview())
  expect(page.get('[data-test=consent-status]').text()).toBe('All users.')

  await liveStreams[0]!.update(overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 5 }) }] }))
  await flushPromises()
  expect(calls).toHaveLength(2)
  expect(page.get('[data-test=person]').text()).toContain('Person 9')
  expect(page.get('[data-test=consent-status]').text()).toContain('was in the queue')
  page.unmount()
  expect(liveStreams[0]!.closed).toBe(true)
})

test('does not say that the queue is empty while the connection is lost', async () => {
  const answers = [list(1, false), list(9, true)]
  stubServer(() => answers.shift()!, true)
  const page = await visit('/consent')
  await liveStreams[0]!.update(overview())
  await liveStreams[0]!.fail()
  await button(page, 'Refresh').trigger('click')
  await flushPromises()
  expect(page.get('[data-test=consent-status]').text()).toContain('was in the queue')
  expect(page.get('[data-test=person]').text()).toContain('Message in the queue')
})

test('notices that sending started while the connection was lost', async () => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  const answers = [list(1, false), list(9, true)]
  stubServer(() => answers.shift()!, true)
  const page = await visit('/consent')
  await liveStreams[0]!.update(overview())
  await liveStreams[0]!.fail()
  vi.runOnlyPendingTimers()
  vi.useRealTimers()
  await liveStreams[1]!.update(overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 5 }) }] }))
  await flushPromises()
  expect(page.get('[data-test=person]').text()).toContain('Person 9')
})

test('gets the focus from the link on the dashboard, but not from the menu', async () => {
  stubServer((call) => (call.includes('people') ? list(9, true) : reply(200, { campaigns: [], next: null })), true)
  const page = await visit('/campaigns')
  await liveStreams[0]!.update(overview({ sending: [{ campaign_id: 9, progress: progress({ queued: 5 }) }] }))
  const link = page.get<HTMLElement>('main a[href="/consent"]')
  link.element.focus()
  await link.trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(page.get('h1').element)

  await page.vm.$router.push('/campaigns')
  await flushPromises()
  const menu = page.get<HTMLElement>('nav a[href="/consent"]')
  menu.element.focus()
  await menu.trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(menu.element)
})
