import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import type { Condition } from '../api/segment'
import {
  button, draft, eventStream, item, later, opened, path, reply, review, stubServer, visit, type Sent,
} from '../testing/campaign'
import { segmentFields } from '../testing/segment'

beforeEach(() => void vi.useFakeTimers())
enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

const open = 'GET /api/campaigns/7'
const save = 'PUT /api/campaigns/7/rule'
const preview = 'POST /api/campaigns/7/audience'
const approve = 'POST /api/campaigns/7/approval'

const texts = { sms: 'a', email: { subject: 'b', body: 'c' }, first_name_fallback: 'd' }
const [city, cart] = draft().rule.conditions as [Condition, Condition]
const cartOf = (days: number): Condition => ({ ...cart, value: { days_ago: days } })
const edited = { conditions: [city, cartOf(7)] }
const newAudience = { total_users: 5000, matched_users: 300, recipients: { sms: 100, email: 90 } }

const ready = (changes = {}) => opened({ texts, problems: [], review: review({ blockers: [] }), ...changes })
/** The draft once the edited rule is saved. PUT returns it without the audience, and GET with it. */
const after = { version: 2, texts, problems: [], rule: edited, rule_edited: true, description: ['New rule'] }
const saved = () => reply(200, draft(after))
const counted = () => reply(200, ready({ ...after, audience: newAudience, review: review({ blockers: [], fingerprint: 'f2' }) }))
const lost = async () => { throw new TypeError('network error') }
const conflict = () => reply(409, { error: '', code: 'changed' })
const alreadyApproved = () => reply(409, { error: '', code: 'approved' })

type Answer = () => Response | Promise<Response>

/** A server whose answers can be replaced during a test. */
function server(answers: Record<string, Answer>) {
  const all: Record<string, Answer> = {
    [open]: () => reply(200, ready()),
    [preview]: () => reply(200, { description: ['Preview'], as_of: '2026-12-26T12:00:00Z', ...newAudience }),
    ...answers,
  }
  const sent = stubServer((call) => (call.endsWith('/api/segment/fields') ? reply(200, segmentFields) : all[call]!()))
  return { sent, answers: all }
}

const calls = (sent: Sent[], call: string) => sent.filter((s) => s.call === call)
const text = (page: VueWrapper, name: string) => page.get(`[data-test=${name}]`).text()
const has = (page: VueWrapper, name: string) => page.find(`[data-test=${name}]`).exists()
const isOff = (page: VueWrapper, name: string) => button(page, name).attributes('aria-disabled') === 'true'
const editor = (page: VueWrapper) => page.find('[aria-labelledby=audience-title]')
const focused = () => document.activeElement?.textContent?.trim()

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

async function openEditor() {
  const page = await visit('/campaigns/7')
  await click(page, 'Change audience')
  return page
}

const setDays = (page: VueWrapper, days: string) => page.get('.row input[type=number]').setValue(days)

async function pause() {
  await vi.advanceTimersByTimeAsync(500)
  await flushPromises()
}

test('changes, adds and removes conditions, saves them and approves the new audience', async () => {
  const { sent, answers } = server({ [save]: saved, [approve]: () => reply(200, ready({ ...after, version: 3, status: 'approved' })) })
  const page = await openEditor()
  expect(focused()).toBe('Change audience')
  expect(editor(page).text()).toMatch(/count from when the brief was submitted, 26 Dec 2026,? 15:00\s+\(Turkish time\)/)
  expect(page.text()).not.toContain('1,200 of 5,000 users match.')

  await setDays(page, '7')
  await page.get('[aria-label="Remove condition 1"]').trigger('click')
  await click(page, 'Add condition')
  expect(text(page, 'save-audience-reason')).toBe('Finish the conditions first.')
  await page.findAll('.row')[1]!.get('select').setValue('city')
  await page.findAll('.row')[1]!.get('input[value="Ankara"]').setValue(true)
  await pause()
  const conditions = [cartOf(7), { field: 'city', op: 'in', value: ['Ankara'] }]
  expect(calls(sent, preview).at(-1)!.body).toEqual({ conditions })
  expect(page.text()).toContain('300 of 5,000 users match.')

  answers[open] = counted
  await click(page, 'Save audience')
  expect(calls(sent, save).map(({ body }) => body)).toEqual([{ version: 1, rule: { conditions } }])
  expect(editor(page).exists()).toBe(false)
  expect(focused()).toBe('Change audience')
  expect(text(page, 'change-note')).toBe('Audience saved.')
  expect(text(page, 'audience')).toContain('New rule')
  expect(page.text()).toContain('300 of 5,000 users match.')

  await page.get('form:has(button.approve)').trigger('submit')
  await flushPromises()
  expect(calls(sent, approve)[0]!.body).toEqual({ version: 2, fingerprint: 'f2', confirmed: null })
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(button(page, 'Change audience')).toBeUndefined()
  expect(has(page, 'audience-lost')).toBe(false)
})

