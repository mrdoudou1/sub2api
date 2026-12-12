<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { isChatModel, type Gateway } from './gateway'
import { useAuthStore } from '@/stores/auth'

const g = defineModel<Gateway>('g', {required:true})
const effort = defineModel<string>('effort', {required:true})
const props = defineProps<{ busy: boolean }>()
const auth = useAuthStore()
const tab = ref<'model'|'effort'>()
const anchor = ref<HTMLElement>()
const panel = ref<HTMLElement>()
const slider = ref<HTMLInputElement>()
const search = ref<HTMLInputElement>()
const modelButton = ref<HTMLButtonElement>()
const effortButton = ref<HTMLButtonElement>()
const query = ref('')
const cursor = ref(0)
const position = ref({})
const recent = ref<string[]>([])
const recentKey = computed(() => g.value.custom || !g.value.current ? '' :
  'ai-recent:' + auth.user?.id + ':' + g.value.current.id)
const levels = [
  { id:'', label:'自动', hint:'使用模型默认设置' },
  { id:'low', label:'低', hint:'快速回答简单问题' },
  { id:'medium', label:'中', hint:'平衡速度与推理深度' },
  { id:'high', label:'高', hint:'适合复杂分析和代码任务' },
  { id:'xhigh', label:'超高', hint:'仅部分模型支持，可能耗时更长' }
]
const currentLevel = computed(() => levels.find(x => x.id === effort.value) || levels[0])
const choices = computed(() => {
  const s = query.value.trim()
  const ids = [...new Set([g.value.model, ...recent.value.filter(id => g.value.models.includes(id)), ...g.value.models])]
    .filter(id => id && (id === g.value.model || isChatModel(id)) && id.toLowerCase().includes(s.toLowerCase()))
  const result = ids.map(id => ({id,label:id,hint:recent.value.includes(id) && id!==g.value.model?'最近使用':''}))
  if (s && !ids.includes(s)) result.push({id:s,label:s,hint:'使用自定义模型 ID'})
  return result
})
watch(recentKey, key => {
  recent.value = []
  if (!key) return
  try {
    const ids = JSON.parse(localStorage.getItem(key) || '[]')
    if (Array.isArray(ids)) recent.value = ids.filter(s => typeof s === 'string').slice(0,4)
  } catch { /* Private browsing may disable storage. */ }
}, {immediate:true})
watch(query, () => { cursor.value = 0 })
watch(() => props.busy, busy => { if (busy) close() })
function locate() {
  const rect = (tab.value === 'effort' ? effortButton : modelButton).value?.getBoundingClientRect()
  if (!rect) return
  const view = window.visualViewport
  const top = view?.offsetTop || 0
  const bottom = top + (view?.height || innerHeight)
  const width = Math.min(innerWidth - 24, tab.value === 'model' ? 344 : 284)
  const above = rect.top - top - 20
  const below = bottom - rect.bottom - 20
  const up = above >= 310 || above > below
  const height = Math.min(390, Math.max(150,up ? above : below))
  const y = up ? Math.min(rect.top-8,bottom-12) : Math.max(rect.bottom+8,top+12)
  position.value = {
    width:width+'px', maxHeight:height+'px',
    left:Math.max(12,Math.min(innerWidth-width-12,rect.left-8))+'px',
    top: (up ? Math.max(top+height+12,y) : Math.min(y,bottom-height-12))+'px',
    transform:up?'translateY(-100%)':'none'
  }
}
function outside(e: Event) {
  const target = e.target as Node
  if (!panel.value?.contains(target) && !anchor.value?.contains(target)) close()
}
function close(restore=false) {
  const button = tab.value==='effort' ? effortButton : modelButton
  tab.value = undefined
  document.removeEventListener('pointerdown',outside)
  document.removeEventListener('focusin',outside)
  window.removeEventListener('resize', locate)
  window.visualViewport?.removeEventListener('resize', locate)
  window.visualViewport?.removeEventListener('scroll', locate)
  if (restore) button.value?.focus()
}
onUnmounted(() => close())
async function toggle(which:'model'|'effort') {
  if (tab.value === which) return close(true)
  query.value = ''
  tab.value = which
  await nextTick()
  cursor.value = which === 'effort' ? Math.max(0,levels.indexOf(currentLevel.value)) : 0
  locate()
  document.addEventListener('pointerdown',outside)
  document.addEventListener('focusin',outside)
  window.addEventListener('resize',locate)
  window.visualViewport?.addEventListener('resize',locate)
  window.visualViewport?.addEventListener('scroll',locate)
  if (which==='effort') slider.value?.focus({preventScroll:true})
  else if (!matchMedia('(pointer: coarse)').matches) search.value?.focus({preventScroll:true})
  else panel.value?.focus({preventScroll:true})
}
function pick(id:string) {
  if (props.busy) return
  if (tab.value === 'effort') effort.value = id
  else {
    if (id !== g.value.model) effort.value = ''
    g.value.model = id
    if (recentKey.value && g.value.models.includes(id)) {
      recent.value = [id,...recent.value.filter(v=>v!==id)].slice(0,4)
      try { localStorage.setItem(recentKey.value, JSON.stringify(recent.value)) } catch { /* optional */ }
    }
  }
  close(true)
}
function keys(e:KeyboardEvent) {
  if (e.isComposing) return
  if (e.key==='Escape') { e.preventDefault(); close(true); return }
  if (tab.value==='effort') {
    if (e.key==='Enter') close(true)
    return
  }
  if (e.key==='Enter' && (e.target===search.value || e.target===panel.value)) {
    e.preventDefault()
    const row = choices.value[cursor.value]
    if (row) pick(row.id)
    return
  }
  if (!['ArrowDown','ArrowUp'].includes(e.key) || !choices.value.length) return
  e.preventDefault()
  const n=choices.value.length
  cursor.value=(cursor.value + (e.key==='ArrowDown'?1:-1)+n)%n
  const row=panel.value?.querySelectorAll<HTMLElement>('[role="option"]')[cursor.value]
  row?.scrollIntoView({block:'nearest'})
  if (e.target!==search.value) panel.value?.focus({preventScroll:true})
}
</script>

