import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, draft, eventStream, item, later, opened, path, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const open = 'GET /api/campaigns/7'
const write = 'POST /api/campaigns/7/content'
const save = 'PUT /api/campaigns/7/content'
const channels = 'PUT /api/campaigns/7/channels'

const texts = {
  sms: 'Merhaba {{first_name}}, sepetin bekliyor.',
  email: { subject: '{{first_name}}, sepetin', body: 'Merhaba {{first_name}},\n\nSepetin bekliyor.' },
  first_name_fallback: 'dostum',
}
const lengths = (sms = {}, subject = {}, sms_parts = 1) => ({
  sms: { limit: 160, recipients: 600, too_long: 0, longest: 'Merhaba Muhammed, sepetin bekliyor.', ...sms },
  sms_parts,
  subject: { limit: 80, recipients: 400, too_long: 0, longest: 'Alexandra, sepetin', ...subject },
})
const written = (changes = {}) => opened({ texts, problems: [], version: 2, lengths: lengths(), ...changes })
const savedAs = (changes = {}) => draft({ texts, problems: [], version: 3, ...changes })

const field = (page: VueWrapper, id: string) =>
  page.get(`#${id}`).element as HTMLInputElement | HTMLTextAreaElement
const values = (page: VueWrapper) => ['sms', 'subject', 'body', 'fallback'].map((id) => field(page, id).value)
const status = (page: VueWrapper) => page.get('[data-test=texts-status]').text()
const alerts = (page: VueWrapper) => page.findAll('[role=alert]').map((a) => a.text()).join(' ')
const box = (page: VueWrapper, name: 'SMS' | 'Email') =>
  page.findAll('fieldset label').find((l) => l.text() === (name === 'SMS' ? 'Send SMS' : 'Send email'))!.get('input')
const ticked = (page: VueWrapper) =>
  page.findAll('fieldset input').map((i) => (i.element as HTMLInputElement).checked)

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

async function saveTexts(page: VueWrapper) {
  await page.get('form').trigger('submit')
  await flushPromises()
}

/** A server whose answers can be replaced during a test. */
function server(answers: Record<string, () => Response | Promise<Response>>) {
  return stubServer((call) => answers[call]!())
}

test('shows both texts bit by bit right after the draft is created', async () => {
  const stream = eventStream()
  let campaign = opened()
  const sent = server({ [open]: () => reply(200, campaign), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  // The brief names no channel, so both are written although only email is selected.
  expect(sent.map(({ call, body }) => [call, body])).toEqual([[open, undefined], [write, { channels: ['sms', 'email'] }]])
  expect(status(page)).toContain('The AI is writing.')

  await stream.send('start', {})
  await stream.send('text', { field: 'sms', text: 'Merhaba {{first' })
  expect(field(page, 'sms').value).toBe('Merhaba {{first')
  expect(field(page, 'sms').readOnly).toBe(true)
  expect(page.text()).not.toContain('There is no email text yet.')

  // The network cuts in the middle of "ş" and of an event.
  const event = stream.bytes('text', { field: 'subject', text: 'Alışveriş 🛒' })
  const middle = event.indexOf(0xc5) + 1
  await stream.raw(event.slice(0, middle))
  expect(field(page, 'subject').value).toBe('')
  await stream.raw(event.slice(middle))
  expect(field(page, 'subject').value).toBe('Alışveriş 🛒')

  await stream.send('text', { field: 'body', text: 'a\n\nb' })
  await stream.send('text', { field: 'body', text: '\n\nevent: done' })
  await stream.send('text', { field: 'first_name_fallback', text: 'dos' })
  expect(values(page)).toEqual(['Merhaba {{first', 'Alışveriş 🛒', 'a\n\nb\n\nevent: done', 'dos'])

  // The checked result replaces what was shown.
  campaign = written()
  await stream.send('done', draft({ texts, problems: [], version: 2 }))
  expect(values(page)).toEqual([texts.sms, texts.email.subject, texts.email.body, 'dostum'])
  expect(field(page, 'sms').readOnly).toBe(false)
  expect(status(page)).toContain('The AI has finished.')
  // The lengths with real names come from opening the campaign again.
  expect(sent.at(-1)!.call).toBe(open)
  expect(page.get('[data-test=sms-preview]').text()).toContain('Merhaba Muhammed, sepetin bekliyor.')
  expect(page.text()).not.toContain('Write the')
})

test('a reload doesn’t start the AI again, but a button does', async () => {
  const stream = eventStream()
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  page.unmount()
  const reloaded = await visit(path(), window.history.state)
  expect(sent.filter(({ call }) => call === write)).toHaveLength(1)
  expect(button(reloaded, 'Write the SMS and email texts')).toBeDefined()
})

test('Back doesn’t start the AI again either', async () => {
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => eventStream().response })
  const page = await visit('/campaigns/7', { write: true })
  await page.get('a[href="/campaigns/new"]').trigger('click')
  await flushPromises()
  expect(path()).toBe('/campaigns/new')
  window.history.back()
  await vi.waitFor(() => expect(page.find('#texts-title').exists()).toBe(true))
  await flushPromises()
  expect(sent.map(({ call }) => call)).toEqual([open, write, open])
})

