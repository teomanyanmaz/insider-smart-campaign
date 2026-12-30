import { expect, test } from 'vitest'
import type { Condition } from '../api/segment'
import { segmentFields } from '../testing/segment'
import { fromCondition, toCondition } from './draft'

test.each<[string, Condition]>([
  ['cities', { field: 'city', op: 'in', value: ['İstanbul', 'Ankara'] }],
  ['days', { field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } }],
  ['a period', { field: 'abandoned_cart', op: 'during', value: { period: 'last_month' } }],
  ['a number', { field: 'order_count', op: 'gte', value: 3 }],
  ['zero, which is not empty', { field: 'order_count', op: 'gte', value: 0 }],
  ['all users', { field: 'all_users', op: 'is', value: true }],
])('a condition stays the same when it is opened for editing: %s', (_, condition) => {
  expect(toCondition(fromCondition(4, condition), segmentFields.fields)).toEqual(condition)
  expect(fromCondition(4, condition).id).toBe(4)
})
