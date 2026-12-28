// Always Turkish time, like the calendar periods in the rule.
const dateTime = new Intl.DateTimeFormat('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'Europe/Istanbul' })

export const turkishTime = (time: string) => dateTime.format(new Date(time))

export const count = (n: number) => n.toLocaleString('en')

/** "3,001 messages: 3,000 SMS and 1 email", or only "1 email". Empty when there are none. */
export function countMessages({ sms, email }: { sms: number; email: number }): string {
  const emails = email === 1 ? '1 email' : `${count(email)} emails`
  if (sms === 0) return email === 0 ? '' : emails
  return email === 0 ? `${count(sms)} SMS` : `${count(sms + email)} messages: ${count(sms)} SMS and ${emails}`
}
