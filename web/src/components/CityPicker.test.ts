import { mount } from '@vue/test-utils'
import { expect, test } from 'vitest'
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

test('says when no city matches', async () => {
  const { picker } = show()
  await picker.get('input[type=search]').setValue('paris')
  expect(picker.text()).toContain('No city matches “paris”.')
})
