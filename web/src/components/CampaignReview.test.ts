import { enableAutoUnmount, flushPromises, type VueWrapper } from '@vue/test-utils'
import { afterEach, expect, test, vi } from 'vitest'
import {
  button, draft, eventStream, item, later, opened, path, reply, review, stubServer, visit,
} from '../testing/campaign'

enableAutoUnmount(afterEach)
afterEach(() => vi.unstubAllGlobals())

const status = (page: VueWrapper) => page.get('[data-test=review-status]').text()
const lines = (page: VueWrapper, list: string) => page.findAll(`[data-test=${list}] li`).map((li) => li.text())
const ready = (changes = {}) => review({ blockers: [], ...changes })
const checking = 'Checking again…'
const free = 'Nothing blocks the approval.'

async function click(page: VueWrapper, name: string) {
  await button(page, name).trigger('click')
  await flushPromises()
}

test('shows what blocks the approval and what is good to know', async () => {
  stubServer(() => reply(200, opened({
    review: review({
      messages: { sms: 3000, email: 4361 },
      blockers: ['SMS: There is no SMS text yet.', '<b>Subject</b>'],
      infos: [
        { message: 'The dates are old.', campaign_id: null },
        { message: 'The same brief was already approved in the last 7 days.', campaign_id: 12 },
      ],
    }),
  })))
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe('2 things block the approval.')
  expect(lines(page, 'blockers')).toEqual(['SMS: There is no SMS text yet.', '<b>Subject</b>'])
  expect(page.get('[data-test=messages]').text()).toBe('Sends 7,361 messages: 3,000 SMS and 4,361 emails')
  expect(page.find('[data-test=broad]').exists()).toBe(false)
  expect(page.findAll('[data-test=infos] li')[0]!.find('a').exists()).toBe(false)

  await page.get('[data-test=infos] a').trigger('click')
  await flushPromises()
  expect(path()).toBe('/campaigns/12')
})

test.each([
  [{ sms: 0, email: 1 }, 'Sends 1 email'],
  [{ sms: 1200, email: 0 }, 'Sends 1,200 SMS'],
  [{ sms: 0, email: 0 }, undefined],
])('says how many messages are sent for %o', async (messages, want) => {
  stubServer(() => reply(200, opened({ review: review({ messages }) })))
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe('1 thing blocks the approval.')
  const line = page.find('[data-test=messages]')
  expect(line.exists() ? line.text() : undefined).toBe(want)
})

test.each([[1, 'is 1 thing'], [2, 'are 2 things']])('says that there is something to know: %i', async (n, want) => {
  const infos = Array.from({ length: n }, (_, i) => ({ message: `Info ${i}`, campaign_id: null }))
  stubServer(() => reply(200, opened({ review: ready({ infos }) })))
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe(`Nothing blocks the approval, but there ${want} to know.`)
})

test('says when nothing blocks, and that a broad audience needs the number typed', async () => {
  stubServer(() => reply(200, opened({ review: ready({ confirm: 400 }) })))
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe(free)
  expect(page.find('[data-test=blockers]').exists()).toBe(false)
  expect(page.get('[data-test=broad]').text()).toContain('More than half of all users match')
})

test.each([['with', { review: ready() }], ['without', { review: undefined }]])(
  'an approved campaign %s a review doesn’t show one', async (_, changes) => {
    stubServer(() => reply(200, opened({ status: 'approved', ...changes })))
    const page = await visit('/campaigns/7')
    expect(page.get('h1').text()).toBe('Approved campaign')
    expect(page.text()).not.toContain('Before you approve')
  })

test.each([
  ['no review', undefined],
  ['an unknown number to type', review({ confirm: '400' as never })],
  ['no blockers', { ...review(), blockers: undefined }],
  ['a faulty info', review({ infos: [{ message: 'a' } as never] })],
])('a draft with %s is not shown as ready', async (_, faulty) => {
  stubServer(() => reply(200, opened({ review: faulty })))
  const page = await visit('/campaigns/7')
  expect(page.get('[role=alert]').text()).toContain('could not open the campaign')
  expect(page.text()).not.toContain('Before you approve')
})

test('never shows the review of an older version, also when its answer is late', async () => {
  const unsupported = [item('a'), item('b')]
  const reads = [later(), later()]
  let first = true
  let read = 0
  let version = 1
  stubServer((call) => {
    if (call.startsWith('PUT')) return reply(200, draft({ version: ++version, unsupported }))
    if (!first) return reads[read++]!.promise
    first = false
    return reply(200, opened({ unsupported, review: ready() }))
  })
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe(free)

  const choose = page.findAll('[data-test=unsupported] button')
  await choose[0]!.trigger('click')
  await flushPromises()
  expect(status(page)).toBe(checking)
  expect(page.find('[data-test=messages]').exists()).toBe(false)
  await choose[1]!.trigger('click')
  await flushPromises()

  reads[0]!.answer(reply(200, opened({ version: 2, unsupported, review: ready() })))
  await flushPromises()
  expect(status(page)).toBe(checking)
  reads[1]!.answer(reply(200, opened({ version: 3, unsupported, review: review({ blockers: ['new'] }) })))
  await flushPromises()
  expect(lines(page, 'blockers')).toEqual(['new'])
})

