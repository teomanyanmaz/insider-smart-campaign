// Follows a stream of the server that sends its complete state every second.
import { onScopeDispose, readonly, ref, shallowRef } from 'vue'

// The browser connects again by itself after a lost connection, but gives up after
// an error status. Doing it here covers both.
const RETRY_MS = 3_000
// A connection can also die without an error. The server sends every second.
const SILENCE_MS = 5_000

/**
 * Follows `url` as long as the component is there and its tab is visible. A browser allows only
 * about 6 connections per site, so tabs that nobody looks at must not hold one. `latest` keeps its
 * last value while `lost` is true, and is old then. After the value that `isLast` accepts, the
 * stream is closed for good.
 */
export function followLive<T>(
  url: string, check: (value: unknown) => value is T, isLast: (value: T) => boolean = () => false,
) {
  const latest = shallowRef<T>()
  const lost = ref(false)
  let source: EventSource | undefined
  let timer: ReturnType<typeof setTimeout> | undefined
  let ended = false

  function close() {
    clearTimeout(timer)
    source?.close()
    source = undefined
  }

  function connect() {
    close()
    if (ended || document.hidden) return
    const mine = new EventSource(url)
    source = mine
    timer = setTimeout(lose, SILENCE_MS)
    mine.addEventListener('error', () => { if (source === mine) lose() })
    mine.addEventListener('update', ({ data }: MessageEvent<string>) => {
      if (source !== mine) return
      const value = parse(data)
      if (!check(value)) return lose()
      latest.value = value
      lost.value = false
      clearTimeout(timer)
      if (isLast(value)) {
        ended = true
        close()
      } else {
        timer = setTimeout(lose, SILENCE_MS)
      }
    })
  }

  function lose() {
    close()
    lost.value = true
    timer = setTimeout(connect, RETRY_MS)
  }

  document.addEventListener('visibilitychange', connect) // Only closes it in a hidden tab.
  onScopeDispose(() => {
    document.removeEventListener('visibilitychange', connect)
    close()
  })
  connect()
  return { latest: readonly(latest) as Readonly<typeof latest>, lost: readonly(lost) }
}

function parse(data: string): unknown {
  try {
    return JSON.parse(data)
  } catch {
    return undefined
  }
}