test('says who chose the audience, and what an edit means for the brief', async () => {
  const unsupported = [item('kadın')]
  const { answers } = server({ [open]: () => reply(200, ready({ unsupported })) })
  const before = await visit('/campaigns/7')
  expect(text(before, 'rule-source')).toBe('From the brief')
  expect(text(before, 'left-out')).toBe('Counted without: “kadın”')
  expect(before.get('#edit-note').text()).not.toContain('not copied')
  before.unmount()

  answers[open] = () => reply(200, ready({ ...after, unsupported }))
  const page = await visit('/campaigns/7')
  expect(text(page, 'rule-source')).toBe('Changed by you')
  expect(text(page, 'left-out')).toBe('The AI couldn’t use: “kadın”. Check if your conditions cover this.')
  expect(page.get('#edit-note').text()).toContain('Your changes to the audience are not copied.')
  expect(button(page, 'Continue without this')).toBeDefined()
})

test('the approval is off while the editor is open, also without changes', async () => {
  const { sent } = server({})
  const page = await openEditor()
  expect(text(page, 'approve-reason')).toBe('Save or cancel your audience changes first.')
  expect(isOff(page, 'Approve 400 messages')).toBe(true)
  await page.get('form:has(button.approve)').trigger('submit')
  expect(calls(sent, approve)).toHaveLength(0)

  await click(page, 'Cancel')
  expect(focused()).toBe('Change audience')
  expect(text(page, 'approve-reason')).toBe('')
  expect(text(page, 'change-note')).toBe('')
})

test('cancel keeps the saved audience, and editing again starts from it', async () => {
  const { sent } = server({})
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Cancel')
  expect(page.text()).toContain('1,200 of 5,000 users match.')
  await click(page, 'Change audience')
  expect(page.get<HTMLInputElement>('.row input[type=number]').element.value).toBe('30')
  expect(calls(sent, save)).toHaveLength(0)
})

test('only a finished change can be saved, and only once', async () => {
  const { promise, answer } = later()
  const { sent } = server({ [save]: () => promise })
  const page = await openEditor()
  expect(text(page, 'save-audience-reason')).toBe('Nothing is changed yet.')
  await click(page, 'Save audience')
  await setDays(page, '')
  expect(text(page, 'save-audience-reason')).toBe('Finish the conditions first.')
  await click(page, 'Save audience')
  expect(calls(sent, save)).toHaveLength(0)
  await setDays(page, '30')
  expect(isOff(page, 'Save audience')).toBe(true)

  await setDays(page, '7')
  await click(page, 'Save audience')
  await click(page, 'Save audience')
  await click(page, 'Cancel')
  expect(text(page, 'save-audience-reason')).toBe('Saving…')
  expect(editor(page).find('[inert]').exists()).toBe(true)
  expect(calls(sent, save)).toHaveLength(1)
  answer(saved())
  await flushPromises()
  expect(editor(page).exists()).toBe(false)
})