test('starts after a failed loading too', async () => {
  let answer = reply(503, { error: '' })
  const sent = server({ [open]: () => answer, [write]: () => eventStream().response })
  const page = await visit('/campaigns/7', { write: true })
  answer = reply(200, opened())
  await click(page, 'Try again')
  expect(sent.map(({ call }) => call)).toEqual([open, open, write])
})

test('clears the first attempt when the AI tries again', async () => {
  const stream = eventStream()
  server({ [open]: () => reply(200, opened()), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  await stream.send('text', { field: 'sms', text: 'first' })
  await stream.send('start', {})
  expect(field(page, 'sms').value).toBe('')
  await stream.send('text', { field: 'sms', text: 'second' })
  expect(field(page, 'sms').value).toBe('second')
})

test('shows texts from the AI as plain text', async () => {
  const html = '<img src=x onerror=alert(1)>'
  const mine = { ...texts, sms: html, email: { subject: html, body: html } }
  const problems = [{ field: 'body', message: html, warning: false }]
  server({ [open]: () => reply(200, written({ texts: mine, problems })) })
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=sms-preview] p').text()).toBe(html)
  expect(page.get('[data-test=email-preview]').text()).toContain(html)
  expect(page.get('[data-test=body-problems]').text()).toContain(html)
  expect(page.find('img').exists()).toBe(false)
})

test('starts the AI once when the button is clicked twice', async () => {
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => eventStream().response })
  const page = await visit('/campaigns/7')
  const start = button(page, 'Write the SMS and email texts')
  await Promise.all([start.trigger('click'), start.trigger('click')])
  await flushPromises()
  expect(sent.filter(({ call }) => call === write)).toHaveLength(1)
  expect(document.activeElement).toBe(page.get('#texts-title').element)
})

test('leaving the page stops the AI, and late pieces change nothing', async () => {
  const stream = eventStream()
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  await page.get('a[href="/audience"]').trigger('click')
  await flushPromises()
  expect(sent.find(({ call }) => call === write)!.signal.aborted).toBe(true)
  const before = sent.length
  await stream.send('done', draft({ texts, problems: [], version: 2 }))
  expect(sent).toHaveLength(before)
  expect(path()).toBe('/audience')
})

test.each([
  ['an error from the AI', 'The AI could not write the texts, try again.', 0,
    (s: ReturnType<typeof eventStream>) => s.send('error', { error: 'the AI could not write the texts, try again' })],
  ['a refusal', 'The AI refused, edit the brief.', 0,
    (s: ReturnType<typeof eventStream>) => s.send('error', { error: 'the AI refused, edit the brief', code: 'refused' })],
  ['a lost connection', 'The connection was lost', 1, (s: ReturnType<typeof eventStream>) => s.breakOff()],
  ['a stream without an end', 'The connection was lost', 1, (s: ReturnType<typeof eventStream>) => s.end()],
  ['a broken result', 'unexpected', 1, (s: ReturnType<typeof eventStream>) => s.send('done', { id: 7 })],
  ['an unknown field', 'unexpected', 1, (s: ReturnType<typeof eventStream>) => s.send('text', { field: 'push', text: 'a' })],
  ['an unknown event', 'unexpected', 1, (s: ReturnType<typeof eventStream>) => s.send('sent', {})],
])('removes the unfinished texts after %s, then recovers', async (_, message, reloads, fail) => {
  let stream = eventStream()
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  await stream.send('text', { field: 'sms', text: 'half' })
  await fail(stream)
  expect(alerts(page)).toContain(message)
  expect(values(page)).toEqual(['', '', '', ''])
  expect(field(page, 'sms').readOnly).toBe(false)
  expect(sent.filter(({ call }) => call === open)).toHaveLength(1 + reloads)

  stream = eventStream()
  await click(page, 'Write the SMS and email texts')
  await stream.send('start', {})
  await stream.send('done', draft({ texts, problems: [], version: 2 }))
  expect(alerts(page)).toBe('')
  expect(field(page, 'sms').value).toBe(texts.sms)
})

