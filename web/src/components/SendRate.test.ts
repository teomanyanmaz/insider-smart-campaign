import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, expect, test } from 'vitest'
import type { Overview } from '../api/dashboard'
import { activity, overview, words } from '../testing/campaign'
import RequestTable from './RequestTable.vue'
import SendRate from './SendRate.vue'

enableAutoUnmount(afterEach)

const show = (sms = activity(), changes = {}) =>
  mount(SendRate, { props: { overview: overview({ channels: { sms, email: activity() }, ...changes }) as Overview } })

test('pointing at a second shows its numbers', async () => {
  const page = show(activity({ seconds: [{ requests: 90, failed: 4 }, { requests: 1, failed: 0 }] }))
  const graph = page.get('[data-test=graph-sms]')
  const seconds = graph.findAll('g')
  expect(seconds).toHaveLength(60)
  await seconds[58]!.trigger('pointerenter')
  expect(graph.get('figcaption').text()).toBe('3 seconds ago: 90 requests, 4 failed')
  await seconds[59]!.trigger('pointerenter')
  expect(graph.get('figcaption').text()).toBe('2 seconds ago: 1 request, 0 failed')
  await graph.get('svg').trigger('pointerleave')
  expect(graph.get('figcaption').text()).toBe('Last minute: 91 requests, 4 failed')
  expect(graph.get('svg').attributes('aria-label')).toBe('SMS requests per second. Last minute: 91 requests, 4 failed')
})

test('the bars are as high as their numbers, with the failed ones at the bottom', () => {
  const page = show(activity({ seconds: [{ requests: 100, failed: 25 }, { requests: 50, failed: 50 }, { requests: 50, failed: 0 }] }))
  const bars = page.get('[data-test=graph-sms]').findAll('g').slice(57)
  const place = (i: number, part: string) => {
    const bar = bars[i]!.get(`.${part}`)
    return [Number(bar.attributes('y')), Number(bar.attributes('height'))]
  }
  // 125 fills the graph, so that the limit has room for its name.
  expect(place(0, 'failed')).toEqual([80, 20])
  expect(place(0, 'accepted')).toEqual([20, 59]) // One less, to separate the colours.
  expect(place(1, 'failed')).toEqual([60, 40])
  expect(place(1, 'accepted')[1]).toBe(0)
  expect(place(2, 'failed')[1]).toBe(0)
  expect(place(2, 'accepted')).toEqual([60, 40])
  expect(page.get('.limit').attributes('y1')).toBe('20')
})

test('more requests than the limit still fit', () => {
  const page = show(activity({ seconds: [{ requests: 200, failed: 0 }] }))
  const bar = page.get('[data-test=graph-sms]').findAll('g')[59]!.get('.accepted')
  expect([bar.attributes('y'), bar.attributes('height')]).toEqual(['0', '100'])
})

test('says that nothing happened instead of showing two empty graphs', () => {
  const quiet = show()
  expect(quiet.get('[data-test=quiet]').text()).toBe('There were no requests in the last minute.')
  expect(quiet.find('svg').exists()).toBe(false)
  expect(quiet.get('[data-test=rate-sms]').text()).toContain('Limit 100')
  // With requests on one channel both are shown, so that they can be compared.
  const busy = show(activity({ seconds: [{ requests: 1, failed: 0 }] }))
  expect(busy.find('[data-test=quiet]').exists()).toBe(false)
  expect(busy.findAll('svg')).toHaveLength(2)
  // The rate can know about the first requests before the graph does.
  expect(show(activity(), { per_second: { sms: 90, email: 0 } }).find('[data-test=quiet]').exists()).toBe(false)
})

test('the same numbers are in a table, the newest first', async () => {
  const sms = activity({ seconds: [{ requests: 90, failed: 4 }, { requests: 7, failed: 0 }] })
  const channels = (changes = {}) => (overview({ channels: { sms, email: activity(), ...changes } }) as Overview).channels
  const page = mount(RequestTable, { props: { channels: channels() } })
  expect(page.find('table').exists()).toBe(false)
  const details = page.get('details')
  ;(details.element as HTMLDetailsElement).open = true
  await details.trigger('toggle')
  const rows = page.findAll('tbody tr').map(words)
  expect(rows).toHaveLength(60)
  expect(rows.slice(0, 2)).toEqual(['2 7 0 0 0', '3 90 4 0 0'])

  await page.setProps({ channels: channels({ sms: activity() }) })
  expect(words(page.get('tbody tr'))).toBe('2 0 0 0 0')
  expect((page.get('details').element as HTMLDetailsElement).open).toBe(true) // It doesn't close by itself.
})

test.each([[1, '1 more second'], [1000, '1 more second'], [1001, '2 more seconds'], [300_000, '300 more seconds']])(
  'a pause of %i ms is %s', (paused_ms, text) => {
    expect(show(activity({ paused_ms })).get('[data-test=pause-sms]').text()).toBe(`Paused by the provider for ${text}`)
  })
