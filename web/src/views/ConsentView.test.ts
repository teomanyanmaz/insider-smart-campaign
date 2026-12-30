import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { liveStreams, overview, progress, reply, stubServer, visit } from '../testing/campaign'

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
