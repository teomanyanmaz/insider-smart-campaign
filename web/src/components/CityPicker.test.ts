import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
import { nextTick } from 'vue'
import CityPicker from './CityPicker.vue'

const cities = ['Ankara', 'Çanakkale', 'Iğdır', 'İstanbul', 'İzmir', 'Şanlıurfa']

function show(chosen: string[] = []) {
  const picker = mount(CityPicker, {
    attachTo: document.body,
    props: {
      cities,
      modelValue: chosen,
      'onUpdate:modelValue': (modelValue: string[]) => picker.setProps({ modelValue }),
    },
  })
  const listed = () => picker.findAll('.city').map((city) => city.text())
  return { picker, listed }
}

test.each([
  ['istanbul', ['İstanbul']],
  ['ISTANBUL', ['İstanbul']],
  ['İSTANBUL', ['İstanbul']],
  ['ıstanbul', ['İstanbul']],
  [' sanliurfa ', ['Şanlıurfa']],
  ['igdir', ['Iğdır']],
  ['ÇANAK', ['Çanakkale']],
  ['', cities],
])('finds cities for "%s"', async (search, expected) => {
  const { picker, listed } = show()
  await picker.get('input[type=search]').setValue(search)
  expect(listed()).toEqual(expected)
})

test('keeps chosen cities visible when the search hides them', async () => {
  const { picker, listed } = show()
  await picker.get('input[value="İstanbul"]').setValue(true)
  await picker.get('input[type=search]').setValue('ankara')
  await picker.get('input[value="Ankara"]').setValue(true)
  expect(listed()).toEqual(['Ankara'])
  expect(picker.props('modelValue')).toEqual(['İstanbul', 'Ankara'])

  await picker.get('[aria-label="Remove İstanbul"]').trigger('click')
  expect(picker.props('modelValue')).toEqual(['Ankara'])
  expect(document.activeElement).toBe(picker.get('input[type=search]').element)
})

test('shows the list only while somebody chooses', async () => {
  const { picker } = show()
  const search = picker.get<HTMLInputElement>('input[type=search]')
  const ankara = picker.get<HTMLInputElement>('input[value="Ankara"]')
  const open = () => picker.get('.list').classes('open')
  expect(open()).toBe(false)

  search.element.focus()
  await nextTick()
  expect(open()).toBe(true)
  ankara.element.focus()
  await nextTick()
  expect(open()).toBe(true)

  await ankara.trigger('keydown', { key: 'Escape' })
  expect(open()).toBe(false)
  expect(document.activeElement).toBe(search.element)

  await search.setValue('an')
  expect(open()).toBe(true)
  search.element.blur()
  await nextTick()
  expect(open()).toBe(false)
})

test('says when no city matches', async () => {
  const { picker } = show()
  await picker.get('input[type=search]').setValue('paris')
  expect(picker.text()).toContain('No city matches “paris”.')
})