test('shows a problem at its condition, and keeps the edit when the save is refused', async () => {
  const invalid = () => reply(422, { error: '', problems: [{ condition: 1, message: 'At most 365 days.' }] })
  const { answers } = server({ [preview]: invalid, [save]: invalid })
  const page = await openEditor()
  await setDays(page, '999')
  await pause()
  expect(page.findAll('.row')[1]!.get('[role=alert]').text()).toBe('Problem: At most 365 days.')
  await click(page, 'Save audience')
  expect(text(page, 'audience-problem')).toContain('not valid, so it was not saved')

  await setDays(page, '7')
  expect(has(page, 'audience-problem')).toBe(false)
  answers[save] = saved
  answers[open] = counted
  await click(page, 'Save audience')
  expect(page.text()).toContain('300 of 5,000 users match.')
})

test('saves again by itself when another tab changed something else', async () => {
  const replies = [conflict, saved]
  const { sent, answers } = server({ [save]: () => replies.shift()!() })
  const page = await openEditor()
  await setDays(page, '7')
  answers[open] = () => reply(200, ready({ version: 5, channels: ['sms'], channels_source: 'marketer' }))
  await click(page, 'Save audience')
  expect(calls(sent, save).map(({ body }) => body)).toEqual([{ version: 1, rule: edited }, { version: 5, rule: edited }])
  expect(editor(page).exists()).toBe(false)
})

test('never overwrites an audience from another tab', async () => {
  const theirs = { conditions: [cartOf(90)] }
  const { sent, answers } = server({ [save]: conflict })
  const page = await openEditor()
  await setDays(page, '7')
  answers[open] = () => reply(200, ready({ version: 5, rule: theirs, rule_edited: true, description: ['Theirs'] }))
  await click(page, 'Save audience')
  expect(text(page, 'audience-problem')).toContain('changed in another tab')
  expect(page.get<HTMLInputElement>('.row input[type=number]').element.value).toBe('7')

  // The page knows the newest version now, but this edit started from an older rule.
  await click(page, 'Save audience')
  expect(calls(sent, save).map(({ body }) => (body as { version: number }).version)).toEqual([1, 1])

  await click(page, 'Cancel')
  expect(text(page, 'audience')).toContain('Theirs')
  await click(page, 'Change audience')
  expect(page.findAll('.row')).toHaveLength(1)
  expect(page.get<HTMLInputElement>('.row input[type=number]').element.value).toBe('90')
})

test('can save again when only the answer got lost', async () => {
  const replies: Answer[] = [lost, conflict, () => reply(200, draft({ ...after, version: 3 }))]
  const { sent, answers } = server({ [save]: () => replies.shift()!() })
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Save audience')
  expect(text(page, 'audience-problem')).toContain('may not be saved')

  // It was saved after all, so this isn't a change from another tab.
  answers[open] = counted
  await setDays(page, '8')
  await click(page, 'Save audience')
  expect(calls(sent, save).map(({ body }) => (body as { version: number }).version)).toEqual([1, 1, 2])
  expect(editor(page).exists()).toBe(false)
})

test('knows its own audience after several failed saves', async () => {
  const replies: Answer[] = [lost, conflict, conflict, () => reply(200, draft({ ...after, version: 3 }))]
  const { sent, answers } = server({ [save]: () => replies.shift()!() })
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Save audience') // Saved as version 2, but the answer is lost.
  answers[open] = lost
  await setDays(page, '8')
  await click(page, 'Save audience')
  answers[open] = counted
  await click(page, 'Save audience')
  expect(calls(sent, save).at(-1)!.body).toEqual({ version: 2, rule: { conditions: [city, cartOf(8)] } })
  expect(editor(page).exists()).toBe(false)
})

test('doesn’t blame another tab for the audience when something else changed twice', async () => {
  const replies: Answer[] = [conflict, conflict, () => reply(200, draft({ ...after, version: 4 }))]
  const { sent, answers } = server({ [save]: () => replies.shift()!() })
  const page = await openEditor()
  await setDays(page, '7')
  answers[open] = () => reply(200, ready({ version: 3 }))
  await click(page, 'Save audience')
  expect(text(page, 'audience-problem')).toBe('Your audience could not be saved. Try again.')
  await click(page, 'Save audience')
  expect(calls(sent, save)).toHaveLength(3)
  expect(editor(page).exists()).toBe(false)
})

