<template>
  <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
    <label class="input-label">{{ t('admin.accounts.openai.mediaProtocols') }}</label>
    <p class="input-hint">{{ t('admin.accounts.openai.mediaProtocolsDesc') }}</p>
    <div v-for="(rule, index) in modelValue" :key="index" class="mt-2 flex gap-2">
      <input class="input flex-1" :value="rule.model" :placeholder="t('admin.accounts.openai.mediaModel')" @input="update(index, 'model', ($event.target as HTMLInputElement).value)" />
      <select class="input flex-1" :value="rule.protocol" @change="update(index, 'protocol', ($event.target as HTMLSelectElement).value)">
        <option value="openai_images">OpenAI Images</option>
        <option value="dashscope_image">Wan Images (DashScope)</option>
        <option value="openai_videos">OpenAI Videos</option>
        <option value="dashscope_video">Wan Videos (DashScope)</option>
        <option value="seedance">Seedance (Ark)</option>
      </select>
      <button type="button" class="btn btn-secondary" @click="remove(index)">{{ t('common.delete') }}</button>
    </div>
    <button type="button" class="btn btn-secondary mt-2" @click="add">{{ t('admin.accounts.openai.mediaAdd') }}</button>
    <label class="input-label mt-3">{{ t('admin.accounts.openai.mediaMaxTokens') }}</label>
    <input type="number" min="1" step="1" class="input" :value="maxTokens ?? ''" @input="emit('update:maxTokens', Number(($event.target as HTMLInputElement).value) || null)" />
    <p class="input-hint">{{ t('admin.accounts.openai.mediaMaxTokensDesc') }}</p>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { MediaProtocolRule } from './mediaProtocol'
const props = defineProps<{ modelValue: MediaProtocolRule[]; maxTokens: number | null }>()
const emit = defineEmits<{ 'update:modelValue': [value: MediaProtocolRule[]]; 'update:maxTokens': [value: number | null] }>()
const { t } = useI18n()
const update = (index: number, field: 'model' | 'protocol', value: string) => emit('update:modelValue', props.modelValue.map((row, i) => i === index ? { ...row, [field]: value } : row))
const add = () => emit('update:modelValue', [...props.modelValue, { model: '', protocol: 'openai_images' }])
const remove = (index: number) => emit('update:modelValue', props.modelValue.filter((_, i) => i !== index))
</script>