test('a change from another tab comes with its own review', async () => {
  const unsupported = [item('a')]
  let campaign = opened({ unsupported, review: ready() })
  stubServer((call) =>
    call.startsWith('PUT') ? reply(200, draft({ version: 2, unsupported })) : reply(200, campaign))
  const page = await visit('/campaigns/7')
  // Another tab saves right after this one.
  campaign = opened({ version: 3, unsupported, review: review({ blockers: ['from the other tab'] }) })
  await click(page, 'Continue without this')
  expect(lines(page, 'blockers')).toEqual(['from the other tab'])
})

test('says when the check failed, and can check again', async () => {
  const unsupported = [item('a')]
  let answer = () => reply(200, opened({ unsupported, review: ready() }))
  stubServer((call) => (call.startsWith('PUT') ? reply(200, draft({ version: 2, unsupported })) : answer()))
  const page = await visit('/campaigns/7')
  answer = () => reply(503, { error: '' })
  await click(page, 'Continue without this')
  expect(status(page)).toBe('The campaign could not be checked.')
  expect(page.find('[data-test=messages]').exists()).toBe(false)

  answer = () => reply(200, opened({ version: 2, unsupported, review: ready() }))
  await click(page, 'Check again')
  expect(status(page)).toBe(free)
  expect(button(page, 'Check again')).toBeUndefined()
  expect(document.activeElement).toBe(page.get('#review-title').element)
})

test.each([
  ['a choice', { unsupported: [item('a')] }, (page: VueWrapper) => click(page, 'Continue without this')],
  ['a channel', {}, async (page: VueWrapper) => {
    await page.get('fieldset input').trigger('click')
    await flushPromises()
  }],
  ['texts', {}, async (page: VueWrapper) => {
    await page.get('#subject').setValue('new')
    await page.get('form').trigger('submit')
    await flushPromises()
  }],
])('drops the review when the answer to saving %s got lost', async (_, changes, save) => {
  let campaign = opened({ ...changes, review: ready() })
  stubServer((call) => {
    if (call.startsWith('PUT')) throw new TypeError('network error')
    return reply(200, campaign)
  })
  const page = await visit('/campaigns/7')
  expect(status(page)).toBe(free)
  // The server saved it, and that blocks the approval.
  campaign = opened({ ...changes, version: 2, review: review({ blockers: ['new'] }) })
  await save(page)
  expect(page.text()).toContain('may not be saved')
  expect(status(page)).toBe('The campaign could not be checked.')
  expect(page.find('[data-test=messages]').exists()).toBe(false)
  await click(page, 'Check again')
  expect(lines(page, 'blockers')).toEqual(['new'])
})

test('a save that fails during a check starts the check again', async () => {
  const unsupported = [item('a'), item('b')]
  const early = later()
  const reads = [reply(200, opened({ unsupported })), early.promise, reply(200, opened({ version: 3, unsupported, review: review({ blockers: ['new'] }) }))]
  let put = 0
  stubServer((call) => {
    if (call.startsWith('GET')) return reads.shift()!
    if (put++ > 0) throw new TypeError('network error')
    return reply(200, draft({ version: 2, unsupported }))
  })
  const page = await visit('/campaigns/7')
  const choose = page.findAll('[data-test=unsupported] button')
  await choose[0]!.trigger('click')
  await flushPromises()
  expect(status(page)).toBe(checking)
  await choose[1]!.trigger('click')
  await flushPromises()
  early.answer(reply(200, opened({ version: 2, unsupported, review: ready() })))
  await flushPromises()
  expect(lines(page, 'blockers')).toEqual(['new'])
})

test('another campaign shows its review while the AI still writes for this one', async () => {
  const stream = eventStream()
  stubServer((call) => {
    if (call.startsWith('POST')) return stream.response
    return reply(200, call.endsWith('/8') ? opened({ id: 8, review: ready() }) : opened())
  })
  const page = await visit('/campaigns/7', { write: true })
  await page.vm.$router.push('/campaigns/8')
  await flushPromises()
  expect(status(page)).toBe(free)
})

test('waits until the AI has finished writing', async () => {
  const stream = eventStream()
  let campaign = opened()
  stubServer((call) => (call.startsWith('POST') ? stream.response : reply(200, campaign)))
  const page = await visit('/campaigns/7', { write: true })
  expect(status(page)).toBe('The campaign is checked when the AI has finished writing.')
  expect(page.find('[data-test=blockers]').exists()).toBe(false)
  expect(button(page, 'Check again')).toBeUndefined()

  const texts = { sms: 'a', email: { subject: 'b', body: 'c' }, first_name_fallback: 'd' }
  campaign = opened({ version: 2, texts, problems: [], review: ready() })
  await stream.send('done', draft({ version: 2, texts, problems: [] }))
  expect(status(page)).toBe(free)
})

test('shows the review again when the AI fails', async () => {
  const stream = eventStream()
  stubServer((call) => (call.startsWith('POST') ? stream.response : reply(200, opened())))
  const page = await visit('/campaigns/7', { write: true })
  await stream.breakOff()
  expect(status(page)).toBe('1 thing blocks the approval.')
})