test('finds the texts when only the last answer got lost', async () => {
  const stream = eventStream()
  let campaign = opened()
  server({ [open]: () => reply(200, campaign), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  campaign = written()
  await stream.breakOff()
  expect(field(page, 'sms').value).toBe(texts.sms)
})

test.each([
  ['written in another tab', async () => reply(409, { error: 'this text is already written' }), 'This text is already written.', 1],
  ['being written in another tab', async () => reply(409, { error: 'the texts of this campaign are being written' }),
    'The texts of this campaign are being written.', 1],
  ['over the cap', async () => reply(429, { error: '' }, { 'Retry-After': '42' }), 'Try again in 42 seconds.', 0],
  ['an unknown campaign', async () => reply(404, { error: '' }), 'does not exist', 0],
  ['a slow database', async () => reply(503, { error: '' }), 'took too long', 0],
  ['a server error', async () => reply(500, { error: '' }), 'could not start writing', 0],
  ['an error page', async () => new Response('<html>', { status: 502 }), 'could not start writing', 0],
  ['no connection', async () => { throw new TypeError('network error') }, 'connection was lost', 1],
])('explains why the AI didn’t start: %s', async (_, answer, message, reloads) => {
  const sent = server({ [open]: () => reply(200, opened()), [write]: answer })
  const page = await visit('/campaigns/7')
  await click(page, 'Write the SMS and email texts')
  expect(alerts(page)).toContain(message)
  expect(button(page, 'Write the SMS and email texts').attributes('aria-disabled')).toBe('false')
  expect(sent.filter(({ call }) => call === open)).toHaveLength(1 + reloads)
})

test('waits longer than the 70 seconds the server can take', async () => {
  const timeout = vi.spyOn(AbortSignal, 'timeout')
  server({ [open]: () => reply(200, opened()), [write]: () => eventStream().response })
  await visit('/campaigns/7', { write: true })
  expect(timeout.mock.calls.at(-1)![0]).toBeGreaterThan(70_000)
})

const noText = { subject: '', body: '' }
test.each([
  ['a draft without texts', opened(), 'Write the SMS and email texts', ['sms', 'email']],
  ['only SMS in the brief', opened({ channels: ['sms'], channels_source: 'brief' }), 'Write the SMS text', ['sms']],
  ['an emptied email', written({ texts: { ...texts, email: noText } }), 'Write the email text', ['email']],
  ['an emptied SMS', written({ texts: { ...texts, sms: '' } }), 'Write the SMS text', ['sms']],
])('offers to write what is missing: %s', async (_, campaign, name, wanted) => {
  const sent = server({ [open]: () => reply(200, campaign), [write]: () => eventStream().response })
  const page = await visit('/campaigns/7')
  await click(page, name)
  expect(sent.at(-1)).toMatchObject({ call: write, body: { channels: wanted } })
})

test('a text added later leaves everything else alone', async () => {
  const stream = eventStream()
  server({
    [open]: () => reply(200, written({ texts: { ...texts, email: noText }, channels: ['sms', 'email'], channels_source: 'marketer' })),
    [write]: () => stream.response,
  })
  const page = await visit('/campaigns/7')
  expect(page.text()).toContain('not your other text')
  await click(page, 'Write the email text')
  await stream.send('start', {})
  // Only the email was asked for, and the campaign already has a replacement text.
  await stream.send('text', { field: 'sms', text: 'evil' })
  await stream.send('text', { field: 'first_name_fallback', text: 'evil' })
  await stream.send('text', { field: 'body', text: 'new' })
  expect(values(page)).toEqual([texts.sms, '', 'new', 'dostum'])
  await stream.send('done', savedAs({ channels: ['sms', 'email'] }))
  expect(status(page)).toContain('compare the two')
})

test('saves edits with the button, then checks them with real names', async () => {
  const mine = { ...texts, sms: 'Selam {{first_name}}!' }
  const problems = [{ field: 'sms', message: 'Not good.', warning: false }]
  let campaign = written()
  const sent = server({ [open]: () => reply(200, campaign), [save]: () => reply(200, savedAs({ texts: mine, problems })) })
  const page = await visit('/campaigns/7')
  expect(button(page, 'Save texts').attributes('aria-disabled')).toBe('true')
  await saveTexts(page)
  expect(sent).toHaveLength(1)

  await page.get('#sms').setValue('Selam {{first_name}}!')
  expect(status(page)).toBe('You have unsaved changes.')
  expect(page.get('[data-test=sms-preview]').text()).toContain('Selam Muhammed!')
  expect(sent).toHaveLength(1) // Nothing is saved while typing.

  campaign = written({ texts: mine, problems, version: 3, lengths: lengths({ longest: 'Selam Abdurrahman!' }) })
  await saveTexts(page)
  expect(sent.slice(1).map(({ call, body }) => [call, body])).toEqual([[save, { version: 2, texts: mine }], [open, undefined]])
  expect(status(page)).toBe('Saved.')
  expect(page.get('[data-test=sms-preview]').text()).toContain('Selam Abdurrahman!')
  expect(page.get('[data-test=sms-problems]').text()).toBe('To fix: Not good.')
})

test('ignores late lengths of texts that were replaced meanwhile', async () => {
  const slow = later()
  const counts = [reply(200, written()), slow.promise]
  const answers = [savedAs({ texts: { ...texts, sms: 'other' } }), savedAs({ version: 4 })]
  server({ [open]: () => counts.shift()!, [save]: () => reply(200, answers.shift()) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('other')
  await saveTexts(page)
  await page.get('#sms').setValue(texts.sms)
  await saveTexts(page)
  slow.answer(reply(200, written({ version: 3, texts: { ...texts, sms: 'other' }, lengths: lengths({ longest: 'other' }) })))
  await flushPromises()
  expect(page.get('[data-test=sms-preview]').text()).toContain('Merhaba Muhammed')
})

test('undoing an edit leaves nothing to save', async () => {
  server({ [open]: () => reply(200, written()) })
  const page = await visit('/campaigns/7')
  await page.get('#subject').setValue('x')
  await page.get('#subject').setValue(texts.email.subject)
  expect(status(page)).toBe('')
  expect(button(page, 'Save texts').attributes('aria-disabled')).toBe('true')
})

test.each([
  ['a server error', async () => reply(500, { error: '' }), 'could not be saved'],
  ['a huge text', async () => reply(422, { error: 'a text is too long' }), 'at most 5,000 characters'],
  ['an unexpected answer', async () => reply(200, {}), 'could not be saved'],
  ['no connection', async () => { throw new TypeError('network error') }, 'may not be saved'],
])('keeps the edits after %s, then recovers', async (_, failure, message) => {
  let answer: () => Promise<Response> = failure
  server({ [open]: () => reply(200, written()), [save]: () => answer() })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  await saveTexts(page)
  expect(alerts(page)).toContain(message)
  expect(field(page, 'sms').value).toBe('mine')
  expect(status(page)).toBe('You have unsaved changes.')

  answer = async () => reply(200, savedAs({ texts: { ...texts, sms: 'mine' } }))
  await saveTexts(page)
  expect(alerts(page)).toBe('')
  expect(status(page)).toBe('Saved.')
})

test('saves once, and can’t be edited meanwhile', async () => {
  const { promise, answer } = later()
  const sent = server({ [open]: () => reply(200, written()), [save]: () => promise })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  await saveTexts(page)
  await saveTexts(page)
  expect(field(page, 'sms').readOnly).toBe(true)
  expect(sent.filter(({ call }) => call === save)).toHaveLength(1)
  answer(reply(200, savedAs({ texts: { ...texts, sms: 'mine' } })))
  await flushPromises()
  expect(field(page, 'sms').readOnly).toBe(false)
})

test('never overwrites texts that were saved in another tab', async () => {
  const theirs = { ...texts, sms: 'theirs' }
  let campaign = written()
  const sent = server({
    [open]: () => reply(200, campaign),
    [save]: () => reply(409, { error: 'the campaign was changed in the meantime' }),
  })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  campaign = written({ texts: theirs, version: 5 })
  await saveTexts(page)
  expect(alerts(page)).toContain('changed in another tab, so yours are not saved')
  expect(field(page, 'sms').value).toBe('mine')

  // Trying again must not use the newer version, which this page knows by now.
  await saveTexts(page)
  expect(sent.filter(({ call }) => call === save).map(({ body }) => (body as { version: number }).version)).toEqual([2, 2])

  await click(page, 'Discard mine and load the newest texts')
  expect(field(page, 'sms').value).toBe('theirs')
  expect(alerts(page)).toBe('')
  expect(status(page)).toBe('')
})

test('typing the old text back ends a conflict', async () => {
  let campaign = written()
  server({ [open]: () => reply(200, campaign), [save]: () => reply(409, { error: '' }) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  campaign = written({ texts: { ...texts, sms: 'theirs' }, version: 5 })
  await saveTexts(page)
  await page.get('#sms').setValue(texts.sms)
  expect(field(page, 'sms').value).toBe('theirs')
  expect(alerts(page)).toBe('')
})

test('doesn’t blame another tab when it can’t check that', async () => {
  let campaign = () => reply(200, written())
  let answer = () => reply(409, { error: '' })
  server({ [open]: () => campaign(), [save]: () => answer() })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  campaign = () => reply(503, { error: '' })
  await saveTexts(page)
  expect(alerts(page)).toBe('Your changes could not be saved. Try again.')
  expect(field(page, 'sms').value).toBe('mine')

  campaign = () => reply(200, written({ version: 4, texts: { ...texts, sms: 'mine' } }))
  answer = () => reply(200, savedAs({ version: 4, texts: { ...texts, sms: 'mine' } }))
  await saveTexts(page)
  expect(status(page)).toBe('Saved.')
})

test('a save whose answer got lost is not taken for another tab', async () => {
  let campaign = written()
  const answers = [
    async () => { throw new TypeError('network error') },
    async () => reply(409, { error: '' }),
    async () => reply(200, savedAs({ version: 4, texts: { ...texts, sms: 'second' } })),
  ]
  const sent = server({ [open]: () => reply(200, campaign), [save]: () => answers.shift()!() })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('first ')
  await saveTexts(page)
  campaign = written({ version: 3, texts: { ...texts, sms: 'first' } }) // It was saved after all.
  await page.get('#sms').setValue('second')
  await saveTexts(page)
  expect(sent.filter(({ call }) => call === save).map(({ body }) => (body as { version: number }).version)).toEqual([2, 2, 3])
  expect(status(page)).toBe('Saved.')
  expect(alerts(page)).toBe('')
})

test('saves on top of a change that left the texts alone', async () => {
  let campaign = written()
  const answers = [reply(409, { error: '' }), reply(200, savedAs({ version: 6, texts: { ...texts, sms: 'mine' } }))]
  const sent = server({ [open]: () => reply(200, campaign), [save]: () => answers.shift()! })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  // Another tab only chose other channels.
  campaign = written({ version: 5, channels: ['sms'], channels_source: 'marketer' })
  await saveTexts(page)
  expect(sent.filter(({ call }) => call === save).map(({ body }) => (body as { version: number }).version)).toEqual([2, 5])
  expect(status(page)).toBe('Saved.')
  expect(alerts(page)).toBe('')
})

test('"Continue without this" keeps the edits and doesn’t get in the way of saving', async () => {
  const unsupported = [item('kadın')]
  const choice = 'PUT /api/campaigns/7/unsupported/0'
  const sent = server({
    [open]: () => reply(200, written({ unsupported })),
    [choice]: () => reply(200, savedAs({ unsupported: [item('kadın', 'unknown_field', true)] })),
    [save]: () => reply(200, savedAs({ version: 4, texts: { ...texts, sms: 'mine' } })),
  })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  await click(page, 'Continue without this')
  expect(field(page, 'sms').value).toBe('mine')
  await saveTexts(page)
  expect(sent.find(({ call }) => call === save)!.body).toMatchObject({ version: 3 })
})

// The answer to another change on this page also brings a newer version. Saving
// with it would overwrite the other tab without a warning.
test('a newer version with other texts is not used for saving', async () => {
  const unsupported = [item('kadın')]
  const theirs = { texts: { ...texts, sms: 'theirs' }, version: 6, unsupported }
  let campaign = written({ unsupported })
  const sent = server({
    [open]: () => reply(200, campaign),
    'PUT /api/campaigns/7/unsupported/0': () => reply(200, savedAs(theirs)),
    [save]: () => reply(409, { error: '' }),
  })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  campaign = written(theirs)
  await click(page, 'Continue without this')
  expect(field(page, 'sms').value).toBe('mine')
  await saveTexts(page)
  expect(sent.find(({ call }) => call === save)!.body).toMatchObject({ version: 2 })
  expect(alerts(page)).toContain('changed in another tab')
})

const alreadyApproved = async () => reply(409, { error: 'this campaign is already approved', code: 'approved' })
const approved = (changes = {}) => written({ status: 'approved', version: 5, ...changes })
const lostEdits = (page: VueWrapper) => page.find('[data-test=lost-edits]')
const count = (sent: { call: string }[], wanted: string) => sent.filter(({ call }) => call === wanted).length

test('an approved campaign can only be read', async () => {
  const problems = [{ field: 'sms', message: '30% is not in the brief.', warning: true }]
  const sent = server({
    [open]: () => reply(200, approved({
      texts: { ...texts, email: noText }, channels: ['sms', 'email'], channels_source: 'marketer', problems,
      lengths: lengths({ too_long: 3 }),
    })),
  })
  const page = await visit('/campaigns/7', { write: true })
  for (const id of ['sms', 'subject', 'body', 'fallback']) expect(field(page, id).readOnly).toBe(true)
  expect(values(page)).toEqual([texts.sms, '', '', 'dostum'])
  // A browser refuses to type here, but the form must not depend on that.
  await page.get('#sms').setValue('mine')
  await saveTexts(page)
  expect(lostEdits(page).exists()).toBe(false)
  expect(page.findAll('button').map((b) => b.text())).toEqual(['Edit brief'])
  expect(page.find('fieldset').exists()).toBe(false)
  expect(page.text()).not.toContain('To fix')
  expect(page.text()).not.toContain('is not in the brief')
  expect(alerts(page)).toBe('')
  expect(sent.map(({ call }) => call)).toEqual([open]) // The AI isn't started either.
})

test.each([
  ['at once', alreadyApproved],
  ['when it looks for the reason', async () => reply(409, { error: '', code: 'changed' })],
])('keeps edits on screen when another tab approved the campaign: %s', async (_, answer) => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  let campaign = written()
  const sent = server({ [open]: () => reply(200, campaign), [save]: answer })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine <b>')
  // Only the status changed, so the texts alone don't show that saving again is useless.
  campaign = approved()
  await saveTexts(page)
  expect(count(sent, save)).toBe(1)
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(document.activeElement).toBe(page.get('h1').element)
  expect(field(page, 'sms').value).toBe(texts.sms)
  expect(lostEdits(page).text()).toContain('mine <b>')
  expect(lostEdits(page).findAll('dt').map((e) => e.text())).toEqual(['Your SMS text'])
  expect(alerts(page)).not.toContain('another tab')

  await click(page, 'Edit brief')
  expect(confirm).toHaveBeenCalledTimes(1)
  await click(page, 'Discard my changes')
  expect(lostEdits(page).exists()).toBe(false)
  await click(page, 'Edit brief')
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(path()).toBe('/campaigns/new')
})

test('a save whose answer got lost before the approval is not called lost', async () => {
  let campaign = written()
  const answers = [async () => { throw new TypeError('network error') }, alreadyApproved]
  server({ [open]: () => reply(200, campaign), [save]: () => answers.shift()!() })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine ')
  await saveTexts(page)
  campaign = approved({ texts: { ...texts, sms: 'mine' } })
  await saveTexts(page)
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(field(page, 'sms').value).toBe('mine')
  expect(alerts(page)).toBe('')
})

test('says so when the approved campaign can’t be loaded', async () => {
  let answer = () => reply(200, written())
  server({ [open]: () => answer(), [save]: alreadyApproved })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  answer = () => reply(503, { error: '' })
  await saveTexts(page)
  expect(alerts(page)).toContain('already approved, so your changes were not saved')
  expect(field(page, 'sms').value).toBe('mine')

  answer = () => reply(200, approved())
  await click(page, 'Try again')
  expect(lostEdits(page).text()).toContain('mine')
})

test('a channel choice after the approval shows the approved campaign', async () => {
  let campaign = written()
  const sent = server({ [open]: () => reply(200, campaign), [channels]: alreadyApproved })
  const page = await visit('/campaigns/7')
  campaign = approved()
  await box(page, 'SMS').trigger('click')
  await flushPromises()
  expect(count(sent, channels)).toBe(1)
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(alerts(page)).toBe('')
})

test('an approval while the AI writes shows the approved campaign', async () => {
  const stream = eventStream()
  let campaign = opened()
  server({ [open]: () => reply(200, campaign), [write]: () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  await stream.send('text', { field: 'sms', text: 'from the AI' })
  campaign = approved({ texts: { ...texts, sms: '' } })
  await stream.send('error', { error: 'this campaign is already approved', code: 'approved' })
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(field(page, 'sms').value).toBe('')
  expect(field(page, 'body').value).toBe(texts.email.body)
})

test('an approval noticed elsewhere on the page stops the AI and hides its unfinished text', async () => {
  const stream = eventStream()
  const unsupported = [item('kadın', 'unknown_field', true)]
  const withoutSMS = { texts: { ...texts, sms: '' }, unsupported }
  let campaign = written(withoutSMS)
  const sent = server({
    [open]: () => reply(200, campaign),
    [write]: () => stream.response,
    'PUT /api/campaigns/7/unsupported/0': alreadyApproved,
  })
  const page = await visit('/campaigns/7', { write: true })
  await stream.send('start', {})
  await stream.send('text', { field: 'sms', text: 'unfinished' })
  expect(field(page, 'sms').value).toBe('unfinished')

  campaign = approved(withoutSMS)
  await click(page, 'Undo')
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(field(page, 'sms').value).toBe('')
  expect(sent.find(({ call }) => call === write)!.signal.aborted).toBe(true)
  await stream.send('text', { field: 'sms', text: ' more' })
  expect(field(page, 'sms').value).toBe('')
  expect(alerts(page)).toBe('')
  expect(count(sent, open)).toBe(2)
})

test.each([
  ['sms', 160, 'Merhaba Muhammed'],
  ['subject', 80, 'Merhaba Alexandra'],
])('counts the %s while typing, with a real name', async (id, limit, start) => {
  server({ [open]: () => reply(200, written()) })
  const page = await visit('/campaigns/7')
  const fits = `Merhaba {{first_name}}${'🛒'.repeat(limit - start.length)}`
  await page.get(`#${id}`).setValue(fits)
  expect(page.get(`[data-test=${id}-length]`).text()).toBe(`${limit} / ${limit} characters with “${start.slice(8)}”`)
  expect(field(page, id).getAttribute('aria-invalid')).toBe('false')
  await page.get(`#${id}`).setValue(`${fits}a`)
  expect(page.get(`[data-test=${id}-length]`).text()).toContain(', 1 too many')
  expect(field(page, id).getAttribute('aria-invalid')).toBe('true')
})

test('uses the replacement text when no real name is known', async () => {
  server({ [open]: () => reply(200, written({ lengths: lengths({ longest: 'Merhaba dostum, sepetin bekliyor.' }, { longest: 'dostum, sepetin' }) })) })
  const page = await visit('/campaigns/7')
  await page.get('#fallback').setValue('değerli\u200b müşterimiz')
  const preview = page.get('[data-test=sms-preview]').text()
  expect(preview).toContain('Preview without a first name')
  expect(preview).toContain('Merhaba değerli müşterimiz, sepetin bekliyor.')
})

test('can preview the texts for someone without a first name, but still counts the longest one', async () => {
  server({ [open]: () => reply(200, written()) })
  const page = await visit('/campaigns/7')
  const previews = () => ['sms', 'email'].map((channel) => page.get(`[data-test=${channel}-preview]`).text())
  const length = page.get('[data-test=sms-length]').text()
  expect(previews()[0]).toContain('Merhaba Muhammed')
  expect(previews()[1]).toContain('Merhaba Alexandra')

  const box = page.findAll('label').find((l) => l.text() === 'Preview for someone without a first name')!.get('input')
  await box.setValue(true)
  for (const preview of previews()) {
    expect(preview).toContain('Preview without a first name')
    expect(preview).toContain('Merhaba dostum')
  }
  expect(page.get('[data-test=sms-length]').text()).toBe(length)

  await box.setValue(false)
  expect(previews()[0]).toContain('Merhaba Muhammed')
})

test('the choice of the preview stays while the names load again after a save', async () => {
  const again = later()
  const reads = [reply(200, written()), again.promise]
  server({ [open]: () => reads.shift()!, [save]: () => reply(200, savedAs({ texts: { ...texts, sms: 'Selam {{first_name}}!' } })) })
  const page = await visit('/campaigns/7')
  const choice = () => page.findAll('label').find((l) => l.text() === 'Preview for someone without a first name')!.get('input').element
  await page.get('#sms').setValue('Selam {{first_name}}!')
  choice().click()
  choice().focus()
  await saveTexts(page)
  expect(status(page)).toBe('Saved.')
  expect([choice().checked, document.activeElement === choice()]).toEqual([true, true])
  again.answer(reply(200, written({ version: 3, texts: { ...texts, sms: 'Selam {{first_name}}!' } })))
  await flushPromises()
  expect([choice().checked, document.activeElement === choice()]).toEqual([true, true])
})

test('counts with the replacement when it is longer than every name on that channel', async () => {
  // Someone without a name gets the SMS, but everyone with an email has a shorter name.
  const long = { ...texts, sms: 'Merhaba {{first_name}}', first_name_fallback: 'değerli müşterimiz' }
  const measured = lengths({ longest: 'Merhaba değerli müşterimiz' }, { longest: 'Ada, sepetin' })
  server({ [open]: () => reply(200, written({ texts: long, lengths: measured })) })
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=sms-length]').text()).toBe('26 / 160 characters with “değerli müşterimiz”')
  expect(page.get('[data-test=subject-length]').text()).toBe('12 / 80 characters with “Ada”')
})

test('counts a subject like the server, which removes double spaces', async () => {
  server({ [open]: () => reply(200, written()) })
  const page = await visit('/campaigns/7')
  await page.get('#subject').setValue(`a  ${'b'.repeat(78)}`)
  expect(page.get('[data-test=subject-length]').text()).toBe('80 / 80 characters')
})

test('shows what is wrong, what is only a warning and what an SMS costs', async () => {
  const problems = [
    { field: 'sms', message: 'A link.', warning: false },
    { field: 'body', message: '50% is not in the brief.', warning: true },
    { field: 'first_name_fallback', message: 'Write it.', warning: false },
  ]
  const long = lengths({ too_long: 1200, recipients: 3000 }, {}, 3)
  server({ [open]: () => reply(200, written({ problems, lengths: long, channels: ['sms', 'email'] })) })
  const page = await visit('/campaigns/7')
  const list = (id: string) => page.get(`[data-test=${id}-problems]`).text()
  expect(list('sms')).toContain('To fix: A link.')
  expect(list('sms')).toContain('To fix: 1,200 of 3,000 recipients would get more than 160 characters.')
  expect(list('body')).toBe('Warning: 50% is not in the brief.')
  expect(list('fallback')).toBe('To fix: Write it.')
  expect(page.get('[data-test=sms-parts]').text()).toContain('up to 3 SMS per person')

  // Both were counted for the saved text.
  await page.get('#sms').setValue('short')
  expect(list('sms')).toBe('To fix: A link.')
  expect(page.find('[data-test=sms-parts]').exists()).toBe(false)
  expect(page.text()).toContain('Problems are checked again when you save.')
})

test('a text that isn’t sent has nothing to fix', async () => {
  server({ [open]: () => reply(200, written({ lengths: lengths({ too_long: 5 }) })) })
  const page = await visit('/campaigns/7')
  expect(page.text()).toContain('Not selected')
  expect(page.find('[data-test=sms-problems]').exists()).toBe(false)
})

test('the numbers are fine again when the old texts come back', async () => {
  const counts = [reply(200, written()), reply(503, { error: '' }), reply(200, written({ version: 4 }))]
  const answers = [savedAs({ texts: { ...texts, sms: 'other' } }), savedAs({ version: 4 })]
  server({ [open]: () => counts.shift()!, [save]: () => reply(200, answers.shift()) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('other')
  await saveTexts(page)
  expect(alerts(page)).toContain('could not be loaded')
  await page.get('#sms').setValue(texts.sms)
  await saveTexts(page)
  expect(alerts(page)).toBe('')
})

test('offers to load the numbers again', async () => {
  let answer = () => reply(200, written({ lengths: lengths({}, {}, 3) }))
  server({ [open]: () => answer(), [save]: () => reply(200, savedAs({ texts: { ...texts, sms: 'mine' } })) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  answer = () => reply(503, { error: '' })
  await saveTexts(page)
  // The save itself worked, so it must not look failed.
  expect(status(page)).toBe('Saved.')
  expect(alerts(page)).toContain('Saved texts are safe.')
  // The old numbers belong to the text before.
  expect(page.find('[data-test=sms-parts]').exists()).toBe(false)

  answer = () => reply(200, written({ version: 3, texts: { ...texts, sms: 'mine' }, lengths: lengths({ longest: 'mine' }, {}, 2) }))
  await click(page, 'Try again')
  expect(alerts(page)).toBe('')
  expect(document.activeElement).toBe(page.get('#texts-title').element)
  expect(page.get('[data-test=sms-parts]').text()).toContain('up to 2 SMS')
})

test('adds and removes a channel, and keeps the text', async () => {
  let answer = savedAs({ channels: ['sms', 'email'], channels_source: 'marketer' })
  const sent = server({ [open]: () => reply(200, written()), [channels]: () => reply(200, answer) })
  const page = await visit('/campaigns/7')
  expect(ticked(page)).toEqual([false, true])
  expect(page.text()).toContain('Not selected, so this text is kept but not sent.')

  await box(page, 'SMS').trigger('click')
  await flushPromises()
  expect(sent.filter(({ call }) => call === channels).at(-1)).toMatchObject({ body: { version: 2, channels: ['email', 'sms'] } })
  expect(ticked(page)).toEqual([true, true])
  expect(page.text()).not.toContain('Not selected')

  answer = savedAs({ version: 4, channels: ['sms'], channels_source: 'marketer' })
  await box(page, 'Email').trigger('click')
  await flushPromises()
  expect(ticked(page)).toEqual([true, false])
  expect(field(page, 'body').value).toBe(texts.email.body)

  await box(page, 'SMS').trigger('click')
  await flushPromises()
  expect(alerts(page)).toContain('at least one channel')
  expect(sent.filter(({ call }) => call === channels)).toHaveLength(2)
  expect(ticked(page)).toEqual([true, false])
})

test('a channel that is not part of the campaign has a card to add it, until the approval', async () => {
  const onlySMS = { texts: { ...texts, email: noText }, channels: ['sms'], channels_source: 'brief' }
  let campaign = written(onlySMS)
  server({ [open]: () => reply(200, campaign), [channels]: alreadyApproved })
  const page = await visit('/campaigns/7')
  expect(page.text()).toContain('This campaign has no email.')
  await box(page, 'SMS').trigger('click')
  expect(page.get('[aria-labelledby=sms-title] [role=alert]').text()).toContain('at least one channel')
  expect(page.find('[aria-labelledby=email-title] [role=alert]').exists()).toBe(false)
  // Each channel can fix what the other one says, so there is only one message.
  campaign = approved(onlySMS)
  await box(page, 'Email').trigger('click')
  await flushPromises()
  expect(alerts(page)).not.toContain('at least one channel')
  expect(page.text()).not.toContain('This campaign has no email.')
  expect(page.find('#email-title').exists()).toBe(false)
})

test('saves one channel choice at a time, and none while the AI writes', async () => {
  const stream = eventStream()
  const { promise, answer } = later()
  const sent = server({ [open]: () => reply(200, opened()), [write]: () => stream.response, [channels]: () => promise })
  const page = await visit('/campaigns/7', { write: true })
  await box(page, 'SMS').trigger('click')
  expect(sent.filter(({ call }) => call === channels)).toHaveLength(0)

  await stream.send('done', draft({ texts, problems: [], version: 2 }))
  await box(page, 'SMS').trigger('click')
  await box(page, 'SMS').trigger('click')
  await box(page, 'Email').trigger('click')
  expect(alerts(page)).toBe('')
  expect(sent.filter(({ call }) => call === channels)).toHaveLength(1)
  expect(ticked(page)).toEqual([false, true]) // Only what is saved is ticked.
  answer(reply(200, savedAs({ channels: ['sms', 'email'], channels_source: 'marketer' })))
  await flushPromises()
  expect(ticked(page)).toEqual([true, true])
})

test('the text of a removed channel can be emptied and typed again', async () => {
  server({ [open]: () => reply(200, written({ channels: ['email'], channels_source: 'marketer' })) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('')
  await page.get('#sms').setValue('new')
  expect(field(page, 'sms').value).toBe('new')
})

test('an added channel without a text gets an empty form, a problem and a button', async () => {
  const onlySMS = { texts: { ...texts, email: noText }, channels: ['sms'], channels_source: 'brief' }
  const problems = [{ field: 'body', message: 'There is no email text yet.', warning: false }]
  server({
    [open]: () => reply(200, written(onlySMS)),
    [channels]: () => reply(200, savedAs({ ...onlySMS, channels: ['sms', 'email'], channels_source: 'marketer', problems })),
  })
  const page = await visit('/campaigns/7')
  expect(page.find('#body').exists()).toBe(false)
  expect(page.text()).not.toContain('Write the')
  await box(page, 'Email').trigger('click')
  await flushPromises()
  expect(field(page, 'body').value).toBe('')
  expect(page.get('[data-test=body-problems]').text()).toBe('To fix: There is no email text yet.')
  expect(button(page, 'Write the email text')).toBeDefined()
})

test.each([
  ['a server error', async () => reply(500, { error: '' }), 'could not be saved', 0],
  ['no connection', async () => { throw new TypeError('network error') }, 'may not be saved', 0],
  ['a change in another tab', async () => reply(409, { error: '' }), 'changed in the meantime', 1],
])('leaves the channels as they are after %s', async (_, answer, message, reloads) => {
  const sent = server({ [open]: () => reply(200, written()), [channels]: answer })
  const page = await visit('/campaigns/7')
  await box(page, 'SMS').trigger('click')
  await flushPromises()
  expect(alerts(page)).toContain(message)
  expect(ticked(page)).toEqual([false, true])
  expect(sent.filter(({ call }) => call === open)).toHaveLength(1 + reloads)
})

test('unsaved edits must be saved before the AI writes', async () => {
  const sent = server({ [open]: () => reply(200, opened()) })
  const page = await visit('/campaigns/7')
  await page.get('#sms').setValue('mine')
  const start = button(page, 'Write the SMS and email texts')
  expect(start.attributes('aria-disabled')).toBe('true')
  expect(page.text()).toContain('Save your changes first.')
  await start.trigger('click')
  expect(sent).toHaveLength(1)
  expect(field(page, 'sms').value).toBe('mine')
})

test('asks before unsaved edits are lost', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  server({ [open]: () => reply(200, written()), 'GET /api/campaigns/8': () => reply(200, written({ id: 8 })) })
  const page = await visit('/campaigns/7')
  const closing = () => {
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }
  expect(closing()).toBe(false)

  await page.get('#sms').setValue('mine')
  expect(closing()).toBe(true)
  await click(page, 'Edit brief')
  await page.vm.$router.push('/campaigns/8')
  expect(confirm).toHaveBeenCalledTimes(2)
  expect(path()).toBe('/campaigns/7')
  expect(field(page, 'sms').value).toBe('mine')

  confirm.mockReturnValue(true)
  await click(page, 'Edit brief')
  expect(path()).toBe('/campaigns/new')
  expect(closing()).toBe(false)
})

test('leaves without a question when everything is saved', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  server({ [open]: () => reply(200, written()) })
  const page = await visit('/campaigns/7')
  await click(page, 'Edit brief')
  expect(path()).toBe('/campaigns/new')
  expect(confirm).not.toHaveBeenCalled()
})
