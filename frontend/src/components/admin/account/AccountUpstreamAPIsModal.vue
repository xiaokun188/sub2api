<template>
  <BaseDialog
    :show="show"
    :title="t('admin.accounts.upstreamAPIsTitle')"
    width="wide"
    @close="handleClose"
  >
    <div class="space-y-4">
      <p class="text-sm text-gray-600 dark:text-dark-300">
        {{ t('admin.accounts.upstreamAPIsHint') }}
      </p>

      <div class="flex items-center justify-between gap-3">
        <span class="text-sm font-medium text-gray-700 dark:text-gray-200">
          {{ t('admin.accounts.upstreamAPIs') }} ({{ rows.length }})
        </span>
        <button type="button" class="btn btn-secondary shrink-0" :disabled="saving" @click="addRow">
          <Icon name="plus" size="sm" />
          {{ t('admin.accounts.addUpstreamAPI') }}
        </button>
      </div>

      <div v-if="rows.length" class="max-h-[55vh] space-y-3 overflow-y-auto pr-1">
        <div
          v-for="(row, index) in rows"
          :key="row.id"
          class="grid grid-cols-1 gap-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600 sm:grid-cols-[minmax(0,0.8fr)_minmax(0,1.5fr)_auto] sm:items-end"
        >
          <div>
            <label class="input-label" :for="`upstream-name-${row.id}`">
              {{ t('admin.accounts.upstreamName') }}
            </label>
            <input
              :id="`upstream-name-${row.id}`"
              v-model="row.name"
              type="text"
              maxlength="100"
              class="input w-full"
              :placeholder="t('admin.accounts.upstreamNamePlaceholder')"
              :disabled="saving"
            />
          </div>
          <div>
            <label class="input-label" :for="`upstream-url-${row.id}`">
              {{ t('admin.accounts.upstreamURL') }}
            </label>
            <input
              :id="`upstream-url-${row.id}`"
              v-model="row.base_url"
              type="url"
              maxlength="2048"
              class="input w-full"
              :placeholder="t('admin.accounts.upstreamURLPlaceholder')"
              :disabled="saving"
            />
          </div>
          <button
            type="button"
            class="btn btn-secondary shrink-0 text-red-600 hover:text-red-700 dark:text-red-400"
            :aria-label="t('admin.accounts.removeUpstreamAPI', { index: index + 1 })"
            :title="t('admin.accounts.removeUpstreamAPI', { index: index + 1 })"
            :disabled="saving"
            @click="removeRow(index)"
          >
            <Icon name="trash" size="sm" />
            <span class="sm:hidden">{{ t('admin.accounts.removeUpstreamAPIShort') }}</span>
          </button>
        </div>
      </div>
      <div
        v-else
        class="rounded-lg border border-dashed border-gray-300 px-4 py-10 text-center text-sm text-gray-500 dark:border-dark-600 dark:text-dark-400"
      >
        {{ t('admin.accounts.noUpstreamAPIs') }}
      </div>

      <p v-if="errorMessage" class="text-sm text-red-600 dark:text-red-400" role="alert">
        {{ errorMessage }}
      </p>
    </div>

    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="handleClose">
          {{ t('common.cancel') }}
        </button>
        <button type="button" class="btn btn-primary" :disabled="saving" @click="save">
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { AdminAccountUpstreamAPI } from '@/api/admin/settings'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{
  show: boolean
  items: AdminAccountUpstreamAPI[]
}>()

const emit = defineEmits<{
  close: []
  saved: [items: AdminAccountUpstreamAPI[]]
}>()

const { t } = useI18n()
const rows = ref<AdminAccountUpstreamAPI[]>([])
const saving = ref(false)
const errorMessage = ref('')

const cloneItems = (items: AdminAccountUpstreamAPI[]) => items.map(item => ({ ...item }))

watch(() => props.show, isOpen => {
  if (isOpen) {
    rows.value = cloneItems(props.items)
    errorMessage.value = ''
  }
})
watch(() => props.items, items => {
  if (props.show) rows.value = cloneItems(items)
})

const newID = () => {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') return crypto.randomUUID()
  return `${Date.now()}-${Math.random().toString(36).slice(2)}`
}

const addRow = () => {
  rows.value.push({ id: newID(), name: '', base_url: '' })
  errorMessage.value = ''
}

const removeRow = (index: number) => {
  rows.value.splice(index, 1)
  errorMessage.value = ''
}

const handleClose = () => {
  if (!saving.value) emit('close')
}

const save = async () => {
  errorMessage.value = ''
  const items = rows.value.map(item => ({
    id: item.id.trim(),
    name: item.name.trim(),
    base_url: item.base_url.trim()
  }))
  const seenURLs = new Set<string>()
  for (const item of items) {
    if (!item.name || !item.base_url) {
      errorMessage.value = t('admin.accounts.upstreamAPIsRequired')
      return
    }
    let parsedURL: URL
    try {
      parsedURL = new URL(item.base_url)
    } catch {
      errorMessage.value = t('admin.accounts.upstreamAPIURLInvalid')
      return
    }
    if (parsedURL.protocol !== 'http:' && parsedURL.protocol !== 'https:') {
      errorMessage.value = t('admin.accounts.upstreamAPIURLInvalid')
      return
    }
    const normalizedURL = item.base_url.replace(/\/+$/, '').toLowerCase()
    if (seenURLs.has(normalizedURL)) {
      errorMessage.value = t('admin.accounts.upstreamAPIURLDuplicate')
      return
    }
    seenURLs.add(normalizedURL)
  }

  saving.value = true
  try {
    const savedItems = await adminAPI.settings.updateAccountUpstreamAPIs(items)
    emit('saved', savedItems)
    emit('close')
  } catch (error) {
    errorMessage.value = extractApiErrorMessage(error, t('common.error'))
  } finally {
    saving.value = false
  }
}
</script>
