import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import { button, draft, exampleBrief, item, later, opened, path, reply, stubServer, visit } from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const parts = (page: VueWrapper) => page.findAll('[data-test=unsupported]')
const choose = (page: VueWrapper, index: number) => parts(page)[index]!.get('button').trigger('click')

test('shows the draft', async () => {
  // Already 1 January in Turkey, but still 31 December in UTC and further west.
  const sent = stubServer(() => reply(200, opened({ as_of: '2026-12-31T21:30:00Z' })))
  const page = await visit('/campaigns/7')
  expect(sent.map(({ call }) => call)).toEqual(['GET /api/campaigns/7'])
  expect(page.get('[data-test=brief]').text()).toBe(exampleBrief)
  expect(page.get('[data-test=channels]').text()).toMatch(/^Email\s*Default, because the brief doesn’t ask for SMS or email$/)
  expect(page.get('[data-test=source]').text()).toBe('Mock AI')
  const audience = page.get('[data-test=audience]').text()
  for (const part of ['Lives in İstanbul', 'in the last 30 days', 'Matched users1,200', 'SMS recipients600', 'Email recipients400']) {
    expect(audience).toContain(part)
  }
  expect(audience).toMatch(/Data as of 1 Jan 2027,? 00:30 \(Turkish time\)/)
  expect(parts(page)).toHaveLength(0)
  expect(page.find('[data-test=left-out]').exists()).toBe(false)
})

test.each([
  ['brief', /^SMS and Email\s*From the brief$/],
  ['marketer', /^SMS and Email\s*Chosen by you$/],
])('says when the channels come from the %s', async (channels_source, label) => {
  stubServer(() => reply(200, opened({ channels: ['sms', 'email'], channels_source })))
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=channels]').text()).toMatch(label)
})

test.each([
  ['a draft from the mock AI', {}, true],
  ['a draft from Claude', { ai_source: 'claude' }, false],
  ['an approved campaign', { status: 'approved', approved_at: '2026-12-31T21:30:00Z' }, false],
])('asks to check the rule of the mock AI: %s', async (_, changes, shown) => {
  stubServer(() => reply(200, opened(changes)))
  const page = await visit('/campaigns/7')
  expect(page.find('[data-test=source]').exists()).toBe(true)
  expect(page.find('[data-test=mock-note]').exists()).toBe(shown)
})

test.each([
  ['no key was set', {}, true],
  ['Claude failed', { ai_fallback: 'Claude is busy, continuing with the mock AI.' }, false],
])('blames a missing key only when that is why the mock AI was used: %s', async (_, changes, blamed) => {
  stubServer(() => reply(200, opened(changes)))
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=mock-note]').text().includes('no API key was set')).toBe(blamed)
})

test('goes from the brief to the audience, the texts and the approval', async () => {
  stubServer(() => reply(200, opened({ unsupported: [item('kadın')] })))
  const page = await visit('/campaigns/7')
  expect(page.findAll('h2').map((h) => h.text()))
    .toEqual(['Brief', 'Parts of the brief that can’t be used', 'Who it reaches', 'Texts', 'Before you approve'])
})

test('doesn’t call a campaign that doesn’t exist a draft', async () => {
  stubServer(() => reply(404, { error: '' }))
  const page = await visit('/campaigns/999')
  expect(page.get('h1').text()).toBe('Campaign not found')
})

const rejected = 'Anthropic key rejected, continuing with the mock AI.'
const texts = { sms: 'Merhaba', email: { subject: '', body: '' }, first_name_fallback: '' }
test.each([
  ['Claude did both', { ai_source: 'claude', texts, texts_source: 'claude' }, ['Claude', undefined, 'Claude', undefined]],
  ['the mock took over for both', { ai_fallback: rejected, texts, texts_source: 'mock', texts_fallback: rejected },
    ['Mock AI', rejected, 'Mock AI', rejected]],
  ['the mock only wrote', { ai_source: 'claude', texts, texts_source: 'mock', texts_fallback: rejected },
    ['Claude', undefined, 'Mock AI', rejected]],
  ['the mock was chosen', { texts, texts_source: 'mock' }, ['Mock AI', undefined, 'Mock AI', undefined]],
  ['the marketer wrote', { ai_source: 'claude', texts }, ['Claude', undefined, undefined, undefined]],
])('says which AI was used and why: %s', async (_, changes, shown) => {
  stubServer(() => reply(200, opened(changes)))
  const page = await visit('/campaigns/7')
  expect(['source', 'fallback', 'texts-source', 'texts-fallback'].map((name) => {
    const part = page.find(`[data-test=${name}]`)
    return part.exists() ? part.text() : undefined
  })).toEqual(shown)
})

