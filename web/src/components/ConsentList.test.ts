import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, later, reply, stubServer, words } from '../testing/campaign'
import ConsentList from './ConsentList.vue'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const consent = (address: string, changes = {}) => ({ address, allowed: true, waiting: false, ...changes })
const person = (id: number, changes = {}) =>
  ({ id, name: `Person ${id}`, sms: consent('••• 2233'), email: consent('a•••@example.com'), ...changes })
const list = (people: unknown[], { waiting = false, next = null as number | null } = {}) => reply(200, { waiting, people, next })

const LOAD = 'GET /api/people'

async function show(answer: Parameters<typeof stubServer>[0], sending: boolean | undefined = true) {
  const sent = stubServer(answer, true)
  const page = mount(ConsentList, { props: { sending }, attachTo: document.body })
  await flushPromises()
  return { page, sent, calls: () => sent.map(({ call }) => call) }
}
const people = (page: VueWrapper) => page.findAll('[data-test=person]').map(words)
const status = (page: VueWrapper) => page.get('[data-test=consent-status]').text()
const channel = (page: VueWrapper, name: string, row = 0) => page.findAll(`[data-test=person] [data-test=${name}]`)[row]!

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

test('shows the people whose message is still in the queue', async () => {
  const { page, calls } = await show(() => list([
    person(9, { email: consent('a•••@example.com', { waiting: true }) }),
    person(8, { sms: consent('', { allowed: false }), email: consent('b•••@example.com', { allowed: false, waiting: true }) }),
  ], { waiting: true }))
  expect(calls()).toEqual([LOAD])
  // With the time, because the message can be sent while the list is on screen.
  expect(status(page)).toMatch(/^People whose message was in the queue at \d\d:\d\d:\d\d, .* unless it was sent since then\./)
  expect(people(page)).toEqual([
    'Person 9 SMS to ••• 2233 Allowed Withdraw SMS for Person 9 ' +
      'Email to a•••@example.com Message in the queue Allowed Withdraw Email for Person 9',
    'Person 8 No phone number Email to b•••@example.com Message in the queue Not allowed Allow Email for Person 8',
  ])
})

test('withdraws a consent and gives it back', async () => {
  let allowed = true
  const { page, sent } = await show((call, body) => {
    if (call === LOAD) return list([person(9), person(8)], { waiting: true })
    allowed = (body as { allowed: boolean }).allowed
    return reply(200, person(9, { sms: consent('••• 2233', { allowed }) }))
  })
  await channel(page, 'sms').get('button').trigger('click')
  await flushPromises()
  expect(sent[1]).toMatchObject({ call: 'PUT /api/people/9/consent/sms', body: { allowed: false } })
  expect(words(channel(page, 'sms'))).toContain('Not allowed Allow')
  expect(words(channel(page, 'email'))).toContain('Allowed Withdraw')
  expect(words(channel(page, 'sms', 1))).toContain('Allowed Withdraw') // Somebody else.
  await channel(page, 'sms').get('button').trigger('click')
  await flushPromises()
  expect(sent[2]!.body).toEqual({ allowed: true })
  expect(words(channel(page, 'sms'))).toContain('Allowed Withdraw')
})

test('saves one change at a time', async () => {
  const answer = later()
  const { page, calls } = await show((call) => (call === LOAD ? list([person(9)]) : answer.promise))
  await channel(page, 'sms').get('button').trigger('click')
  await channel(page, 'sms').get('button').trigger('click')
  await channel(page, 'email').get('button').trigger('click')
  await click(page, 'Refresh') // Could show the state from before.
  expect(calls()).toEqual([LOAD, 'PUT /api/people/9/consent/sms'])
  expect(words(channel(page, 'sms'))).toContain('Allowed Withdraw') // Only what is saved is shown.
  answer.answer(reply(200, person(9, { sms: consent('••• 2233', { allowed: false }) })))
  await flushPromises()
  expect(words(channel(page, 'sms'))).toContain('Not allowed')
})

test.each([
  ['the server fails', async () => reply(500, { error: '' })],
  ['there is no answer', async () => { throw new TypeError('network error') }],
  ['the answer has the wrong shape', async () => reply(200, { id: 9 })],
])('says that a change may not be saved when %s', async (_, failure) => {
  const { page } = await show((call) => (call === LOAD ? list([person(9)]) : failure()))
  await channel(page, 'sms').get('button').trigger('click')
  await flushPromises()
  expect(page.get('[role=alert]').text()).toContain('The change may not have been saved.')
  expect(words(channel(page, 'sms'))).toContain('Allowed Withdraw')
  await click(page, 'Refresh')
  expect(page.find('[role=alert]').exists()).toBe(false)
})

