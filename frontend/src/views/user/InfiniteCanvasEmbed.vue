<template>
  <div class="flex h-full min-h-0 flex-col">
    <div class="flex flex-wrap items-center gap-3 border-b border-gray-200 px-4 py-3 dark:border-dark-600">
      <label for="canvas-api-key" class="text-sm font-medium text-gray-700 dark:text-gray-200">
        {{ t("customPage.canvasKeyLabel") }}
      </label>
      <select
        id="canvas-api-key"
        v-model.number="selectedKeyId"
        class="input min-w-56 max-w-full"
        :disabled="loadingKeys || !apiKeys.length"
        data-testid="canvas-api-key-select"
      >
        <option :value="null" disabled>{{ t("customPage.canvasKeyPlaceholder") }}</option>
        <option v-for="key in apiKeys" :key="key.id" :value="key.id">
          {{ key.name }}<template v-if="key.group?.name"> · {{ key.group.name }}</template>
        </option>
      </select>
      <span v-if="loadingGrant" class="text-xs text-gray-500 dark:text-gray-400" role="status">
        {{ t("customPage.canvasConnecting") }}
      </span>
      <span v-if="refreshError" class="text-xs text-amber-600 dark:text-amber-400" role="status">
        {{ refreshError }}
      </span>
    </div>

    <div v-if="loadingKeys" class="flex flex-1 items-center justify-center text-sm text-gray-500" role="status">
      {{ t("customPage.canvasLoadingKeys") }}
    </div>
    <div v-else-if="!apiKeys.length" class="flex flex-1 items-center justify-center p-6 text-center">
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t("customPage.canvasNoKeys") }}</p>
    </div>
    <div v-else-if="!selectedKeyId" class="flex flex-1 items-center justify-center p-6 text-center">
      <p class="text-sm text-gray-500 dark:text-gray-400">{{ t("customPage.canvasChooseKey") }}</p>
    </div>
    <div v-else-if="!grant && !loadingGrant" class="flex flex-1 items-center justify-center p-6 text-center">
      <p class="text-sm text-red-600 dark:text-red-400" role="alert">{{ refreshError || t("customPage.canvasConnectFailed") }}</p>
    </div>
    <iframe
      v-if="grant"
      ref="iframeRef"
      :src="url"
      class="min-h-0 flex-1 border-0"
      :title="t('customPage.title')"
      referrerpolicy="origin"
      allowfullscreen
      @load="sendHostModels"
    />
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { keysAPI } from '@/api/keys'
import { buildGatewayUrl } from '@/api/client'
import type { ApiKey } from '@/types'

const props = defineProps<{ url: string; menuItemId: string }>()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()
const iframeRef = ref<HTMLIFrameElement | null>(null)
const apiKeys = ref<ApiKey[]>([])
const selectedKeyId = ref<number | null>(null)
const loadingKeys = ref(true)
const loadingGrant = ref(false)
const refreshError = ref('')
const grant = ref<{ access_token: string; user_id: number; credential_id: string; poll_only: boolean; expires_at: string } | null>(null)
const models = ref<string[]>([])
let refreshTimer: number | undefined
let requestGeneration = 0

const canvasOrigin = () => {
  try {
    return new URL(props.url).origin
  } catch {
    return ''
  }
}

async function loadKeys() {
  loadingKeys.value = true
  try {
    const page = await keysAPI.list(1, 100, { status: 'active' })
    apiKeys.value = (page.items || []).filter((key) => key.status === 'active')
    if (apiKeys.value.length === 1) selectedKeyId.value = apiKeys.value[0].id
  } catch {
    apiKeys.value = []
    refreshError.value = t('customPage.canvasKeyLoadFailed')
  } finally {
    loadingKeys.value = false
  }
}

