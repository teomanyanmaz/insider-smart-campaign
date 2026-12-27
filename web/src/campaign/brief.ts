// Matches CleanBrief in internal/campaign/brief.go, so the counter shows what the
// server will count. The server still decides.

export const MAX_BRIEF_LENGTH = 500

/** Counts Unicode characters after cleaning. `.length` would count an emoji twice. */
export function countBrief(raw: string): number {
  const visible = raw
    .replace(/\r\n|[\r\v\f\u0085\u2028\u2029]/g, '\n')
    .replace(/[\p{C}\p{Default_Ignorable_Code_Point}]/gu, (char) => (char === '\n' || char === '\t' ? char : ''))
  return [...visible.normalize('NFC').trim()].length
}
