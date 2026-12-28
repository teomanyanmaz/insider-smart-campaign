import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { draft, eventStream, item, later, opened, reply, review, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const open = 'GET /api/campaigns/7'
const approve = 'POST /api/campaigns/7/approval'
const texts = { sms: 'a', email: { subject: 'b', body: 'c' }, first_name_fallback: 'd' }
const ready = (changes = {}, reviewed = {}) =>
  opened({ version: 2, texts, problems: [], review: review({ blockers: [], ...reviewed }), ...changes })
const broad = (confirm: number, fingerprint = 'f1') =>
  ready({}, { messages: { sms: 3397, email: confirm - 3397 }, confirm, fingerprint })
const approved = (changes = {}) => ready({
  version: 3, status: 'approved', approved_at: '2026-12-28T13:55:00Z', review: undefined, ...changes,
})

const approveButton = (page: VueWrapper) => page.get('button.approve')
const isOff = (page: VueWrapper) => approveButton(page).attributes('aria-disabled') === 'true'
const reason = (page: VueWrapper) => page.get('[data-test=approve-reason]').text()
const alerts = (page: VueWrapper) => page.findAll('[role=alert]').map((a) => a.text()).join(' ')
const heading = (page: VueWrapper) => page.get('h1').text()

async function submit(page: VueWrapper) {
  // The button submits the form around it. A click does nothing more in the test browser.
  await page.get('form:has(button.approve)').trigger('submit')
  await flushPromises()
}

/** A server whose answers can be replaced during a test. */
function server(answers: Record<string, () => Response | Promise<Response>>) {
  return stubServer((call) => answers[call]!())
}

test('approves with one click and shows the approved campaign', async () => {
  const sent = server({ [open]: () => reply(200, ready()), [approve]: () => reply(200, approved()) })
  const page = await visit('/campaigns/7')
  expect(approveButton(page).text()).toBe('Approve 400 messages')
  expect(page.text()).toContain('This is final.')
  expect(page.find('#confirm').exists()).toBe(false)
  expect(isOff(page)).toBe(false)
  expect(reason(page)).toBe('')

  await submit(page)
  expect(sent.map(({ call, body }) => [call, body])).toEqual([
    [open, undefined], [approve, { version: 2, fingerprint: 'f1', confirmed: null }],
  ])
  expect(heading(page)).toBe('Approved campaign')
  expect(document.activeElement).toBe(page.get('h1').element)
  expect(page.text()).toMatch(/Approved on 28 Dec 2026,? 16:55 \(Turkish time\)/)
  expect(page.text()).not.toContain('Before you approve')
  expect(alerts(page)).toBe('')
})

test('names a single message', async () => {
  server({ [open]: () => reply(200, ready({}, { messages: { sms: 1, email: 0 } })) })
  expect(approveButton(await visit('/campaigns/7')).text()).toBe('Approve 1 message')
})

test('a double click approves once', async () => {
  const { promise, answer } = later()
  const sent = server({ [open]: () => reply(200, ready()), [approve]: () => promise })
  const page = await visit('/campaigns/7')
  await submit(page)
  expect(reason(page)).toBe('Approving…')
  await submit(page)
  expect(sent.filter(({ call }) => call === approve)).toHaveLength(1)
  answer(reply(200, approved()))
  await flushPromises()
  expect(heading(page)).toBe('Approved campaign')
})

test('a broad audience needs the number of messages', async () => {
  const sent = server({ [open]: () => reply(200, broad(7361)), [approve]: () => reply(200, approved()) })
  const page = await visit('/campaigns/7')
  const field = page.get('#confirm')
  expect(page.get('label[for=confirm]').text()).toBe('Number of messages')
  expect(reason(page)).toBe('Type the number of messages first.')
  for (const wrong of ['5000', '736', '73611', '-7361', '7361 messages', '7e3', '٧٣٦١']) {
    await field.setValue(wrong)
    expect([wrong, isOff(page), reason(page)]).toEqual([wrong, true, 'That is not the number of messages.'])
  }
  await submit(page)
  expect(sent.map(({ call }) => call)).toEqual([open])
  for (const right of ['7361', '7,361', '7.361', ' 7 361 ']) {
    await field.setValue(right)
    expect([right, isOff(page), reason(page)]).toEqual([right, false, ''])
  }
  await submit(page)
  expect(sent.at(-1)).toMatchObject({ call: approve, body: { confirmed: 7361 } })
  expect(heading(page)).toBe('Approved campaign')
})

test('empties the number when the audience changed, also with the same number of messages', async () => {
  let campaign = broad(7361)
  server({
    [open]: () => reply(200, campaign),
    [approve]: () => reply(409, { error: '', code: 'review_changed' }),
  })
  const page = await visit('/campaigns/7')
  await page.get('#confirm').setValue('7361')
  campaign = broad(7361, 'f2')
  await submit(page)
  expect(alerts(page)).toContain('The audience or a warning changed, so nothing was approved.')
  expect((page.get('#confirm').element as HTMLInputElement).value).toBe('')
  expect(isOff(page)).toBe(true)
})

test('Enter in the number field keeps the focus in the form when nothing was approved', async () => {
  server({
    [open]: () => reply(200, broad(7361)),
    [approve]: () => reply(422, { error: '', code: 'confirm' }),
  })
  const page = await visit('/campaigns/7')
  const field = page.get<HTMLInputElement>('#confirm')
  await field.setValue('7361')
  field.element.focus()
  await submit(page)
  expect(document.activeElement).toBe(approveButton(page).element)
  expect(alerts(page)).toContain('nothing was approved')
  await page.get('#confirm').setValue('7361')
  expect(alerts(page)).toBe('')
})

test('the message goes away when its cause is fixed', async () => {
  let campaign = ready()
  const changed = { ...texts, email: { subject: 'new', body: 'c' } }
  server({
    [open]: () => reply(200, campaign),
    [approve]: () => reply(422, { error: '', code: 'blocked' }),
    'PUT /api/campaigns/7/content': () => reply(200, draft({ version: 3, texts: changed, problems: [] })),
  })
  const page = await visit('/campaigns/7')
  campaign = ready({}, { blockers: ['Subject: too long'] })
  await submit(page)
  expect(alerts(page)).toContain('Something blocks the approval')

  campaign = ready({ version: 3, texts: changed })
  await page.get('#subject').setValue('new')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(alerts(page)).toBe('')
  expect(isOff(page)).toBe(false)
})

test('shows a new warning, and the second click approves', async () => {
  let campaign = ready()
  const answers = [reply(409, { error: '', code: 'review_changed' }), reply(200, approved())]
  const sent = server({ [open]: () => reply(200, campaign), [approve]: () => answers.shift()! })
  const page = await visit('/campaigns/7')
  campaign = ready({}, {
    fingerprint: 'f2', infos: [{ message: 'The same brief was already approved in the last 7 days.', campaign_id: 6 }],
  })
  page.get<HTMLButtonElement>('button.approve').element.focus()
  await submit(page)
  expect(heading(page)).toBe('Campaign draft')
  expect(alerts(page)).toContain('nothing was approved')
  expect(page.get('[data-test=infos]').text()).toContain('The same brief was already approved')
  expect(document.activeElement).toBe(approveButton(page).element)

  await submit(page)
  expect(sent.at(-1)!.body).toEqual({ version: 2, fingerprint: 'f2', confirmed: null })
  expect(heading(page)).toBe('Approved campaign')
})

test.each([
  ['changed in another tab', 409, 'changed', 'changed in another tab, so nothing was approved'],
  ['blocked meanwhile', 422, 'blocked', 'Something blocks the approval, so nothing was approved.'],
  ['a number that is no longer right', 422, 'confirm', 'not the number of messages, so nothing was approved'],
  ['a slow database', 503, undefined, 'The database took too long.'],
  ['a server error', 500, undefined, 'This campaign could not be approved. Try again.'],
])('explains %s and checks again', async (_, status, code, message) => {
  let campaign = ready()
  const sent = server({ [open]: () => reply(200, campaign), [approve]: () => reply(status, { error: 'x', code }) })
  const page = await visit('/campaigns/7')
  campaign = ready({ version: 4 }, { blockers: ['new'] })
  await submit(page)
  expect(alerts(page)).toContain(message)
  expect(heading(page)).toBe('Campaign draft')
  expect(sent.map(({ call }) => call)).toEqual([open, approve, open])
  expect(reason(page)).toBe('Fix what blocks the approval first.')
})

test.each([
  ['the answer got lost', async () => { throw new TypeError('network error') }],
  ['the answer makes no sense', async () => reply(200, {})],
  ['another tab approved it', async () => reply(409, { error: '', code: 'approved' })],
])('shows the approved campaign when %s', async (_, answer) => {
  let campaign = ready()
  server({ [open]: () => reply(200, campaign), [approve]: answer })
  const page = await visit('/campaigns/7')
  campaign = approved()
  await submit(page)
  expect(heading(page)).toBe('Approved campaign')
  expect(alerts(page)).toBe('')
})

test('a lost answer to an approval that didn’t happen can be tried again', async () => {
  const answers = [async () => { throw new TypeError('network error') }, async () => reply(200, approved())]
  server({ [open]: () => reply(200, ready()), [approve]: () => answers.shift()!() })
  const page = await visit('/campaigns/7')
  await submit(page)
  expect(alerts(page)).toContain('The server did not answer. If this campaign is still a draft, try again.')
  expect(isOff(page)).toBe(false)
  await submit(page)
  expect(heading(page)).toBe('Approved campaign')
})

test('is off while something blocks the approval', async () => {
  const sent = server({ [open]: () => reply(200, opened()) })
  const page = await visit('/campaigns/7')
  expect(isOff(page)).toBe(true)
  expect(reason(page)).toBe('Fix what blocks the approval first.')
  await submit(page)
  expect(sent).toHaveLength(1)
})

test('is off while texts are unsaved, being saved or being checked', async () => {
  const saved = later()
  const checked = later()
  const reads = [reply(200, ready()), checked.promise]
  server({ [open]: () => reads.shift()!, 'PUT /api/campaigns/7/content': () => saved.promise })
  const page = await visit('/campaigns/7')
  await page.get('#subject').setValue('new')
  expect([isOff(page), reason(page)]).toEqual([true, 'Save or undo your text changes first.'])
  await page.get('#subject').setValue('b')
  expect([isOff(page), reason(page)]).toEqual([false, ''])

  await page.get('#subject').setValue('new')
  await page.get('form').trigger('submit')
  expect([isOff(page), reason(page)]).toEqual([true, 'Wait until your changes are saved.'])
  const changed = { ...texts, email: { subject: 'new', body: 'c' } }
  saved.answer(reply(200, draft({ version: 3, texts: changed, problems: [] })))
  await flushPromises()
  expect([isOff(page), reason(page)]).toEqual([true, 'Wait until the campaign is checked.'])
  checked.answer(reply(200, ready({ version: 3, texts: changed })))
  await flushPromises()
  expect([isOff(page), reason(page)]).toEqual([false, ''])
})

test.each([
  ['a channel', 'fieldset input'],
  ['a part of the brief', '[data-test=unsupported] button'],
])('is off while %s is being saved, and when that fails', async (_, target) => {
  const saved = later()
  const unsupported = [item('a', 'unknown_field', true)]
  stubServer((call) => (call === open ? reply(200, ready({ unsupported })) : saved.promise))
  const page = await visit('/campaigns/7')
  await page.get(target).trigger('click')
  expect([isOff(page), reason(page)]).toEqual([true, 'Wait until your changes are saved.'])
  saved.answer(reply(500, { error: '' }))
  await flushPromises()
  expect([isOff(page), reason(page)]).toEqual([true, 'The campaign has to be checked first.'])
})

test('is off while the AI writes', async () => {
  const stream = eventStream()
  server({ [open]: () => reply(200, ready({ texts: { ...texts, sms: '' } })), 'POST /api/campaigns/7/content': () => stream.response })
  const page = await visit('/campaigns/7', { write: true })
  expect([isOff(page), reason(page)]).toEqual([true, 'Wait until the AI has finished writing.'])
})

test('a late answer about the draft doesn’t bring it back', async () => {
  const late = later()
  const unsupported = [item('a')]
  const approval = later()
  server({
    [open]: () => reply(200, ready({ unsupported })),
    [approve]: () => approval.promise,
    'PUT /api/campaigns/7/unsupported/0': () => late.promise,
  })
  const page = await visit('/campaigns/7')
  await submit(page)
  await page.get('[data-test=unsupported] button').trigger('click')
  approval.answer(reply(200, approved({ unsupported })))
  await flushPromises()
  late.answer(reply(200, draft({ version: 2, texts, unsupported })))
  await flushPromises()
  expect(heading(page)).toBe('Approved campaign')
})

test('a late approval never shows up under another campaign', async () => {
  const approval = later()
  server({
    [open]: () => reply(200, ready()),
    'GET /api/campaigns/8': () => reply(200, ready({ id: 8, brief: 'eight' })),
    [approve]: () => approval.promise,
  })
  const page = await visit('/campaigns/7')
  await submit(page)
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  approval.answer(reply(200, approved()))
  await flushPromises()
  expect(heading(page)).toBe('Campaign draft')
  expect(page.get('[data-test=brief]').text()).toBe('eight')
  expect(isOff(page)).toBe(false)
})

test('shows the fixed numbers when a save finds out that another tab approved it', async () => {
  const audience = { total_users: 5000, matched_users: 90, recipients: { sms: 0, email: 61 } }
  // Anything read after that fails, so it can't correct wrong numbers.
  const reads = [reply(200, ready()), reply(200, approved({ audience }))]
  server({
    [open]: () => reads.shift() ?? reply(503, { error: '' }),
    'PUT /api/campaigns/7/content': () => reply(409, { error: '', code: 'changed' }),
  })
  const page = await visit('/campaigns/7')
  expect(page.text()).toContain('1,200 of 5,000 users match')
  await page.get('#subject').setValue('new')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(heading(page)).toBe('Approved campaign')
  expect(page.text()).toContain('90 of 5,000 users match')
  expect(alerts(page)).not.toContain('could not be loaded')
})

test('edits made during the approval stay visible', async () => {
  const approval = later()
  server({ [open]: () => reply(200, ready()), [approve]: () => approval.promise })
  const page = await visit('/campaigns/7')
  await submit(page)
  await page.get('#subject').setValue('too late')
  approval.answer(reply(200, approved()))
  await flushPromises()
  expect(page.get('[data-test=lost-edits]').text()).toContain('too late')
})
