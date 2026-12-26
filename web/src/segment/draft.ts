import type { Condition, Field } from '../api/segment'

/** A condition while it is being edited. Any part of it can still be empty. */
export interface Draft {
  id: number
  field: string
  op: string
  cities: string[]
  number: number | ''
}

export function emptyDraft(id: number): Draft {
  return { id, field: '', op: '', cities: [], number: '' }
}

/** Returns undefined while something is still missing. The backend decides if the values are valid. */
export function toCondition(draft: Draft, fields: Field[]): Condition | undefined {
  const field = fields.find((f) => f.name === draft.field)
  const value = field && toValue(draft, field)
  return value === undefined ? undefined : { field: draft.field, op: draft.op, value }
}

function toValue(draft: Draft, field: Field): Condition['value'] | undefined {
  switch (field.kind) {
    case 'cities':
      return draft.cities.length > 0 ? draft.cities : undefined
    case 'days_ago':
      return draft.number === '' ? undefined : { days_ago: draft.number }
    case 'number':
      return draft.number === '' ? undefined : draft.number
    case 'true':
      return true
  }
}
