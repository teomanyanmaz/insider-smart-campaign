// Matches Clean, Fill and Measure in internal/content, so the live counter shows
// what the server will count. The server still decides.
import type { Channel, TextField, Texts } from '../api/campaign'

export const VARIABLE = '{{first_name}}'
export const MAX_SMS_LENGTH = 160
export const MAX_SUBJECT_LENGTH = 80

const invisible = /[\p{C}\p{Default_Ignorable_Code_Point}]/u
const emoji = /[\p{So}\p{Sk}]/u
const canBeColoured = /[\p{So}\p{Sk}\p{Sm}0-9#*]/u
const COLOURED = '\ufe0f' // Asks for the coloured form, as in ❤️ and 1️⃣.
const JOINER = '\u200d' // Joins several emoji into one, as in families.

/** Unlike in a brief, emoji stay in one piece, because this text is sent. */
export function cleanText(raw: string): string {
  let kept = ''
  let last = ''
  for (const char of raw.replace(/\r\n|[\r\v\f\u0085\u2028\u2029]/g, '\n')) {
    const stays =
      char === '\n' ||
      char === '\t' ||
      (char === COLOURED && canBeColoured.test(last)) ||
      (char === JOINER && (emoji.test(last) || last === COLOURED)) ||
      !invisible.test(char)
    if (!stays) continue
    kept += char
    last = char
  }
  return kept.normalize('NFC').trim()
}

/** For the subject and the replacement text, which are a single line. */
export function cleanLine(raw: string): string {
  return cleanText(raw).split(/\s+/).join(' ')
}

/** What the server makes of these texts when it saves them. */
export function cleanTexts(texts: Texts): Texts {
  return {
    sms: cleanText(texts.sms),
    email: { subject: cleanLine(texts.email.subject), body: cleanText(texts.email.body) },
    first_name_fallback: cleanLine(texts.first_name_fallback),
  }
}

export function fill(text: string, name: string): string {
  // A function, because "$&" in a name would mean something in a string.
  return text.replaceAll(VARIABLE, () => name)
}

/** Counts Unicode characters of a cleaned text. `.length` would count an emoji twice. */
export function countFilled(text: string, name: string): number {
  return [...fill(text, name)].length
}

/** The name that turned `text` into `filled`. Undefined when the text has no variable. */
export function nameIn(text: string, filled: string): string | undefined {
  const parts = text.split(VARIABLE)
  if (parts.length < 2) return undefined
  const start = parts[0]!.length
  const length = (filled.length - parts.join('').length) / (parts.length - 1)
  const name = filled.slice(start, start + length)
  return name !== '' && parts.join(name) === filled ? name : undefined
}

export function readText(texts: Texts, field: TextField): string {
  return field === 'subject' || field === 'body' ? texts.email[field] : texts[field]
}

/** A copy with one text changed. */
export function withText(texts: Texts, field: TextField, value: string): Texts {
  return field === 'subject' || field === 'body'
    ? { ...texts, email: { ...texts.email, [field]: value } }
    : { ...texts, [field]: value }
}

export function sameTexts(a: Texts, b: Texts): boolean {
  return (
    a.sms === b.sms &&
    a.email.subject === b.email.subject &&
    a.email.body === b.email.body &&
    a.first_name_fallback === b.first_name_fallback
  )
}

/**
 * The edited texts that are missing from `approved`. One that was only changed in another tab is
 * not listed, and neither is an edit that was saved in time.
 */
export function lostEdits(edited: Texts, from: Texts, approved: Texts): TextField[] {
  const fields: TextField[] = ['sms', 'subject', 'body', 'first_name_fallback']
  const saved = cleanTexts(edited)
  return fields.filter(
    (field) =>
      readText(edited, field) !== readText(from, field) && readText(saved, field) !== readText(approved, field),
  )
}

/** Half an email counts as one, like on the server. */
export function hasText(texts: Texts, channel: Channel): boolean {
  return channel === 'sms' ? texts.sms !== '' : texts.email.subject !== '' || texts.email.body !== ''
}