test('refuses an AI it doesn’t know', async () => {
  stubServer(() => reply(200, opened({ texts_source: 'other' })))
  const page = await visit('/campaigns/7')
  expect(page.get('[role=alert]').text()).toContain('could not open the campaign')
})

test('shows the brief and its unsupported words as plain text', async () => {
  const html = '<img src=x onerror=alert(1)>'
  stubServer(() => reply(200, opened({ brief: html, unsupported: [item(html)] })))
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=brief]').text()).toBe(html)
  expect(parts(page)[0]!.text()).toContain(`“${html}”`)
  expect(page.find('img').exists()).toBe(false)
})

test('says what the counts leave out, but only parts about the audience', async () => {
  stubServer(() => reply(200, opened({
    unsupported: [
      item('kadın'), item('yarın 10’da', 'timing'), item('WhatsApp', 'channel'), item('izinsiz', 'consent'),
      item('zengin', 'not_understood', true),
    ],
  })))
  const page = await visit('/campaigns/7')
  expect(page.get('[data-test=left-out]').text()).toBe('Counted without: “kadın”, “zengin”')
})

test('saves "Continue without this", keeps the counts and can undo it', async () => {
  let version = 1
  const sent = stubServer((call, body) => {
    if (call.startsWith('GET')) return reply(200, opened({ unsupported: [item('kadın'), item('zengin')] }))
    const { ignored } = body as { ignored: boolean }
    return reply(200, draft({ version: ++version, unsupported: [item('kadın'), item('zengin', 'unknown_field', ignored)] }))
  })
  const saved = () => sent.filter(({ call }) => call.startsWith('PUT')).at(-1)!
  const page = await visit('/campaigns/7')
  expect(page.text()).toContain('2 of 2 still open.')
  expect(parts(page)[1]!.text()).toContain('Explains zengin.')

  await choose(page, 1)
  await flushPromises()
  expect(saved()).toMatchObject({ call: 'PUT /api/campaigns/7/unsupported/1', body: { ignored: true } })
  expect(page.text()).toContain('1 of 2 still open.')
  expect(parts(page)[0]!.text()).toContain('Continue without this')
  expect(parts(page)[1]!.text()).toContain('Continuing without this.')
  expect(page.text()).toContain('1,200 of 5,000 users match.')

  await choose(page, 1)
  await flushPromises()
  expect(saved().body).toEqual({ ignored: false })
  expect(page.text()).toContain('2 of 2 still open.')
})

test('keeps both choices when the answers arrive in the wrong order', async () => {
  const answers = [later(), later()]
  let put = 0
  stubServer((call) =>
    call.startsWith('GET') ? reply(200, opened({ unsupported: [item('a'), item('b')] })) : answers[put++]!.promise)
  const page = await visit('/campaigns/7')
  await choose(page, 0)
  await choose(page, 1)
  const reason = 'unknown_field'
  answers[1]!.answer(reply(200, draft({ version: 3, unsupported: [item('a', reason, true), item('b', reason, true)] })))
  await flushPromises()
  answers[0]!.answer(reply(200, draft({ version: 2, unsupported: [item('a', reason, true), item('b')] })))
  await flushPromises()
  expect(page.text()).toContain('You chose to continue without all of them.')
})

test('saves a choice once when it is clicked twice', async () => {
  const { promise, answer } = later()
  const sent = stubServer((call) =>
    call.startsWith('GET') ? reply(200, opened({ unsupported: [item('a')] })) : promise)
  const page = await visit('/campaigns/7')
  await choose(page, 0)
  await choose(page, 0)
  expect(sent.filter(({ call }) => call.startsWith('PUT'))).toHaveLength(1)

  answer(reply(200, draft({ version: 2, unsupported: [item('a', 'unknown_field', true)] })))
  await flushPromises()
  expect(button(page, 'Undo').attributes('aria-disabled')).toBe('false')
})

