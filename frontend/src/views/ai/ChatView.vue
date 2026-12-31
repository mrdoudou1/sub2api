<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ModelPicker from './ModelPicker.vue'
import ConnectionBar from './ConnectionBar.vue'
import AnswerText from './AnswerText.vue'
import { accepted } from './attachments'
import { useChat } from './useChat'
import {cacheLabel,cacheTotals,type Attachment} from './chat'

const { g, thread, error, warning, draft, pending, search, sending, compressing, reading, busy, editing, queued, elapsed, away, scroll, measureScroll,
  historyOpen, settings, scroller, box, sorted, tokens, save, open, remove, rename, download,
  files, edit, clearDraft, send, stop, copy } = useChat()
const connections = ref(false)
const totals=computed(()=>cacheTotals(thread.value))
const empty = computed(() => !thread.value.messages.length)
const connectionTitle = computed(() => {
  if (!g.custom) return g.current?.name || (g.ready ? '选择密钥' : '读取中…')
  try { return new URL(g.address).hostname } catch { return '自定义中转站' }
})
const waiting = computed(() => {
  const t = thread.value
  const image = t.messages.some(m => m.files?.some(f => f.image))
  return (image?'正在分析图片':'正在生成') + ' · ' + elapsed.value + ' 秒'
})
watch(() => thread.value.id, () => { connections.value = g.custom && !g.secret })
watch(sending, value => { if (value) connections.value = false })
watch(draft, async () => {
  await nextTick()
  if (box.value) {
    box.value.style.height = 'auto'
    box.value.style.height = Math.min(box.value.scrollHeight, 164) + 'px'
  }
})
const picker = ref<HTMLInputElement>()
const preview = ref<Attachment>()
const dialog = ref<HTMLDialogElement>()
function inspect(f: Attachment) { preview.value = f; dialog.value?.showModal() }
function picked(e: Event) {
  const input = e.target as HTMLInputElement
  void files(input.files)
  input.value = ''
}
function enter(e: KeyboardEvent) {
  if (!e.isComposing && !e.shiftKey && !e.repeat) { e.preventDefault(); void send() }
}
</script>

