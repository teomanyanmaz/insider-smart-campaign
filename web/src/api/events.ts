// Reads server-sent events from a normal response. The browser's EventSource only
// sends GET, and reconnects by itself, which could start a second AI call.

export interface ServerEvent {
  name: string
  data: unknown
}

/** Throws when the connection breaks or an event isn't JSON. An unfinished event at the end is dropped. */
export async function* readEvents(body: ReadableStream<Uint8Array>): AsyncGenerator<ServerEvent> {
  const reader = body.getReader()
  const decoder = new TextDecoder()
  let unread = ''
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) return
      // The network can cut anywhere, also in the middle of a letter.
      unread += decoder.decode(value, { stream: true })
      const events = unread.split('\n\n')
      unread = events.pop()!
      for (const event of events) yield parseEvent(event)
    }
  } finally {
    // Not awaited, because a dead connection may never answer.
    reader.cancel().catch(() => {})
  }
}

function parseEvent(text: string): ServerEvent {
  let name = ''
  let data = ''
  for (const line of text.split('\n')) {
    if (line.startsWith('event: ')) name = line.slice('event: '.length)
    if (line.startsWith('data: ')) data = line.slice('data: '.length)
  }
  return { name, data: JSON.parse(data) }
}
