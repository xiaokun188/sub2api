import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import MediaProtocolField from '../MediaProtocolField.vue'
import { applyMediaProtocolRules, readMediaProtocolRules, type MediaProtocolRule } from '../mediaProtocol'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

describe('media protocol configuration', () => {
  it('round trips model rules and the video token limit', () => {
    const credentials: Record<string, unknown> = { api_key: 'unchanged' }
    const rules = [
      { model: ' wan-image ', protocol: 'dashscope_image' },
      { model: 'seedance-video', protocol: 'seedance' }
    ]
    applyMediaProtocolRules(credentials, rules, 123456)
    expect(credentials).toEqual({ api_key: 'unchanged', media_protocols: { 'wan-image': 'dashscope_image', 'seedance-video': 'seedance' }, media_video_max_output_tokens: 123456 })
    expect(readMediaProtocolRules(credentials)).toEqual([
      { model: 'wan-image', protocol: 'dashscope_image' },
      { model: 'seedance-video', protocol: 'seedance' }
    ])
    applyMediaProtocolRules(credentials, [], null)
    expect(credentials).toEqual({ api_key: 'unchanged' })
  })

  it('adds, edits and removes a protocol rule', async () => {
    const wrapper = mount(MediaProtocolField, {
      props: {
        modelValue: [] as MediaProtocolRule[], maxTokens: null,
        'onUpdate:modelValue': (value: MediaProtocolRule[]) => wrapper.setProps({ modelValue: value })
      }
    })
    await wrapper.findAll('button')[0].trigger('click')
    await wrapper.findAll('input')[0].setValue('wan-video')
    await wrapper.get('select').setValue('dashscope_video')
    expect(wrapper.props('modelValue')).toEqual([{ model: 'wan-video', protocol: 'dashscope_video' }])
    await wrapper.findAll('button')[0].trigger('click')
    expect(wrapper.props('modelValue')).toEqual([])
  })
})