test('undoing a refused edit leaves nothing to save', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  server({ [save]: () => reply(422, { error: '', problems: [{ condition: 1, message: 'At most 365 days.' }] }) })
  const page = await openEditor()
  await setDays(page, '999')
  await click(page, 'Save audience')
  await setDays(page, '30')
  expect(text(page, 'save-audience-reason')).toBe('Nothing is changed yet.')
  await click(page, 'Edit brief')
  expect(confirm).not.toHaveBeenCalled()
  expect(path()).toBe('/campaigns/new')
})

test('a finished save doesn’t take the focus from a text', async () => {
  const { promise, answer } = later()
  server({ [save]: () => promise })
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Save audience')
  page.get<HTMLTextAreaElement>('#sms').element.focus()
  answer(saved())
  await flushPromises()
  expect(editor(page).exists()).toBe(false)
  expect(document.activeElement?.id).toBe('sms')
})

test('another campaign opens without the edit, and only after asking', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  const { promise, answer } = later()
  server({ [save]: () => promise, 'GET /api/campaigns/8': () => reply(200, ready({ id: 8, brief: 'eight' })) })
  const page = await openEditor()
  await setDays(page, '7')
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  expect(path()).toBe('/campaigns/7')
  expect(page.get<HTMLInputElement>('.row input[type=number]').element.value).toBe('7')

  // Leaves while the save is still running. Its late answer is about the other campaign.
  await click(page, 'Save audience')
  confirm.mockReturnValue(true)
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  answer(saved())
  await flushPromises()
  expect(page.get('[data-test=brief]').text()).toBe('eight')
  expect(editor(page).exists()).toBe(false)
  expect(text(page, 'change-note')).toBe('')
  expect(text(page, 'rule-source')).toBe('From the brief')
  expect(text(page, 'approve-reason')).toBe('')
})

test('cancel after a failed save shows what is really saved', async () => {
  const { answers } = server({ [save]: lost })
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Save audience')
  answers[open] = counted
  await click(page, 'Cancel')
  expect(text(page, 'rule-source')).toBe('Changed by you')
  expect(page.text()).toContain('300 of 5,000 users match.')
})

test('doesn’t blame another tab when the reason can’t be loaded', async () => {
  const { answers } = server({ [save]: conflict })
  const page = await openEditor()
  await setDays(page, '7')
  answers[open] = lost
  await click(page, 'Save audience')
  expect(text(page, 'audience-problem')).toBe('Your audience could not be saved. Try again.')
})

test.each([['at once', alreadyApproved], ['when it looks for the reason', conflict]])(
  'closes the editor when another tab approved the campaign: %s', async (_, answer) => {
    const { sent, answers } = server({ [save]: answer })
    const page = await openEditor()
    await setDays(page, '7')
    answers[open] = () => reply(200, ready({ version: 2, status: 'approved' }))
    await click(page, 'Save audience')
    expect(calls(sent, save)).toHaveLength(1)
    expect(page.get('h1').text()).toBe('Approved campaign')
    expect(document.activeElement).toBe(page.get('h1').element)
    expect(editor(page).exists()).toBe(false)
    expect(text(page, 'audience-lost')).toContain('approved before your changes to the audience were saved')
    expect(text(page, 'rule-source')).toBe('From the brief')
  })

test('an audience that was saved before the approval is not called lost', async () => {
  const replies: Answer[] = [lost, alreadyApproved]
  const { answers } = server({ [save]: () => replies.shift()!() })
  const page = await openEditor()
  await setDays(page, '7')
  await click(page, 'Save audience')
  answers[open] = () => reply(200, ready({ ...after, version: 3, status: 'approved' }))
  await click(page, 'Save audience')
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(has(page, 'audience-lost')).toBe(false)
})

test('an open editor without changes loses nothing when another tab approves', async () => {
  const { answers } = server({ 'PUT /api/campaigns/7/channels': alreadyApproved })
  const page = await openEditor()
  answers[open] = () => reply(200, ready({ version: 2, status: 'approved' }))
  await page.findAll('fieldset').find((f) => f.text().startsWith('Send as'))!.get('input').trigger('click')
  await flushPromises()
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(has(page, 'audience-lost')).toBe(false)
})

