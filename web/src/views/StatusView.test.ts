import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import StatusView from './StatusView.vue'

afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const reply = (status: number, database: string) =>
  new Response(JSON.stringify({ checks: { database } }), { status })

async function show(fetchMock: () => Promise<Response>) {
  vi.stubGlobal('fetch', vi.fn(fetchMock))
  const page = mount(StatusView)
  await flushPromises()
  const text = (name: string) => page.get(`[data-test=${name}]`).text()
  return { page, text }
}

test('shows both services working', async () => {
  const { page, text } = await show(async () => reply(200, 'ok'))
  expect([text('api'), text('database')]).toEqual(['Working', 'Working'])
  page.unmount()
})

test('shows a database outage while the API is up', async () => {
  const { page, text } = await show(async () => reply(503, 'unavailable'))
  expect([text('api'), text('database')]).toEqual(['Working', 'Unavailable'])
  page.unmount()
})

test('shows an unreachable API, then recovers without a reload', async () => {
  vi.useFakeTimers()
  let up = false
  const { page, text } = await show(async () => {
    if (!up) throw new TypeError('network error')
    return reply(200, 'ok')
  })
  expect([text('api'), text('database')]).toEqual(['Unavailable', 'Unknown'])

  up = true
  await vi.advanceTimersByTimeAsync(5000)
  expect([text('api'), text('database')]).toEqual(['Working', 'Working'])
  page.unmount()
})