<template>
  <div ref="anchor" class="flex min-w-0 items-center gap-0.5">
    <button ref="modelButton" class="trigger min-w-0" :title="g.model || '切换模型'" aria-label="切换模型" :aria-expanded="tab==='model'" :disabled="busy" @click="toggle('model')">
      <span class="truncate">{{ g.model || (g.loading?'读取中…':'选择模型') }}</span><Icon name="chevronDown" size="xs" class="shrink-0"/>
    </button>
    <button ref="effortButton" class="trigger shrink-0" title="推理强度" aria-label="推理强度" :aria-expanded="tab==='effort'" :disabled="busy" @click="toggle('effort')">
      <Icon name="brain" size="sm"/>{{ currentLevel.label }}<Icon name="chevronDown" size="xs"/>
    </button>
  </div>
  <Teleport to="body">
    <section v-if="tab" ref="panel" tabindex="-1" :style="position" class="fixed z-[100] flex flex-col overflow-hidden rounded-2xl border border-gray-200 bg-white p-1.5 text-sm text-gray-800 shadow-[0_10px_42px_#0f172a22] outline-none dark:border-dark-600 dark:bg-dark-800 dark:text-gray-100" @keydown="keys">
      <div class="flex shrink-0 items-center justify-between px-3 py-2 text-xs font-medium text-gray-500 dark:text-gray-400">
        {{ tab==='model' ? '切换模型' : '推理强度' }}
        <button v-if="tab==='model'" title="刷新模型" :disabled="g.loading" @click="g.refresh"><Icon name="refresh" size="sm" :class="{'animate-spin':g.loading}"/></button>
      </div>
      <label v-if="tab==='model'" class="mx-1 mb-1 flex shrink-0 items-center gap-2 rounded-xl bg-gray-100 px-3 dark:bg-dark-900">
        <Icon name="search" size="sm"/>
        <input ref="search" v-model="query" class="min-w-0 flex-1 border-0 bg-transparent py-2 outline-none focus:ring-0" placeholder="搜索或输入模型 ID" autocomplete="off" maxlength="160">
      </label>
      <div v-if="tab==='effort'" class="px-3 pb-3">
        <div class="flex items-center gap-2"><Icon name="brain"/><strong>{{ currentLevel.label }}</strong></div>
        <div class="relative mx-1 mt-2 flex h-9 items-center">
          <div class="pointer-events-none absolute inset-x-2 flex h-1 items-center justify-between rounded-full bg-gray-200 dark:bg-dark-600">
            <div class="absolute h-1 rounded-full bg-primary-500" :style="{width: levels.indexOf(currentLevel)*25 + '%'}"/>
            <span v-for="(_,i) in levels" :key="i" class="z-[1] h-2 w-2 rounded-full" :class="i<=levels.indexOf(currentLevel)?'bg-primary-500':'bg-gray-300 dark:bg-dark-500'"/>
          </div>
          <input ref="slider" aria-label="推理强度档位" :aria-valuetext="currentLevel.label" type="range" min="0" :max="levels.length-1" step="1" :value="levels.indexOf(currentLevel)" class="effort-slider" @input="effort=levels[($event.target as HTMLInputElement).valueAsNumber].id">
        </div>
        <div class="flex justify-between">
          <button v-for="item in levels" :key="item.id" class="min-h-8 min-w-7 text-xs" :class="effort===item.id?'font-semibold text-primary-600 dark:text-primary-400':'text-gray-500 dark:text-gray-400'" @click="effort=item.id">{{ item.label }}</button>
        </div>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ currentLevel.hint }}</p>
      </div>
      <div v-else role="listbox" aria-label="可用模型"  class="min-h-0 overflow-y-auto overscroll-contain">
        <button v-for="(item,i) in choices" :key="item.id" role="option" :aria-selected="item.id===(tab==='model'?g.model:effort)" class="flex w-full items-center gap-3 rounded-xl px-3 py-2.5 text-left focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500" :class="i===cursor?'bg-gray-100 dark:bg-dark-700':''" @pointermove="cursor=i" @click="pick(item.id)">
          <span class="min-w-0 flex-1"><span class="block break-all font-medium">{{ item.label }}</span><span v-if="item.hint" class="block text-xs text-gray-500 dark:text-gray-400">{{ item.hint }}</span></span>
          <Icon v-if="item.id===(tab==='model'?g.model:effort)" name="check" class="shrink-0 text-primary-600"/>
        </button>
        <p v-if="!choices.length" class="p-3 text-xs text-gray-500">{{ g.loading?'正在读取…':'没有可用的对话模型，可直接输入模型 ID' }}</p>
      </div>
    </section>
  </Teleport>
</template>
<style scoped>
.effort-slider { appearance:none; position:relative; width:100%; height:36px; cursor:pointer; touch-action:pan-y; background:transparent; z-index:2; }
.effort-slider::-webkit-slider-thumb { appearance:none; width:18px; height:18px; background:white; border:2px solid #0d9488; border-radius:50%; box-shadow:0 1px 4px #0002; }
.effort-slider::-moz-range-thumb { width:15px;height:15px;background:white;border:2px solid #0d9488;border-radius:50%; }
.trigger { @apply inline-flex h-9 items-center gap-1 rounded-full px-2 text-[13px] font-medium text-gray-600 hover:bg-gray-100 disabled:opacity-60 dark:text-gray-300 dark:hover:bg-dark-700; }
.trigger[aria-expanded=true] { @apply bg-gray-100 dark:bg-dark-700; }
</style>
