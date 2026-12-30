// Shared by the tests of the rule editor.
import type { SegmentFields } from '../api/segment'

/** What GET /api/segment/fields returns, with one field for each kind of value. */
export const segmentFields: SegmentFields = {
  fields: [
    { name: 'city', label: 'City', unit: '', operators: [{ name: 'in', label: 'is one of', kind: 'cities' }], min: 0, max: 0 },
    {
      name: 'abandoned_cart', label: 'Abandoned cart', unit: 'days', min: 1, max: 365,
      operators: [{ name: 'since', label: 'in the last', kind: 'days_ago' }, { name: 'during', label: 'during', kind: 'period' }],
    },
    { name: 'order_count', label: 'Number of orders', unit: 'orders', operators: [{ name: 'gte', label: 'at least', kind: 'number' }], min: 0, max: 1000 },
    { name: 'all_users', label: 'All users', unit: '', operators: [{ name: 'is', label: 'is', kind: 'true' }], min: 0, max: 0 },
  ],
  cities: ['Ankara', 'İstanbul', 'Şanlıurfa'],
  periods: [{ name: 'last_month', label: 'Last month', group: 'Days to years' }],
  max_conditions: 10,
}
