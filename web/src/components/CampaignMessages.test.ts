import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, later, opened, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const list = '/messages'
const approved = (changes = {}) => opened({
  status: 'approved', version: 3, review: undefined,
  audience: { total_users: 5000, matched_users: 90, recipients: { sms: 40, email: 61 } }, ...changes,
})
const sms = (id: string, changes = {}) => (
  { id, channel: 'sms', address: '••• 4567', subject: '', body: `Merhaba ${id}`, status: 'queued', ...changes }
)
const email = (id: string, changes = {}) =>
  sms(id, { channel: 'email', address: 'a•••@example.com', subject: `Konu ${id}`, body: 'Selam,\n\nb', ...changes })

/** Answers the list with these pages, in order. Everything else gets the approved campaign. */
function server(...pages: (() => Response | Promise<Response>)[]) {
  const sent = stubServer((call) => (call.includes(list) ? pages.shift()!() : reply(200, approved())), true)
  return () => sent.map(({ call }) => call).filter((call) => call.includes(list))
}
const messages = (page: VueWrapper) => page.findAll('[data-test=message]')
const status = (page: VueWrapper) => page.get('[data-test=messages-status]').text()

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

test('shows the messages page by page', async () => {
  const second = later()
  const calls = server(() => reply(200, { messages: [sms('1'), email('2')], next: 'x 2' }), () => second.promise)
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe('Showing 2 of 101 messages: 40 SMS and 61 emails.')
  expect(messages(page)[0]!.text()).toMatch(/SMS to ••• 4567\s*Queued\s*Merhaba 1/)
  expect(messages(page)[1]!.text()).toContain('Email to a•••@example.com')
  // The text of an email can be long, so only the subject is open.
  const details = messages(page)[1]!.get('details')
  expect(details.get('summary').text()).toBe('Konu 2')
  expect((details.element as HTMLDetailsElement).open).toBe(false)
  expect(details.get('p').element.textContent).toBe('Selam,\n\nb')

  await click(page, 'Show more')
  expect(status(page)).toBe('Loading the messages…')
  await click(page, 'Show more')
  second.answer(reply(200, { messages: [sms('3')], next: null }))
  await flushPromises()
  expect(calls()).toEqual(['GET /api/campaigns/7/messages', 'GET /api/campaigns/7/messages?after=x%202'])
  expect(messages(page).map((m) => m.text().at(-1))).toHaveLength(3)
  expect(status(page)).toContain('Showing 3 of 101')
  expect(button(page, 'Show more')).toBeUndefined()
  expect(document.activeElement).toBe(messages(page)[2]!.element)
})

test.each([
  ['queued', 'Queued'],
  ['sent', 'Sent'],
  ['failed', 'Failed'],
  ['unknown', 'May have arrived'],
  ['skipped_consent', 'Skipped: no consent any more'],
  ['skipped_address', 'Skipped: address changed'],
])('names the status %s', async (status, name) => {
  server(() => reply(200, { messages: [sms('1', { status })], next: null }))
  expect(messages(await visit('/campaigns/7'))[0]!.get('.badge').text()).toBe(name)
})

test('a draft loads no messages', async () => {
  const sent = stubServer(() => reply(200, opened()), true)
  const page = await visit('/campaigns/7')
  expect(sent.map(({ call }) => call)).toEqual(['GET /api/campaigns/7'])
  expect(page.find('#messages-title').exists()).toBe(false)
})

test('says when there are none', async () => {
  server(() => reply(200, { messages: [], next: null }))
  expect(status(await visit('/campaigns/7'))).toBe('This campaign has no messages.')
})

test('shows names and texts as plain text', async () => {
  const html = '<img src=x onerror=alert(1)>'
  server(() => reply(200, { messages: [sms('1', { body: html }), email('2', { subject: html, body: html })], next: null }))
  const page = await visit('/campaigns/7')
  expect(page.find('img').exists()).toBe(false)
  expect(messages(page)[0]!.text()).toContain(html)
})

test.each([
  ['the database is slow', async () => reply(503, { error: '' })],
  ['there is no connection', async () => { throw new TypeError('network error') }],
  ['a status is unknown', async () => reply(200, { messages: [sms('1', { status: 'lost' })], next: null })],
  ['the place of the next page is missing', async () => reply(200, { messages: [sms('1')] })],
])('can try again when %s', async (_, failure) => {
  const calls = server(
    () => reply(200, { messages: [sms('1')], next: 'n' }), failure, () => reply(200, { messages: [sms('2')], next: null }),
  )
  const page = await visit('/campaigns/7')
  await click(page, 'Show more')
  expect(page.get('[role=alert]').text()).toContain('The messages could not be loaded.')
  expect(messages(page)).toHaveLength(1)
  expect(document.activeElement).toBe(button(page, 'Try again').element)
  await click(page, 'Try again')
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(messages(page)).toHaveLength(2)
  expect(calls().slice(1)).toEqual(Array(2).fill('GET /api/campaigns/7/messages?after=n'))
})

test('a late answer never shows up under another campaign', async () => {
  const late = later()
  stubServer((call) => {
    if (call.includes('/7/messages')) return late.promise
    if (call.includes('/8/messages')) return reply(200, { messages: [sms('eight')], next: null })
    return reply(200, approved(call.endsWith('/8') ? { id: 8 } : {}))
  }, true)
  const page = await visit('/campaigns/7')
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  late.answer(reply(200, { messages: [sms('seven')], next: null }))
  await flushPromises()
  expect(messages(page).map((m) => m.get('p').text())).toEqual(['Merhaba eight'])
})