test('the editor and the AI never work at the same time', async () => {
  const stream = eventStream()
  const empty = { texts: draft().texts, problems: draft().problems }
  const { sent } = server({ [open]: () => reply(200, ready(empty)), 'POST /api/campaigns/7/content': () => stream.response })
  const page = await openEditor()
  const write = 'Write the SMS and email texts'
  expect(isOff(page, write)).toBe(true)
  expect(page.get('#write-note').text()).toBe('Save or cancel your audience changes first.')
  await click(page, write)
  expect(sent.some(({ call }) => call.endsWith('/content'))).toBe(false)

  await click(page, 'Cancel')
  await click(page, write)
  expect(isOff(page, 'Change audience')).toBe(true)
  expect(text(page, 'change-note')).toBe('Wait until the AI has finished writing.')
  await click(page, 'Change audience')
  expect(editor(page).exists()).toBe(false)
})

test('saving the audience keeps unsaved texts', async () => {
  const { answers } = server({ [save]: saved })
  const page = await openEditor()
  await page.get('#sms').setValue('mine')
  await setDays(page, '7')
  answers[open] = counted
  await click(page, 'Save audience')
  expect(page.get<HTMLTextAreaElement>('#sms').element.value).toBe('mine')
  expect(text(page, 'approve-reason')).toBe('Save or undo your text changes first.')
})

test('saving the texts keeps the open editor, and the audience can still be saved', async () => {
  const { sent } = server({
    'PUT /api/campaigns/7/content': () => reply(200, draft({ version: 2, texts: { ...texts, sms: 'mine' }, problems: [] })),
    [save]: saved,
  })
  const page = await openEditor()
  await setDays(page, '7')
  await page.get('#sms').setValue('mine')
  await page.get('form:has(#sms)').trigger('submit')
  await flushPromises()
  expect(page.get<HTMLInputElement>('.row input[type=number]').element.value).toBe('7')
  await click(page, 'Save audience')
  expect(calls(sent, save).map(({ body }) => body)).toEqual([{ version: 2, rule: edited }])
})

test('never shows the old counts as those of the new audience', async () => {
  const { promise, answer } = later()
  const { answers } = server({ [save]: saved })
  const page = await openEditor()
  await setDays(page, '7')
  answers[open] = () => promise
  await click(page, 'Save audience')
  expect(page.text()).toContain('Updating…')
  expect(page.text()).not.toContain('users match.')
  expect(page.get('[data-test=audience]').classes()).toContain('old')

  answer(reply(503, { error: '' }))
  await flushPromises()
  expect(has(page, 'audience')).toBe(false)
  expect(page.text()).toContain('The audience is saved, but it could not be counted.')
  expect(button(page, 'Change audience')).toBeDefined()

  answers[open] = counted
  await click(page, 'Try again')
  expect(page.text()).toContain('300 of 5,000 users match.')
})

test('warns before leaving, but only when something was changed', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  server({})
  const page = await openEditor()
  const closing = () => {
    const event = new Event('beforeunload', { cancelable: true })
    window.dispatchEvent(event)
    return event.defaultPrevented
  }
  expect(closing()).toBe(false)
  await setDays(page, '7')
  expect(closing()).toBe(true)
  await click(page, 'Edit brief')
  expect(confirm).toHaveBeenCalledExactlyOnceWith('Your changes to the audience are not saved. Leave without saving?')
  expect(path()).toBe('/campaigns/7')

  await setDays(page, '30')
  await click(page, 'Edit brief')
  expect(confirm).toHaveBeenCalledTimes(1)
  expect(path()).toBe('/campaigns/new')
  expect(closing()).toBe(false)
})

test.each([
  ['no rule', { rule: undefined }],
  ['an empty rule', { rule: { conditions: [] } }],
  ['a faulty condition', { rule: { conditions: [{ field: 'city', op: 'in', value: [1] }] } }],
  ['no sign of who chose the rule', { rule_edited: undefined }],
])('a campaign with %s is not shown', async (_, faulty) => {
  server({ [open]: () => reply(200, ready(faulty)) })
  const page = await visit('/campaigns/7')
  expect(page.get('[role=alert]').text()).toContain('could not open the campaign')
})
