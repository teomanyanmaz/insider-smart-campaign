import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import AudienceView from './AudienceView.vue'

const when = [{ name: 'since', label: 'in the last', kind: 'days_ago' }, { name: 'during', label: 'during', kind: 'period' }]
const compare = [{ name: 'gt', label: 'more than', kind: 'number' }, { name: 'lte', label: 'at most', kind: 'number' }]
const fields = {
  fields: [
    { name: 'city', label: 'City', unit: '', operators: [{ name: 'in', label: 'is one of', kind: 'cities' }, { name: 'not_in', label: 'is not one of', kind: 'cities' }], min: 0, max: 0 },
    { name: 'abandoned_cart', label: 'Abandoned cart', unit: 'days', operators: when, min: 1, max: 365 },
    { name: 'purchased', label: 'Ordered', unit: 'days', operators: when, min: 1, max: 365 },
    { name: 'order_count', label: 'Number of orders', unit: 'orders', operators: compare, min: 0, max: 1000 },
    { name: 'all_users', label: 'All users', unit: '', operators: [{ name: 'is', label: 'is', kind: 'true' }], min: 0, max: 0 },
  ],
  cities: ['Ankara', 'İstanbul', 'Şanlıurfa'],
  periods: [
    { name: 'last_month', label: 'Last month', group: 'Days to years' },
    { name: 'november', label: 'November', group: 'Months' },
    { name: 'last_november', label: 'Last November', group: 'Months' },
  ],
  max_conditions: 3,
}

function audience(matched: number, description = ['Some rule']) {
  return {
    description,
    as_of: '2026-12-26T12:00:00Z',
    total_users: 5000,
    matched_users: matched,
    recipients: { sms: Math.floor(matched / 2), email: Math.floor(matched / 3) },
  }
}

const reply = (status: number, body: unknown) => new Response(JSON.stringify(body), { status })

let fieldsReply: () => Promise<Response>
let previewReply: () => Promise<Response>
let sent: unknown[]

beforeEach(() => {
  vi.useFakeTimers()
  sent = []
  fieldsReply = async () => reply(200, fields)
  previewReply = async () => reply(200, audience(1200))
  // Ignores the abort signal on purpose, so late responses really arrive.
  vi.stubGlobal('fetch', vi.fn((url: string, init: RequestInit) => {
    if (url === '/api/segment/fields') return fieldsReply()
    sent.push(JSON.parse(String(init.body)))
    return previewReply()
  }))
})

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

async function show() {
  const page = mount(AudienceView, { attachTo: document.body })
  await flushPromises()
  return page
}

const row = (page: VueWrapper, position: number) => page.findAll('.row')[position - 1]!
const button = (page: VueWrapper, name: string) => page.findAll('button').find((b) => b.text() === name)!
const chooseField = (page: VueWrapper, position: number, name: string) => row(page, position).get('select').setValue(name)
const enterNumber = (page: VueWrapper, position: number, value: string) =>
  row(page, position).get('input[type=number]').setValue(value)
const counted = () => vi.advanceTimersByTimeAsync(500)

async function cartRule(page: VueWrapper, days = '30') {
  await chooseField(page, 1, 'abandoned_cart')
  await enterNumber(page, 1, days)
}

test('builds the example rule and shows who it reaches', async () => {
  previewReply = async () => reply(200, audience(1200, ['Lives in İstanbul', 'Added to the cart in the last 30 days']))
  const page = await show()
  await chooseField(page, 1, 'city')
  await row(page, 1).get('input[value="İstanbul"]').setValue(true)
  await button(page, 'Add condition').trigger('click')
  await chooseField(page, 2, 'abandoned_cart')
  await enterNumber(page, 2, '30')
  await counted()

  expect(sent.at(-1)).toEqual({
    conditions: [
      { field: 'city', op: 'in', value: ['İstanbul'] },
      { field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } },
    ],
  })
  const text = page.get('[data-test=audience]').text()
  for (const part of ['Lives in İstanbul', 'Total users5,000', 'Matched users1,200', 'SMS recipients600', 'Email recipients400', 'Data as of 26 Dec 2026']) {
    expect(text).toContain(part)
  }
})

test('removes the right condition and counts again', async () => {
  const page = await show()
  await chooseField(page, 1, 'city')
  await row(page, 1).get('input[value="İstanbul"]').setValue(true)
  await button(page, 'Add condition').trigger('click')
  await chooseField(page, 2, 'abandoned_cart')
  await enterNumber(page, 2, '30')
  await counted()

  await page.get('[aria-label="Remove condition 1"]').trigger('click')
  await flushPromises()
  expect(document.activeElement).toBe(button(page, 'Add condition').element)
  await counted()
  expect(page.findAll('.row')).toHaveLength(1)
  expect(row(page, 1).get('select').element.value).toBe('abandoned_cart')
  expect(row(page, 1).get<HTMLInputElement>('input[type=number]').element.value).toBe('30')
  expect(sent.at(-1)).toEqual({ conditions: [{ field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } }] })
})