test.each([
  ['a server error', async () => reply(500, { error: '' }), 'could not be saved'],
  ['an unexpected answer', async () => reply(200, {}), 'could not be saved'],
  ['no connection', async () => { throw new TypeError('network error') }, 'may not be saved'],
])('leaves the part open after %s, then recovers', async (_, failure, message) => {
  let save: () => Promise<Response> = failure
  stubServer((call) =>
    call.startsWith('GET') ? reply(200, opened({ unsupported: [item('a'), item('b')] })) : save())
  const page = await visit('/campaigns/7')
  await choose(page, 1)
  await flushPromises()
  expect(parts(page)[1]!.get('[role=alert]').text()).toContain(message)
  expect(parts(page)[0]!.find('[role=alert]').exists()).toBe(false)
  expect(page.text()).toContain('2 of 2 still open.')

  save = async () => reply(200, draft({ version: 2, unsupported: [item('a'), item('b', 'unknown_field', true)] }))
  await choose(page, 1)
  await flushPromises()
  expect(page.find('[role=alert]').exists()).toBe(false)
  expect(page.text()).toContain('1 of 2 still open.')
})

test('an approved campaign shows its fixed numbers and no choices', async () => {
  stubServer(() => reply(200, opened({
    status: 'approved', approved_at: '2026-12-31T21:30:00Z', unsupported: [item('a', 'unknown_field', true)],
  })))
  const page = await visit('/campaigns/7')
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(page.text()).toContain('can’t be changed any more')
  expect(page.text()).toMatch(/Approved on 1 Jan 2027,? 00:30 \(Turkish time\)/)
  expect(page.get('[data-test=audience]').text()).toContain('These numbers don’t change any more.')
  expect(page.get('[data-test=audience]').text()).not.toContain('can still change')
  expect(parts(page)[0]!.text()).toContain('Continuing without this.')
  expect(parts(page)[0]!.find('button').exists()).toBe(false)
})

test('undoing a choice after the approval shows the approved campaign', async () => {
  let campaign = opened({ unsupported: [item('a', 'unknown_field', true)] })
  const sent = stubServer((call) =>
    call.startsWith('GET')
      ? reply(200, campaign)
      : reply(409, { error: 'this campaign is already approved', code: 'approved' }))
  const page = await visit('/campaigns/7')
  campaign = { ...campaign, status: 'approved', version: 2 }
  await choose(page, 0)
  await flushPromises()
  expect(sent.filter(({ call }) => call.startsWith('PUT'))).toHaveLength(1)
  expect(page.get('h1').text()).toBe('Approved campaign')
  expect(document.activeElement).toBe(page.get('h1').element)
  expect(page.find('[role=alert]').exists()).toBe(false)
})

test('a late answer to an earlier choice doesn’t hide the approval', async () => {
  const unsupported = [item('a'), item('b')]
  const answers = [later(), later()]
  const reads = [reply(200, opened({ unsupported }))]
  const reload = later()
  let put = 0
  stubServer((call) => (call.startsWith('GET') ? (reads.shift() ?? reload.promise) : answers[put++]!.promise))
  const page = await visit('/campaigns/7')
  await choose(page, 0)
  await choose(page, 1)
  // The first choice was saved, then another tab approved the campaign.
  answers[1]!.answer(reply(409, { error: '', code: 'approved' }))
  await flushPromises()
  reads.push(reply(200, opened({ unsupported, status: 'approved', version: 3 })))
  answers[0]!.answer(reply(200, draft({ version: 2, unsupported: [item('a', 'unknown_field', true), item('b')] })))
  await flushPromises()
  expect(page.get('h1').text()).toBe('Approved campaign')
})

test('edits the brief in a new draft, and Back returns to the old one', async () => {
  stubServer((call) => {
    if (call.startsWith('POST')) return reply(201, draft({ id: 8 }))
    return reply(200, call.endsWith('/8') ? opened({ id: 8, brief: 'changed' }) : opened())
  })
  const page = await visit('/campaigns/7')
  await button(page, 'Edit brief').trigger('click')
  await flushPromises()
  expect(path()).toBe('/campaigns/new')
  expect(page.get('textarea').element.value).toBe(exampleBrief)

  await page.get('textarea').setValue('changed')
  await page.get('form').trigger('submit')
  await flushPromises()
  expect(path()).toBe('/campaigns/8')
  expect(page.get('[data-test=brief]').text()).toBe('changed')

  window.history.go(-2)
  await vi.waitFor(() => expect(page.get('[data-test=brief]').text()).toBe(exampleBrief))
  expect(path()).toBe('/campaigns/7')
})

