export type State = 'ok' | 'unavailable' | 'unknown'

export interface Health {
  api: State
  database: State
}

/** Reads /readyz. A 503 still means the API itself is up. */
export async function fetchHealth(): Promise<Health> {
  try {
    const response = await fetch('/readyz', { signal: AbortSignal.timeout(5000) })
    const body = await response.json()
    const database = body?.checks?.database
    if (database !== 'ok' && database !== 'unavailable') throw new Error('unexpected response')
    return { api: 'ok', database }
  } catch {
    return { api: 'unavailable', database: 'unknown' }
  }
}