test('sends the chosen comparison and number', async () => {
  const page = await show()
  await chooseField(page, 1, 'order_count')
  await row(page, 1).findAll('select')[1]!.setValue('lte')
  await enterNumber(page, 1, '0')
  await counted()
  expect(sent).toEqual([{ conditions: [{ field: 'order_count', op: 'lte', value: 0 }] }])
})

const compareWith = (page: VueWrapper, op: string) => row(page, 1).findAll('select')[1]!.setValue(op)
const periodSelect = (page: VueWrapper) => row(page, 1).findAll('select')[2]!

test('offers the periods in groups and sends the chosen one', async () => {
  const page = await show()
  await chooseField(page, 1, 'abandoned_cart')
  await compareWith(page, 'during')
  const groups = periodSelect(page).findAll('optgroup')
  expect(groups.map((g) => [g.attributes('label'), g.findAll('option').map((o) => o.text())])).toEqual([
    ['Days to years', ['Last month']],
    ['Months', ['November', 'Last November']],
  ])
  await counted()
  expect(page.text()).toContain('Finish condition 1 to see counts.')
  expect(sent).toEqual([])

  await periodSelect(page).setValue('last_november')
  await counted()
  expect(sent).toEqual([{ conditions: [{ field: 'abandoned_cart', op: 'during', value: { period: 'last_november' } }] }])
})

test('sends only the value that belongs to the comparison', async () => {
  const page = await show()
  await cartRule(page)
  await counted()
  await compareWith(page, 'during')
  expect(row(page, 1).find('input[type=number]').exists()).toBe(false)
  expect(page.find('[data-test=audience]').exists()).toBe(false)
  await counted()
  expect(sent).toHaveLength(1)

  await periodSelect(page).setValue('last_month')
  await counted()
  await compareWith(page, 'since')
  await counted()
  expect(sent.slice(1)).toEqual([
    { conditions: [{ field: 'abandoned_cart', op: 'during', value: { period: 'last_month' } }] },
    { conditions: [{ field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } }] },
  ])
})

test('forgets the period when the field changes', async () => {
  const page = await show()
  await chooseField(page, 1, 'abandoned_cart')
  await compareWith(page, 'during')
  await periodSelect(page).setValue('last_month')
  await chooseField(page, 1, 'purchased')
  await compareWith(page, 'during')
  await counted()
  expect(periodSelect(page).element.value).toBe('')
  expect(sent).toEqual([])
})

test('shows the time of the data in Turkish time', async () => {
  // Already 1 January in Turkey, but still 31 December in UTC and further west.
  previewReply = async () => reply(200, { ...audience(5), as_of: '2026-12-31T21:30:00Z' })
  const page = await show()
  await cartRule(page)
  await counted()
  expect(page.get('[data-test=audience]').text()).toMatch(/Data as of 1 Jan 2027,? 00:30 \(Turkish time\)/)
})

test('waits without an error while a condition is unfinished', async () => {
  const page = await show()
  expect(page.text()).toContain('Finish condition 1 to see counts.')
  await chooseField(page, 1, 'abandoned_cart')
  await counted()
  expect(page.text()).toContain('Enter 1 to 365 days.')
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(sent).toEqual([])
})

test('removes old counts when a new condition is unfinished', async () => {
  const page = await show()
  await cartRule(page)
  await counted()
  await button(page, 'Add condition').trigger('click')
  await counted()
  expect(page.text()).toContain('Finish condition 2 to see counts.')
  expect(page.find('[data-test=audience]').exists()).toBe(false)
  expect(sent).toHaveLength(1)
})

test('sends one request for quick edits', async () => {
  const page = await show()
  await cartRule(page, '3')
  await vi.advanceTimersByTimeAsync(200)
  await enterNumber(page, 1, '30')
  await counted()
  expect(sent).toEqual([{ conditions: [{ field: 'abandoned_cart', op: 'since', value: { days_ago: 30 } }] }])
})

test('marks old counts as updating and ignores a late response', async () => {
  const page = await show()
  await cartRule(page)
  await counted()

  const answers: ((response: Response) => void)[] = []
  previewReply = () => new Promise((resolve) => answers.push(resolve))
  await enterNumber(page, 1, '20')
  expect(page.get('[role=status]').text()).toBe('Updating…')
  expect(page.get('[data-test=audience]').text()).toContain('1,200')
  await counted()
  await enterNumber(page, 1, '10')
  await counted()

  answers[1]!(reply(200, audience(10)))
  await flushPromises()
  answers[0]!(reply(200, audience(20)))
  await flushPromises()
  expect(page.get('[role=status]').text()).toBe('10 of 5,000 users match.')
  expect(page.get('[data-test=audience]').text()).toContain('Matched users10')
})

test('stops counting when the page is closed', async () => {
  const page = await show()
  await cartRule(page)
  page.unmount()
  await counted()
  expect(sent).toEqual([])
})

