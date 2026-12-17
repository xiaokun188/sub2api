import { MessageChannel, receiveMessageOnPort } from 'node:worker_threads'
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import InfiniteCanvasEmbed from '../InfiniteCanvasEmbed.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ siteName: 'Sub2API' }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 7 } }) }))
vi.mock('@/api/client', () => ({ buildGatewayUrl: (path: string) => `https://main.example${path}` }))
vi.mock('@/api/keys', () => ({
  keysAPI: {
    list: async () => ({ items: [{ id: 41, name: 'Test', status: 'active' }] }),
    createCanvasEmbedGrant: async () => ({
      access_token: 'test-grant', user_id: 7, credential_id: '41', poll_only: false,
    }),
  },
}))

it('hands the iframe a structured-cloneable grant and model list at the configured origin', async () => {
  const origin = 'https://canvas.example'
  const { port1, port2 } = new MessageChannel()
  vi.stubGlobal('fetch', vi.fn(async () => ({ ok: true, json: async () => ({ data: [{ id: 'image-model' }] }) })))
  const wrapper = mount(InfiniteCanvasEmbed, { attachTo: document.body, props: { url: `${origin}/image`, menuItemId: 'canvas' } })
  try {
    await flushPromises()
    const frame = wrapper.get<HTMLIFrameElement>('iframe').element.contentWindow!
    const postMessage = vi.spyOn(frame, 'postMessage').mockImplementation(message => port1.postMessage(message))
    window.dispatchEvent(new MessageEvent('message', {
      origin, source: frame, data: { type: 'infinite-canvas:request-host-models' },
    }))
    await flushPromises()

    expect(postMessage.mock.calls[0]?.[1]).toBe(origin)
    expect(receiveMessageOnPort(port2)?.message).toEqual({
      type: 'infinite-canvas:host-models', userId: 7, credentialId: '41', pollOnly: false,
      accessToken: 'test-grant', models: ['image-model'], baseUrl: 'https://main.example/v1', sourceName: 'Sub2API',
    })
    expect(wrapper.text()).not.toContain('customPage.canvasHandoffFailed')
  } finally {
    vi.restoreAllMocks()
    wrapper.unmount()
    vi.unstubAllGlobals()
    port1.close()
    port2.close()
  }
})
