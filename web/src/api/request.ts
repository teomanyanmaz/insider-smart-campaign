// Shared by the files in this folder.
import { readBody } from './check'

/** Undefined when no complete answer arrived. */
export async function request(method: string, url: string, input: unknown, signal: AbortSignal, timeout: number) {
  try {
    const response = await send(method, url, input, signal, timeout)
    return { response, body: await readBody(response) }
  } catch {
    return undefined
  }
}

export function send(method: string, url: string, input: unknown, signal: AbortSignal, timeout: number): Promise<Response> {
  return fetch(url, {
    method,
    ...(input !== undefined && {
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(input),
    }),
    signal: AbortSignal.any([signal, AbortSignal.timeout(timeout)]),
  })
}

export function failed(message: string): { status: 'failed'; message: string } {
  return { status: 'failed', message }
}