test('says when no users match', async () => {
  previewReply = async () => reply(200, audience(0))
  const page = await show()
  await cartRule(page)
  await counted()
  expect(page.get('[role=status]').text()).toBe('No users match.')
})

test('shows a problem next to its condition until it is edited', async () => {
  const page = await show()
  await cartRule(page)
  await button(page, 'Add condition').trigger('click')
  await chooseField(page, 2, 'order_count')
  previewReply = async () =>
    reply(422, { error: 'the rule is not valid', problems: [{ condition: 1, message: 'Enter a whole number from 0 to 1,000.' }] })
  await enterNumber(page, 2, '5000')
  await counted()
  expect(row(page, 1).text()).not.toContain('Problem')
  expect(row(page, 2).text()).toContain('Problem: Enter a whole number from 0 to 1,000.')
  expect(page.find('[data-test=audience]').exists()).toBe(false)

  await enterNumber(page, 2, '500')
  expect(page.text()).not.toContain('Problem:')
})

test('shows a problem with the whole rule', async () => {
  previewReply = async () => reply(422, { error: '', problems: [{ condition: null, message: 'Not allowed together.' }] })
  const page = await show()
  await cartRule(page)
  await counted()
  expect(page.get('.counts [role=alert]').text()).toBe('Not allowed together.')
})

test.each([
  ['400', async () => reply(400, { error: '' }), 'could not read this rule'],
  ['413', async () => reply(413, { error: '' }), 'too large'],
  ['500', async () => reply(500, { error: '' }), 'could not count the audience'],
  ['503', async () => reply(503, { error: '' }), 'took too long'],
  ['an error page', async () => new Response('<html>', { status: 502 }), 'could not count the audience'],
  ['an unexpected answer', async () => reply(200, { matched_users: 'many' }), 'could not count the audience'],
  ['no connection', async () => { throw new TypeError('network error') }, 'Could not reach the server'],
])('replaces old counts with an error on %s, then recovers', async (_, failure, message) => {
  const page = await show()
  await cartRule(page)
  await counted()
  previewReply = failure
  await enterNumber(page, 1, '20')
  await counted()
  expect(page.get('.counts [role=alert]').text()).toContain(message)
  expect(page.find('[data-test=audience]').exists()).toBe(false)

  previewReply = async () => reply(200, audience(20))
  await button(page, 'Try again').trigger('click')
  expect(document.activeElement).toBe(page.get('h2').element)
  await flushPromises()
  expect(page.get('[role=status]').text()).toBe('20 of 5,000 users match.')
})

test.each([
  ['a server error', async () => reply(500, {})],
  ['an unexpected answer', async () => reply(200, { fields: [{ name: 'city' }] })],
  ['no connection', async () => { throw new TypeError('network error') }],
])('offers to load the fields again after %s', async (_, failure) => {
  fieldsReply = failure
  const page = await show()
  expect(page.get('[role=alert]').text()).toContain('Could not load the list of fields')
  expect(page.find('select').exists()).toBe(false)

  fieldsReply = async () => reply(200, fields)
  await button(page, 'Try again').trigger('click')
  expect(document.activeElement).toBe(page.get('h1').element)
  await flushPromises()
  expect(page.find('select').exists()).toBe(true)
})

test('shows that the fields are loading', async () => {
  fieldsReply = () => new Promise(() => {})
  const page = await show()
  expect(page.get('[role=status]').text()).toBe('Loading fields…')
})

test('allows "All users" only on its own', async () => {
  const page = await show()
  const allUsers = () => row(page, 1).get('option[value=all_users]')
  await button(page, 'Add condition').trigger('click')
  expect(allUsers().attributes()).toHaveProperty('disabled')
  expect(allUsers().text()).toBe('All users (only on its own)')

  await button(page, 'Remove').trigger('click')
  expect(allUsers().attributes()).not.toHaveProperty('disabled')
  await chooseField(page, 1, 'all_users')
  await counted()
  expect(sent).toEqual([{ conditions: [{ field: 'all_users', op: 'is', value: true }] }])
  expect(button(page, 'Add condition').attributes()).toHaveProperty('disabled')
  expect(page.text()).toContain('“All users” can’t be combined with other conditions.')
})

test('stops at the most conditions and asks for one when all are removed', async () => {
  const page = await show()
  await button(page, 'Add condition').trigger('click')
  await button(page, 'Add condition').trigger('click')
  expect(button(page, 'Add condition').attributes()).toHaveProperty('disabled')
  expect(page.text()).toContain('A rule can have at most 3 conditions.')

  for (let i = 0; i < 3; i++) await button(page, 'Remove').trigger('click')
  expect(page.get('.counts').text()).toContain('Add a condition to see who it reaches.')
  expect(sent).toEqual([])
})

test('clears the values when the field changes', async () => {
  const page = await show()
  await cartRule(page)
  await chooseField(page, 1, 'order_count')
  await counted()
  expect(page.text()).toContain('Finish condition 1 to see counts.')
  expect(sent).toEqual([])
})
