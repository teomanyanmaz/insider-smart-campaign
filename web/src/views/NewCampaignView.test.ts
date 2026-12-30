import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, draft, exampleBrief, later, opened, path, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

const text = (page: VueWrapper) => page.get('textarea').element.value
const alertText = (page: VueWrapper) => page.get('[role=alert]').text()

async function send(page: VueWrapper, brief = exampleBrief) {
  await page.get('textarea').setValue(brief)
  await page.get('form').trigger('submit')
  await flushPromises()
}

test('creates a draft from the start page and opens it', async () => {
  const sent = stubServer((call) => (call.startsWith('POST') ? reply(201, draft()) : reply(200, opened())))
  const page = await visit('/')
  expect(path()).toBe('/campaigns/new')
  await send(page)
  expect(sent.map(({ call, body }) => [call, body])).toEqual([
    ['POST /api/campaigns', { brief: exampleBrief }],
    ['GET /api/campaigns/7', undefined],
    ['POST /api/campaigns/7/content', { channels: ['sms', 'email'] }],
  ])
  expect(path()).toBe('/campaigns/7')
  expect(page.text()).toContain('1,200 of 5,000 users match.')
})

const example = (page: VueWrapper, words: string) => page.findAll('button').find((b) => b.text().includes(words))!

test('an example fills in the brief, but only "Create draft" sends it', async () => {
  const sent = stubServer((call) => (call.startsWith('POST') ? reply(201, draft()) : reply(200, opened())))
  const page = await visit('/campaigns/new')
  await page.get('form').trigger('submit')
  expect(alertText(page)).toBe('Write a brief first.')

  await example(page, 'Email women over 30').trigger('click')
  expect(text(page)).toBe('Email women over 30 in Ankara about our sale, 10% off.')
  expect(document.activeElement).toBe(page.get('textarea').element)
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(sent).toEqual([])

  await page.get('form').trigger('submit')
  await flushPromises()
  expect(sent[0]!.body).toEqual({ brief: 'Email women over 30 in Ankara about our sale, 10% off.' })
})

test('an example replaces another one, but asks before it replaces your own text', async () => {
  const confirm = vi.spyOn(window, 'confirm').mockReturnValue(false)
  stubServer(() => later().promise)
  const page = await visit('/campaigns/new')
  await example(page, 'all users').trigger('click')
  await example(page, 'Email women').trigger('click')
  expect(text(page)).toContain('Email women')
  expect(confirm).not.toHaveBeenCalled()

  await page.get('textarea').setValue('My own brief')
  await example(page, 'all users').trigger('click')
  expect(text(page)).toBe('My own brief')

  confirm.mockReturnValue(true)
  await example(page, 'all users').trigger('click')
  expect(text(page)).toContain('all users')
})

test('an example can’t change the brief while it is being read', async () => {
  stubServer(() => later().promise)
  const page = await visit('/campaigns/new')
  await send(page)
  expect(example(page, 'all users').element.disabled).toBe(true)
})

test('makes one draft when it is submitted twice', async () => {
  const { promise, answer } = later()
  const sent = stubServer((call) => (call.startsWith('POST') ? promise : reply(200, opened())))
  const page = await visit('/campaigns/new')
  await send(page)
  expect(button(page, 'Create draft').element.disabled).toBe(true)
  expect(page.get('textarea').element.readOnly).toBe(true)
  expect(page.get('form [role=status]').text()).toContain('Reading the brief…')
  await page.get('form').trigger('submit')

  answer(reply(201, draft()))
  await flushPromises()
  expect(sent.filter(({ call }) => call === 'POST /api/campaigns')).toHaveLength(1)
})

test('waits longer than the 40 seconds the server can take', async () => {
  const timeout = vi.spyOn(AbortSignal, 'timeout')
  stubServer(() => later().promise)
  await send(await visit('/campaigns/new'))
  expect(timeout.mock.calls.at(-1)![0]).toBeGreaterThan(40_000)
})

test('counts characters like the server and never cuts the text', async () => {
  const sent = stubServer(() => later().promise)
  const page = await visit('/campaigns/new')
  await send(page, '🛒'.repeat(503))
  expect(page.get('#brief-length').text()).toBe('503 / 500 characters, 3 too many')
  expect(alertText(page)).toContain('too long')
  expect(text(page)).toBe('🛒'.repeat(503))
  expect(sent).toEqual([])

  await send(page, `${'🛒'.repeat(500)}\n`)
  expect(page.get('#brief-length').text()).toBe('500 / 500 characters')
  expect(sent).toHaveLength(1)
})

