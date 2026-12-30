import type { Condition, Field, Operator } from '../api/segment'

/** A condition while it is being edited. Any part of it can still be empty. */
export interface Draft {
  id: number
  field: string
  op: string
  cities: string[]
  number: number | ''
  period: string
}

export function emptyDraft(id: number): Draft {
  return { id, field: '', op: '', cities: [], number: '', period: '' }
}

/** The reverse of toCondition, to edit a rule that already exists. */
export function fromCondition(id: number, { field, op, value }: Condition): Draft {
  const draft = { ...emptyDraft(id), field, op }
  if (value === true) return draft
  if (typeof value === 'number') return { ...draft, number: value }
  if (Array.isArray(value)) return { ...draft, cities: value }
  return 'period' in value ? { ...draft, period: value.period } : { ...draft, number: value.days_ago }
}

/** Returns undefined while something is still missing. The backend decides if the values are valid. */
export function toCondition(draft: Draft, fields: Field[]): Condition | undefined {
  const operator = fields.find((f) => f.name === draft.field)?.operators.find((o) => o.name === draft.op)
  const value = operator && toValue(draft, operator.kind)
  return value === undefined ? undefined : { field: draft.field, op: draft.op, value }
}

function toValue(draft: Draft, kind: Operator['kind']): Condition['value'] | undefined {
  switch (kind) {
    case 'cities':
      return draft.cities.length > 0 ? draft.cities : undefined
    case 'days_ago':
      return draft.number === '' ? undefined : { days_ago: draft.number }
    case 'period':
      return draft.period === '' ? undefined : { period: draft.period }
    case 'number':
      return draft.number === '' ? undefined : draft.number
    case 'true':
      return true
  }
}

/** The order counts too. That is safe: at worst, an equal rule is saved once more. */
export const sameRule = (a: Condition[], b: Condition[]) => JSON.stringify(a) === JSON.stringify(b)

/** Whether the field only works on its own, like "All users". */
export function isExclusive(field: Field): boolean {
  return field.operators.some((o) => o.kind === 'true')
}
