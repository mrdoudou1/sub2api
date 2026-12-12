import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { detail, useGateway } from './gateway'
import { complete, context, createThread, estimate, type Attachment, type Message, type Thread } from './chat'
import { loadThreads, persist } from './history'
import { parseFile } from './attachments'

export function useChat() {
  const auth = useAuthStore()
  const app = useAppStore()
  const owner = auth.user!.id
  const g = useGateway()
  const history = ref<Thread[]>([])
  const thread = ref(createThread(owner))
  const error = ref('')
  const warning = ref('')
  const draft = ref('')
  const pending = ref<Attachment[]>([])
  const search = ref('')
  const sending = ref(false)
  const compressing = ref(false)
  const reading = ref(false)
  const queued = ref(false)
  const elapsed = ref(0)
  const away = ref(false)
  let clock: ReturnType<typeof setInterval> | undefined
  function measureScroll() {
    const el = scroller.value
    away.value = !!el && el.scrollHeight - el.scrollTop - el.clientHeight > 125
  }
  const busy = computed(() => sending.value || reading.value || compressing.value)
  const editing = ref<number>()
  const historyOpen = ref(window.innerWidth >= 1280)
  const settings = ref(false)
  const scroller = ref<HTMLElement>()
  const box = ref<HTMLTextAreaElement>()
  const sorted = computed(() => history.value.filter(t => t.title.toLowerCase().includes(search.value.trim().toLowerCase()))
    .sort((a,b) => Number(b.pinned) - Number(a.pinned) || b.updated - a.updated))
  const tokens = computed(() => estimate([{ role:'user', text:thread.value.config.system }, ...context(thread.value), { role:'user', text:draft.value, files:pending.value }]))
  const needSummary = computed(() => {
    const t = thread.value
    return t.messages.length - (t.cut || 0) > 6 && t.config.mode !== 'full' &&
      (t.config.mode === 'economy' || tokens.value >= t.config.limit * 0.8)
  })
  let task: AbortController | undefined
  let disposed = false
  function save(t = thread.value, remove = false) {
    if (!t.title) return
    void persist(t,remove).catch(() => { warning.value = '无法写入本地历史记录，请检查浏览器剩余空间。' })
  }
  function scroll(force = false) {
    const el = scroller.value
    if (force) away.value = false
    if (el && !away.value) void nextTick(() => {
      if (!away.value) el.scrollTop = el.scrollHeight
    })
  }
  function clearDraft() {
    editing.value = undefined
    draft.value = ''
    pending.value = []
    error.value = ''
  }
  function open(t?: Thread) {
    if (busy.value) return
    if ((draft.value || pending.value.length) && !confirm('切换对话将清空未发送内容，继续吗？')) return
    clearDraft()
    save()
    settings.value = false
    thread.value = t || createThread(owner)
    thread.value.config.output ??= 'auto'
    if (t) {
      if (t.scope.startsWith('local-')) {
        g.custom = false
        g.selected = Number(t.scope.slice(6))
      } else {
        g.custom = true
        g.address = t.scope
      }
      g.model = t.model
    }
    if (window.innerWidth < 1280) historyOpen.value = false
    scroll(true)
  }
  function remove(t: Thread) {
    if (busy.value || !confirm('删除本地对话及其中的附件？')) return
    history.value = history.value.filter(x => x.id !== t.id)
    if (thread.value.id === t.id) { clearDraft(); thread.value = createThread(owner) }
    save(t,true)
  }
  function rename(t: Thread) {
    const title = prompt('对话名称',t.title)?.trim()
    if (title) { t.title = title.slice(0,80); save(t) }
  }
  function download() {
    const t = thread.value
    const data = t.messages.map(m => '## ' + (m.role === 'user' ? '我' : m.model) + '\n\n' +
      (m.files || []).map(f => '附件：' + f.name + '\n\n').join('') + m.text).join('\n\n')
    const a = document.createElement('a')
    a.href = URL.createObjectURL(new Blob(['# ' + t.title + '\n\n' + data], {type:'text/markdown'}))
    a.download = t.title + '.md'
    a.click()
    setTimeout(() => URL.revokeObjectURL(a.href), 3000)
  }
  async function files(list?: FileList | null) {
    if (!list?.length || busy.value) return
    const selected = Array.from(list)
    reading.value = true
    error.value = ''
    try {
      const known = context(thread.value).filter((_,i,all) => !all[i+1]?.interrupted).flatMap(m => m.files || [])
      for (const file of selected) {
        if (pending.value.length >= 6) throw Error('每次最多添加 6 个附件')
        const item = await parseFile(file, [...known,...pending.value])
        if (pending.value.some(f => f.hash === item.hash)) continue
        if (known.some(f => f.hash === item.hash) && editing.value === undefined) {
          error.value = item.name + ' 已在上下文中，可直接追问，无需重复上传'
          continue
        }
        pending.value.push(item)
      }
    } catch (e) { error.value = e instanceof Error ? e.message : '文件解析失败' }
    finally {
      reading.value = false
      if (queued.value && !error.value && !disposed) void send()
      queued.value = false
      void nextTick(() => box.value?.focus({ preventScroll: true }))
    }
  }
  function edit(index: number) {
    const m = thread.value.messages[index]
    editing.value = index
    draft.value = m.text
    pending.value = [...(m.files || [])]
    box.value?.focus()
  }
  function validate() {
    const conn = g.connection()
    const t = thread.value
    if (!g.model.trim()) throw Error('请选择或输入模型 ID')
    if (t.scope && conn.scope !== t.scope && !confirm('连接已变更。将把本次对话历史及附件发送至 ' + conn.base + '，确定继续？')) return
    if (t.config.temperature !== '' && (t.config.temperature < 0 || t.config.temperature > 2)) throw Error('温度应在 0 至 2 之间')
    if (!t.config.limit || t.config.limit < 1000) throw Error('请设置有效的上下文预算')
    t.scope = conn.scope
    t.model = g.model.trim()
    return conn
  }
  async function summarize() {
    if (busy.value || !confirm('将调用当前模型生成摘要，产生一次额外计费。后续保留摘要和最近两轮，原始消息仍在本地，可切换完整模式恢复。')) return
    const t = thread.value
    try {
      const conn = validate()
      if (!conn) return
      const cut = t.messages.length - 4
      if (cut <= (t.cut || 0)) return
      const messages = context(t).slice(0,-4)
      messages.push({role:'user',text:'仅总结以上对话，保留重要事实、附件要点、约束、决策和未解决项。请在 800 字内完成。'})
      task = new AbortController()
      compressing.value = true
      const result: Message = {role:'assistant', text:''}
      await complete(t,conn,messages,task.signal,result,() => {})
      t.summary = result.text
      t.cut = cut
      save()
    } catch (e) { error.value = task?.signal.aborted ? '已停止压缩' : detail(e) }
    finally { compressing.value = false; task = undefined }
  }
  async function send(retry = false) {
    if (reading.value && !retry) { queued.value = true; return }
    if (busy.value || disposed) return
    const t = thread.value
    if (!retry && !draft.value.trim() && !pending.value.length) return
    const index = retry ? t.messages.length - 2 : editing.value ?? t.messages.length
    if (index < 0) return
    const message: Message = retry ? t.messages[index] : {
      role:'user', text:draft.value.trim() || '请分析附件。', files:[...pending.value]
    }
    if (message.role !== 'user') return
    try {
      const conn = validate()
      if (!conn) return
      if (message.files?.some(f => f.image) && /(?:^o1-mini|^o1-preview|^gpt-3\.5|^text-|^deepseek-reasoner$)/i.test(t.model)) {
        throw Error('该模型可能不支持图片，请切换视觉模型')
      }
      if (!retry && index < t.messages.length && !confirm('重新发送会替换这条提问及后续回答，是否继续？')) return
      const restore = index < (t.cut || 0)
      const historyContext = restore ? t.messages : context(t)
      const input = historyContext.slice(0, historyContext.length - (t.messages.length - index))
      input.push(message)
      if (estimate(input) > t.config.limit && !confirm('预计已超过设定的上下文预算，可能增加费用或请求失败。仍要发送吗？')) return
      if (restore) { t.cut = undefined; t.summary = undefined }
      if (!t.title) {
        t.title = (message.files?.[0]?.name || message.text).slice(0,35)
        history.value.unshift(t)
      }
      t.updated = Date.now()
      t.messages.splice(index, t.messages.length - index, message, { role:'assistant', text:'', model:t.model, interrupted:true })
      const answer = t.messages[index+1]
      if (!retry) clearDraft()
      error.value = ''
      settings.value = false
      sending.value = true
      task = new AbortController()
      scroll(true)
      const start = performance.now()
      elapsed.value = 0
      clock = setInterval(() => { elapsed.value = Math.floor((performance.now()-start)/1000) },1000)
      save(t)
      try {
        await complete(t,conn,input,task.signal,answer,() => scroll())
        answer.interrupted = false
      } finally {
        clearInterval(clock)
        answer.elapsed = (performance.now()-start)/1000
        save(t)
        scroll()
      }
    } catch (e) { error.value = task?.signal.aborted ? '已停止生成' : detail(e) }
    finally {
      sending.value = false
      task = undefined
      scroll()
    }
  }
  function stop() { queued.value = false; task?.abort() }
  function copy(text: string) {
    navigator.clipboard.writeText(text).then(() => app.showSuccess('已复制')).catch(() => app.showError('请手动复制'))
  }
  watch(() => auth.user?.id, id => {
    if (id !== owner) { stop(); history.value = []; thread.value = createThread(owner); clearDraft(); g.secret = ''; g.keys = [] }
  })
  const small = window.matchMedia('(max-width: 1279px)')
  function resized() { historyOpen.value = !small.matches }
  onMounted(async () => {
    small.addEventListener('change', resized)
    try {
      const items = await loadThreads(owner)
      if (disposed || auth.user?.id !== owner) return
      history.value.push(...items)
      if (!thread.value.title && items.length && !draft.value && !pending.value.length && !busy.value && !g.custom) {
        const last = items.sort((a,b) => b.updated - a.updated)[0]
        open(last)
      }
    } catch { warning.value = '此浏览器无法使用本地历史记录' }
  })
  onUnmounted(() => { small.removeEventListener('change',resized); disposed = true; clearInterval(clock); stop(); if (!busy.value) save() })
  return { g, thread, error, warning, draft, pending, search, sending, compressing, reading, busy, editing, queued, elapsed, away, scroll, measureScroll,
    historyOpen, settings, scroller, box, sorted, tokens, needSummary, save, open, remove, rename, download,
    files, edit, clearDraft, summarize, send, stop, copy }
}
