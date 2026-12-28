import { expect, test } from 'vitest'
import { cleanLine, cleanText, countFilled, fill, nameIn } from './text'

// The results match Clean in internal/content/clean.go.
test.each([
  ['outer spaces', ' \n yaz \n', 'yaz'],
  ['line breaks', 'a\r\nb\rc\td\u2028e', 'a\nb\nc\td\ne'],
  ['zero-width characters', 'İz\u200bm\u2060ir', 'İzmir'],
  ['text direction override', 'yaz\u202egizli\u202c', 'yazgizli'],
  ['letters written as two characters', 's\u0327ehir', 'şehir'],
  ['a coloured heart', '❤\ufe0f', '❤\ufe0f'],
  ['a keycap', '1\ufe0f\u20e3', '1\ufe0f\u20e3'],
  ['a family', '👨\u200d👩\u200d👧', '👨\u200d👩\u200d👧'],
  ['an emoji style after a letter', 'a\ufe0f', 'a'],
  ['a joiner after a letter', 'a\u200db', 'ab'],
])('cleans like the server: %s', (_, raw, want) => {
  expect(cleanText(raw)).toBe(want)
})

test('puts a replacement text on one line', () => {
  expect(cleanLine(' değerli\n  müşterimiz ')).toBe('değerli müşterimiz')
})

// The same letters as TestMeasureCountsCharacters in internal/content/length_test.go.
test.each(['ş', '🛒', 'a'])('counts %s once', (letter) => {
  expect(countFilled(letter.repeat(161), '')).toBe(161)
})

test('counts with every name filled in', () => {
  expect(countFilled('{{first_name}}, evet {{first_name}}', 'Ayşe')).toBe(15)
})

test('a name can’t change the rest of the text', () => {
  expect(fill('Merhaba {{first_name}}!', '$&$\'{{first_name}}')).toBe('Merhaba $&$\'{{first_name}}!')
})

test.each([
  ['once', 'Merhaba {{first_name}}!', 'Merhaba Ayşe!', 'Ayşe'],
  ['twice', '{{first_name}}, evet {{first_name}}', 'Can, evet Can', 'Can'],
  ['with an emoji', '🛒 {{first_name}}', '🛒 Ada Su', 'Ada Su'],
  ['nothing else', '{{first_name}}', 'Ada', 'Ada'],
  ['no variable', 'Merhaba!', 'Merhaba!', undefined],
  ['an empty name', 'Merhaba {{first_name}}!', 'Merhaba !', undefined],
  ['another text', '{{first_name}}, evet {{first_name}}', 'Something else', undefined],
  ['a shorter text', 'Merhaba {{first_name}}!', 'Mer', undefined],
])('finds the name again: %s', (_, text, filled, want) => {
  expect(nameIn(text, filled)).toBe(want)
})