async function refreshGrant() {
  const keyId = selectedKeyId.value
  const origin = canvasOrigin()
  if (!keyId || !origin) return
  const generation = ++requestGeneration
  const initial = !grant.value
  let failureMessage = t('customPage.canvasGrantFailed')
  loadingGrant.value = initial
  refreshError.value = ''
  try {
    const nextGrant = await keysAPI.createCanvasEmbedGrant(keyId, origin)
    if (generation !== requestGeneration || keyId !== selectedKeyId.value) return
    failureMessage = t('customPage.canvasModelsRequestFailed')
    const response = await fetch(buildGatewayUrl('/v1/models'), {
      headers: { Authorization: 'Bearer ' + nextGrant.access_token },
      credentials: 'omit',
      redirect: 'error',
    })
    if (!response.ok && nextGrant.poll_only && models.value.length) {
      if (generation !== requestGeneration || keyId !== selectedKeyId.value) return
      grant.value = nextGrant
      loadingGrant.value = false
      failureMessage = t('customPage.canvasHandoffFailed')
      await sendHostModels()
      return
    }
    if (!response.ok) {
      failureMessage = t('customPage.canvasModelsHttpFailed', { status: response.status })
      throw new Error('model-list-unavailable')
    }
    let payload: unknown
    try {
      payload = await response.json()
    } catch {
      if (generation === requestGeneration) {
        refreshError.value = t('customPage.canvasModelListInvalid')
        loadingGrant.value = false
      }
      return
    }
    const rawModels = typeof payload === 'object' && payload !== null && 'data' in payload ? payload.data : null
    if (!Array.isArray(rawModels)) {
      if (generation === requestGeneration) {
        refreshError.value = t('customPage.canvasModelListInvalid')
        loadingGrant.value = false
      }
      return
    }
    const nextModels: string[] = []
    const seenModels = new Set<string>()
    for (const item of rawModels as unknown[]) {
      if (!item || typeof item !== 'object' || !('id' in item) || typeof item.id !== 'string') continue
      const id = item.id.trim()
      if (id && !seenModels.has(id)) {
        seenModels.add(id)
        nextModels.push(id)
      }
    }
    if (generation !== requestGeneration || keyId !== selectedKeyId.value) return
    if (!nextModels.length) {
      refreshError.value = t('customPage.canvasNoAvailableModels')
      loadingGrant.value = false
      return
    }
    grant.value = nextGrant
    models.value = nextModels
    loadingGrant.value = false
    failureMessage = t('customPage.canvasHandoffFailed')
    await sendHostModels()
  } catch {
    if (generation === requestGeneration) {
      refreshError.value = failureMessage
      loadingGrant.value = false
    }
  }
}

async function sendHostModels() {
  const target = iframeRef.value?.contentWindow
  const origin = canvasOrigin()
  const currentGrant = grant.value
  if (!target || !origin || !currentGrant || !models.value.length) return
  target.postMessage({
    type: 'infinite-canvas:host-models',
    userId: currentGrant.user_id,
    credentialId: currentGrant.credential_id,
    pollOnly: currentGrant.poll_only,
    accessToken: currentGrant.access_token,
    models: [...models.value],
    baseUrl: buildGatewayUrl('/v1'),
    sourceName: appStore.siteName || 'Sub2API',
  }, origin)
}

function sendHostLogout() {
  const target = iframeRef.value?.contentWindow
  const origin = canvasOrigin()
  if (!target || !origin) return
  target.postMessage({ type: 'infinite-canvas:host-models', userId: null, accessToken: '', models: [] }, origin)
}

function receiveCanvasMessage(event: MessageEvent) {
  if (
    event.origin !== canvasOrigin() ||
    event.source !== iframeRef.value?.contentWindow ||
    event.data?.type !== 'infinite-canvas:request-host-models'
  ) return
  void refreshGrant()
}

watch(selectedKeyId, (nextKeyId, previousKeyId) => {
  if (nextKeyId === previousKeyId) return
  requestGeneration++
  grant.value = null
  models.value = []
  refreshError.value = ''
  if (nextKeyId) void refreshGrant()
  else sendHostLogout()
})

watch(() => authStore.user?.id, (nextUserId, previousUserId) => {
  if (nextUserId === previousUserId) return
  sendHostLogout()
  requestGeneration++
  grant.value = null
  models.value = []
  selectedKeyId.value = null
  void loadKeys()
})

onMounted(() => {
  window.addEventListener('message', receiveCanvasMessage)
  void loadKeys()
  refreshTimer = window.setInterval(() => {
    if (selectedKeyId.value) void refreshGrant()
  }, 4 * 60 * 1000)
})

onBeforeUnmount(() => {
  window.removeEventListener('message', receiveCanvasMessage)
  if (refreshTimer !== undefined) window.clearInterval(refreshTimer)
  sendHostLogout()
})
</script>