test('goes through all users', async () => {
  const { page, calls } = await show((call) => {
    if (call === LOAD) return list([person(9)], { waiting: true })
    return call.endsWith('=0') ? list([person(1), person(2)], { next: 2 }) : list([person(3)])
  })
  await click(page, 'Show all users')
  expect(document.activeElement?.textContent).toBe('Consent') // The button is gone.
  expect(status(page)).toBe('All users.')
  await click(page, 'Show more people')
  expect(calls()).toEqual([LOAD, `${LOAD}?after=0`, `${LOAD}?after=2`])
  expect(people(page).map((text) => text.slice(0, 8))).toEqual(['Person 1', 'Person 2', 'Person 3'])
  expect(document.activeElement?.textContent).toContain('Person 3')
  expect(button(page, 'Show more people')).toBeUndefined()
})

test('shows who is waiting as soon as sending starts, but not while somebody uses the list', async () => {
  const answers = [list([person(1)]), list([person(9)], { waiting: true }), list([person(5)])]
  const { page, calls } = await show(() => answers.shift()!, false)
  expect(status(page)).toBe('All users.')
  await page.setProps({ sending: true })
  await flushPromises()
  expect(people(page)[0]).toContain('Person 9')
  await page.setProps({ sending: false })
  await flushPromises()
  expect(people(page)[0]).toContain('Person 9') // Stays, so that a change can be undone.
  expect(status(page)).toContain('Nothing is in the queue any more.')
  expect(people(page)[0]).not.toContain('Message in the queue')
  channel(page, 'sms').get('button').element.focus()
  await page.setProps({ sending: true })
  await flushPromises()
  expect(calls()).toHaveLength(2)
})

test('an older answer does not replace a newer one', async () => {
  const old = later()
  const answers = [old.promise, Promise.resolve(list([person(9)], { waiting: true }))]
  const { page } = await show(() => answers.shift()!, false)
  await page.setProps({ sending: true })
  await flushPromises()
  old.answer(list([person(1)]))
  await flushPromises()
  expect(people(page)).toHaveLength(1)
  expect(people(page)[0]).toContain('Person 9')
})

test('can try again when loading fails', async () => {
  const answers = [reply(503, { error: '' }), list([])]
  const { page } = await show(() => answers.shift()!)
  expect(page.get('[role=alert]').text()).toContain('The people could not be loaded.')
  await click(page, 'Try again')
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(status(page)).toBe('There are no users.')
})

test('can try the same page again when loading more fails', async () => {
  const answers = [list([person(1)], { next: 1 }), reply(503, { error: '' }), list([person(2)])]
  const { page, calls } = await show(() => answers.shift()!)
  ;(button(page, 'Show more people').element as HTMLButtonElement).focus()
  await click(page, 'Show more people')
  expect(document.activeElement).toBe(button(page, 'Try again').element) // It replaced "Show more people".
  expect(people(page)).toHaveLength(1)
  await click(page, 'Try again')
  expect(calls()).toEqual([LOAD, `${LOAD}?after=1`, `${LOAD}?after=1`])
  expect(people(page).map((text) => text.slice(0, 8))).toEqual(['Person 1', 'Person 2'])
})

test('a change also shows that the message is gone meanwhile', async () => {
  const waiting = consent('a•••@example.com', { waiting: true })
  const { page } = await show((call) => (call === LOAD
    ? list([person(9, { email: waiting })], { waiting: true })
    : reply(200, person(9, { email: { ...waiting, allowed: false, waiting: false } }))))
  expect(words(channel(page, 'email'))).toContain('Message in the queue')
  await channel(page, 'email').get('button').trigger('click')
  await flushPromises()
  expect(words(channel(page, 'email'))).not.toContain('Message in the queue')
})

test('stops loading when the page is left', async () => {
  const { page, sent } = await show(() => later().promise)
  expect(page.get('[role=status]').text()).toBe('Loading the people…')
  page.unmount()
  expect(sent[0]!.signal.aborted).toBe(true)
})