test('keeps the text of "Edit brief" after a reload', async () => {
  stubServer(() => reply(200, opened()))
  const page = await visit('/campaigns/7')
  await button(page, 'Edit brief').trigger('click')
  await flushPromises()
  page.unmount()
  const reloaded = await visit(path(), window.history.state)
  expect(reloaded.get('textarea').element.value).toBe(exampleBrief)
})

const retry = 'Try again'
const createNew = 'Create a new campaign'
test.each([
  ['a slow count', async () => reply(503, { error: '' }), 'The draft is saved, but', [retry]],
  ['an unknown campaign', async () => reply(404, { error: '' }), 'does not exist', [createNew]],
  ['a draft that can’t be used', async () => reply(500, { error: 'this draft can no longer be used' }),
    'This draft can no longer be used.', [retry, createNew]],
  ['an error page', async () => new Response('<html>', { status: 502 }), 'could not open the campaign', [retry]],
  ['missing counts', async () => reply(200, draft()), 'could not open the campaign', [retry]],
  ['an unknown channel source', async () => reply(200, opened({ channels_source: 'ai' })), 'could not open the campaign', [retry]],
  ['a missing text', async () => reply(200, opened({ texts: { sms: '', first_name_fallback: '' } })),
    'could not open the campaign', [retry]],
  ['a problem in an unknown field', async () => reply(200, opened({ problems: [{ field: 'push', message: '', warning: false }] })),
    'could not open the campaign', [retry]],
  ['missing lengths', async () => reply(200, opened({ lengths: { sms_parts: 0 } })), 'could not open the campaign', [retry]],
  ['no connection', async () => { throw new TypeError('network error') }, 'Could not reach the server', [retry]],
])('explains %s and what to do next', async (_, failure, message, next) => {
  stubServer(failure)
  const page = await visit('/campaigns/7')
  expect(page.get('[role=alert]').text()).toContain(message)
  expect(page.findAll('[role=alert] button, [role=alert] a').map((e) => e.text())).toEqual(next)
})

test('trying again loads the same draft and never makes another', async () => {
  let answer = reply(503, { error: '' })
  const sent = stubServer(() => answer)
  const page = await visit('/campaigns/7')
  expect(page.get('h1').text()).toBe('Campaign')
  answer = reply(200, opened())
  await button(page, 'Try again').trigger('click')
  expect(page.get('[role=status]').text()).toBe('Loading the campaign…')
  expect(page.get('h1').text()).toBe('Campaign')
  expect(document.activeElement).toBe(page.get('h1').element)
  await flushPromises()
  expect(page.get('h1').text()).toBe('Campaign draft')
  expect(page.text()).toContain('1,200 of 5,000 users match.')
  expect(sent.map(({ call }) => call)).toEqual(['GET /api/campaigns/7', 'GET /api/campaigns/7'])
})

test('ignores a late choice for another campaign', async () => {
  const save = later()
  stubServer((call) => {
    if (call.startsWith('PUT')) return save.promise
    return reply(200, call.endsWith('/8') ? opened({ id: 8, brief: 'eight' }) : opened({ unsupported: [item('a')] }))
  })
  const page = await visit('/campaigns/7')
  await choose(page, 0)
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  save.answer(reply(200, draft({ version: 2, brief: 'seven', unsupported: [item('a', 'unknown_field', true)] })))
  await flushPromises()
  expect(page.get('[data-test=brief]').text()).toBe('eight')
  expect(parts(page)).toHaveLength(0)
})

test('ignores a late answer for another campaign', async () => {
  const first = later()
  stubServer((call) => (call.endsWith('/7') ? first.promise : reply(200, opened({ id: 8, brief: 'eight' }))))
  const page = await visit('/campaigns/7')
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  first.answer(reply(200, opened({ brief: 'seven' })))
  await flushPromises()
  expect(page.get('[data-test=brief]').text()).toBe('eight')
})
