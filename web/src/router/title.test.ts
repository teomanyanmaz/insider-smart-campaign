import { enableAutoUnmount, flushPromises } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import { opened, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

beforeEach(() => {
  stubServer((call) => {
    if (call === 'GET /api/campaigns/7') return reply(200, opened())
    if (call === 'GET /api/campaigns/8') return reply(200, opened({ id: 8, status: 'approved' }))
    return reply(503, {})
  })
})

test.each([
  ['/campaigns/new', 'New campaign'],
  ['/campaigns', 'Dashboard'],
  ['/campaigns/7', 'Campaign draft 7'],
  ['/campaigns/8', 'Approved campaign 8'],
  ['/audience', 'Audience'],
  ['/consent', 'Consent'],
  ['/status', 'System status'],
  ['/nothing-here', 'Page not found'],
])('the browser tab of %s is named after the page', async (path, name) => {
  await visit(path)
  expect(document.title).toBe(`${name} | Edge campaign`)
})

test('the name follows when another campaign opens on the same page', async () => {
  const page = await visit('/campaigns/7')
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  expect(document.title).toBe('Approved campaign 8 | Edge campaign')
})
