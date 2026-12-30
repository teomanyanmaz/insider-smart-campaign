import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Condition, PreviewResult } from '../api/segment'
import { reply } from '../testing/campaign'
import { segmentFields } from '../testing/segment'
import RuleEditor from './RuleEditor.vue'

// Building a rule from nothing is tested with the audience page.

const rule: Condition[] = [
  { field: 'city', op: 'in', value: ['İstanbul'] },
  { field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } },
  { field: 'abandoned_cart', op: 'during', value: { period: 'last_month' } },
  { field: 'order_count', op: 'gte', value: 0 },
]
const counts: PreviewResult = {
  status: 'ok',
  audience: {
    description: ['Some rule'], as_of: '2026-12-26T12:00:00Z', total_users: 5000, matched_users: 1200, recipients: { sms: 600, email: 400 },
  },
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('fetch', vi.fn(async () => reply(200, segmentFields)))
})
enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function show(start: Condition[]) {
  const preview = vi.fn<(conditions: Condition[], signal: AbortSignal) => Promise<PreviewResult>>(async () => counts)
  const editor = mount(RuleEditor, { props: { start, preview }, attachTo: document.body })
  await flushPromises()
  return { editor, sent: () => preview.mock.calls.map(([conditions]) => conditions) }
}

const row = (editor: VueWrapper, position: number) => editor.findAll('.row')[position - 1]!
const values = (editor: VueWrapper, position: number) =>
  row(editor, position).findAll<HTMLInputElement | HTMLSelectElement>('select, input[type=number]').map(({ element }) => element.value)
const counted = () => vi.advanceTimersByTimeAsync(500)

test('begins with the given rule and counts it once', async () => {
  const { editor, sent } = await show(rule)
  expect(row(editor, 1).get<HTMLInputElement>('input[value="İstanbul"]').element.checked).toBe(true)
  expect([2, 3, 4].map((position) => values(editor, position))).toEqual([
    ['abandoned_cart', 'since', '30'], ['abandoned_cart', 'during', 'last_month'], ['order_count', '0'],
  ])
  await counted()
  expect(sent()).toEqual([rule])
  expect(editor.get('[role=status]').text()).toBe('1,200 of 5,000 users match.')
})

test('changes, removes and adds conditions of the given rule', async () => {
  const { editor, sent } = await show(rule)
  await row(editor, 2).get('input[type=number]').setValue('7')
  await editor.get('[aria-label="Remove condition 3"]').trigger('click')
  await editor.findAll('button').find((b) => b.text() === 'Add condition')!.trigger('click')
  expect(values(editor, 4)).toEqual([''])
  await row(editor, 4).get('select').setValue('city')
  await row(editor, 4).get('input[value="Ankara"]').setValue(true)
  await counted()
  expect(sent()).toEqual([[
    rule[0], { field: 'abandoned_cart', op: 'since', value: { days_ago: 7 } }, rule[3], { field: 'city', op: 'in', value: ['Ankara'] },
  ]])
})

test('never changes the rule it was given, and keeps edits when a newer one arrives', async () => {
  const given = structuredClone(rule)
  const { editor, sent } = await show(given)
  await row(editor, 1).get('input[value="Ankara"]').setValue(true)
  expect(given).toEqual(rule)
  await editor.setProps({ start: [{ field: 'all_users', op: 'is', value: true }] })
  await counted()
  expect(sent()).toHaveLength(1)
  expect(sent()[0]![0]!.value).toEqual(expect.arrayContaining(['İstanbul', 'Ankara']))
})

test('an empty rule begins with one empty condition', async () => {
  const { editor, sent } = await show([])
  expect(values(editor, 1)).toEqual([''])
  await counted()
  expect(sent()).toEqual([])
})