test('asks for a text instead of sending an empty brief', async () => {
  const sent = stubServer(() => later().promise)
  const page = await visit('/campaigns/new')
  await send(page, ' \n\u200b')
  expect(alertText(page)).toBe('Write a brief first.')
  expect(sent).toEqual([])
})

test('shows why no audience was found and lets the marketer change the text', async () => {
  const part = { text: 'Sadık <b>müşteriler</b>', reason: 'no_exact_value', explanation: 'Explains Sadık.' }
  stubServer(() => reply(422, { error: '', unsupported: [part] }))
  const page = await visit('/campaigns/new')
  await send(page)
  expect(alertText(page)).toContain('nothing was saved')
  // The words come from outside, so they must stay plain text.
  expect(alertText(page)).toContain('“Sadık <b>müşteriler</b>”')
  expect(alertText(page)).toContain('Explains Sadık')
  expect(page.text()).not.toContain('Continue without this')
  expect(text(page)).toBe(exampleBrief)
  expect(document.activeElement).toBe(page.get('textarea').element)
  expect(path()).toBe('/campaigns/new')
})

test('asks who to reach when the brief doesn’t say it', async () => {
  stubServer(() => reply(422, { error: '', unsupported: [] }))
  const page = await visit('/campaigns/new')
  await send(page)
  expect(alertText(page)).toContain('doesn’t say who to reach')
  expect(alertText(page)).not.toContain('mock')
})

test('says when only the mock AI looked for an audience', async () => {
  const ai_fallback = 'Claude is busy, continuing with the mock AI.'
  stubServer(() => reply(422, { error: '', unsupported: [], ai_fallback }))
  const page = await visit('/campaigns/new')
  await send(page)
  expect(alertText(page)).toContain(ai_fallback)
  expect(alertText(page)).toContain('doesn’t say who to reach')
})

test.each([
  ['a brief the server refuses', async () => reply(422, { error: '' }), 'empty or too long'],
  ['a huge text', async () => reply(413, { error: '' }), 'too large'],
  ['the cap', async () => reply(429, { error: '' }, { 'Retry-After': '42' }), 'Try again in 42 seconds.'],
  ['the cap without a time', async () => reply(429, { error: '' }), 'Try again in a moment.'],
  ['an AI failure', async () => reply(502, { error: '' }), 'The AI could not read the brief'],
  ['a refusal', async () => reply(502, { error: '', code: 'refused' }), 'The AI refused this brief. Change it'],
  ['an error page', async () => new Response('<html>', { status: 502 }), 'The AI could not read the brief'],
  ['a slow database', async () => reply(503, { error: '' }), 'took too long'],
  ['a server error', async () => reply(500, { error: '' }), 'could not create the campaign'],
  ['an unexpected answer', async () => reply(201, { id: 7 }), 'could not create the campaign'],
  ['an unknown channel', async () => reply(201, draft({ channels: ['fax'] })), 'could not create the campaign'],
  ['no connection', async () => { throw new TypeError('network error') }, 'The server did not answer'],
])('keeps the text after %s, then recovers', async (_, failure, message) => {
  let create: () => Promise<Response> = failure
  stubServer((call) => (call.startsWith('POST') ? create() : reply(200, opened())))
  const page = await visit('/campaigns/new')
  await send(page)
  expect(alertText(page)).toContain(message)
  expect(text(page)).toBe(exampleBrief)

  create = async () => reply(201, draft())
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(path()).toBe('/campaigns/7')
})

test('stops reading when the page is left, and a late answer changes nothing', async () => {
  const { promise, answer } = later()
  const sent = stubServer((call) => (call.startsWith('POST') ? promise : reply(500, {})))
  const page = await visit('/campaigns/new')
  await send(page)
  await page.get('a[href="/audience"]').trigger('click')
  await flushPromises()
  expect(sent[0]!.signal.aborted).toBe(true)

  answer(reply(201, draft()))
  await flushPromises()
  expect(path()).toBe('/audience')
})
