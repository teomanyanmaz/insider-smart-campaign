// Always Turkish time, like the calendar periods in the rule.
const dateTime = new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'Europe/Istanbul' })

const clock = new Intl.DateTimeFormat('en-GB', { timeStyle: 'medium', timeZone: 'Europe/Istanbul' })

export const turkishTime = (time: string) => dateTime.format(new Date(time))

/** "13:05:09" in Turkish time. */
export const turkishClock = (time: string) => clock.format(new Date(time))

export const count = (n: number) => n.toLocaleString('en')

/** "13.4 seconds". Sending that takes minutes is rare, so there is no other unit. */
export function duration(ms: number): string {
  if (ms < 1000) return 'less than a second'
  const seconds = (ms / 1000).toLocaleString('en', { maximumFractionDigits: 1 })
  return seconds === '1' ? '1 second' : `${seconds} seconds`
}

export const channelNames = { sms: 'SMS', email: 'Email' }

/** What a message status is called, and which badge it gets. */
export const messageStatuses = {
  queued: { name: 'Queued', look: 'unknown' },
  sent: { name: 'Sent', look: 'ok' },
  failed: { name: 'Failed', look: 'unavailable' },
  unknown: { name: 'May have arrived', look: 'unknown' },
  skipped_consent: { name: 'Skipped: no consent any more', look: 'unknown' },
  skipped_address: { name: 'Skipped: address changed', look: 'unknown' },
}

/** How a request to the provider ended. */
export const requestResults = {
  accepted: 'Accepted',
  limited: 'Too many requests',
  server_error: 'Server error',
  timeout: 'No answer in time',
  dropped: 'Connection dropped',
  no_connection: 'No connection',
  refused: 'Refused for good',
  unexpected: 'Unexpected answer',
}

/** "3,001 messages: 3,000 SMS and 1 email", or only "1 email". Empty when there are none. */
export function countMessages({ sms, email }: { sms: number; email: number }): string {
  const emails = email === 1 ? '1 email' : `${count(email)} emails`
  if (sms === 0) return email === 0 ? '' : emails
  return email === 0 ? `${count(sms)} SMS` : `${count(sms + email)} messages: ${count(sms)} SMS and ${emails}`
}
