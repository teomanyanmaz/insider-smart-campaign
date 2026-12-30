import { expect, test } from '@playwright/test'

test('from a brief to sent messages, with a consent withdrawn in between', async ({ page }) => {
  const errors: string[] = []
  page.on('pageerror', (error) => errors.push(error.message))

  await page.goto('/')
  await page.getByRole('button', { name: 'Send an SMS and email to all users' }).click()
  await page.getByRole('button', { name: 'Create draft' }).click()

  // The mock AI proves that no API key got in here.
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Campaign draft')
  await expect(page.getByTestId('source')).toHaveText('Mock AI')
  await expect(page.getByTestId('texts-source')).toHaveText('Mock AI')

  // Change a text. The approval waits until it is saved and checked.
  const approve = page.getByRole('button', { name: /^Approve/ })
  const sms = page.getByLabel('SMS text')
  await expect(sms).toBeEditable()
  await sms.fill('Hi {{first_name}}, our new year sale starts today: 20% off!')
  await expect(page.getByTestId('approve-reason')).toHaveText('Save or undo your text changes first.')
  await page.getByRole('button', { name: 'Save texts' }).click()
  await expect(page.getByTestId('texts-status')).toHaveText('Saved.')
  await expect(page.getByTestId('sms-preview')).toContainText('our new year sale starts today')

  // Everyone matches, so the number of messages has to be typed.
  await expect(page.getByTestId('review-status')).toHaveText('Nothing blocks the approval.')
  await expect(approve).toHaveAttribute('aria-disabled', 'true')
  const total = Number((await approve.innerText()).replace(/\D/g, ''))
  expect(total).toBeGreaterThan(5000)
  await page.getByLabel('Number of messages').fill(String(total))
  await approve.click()
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Approved campaign')
  const campaign = page.url()

  // The last person in the queue still has time to say no.
  await page.getByRole('link', { name: 'Dashboard' }).click()
  await expect(page.getByTestId('sending')).toContainText('Send an SMS and email to all users')
  await page.getByRole('link', { name: 'Withdraw a consent' }).click()
  const waiting = page.getByTestId('person').filter({ hasText: 'Message in the queue' }).first()
  const withdraw = waiting.getByRole('button', { name: /^Withdraw/ }).first()
  // "Withdraw SMS for Ebru Koç". The list can change, so the person is found by name afterwards.
  const who = (await withdraw.innerText()).replace(/\s+/g, ' ').trim().replace('Withdraw ', '')
  await withdraw.click()
  await expect(page.getByRole('button', { name: `Allow ${who}` })).toBeVisible()

  // Everyone else gets the message.
  await page.goto(campaign)
  await expect(page.getByTestId('sending-status')).toHaveText('Sending is finished.', { timeout: 120_000 })
  const progress = await page.getByTestId('sending-channel').allInnerTexts()
  const sent = progress.map((text) => Number(/([\d,]+) of [\d,]+ sent/.exec(text)![1]!.replaceAll(',', '')))
  expect(sent.reduce((sum, n) => sum + n, 0)).toBe(total - 1)
  expect(progress.join(' ')).toMatch(/Skipped: no consent any more\s*1\b/)

  await page.getByRole('link', { name: 'Dashboard' }).click()
  await expect(page.getByTestId('rate-status')).toHaveText('Nothing is being sent right now.')
  await expect(page.getByTestId('campaign').first()).toContainText('Finished')
  expect(errors).toEqual([])
})
