<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import type { Gateway } from './gateway'
const g = defineModel<Gateway>('g', { required: true })
defineProps<{ busy: boolean; media?: boolean; backgroundImages?: boolean }>()
</script>

<template>
  <fieldset :disabled="busy" class="min-w-0 space-y-2">
    <div class="flex flex-wrap items-center gap-2">
      <select v-model="g.custom" class="input !w-auto !py-2" aria-label="连接方式">
        <option :value="false">当前账号</option><option :value="true">自定义中转站</option>
      </select>
      <select v-if="!g.custom" v-model="g.selected" class="input min-w-28 flex-1 !py-2" aria-label="API Key">
        <option v-if="!g.current" :value="null">{{ g.ready ? '暂无可用密钥' : '读取中…' }}</option>
        <option v-for="k in g.keys" :key="k.id" :value="k.id">
          {{ k.name }} · {{ k.group?.name || '#' + k.id }}{{ k.quota ? ' · 剩余 $' + (k.quota-k.quota_used).toFixed(2) : '' }}
        </option>
      </select>
      <template v-else>
        <input v-model.trim="g.address" type="url" class="input min-w-40 flex-1 !py-2" aria-label="中转站地址" placeholder="https://example.com/v1" autocomplete="off">
        <input v-model="g.secret" type="password" class="input min-w-36 flex-1 !py-2" placeholder="API Key" aria-label="自定义 API Key" autocomplete="off">
      </template>
      <button class="btn btn-secondary !p-2" :disabled="g.loading" title="测试连接并刷新模型" @click="g.refresh">
        <Icon name="refresh" :class="{ 'animate-spin': g.loading }"/><span v-if="g.custom">连接</span>
      </button>
      <slot/>
    </div>
    <datalist v-if="media" id="ai-models"><option v-for="id in g.models" :key="id" :value="id"/></datalist>
    <div v-if="!g.custom && g.ready && !g.current" class="text-xs text-amber-600">
      {{ g.keyError || '当前账号没有可用密钥。' }} <RouterLink class="underline" to="/keys">管理密钥</RouterLink>
    </div>
    <p v-if="g.custom || (g.status && !g.models.length)" class="text-xs text-gray-500 dark:text-gray-400">
      {{ g.custom ? (backgroundImages?'后台生图由本站服务器转发至所填中转站，密钥仅在任务期间使用，不写入作品记录。':'消息和附件将直发所填地址，密钥仅在本页使用。请确认站点可信并允许跨域。') : '' }} {{ g.status }}
    </p>
  </fieldset>
</template>
