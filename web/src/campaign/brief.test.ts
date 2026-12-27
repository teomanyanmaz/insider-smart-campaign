import { expect, test } from 'vitest'
import { countBrief } from './brief'

// The same cases as TestCleanBrief in internal/campaign/brief_test.go. Its
// "invalid UTF-8" case can't exist in a JavaScript string.
test.each([
  ['plain', "İzmir'deki kullanıcılara yaz", 28],
  ['outer spaces', ' \n\t yaz \n', 3],
  ['line breaks and tabs stay', 'a\r\nb\rc\td\u2028e', 9],
  ['control characters', 'ya\x00z\x1b[31m\x7f', 7],
  ['zero-width characters', '\ufeffİz\u200bm\u2060i\u200dr', 5],
  ['text direction override', 'yaz\u202egizli\u202c', 8],
  ['invisible tag characters', 'yaz\u{E0053}\u{E004D}\u{E0053}', 3],
  ['invisible variation selectors', 'yaz\ufe0f\u{E0101}\u{E0102}', 3],
  ['invisible letters', 'ya\u3164\u115fz', 3],
  ['letters written as two characters', 'I\u0307zmir, s\u0327ehir', 12],
  ['nothing', '', 0],
  ['only spaces', ' \n\t\u00a0', 0],
  ['only invisible characters', '\u200b\u2060\u{E0041}', 0],
  ['500 characters', 'ş'.repeat(500), 500],
  ['501 characters', 'ş'.repeat(501), 501],
  ['500 emoji', '🛒'.repeat(500), 500],
  ['500 letters written as two characters', 's\u0327'.repeat(500), 500],
  ['500 characters after cleaning', `  ${'a\u200b'.repeat(500)}\n`, 500],
])('counts like the server: %s', (_, raw, want) => {
  expect(countBrief(raw)).toBe(want)
})