<template>
  <AppLayout>
    <div class="card workspace relative flex min-w-0 overflow-hidden text-sm text-gray-800 dark:text-gray-100">
      <button v-if="historyOpen" aria-label="关闭对话列表" class="absolute inset-0 z-10 bg-black/20 xl:hidden" @click="historyOpen=false"></button>
      <aside v-if="historyOpen" class="absolute inset-y-0 left-0 z-20 flex w-60 max-w-full shrink-0 flex-col gap-3 border-r bg-gray-50 p-3 dark:border-dark-700 dark:bg-dark-900 xl:static">
        <button class="btn btn-secondary" :disabled="busy" @click="open()"><Icon name="plus"/>新建对话</button>
        <input v-model="search" class="input !py-2" placeholder="搜索对话标题" aria-label="搜索对话">
        <div class="min-h-0 flex-1 space-y-1 overflow-y-auto">
          <p class="p-2 text-xs text-gray-500">历史对话 · {{ sorted.length }}</p>
          <div v-for="t in sorted" :key="t.id" class="group rounded-xl p-2 hover:bg-gray-100 dark:hover:bg-dark-700"
            :class="t.id===thread.id ? 'bg-primary-100/60 dark:bg-primary-900/40' : ''">
            <button class="block w-full truncate text-left" :disabled="busy" @click="open(t)">{{ t.pinned ? '★ ' : '' }}{{ t.title }}</button>
            <div class="mt-1 flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
              <span class="mr-auto">{{ new Date(t.updated).toLocaleDateString() }}</span>
              <button title="置顶或取消置顶" @click="t.pinned=!t.pinned;save(t)">{{ t.pinned ? '★' : '☆' }}</button>
              <button title="重命名" @click="rename(t)"><Icon name="edit" size="xs"/></button>
              <button title="删除" :disabled="busy" @click="remove(t)"><Icon name="trash" size="xs"/></button>
            </div>
          </div>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">对话与附件仅保存在此浏览器</p>
      </aside>
      <section class="flex min-w-0 flex-1 flex-col">
        <header class="shrink-0 space-y-3 p-3">
          <div class="flex items-center gap-2">
            <button class="tool" title="历史对话" @click="historyOpen=!historyOpen"><Icon name="menu"/></button>
            <strong class="mr-auto min-w-0 truncate">{{ thread.title || '新对话' }}</strong>
            <button class="tool !min-w-0 !shrink" title="切换连接与密钥" :aria-expanded="connections" @click="connections=!connections;settings=false">
              <Icon :name="g.custom?'globe':'key'" size="sm" class="shrink-0"/><span class="max-w-36 truncate text-xs">{{ connectionTitle }}</span><Icon name="chevronDown" size="xs" class="shrink-0"/>
            </button>
            <button v-if="thread.title" class="tool" title="导出 Markdown"  @click="download"><Icon name="download"/></button>
            <button class="tool" title="新建对话" :disabled="busy" @click="open()"><Icon name="plus"/></button>
            <button class="tool" title="对话设置" @click="settings=!settings;connections=false"><Icon name="cog"/></button>
          </div>
          <ConnectionBar v-if="connections || (!g.custom && g.ready && !g.current) || (g.custom && !g.secret)" :g="g" :busy="busy"/>
          <p v-if="!connections && g.status && !g.models.length" class="text-xs text-amber-600">{{ g.status }}</p>
          <fieldset v-if="settings" :disabled="busy" class="grid max-h-[30dvh] grid-cols-2 gap-3 overflow-y-auto px-1 pb-2 text-xs md:grid-cols-3">
            <label>协议<select v-model="thread.config.protocol" class="input"><option value="chat">Chat Completions</option><option value="responses">Responses</option></select></label>
            <label>温度<input v-model.number="thread.config.temperature" class="input" type="number" min="0" max="2" step=".1" placeholder="模型默认"></label>
            <label class="flex items-center gap-1"><input v-model="thread.config.cache" type="checkbox">发送提示词缓存标识</label>
            <textarea v-model="thread.config.system" class="input col-span-full" placeholder="系统提示词（可选）" rows="2"/>
            <p class="col-span-full text-gray-500">缓存、推理和温度取决于模型支持。若中转站拒绝 prompt_cache_key，请关闭缓存标识。接近 272K 时自动生成历史摘要，会消耗模型额度。</p>
          </fieldset>
        </header>
        <div ref="scroller" class="min-h-0 flex-1 overflow-y-auto overscroll-contain px-4" @scroll="measureScroll">
          <div v-if="empty" class="flex min-h-full flex-col items-center justify-end gap-3 pb-4 text-center">
            <h2 class="text-2xl font-semibold tracking-tight sm:text-[28px]">今天想聊点什么？</h2>
          </div>
          <div v-else class="mx-auto max-w-3xl space-y-5 py-4">
            <article v-for="(m,i) in thread.messages" :key="i" class="min-w-0">
              <div v-if="m.role==='user'" class="ml-auto w-fit max-w-[92%] whitespace-pre-wrap rounded-2xl rounded-br-sm bg-primary-500/10 px-4 py-3 [overflow-wrap:anywhere]">{{ m.text }}<div v-if="m.files?.length" class="mt-2 flex flex-wrap gap-2">
                  <button v-for="f in m.files" :key="f.hash" class="chip" @click="inspect(f)"><img v-if="f.image" :src="f.image" class="h-9 w-9 rounded object-cover"><span class="truncate">{{ f.name }}</span></button>
                </div>
              </div>
              <div v-else>
                <div class="mb-2 flex items-center gap-2 font-semibold text-primary-600 dark:text-primary-400"><Icon name="sparkles"/>{{ m.model }}</div>
                <details v-if="m.thought" class="my-2 rounded-lg bg-gray-500/5 p-3"><summary class="cursor-pointer">思考过程</summary><div class="whitespace-pre-wrap [overflow-wrap:anywhere]">{{ m.thought }}</div></details>
                <div v-if="sending && i===thread.messages.length-1" class="whitespace-pre-wrap leading-7 [overflow-wrap:anywhere]">{{ m.text || waiting }}</div>
                <AnswerText v-else-if="m.text" :text="m.text"/>
                <p v-if="m.interrupted && m.elapsed===undefined && !(sending && i===thread.messages.length-1)" class="mt-2 text-xs text-amber-600">未完成</p>
                <div v-if="m.elapsed!==undefined" class="mt-2 flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
                  <span v-if="m.interrupted" class="text-amber-600">未完成</span>
                  <span>输入 {{ m.usage?.input ?? '—' }} · 输出 {{ m.usage?.output ?? '—' }} tokens</span>
                  <span class="text-emerald-600 dark:text-emerald-400">{{ cacheLabel(m,i===1) }}</span>
                  <span v-if="m.billing">实扣 {{ '$'+m.billing.actual.toFixed(6) }} · {{ m.billing.saved==null?'节省金额无法核算':'节省 $'+m.billing.saved.toFixed(6) }}</span>
                  <span v-else-if="m.requestId">账单待核对</span>
                  <span>{{ m.elapsed.toFixed(1) }}s</span>
                </div>
              </div>
              <div class="mt-1 flex gap-1" :class="{ 'justify-end':m.role==='user' }">
                <button v-if="m.text" class="tool" title="复制" @click="copy(m.text)"><Icon name="copy" size="sm"/></button>
                <button v-if="m.role==='user'" class="tool" title="编辑提问" :disabled="busy" @click="edit(i)"><Icon name="edit" size="sm"/></button>
                <button v-else-if="i===thread.messages.length-1 && !busy" class="tool" title="重新生成" @click="send(true)"><Icon name="refresh" size="sm"/></button>
              </div>
            </article>
          </div>
        </div>
        <footer class="relative mx-auto w-full max-w-[812px] shrink-0 space-y-2 p-3 md:px-6" :class="{'home-compose':empty}">
          <button v-if="!empty && away" title="回到最新消息" class="btn btn-secondary absolute -top-10 left-1/2 -translate-x-1/2 !rounded-full !p-2" @click="scroll(true)"><Icon name="arrowDown" size="sm"/></button>
          <p v-if="warning || error"  role="alert" class="text-xs text-amber-600 [overflow-wrap:anywhere]">{{ error || warning }}</p>
          <div v-if="!empty" class="flex flex-wrap justify-center gap-x-3 py-1 text-[11px] text-gray-500 dark:text-gray-400" title="按有缓存数据的输入 Token 加权，含重试和摘要。节省为账单普通输入单价与缓存费用之差，按实际倍率计算。无法核算的账单不计入。">
            <span>累计缓存 {{ totals.hit.toLocaleString() }} tokens · 命中率 {{ totals.rate }}</span>
            <span>{{ totals.known?'已核算节省 $'+totals.saved.toFixed(6):'暂无可核算账单' }}{{ totals.unknown?' · '+totals.unknown+' 笔未核算':'' }}</span>
          </div>
          <p v-if="compressing" role="status" class="text-xs text-gray-500">正在压缩历史，完成后自动发送…</p>
          <div class="rounded-[24px] border border-gray-200 bg-white p-2.5 shadow-[0_2px_10px_#0f172a0b] focus-within:border-gray-400 dark:border-dark-600 dark:bg-dark-800" @dragover.prevent @drop.prevent="files($event.dataTransfer?.files)">
            <div v-if="editing!==undefined" class="mb-2 text-xs">编辑提问 <button class="underline" @click="clearDraft">取消</button></div>
            <div v-if="pending.length" class="mb-2 flex max-h-24 flex-wrap gap-2 overflow-auto">
              <div v-for="(f,i) in pending" :key="f.hash" class="chip">
                <img v-if="f.image" :src="f.image" class="h-8 w-8 rounded object-cover">
                <button class="truncate" @click="inspect(f)">{{ f.name }}</button>
                <button title="移除" @click="pending.splice(i,1)"><Icon name="x" size="sm"/></button>
              </div>
            </div>
            <textarea ref="box" v-model="draft" rows="1" class="mb-2 block min-h-12 w-full resize-none border-0 bg-transparent px-2 py-2 text-[16px] outline-none focus:ring-0" placeholder="输入消息，或粘贴图片…" :readonly="queued" @keydown.enter="enter" @paste="event => { if (event.clipboardData?.files.length) { event.preventDefault(); files(event.clipboardData.files) } }"/>
            <div class="flex items-center gap-0.5 sm:gap-2">
              <input ref="picker" hidden type="file" multiple :accept="accepted" @change="picked">
              <button class="tool !h-9 !w-9 justify-center !rounded-full" :disabled="busy" aria-label="添加附件" title="图片、PDF、DOCX、表格、文本和代码，每个不超过 10 MB" @click="picker?.click()"><Icon :name="reading?'refresh':'plus'" :class="{'animate-spin':reading}"/></button>
              <ModelPicker :g="g" v-model:effort="thread.config.effort" :busy="busy"/>
              <div class="ml-auto"></div>
              <span v-if="!empty || draft || pending.length" class="hidden shrink-0 text-[11px] tabular-nums text-gray-400 sm:inline">{{ thread.cut ? '已压缩 · ' : '' }}{{ (tokens/1000).toFixed(1) }}K / 272K</span>
              <button v-if="sending||compressing||queued" class="send" aria-label="停止生成" @click="stop"><span class="h-3 w-3 rounded-sm bg-current"></span></button>
              <button v-else class="send" aria-label="发送" :disabled="!reading && !draft.trim()&&!pending.length" @click="send()"><Icon name="arrowUp"/></button>
            </div>
          </div>
          <p v-if="reading" class="pl-2 text-xs text-gray-500">{{ queued?'附件解析完成后发送，点击停止可取消':'正在解析附件…' }}</p>
          <div v-if="empty && !reading" class="flex flex-wrap justify-center gap-2 pt-2">
            <button v-for="hint in (['总结文档','分析截图','检查代码'] as const)" :key="hint" class="tool !rounded-full border border-gray-200 !px-3 !py-2 text-xs dark:border-dark-600" @click="draft='请帮我'+hint+'，'+draft;box?.focus()"><Icon :name="hint==='总结文档'?'document':hint==='分析截图'?'grid':'terminal'" size="sm"/>{{hint}}</button>
          </div>
        </footer>
      </section>
    </div>
    <dialog ref="dialog" class="m-auto max-h-[85vh] max-w-[90vw] rounded-2xl p-5 backdrop:bg-black/40 dark:bg-dark-800 dark:text-gray-100">
      <div class="mb-4 flex items-center gap-4"><strong class="mr-auto truncate">{{ preview?.name }}</strong><button title="关闭" @click="dialog?.close()"><Icon name="x"/></button></div>
      <img v-if="preview?.image" :src="preview.image" class="max-h-[65vh] object-contain"><pre v-else class="max-w-3xl whitespace-pre-wrap break-words text-xs">{{ preview?.text }}</pre>
    </dialog>
  </AppLayout>
</template>

<style scoped>
.send { @apply grid h-9 w-9 shrink-0 place-items-center rounded-full bg-gray-900 text-white disabled:opacity-30 dark:bg-white dark:text-gray-900; }
.home-compose { margin-bottom:clamp(20px,23dvh,270px) }
@media(max-height:660px){ .home-compose { margin-bottom:4dvh } }
.workspace { height:calc(100dvh - 130px); min-height:470px }
.tool { @apply inline-flex shrink-0 items-center gap-1 rounded-lg p-1.5 text-gray-500 hover:bg-gray-100 disabled:opacity-40 dark:text-gray-400 dark:hover:bg-dark-700; }
.chip { @apply inline-flex max-w-[190px] items-center gap-2 rounded-xl border px-2 py-1 text-xs dark:border-dark-600; }
@media(max-width:1023px){ .workspace{height:calc(100dvh - 114px)} }
@media(max-width:767px){ .workspace{height:calc(100dvh - 98px)} }
</style>
