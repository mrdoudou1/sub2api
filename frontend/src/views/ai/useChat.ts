import { computed, nextTick, onMounted, onUnmounted, ref, watch } from 'vue'
import { apiClient } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { detail, useGateway } from './gateway'
import { WINDOW, COMPRESS_AT, complete, context, createThread, estimate, type Attachment, type Message, type Thread } from './chat'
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
  const reconciling=new Map<string,Thread | null>()
  async function reconcile(t:Thread){
    if(disposed || auth.user?.id!==owner)return
    if(reconciling.has(t.id)){
      reconciling.set(t.id,t)
      return
    }
    reconciling.set(t.id,null)
    try{
      for(const delay of [300,1800,5000,14000]){
        await new Promise(resolve=>setTimeout(resolve,delay))
        if(disposed || auth.user?.id!==owner || !history.value.some(x=>x.id===t.id))return
        const missing=[...(t.extraUsage||[]),...t.messages].filter(m=>m.requestId && !m.billing)
        if(!missing.length)return
        for(let i=0;i<missing.length;i+=60){
          const batch=missing.slice(i,i+60)
          const {data}=await apiClient.get<Record<string,Message['billing']>>('/studio/cache-billing',{params:{ids:batch.map(m=>m.requestId).join(',')}})
          if(disposed || auth.user?.id!==owner || !history.value.some(x=>x.id===t.id))return
          for(const m of batch)if(m.requestId && data[m.requestId])m.billing=data[m.requestId]
          save(t)
        }
      }
    }catch{ /* A missing receipt must not be represented as zero savings. */ }
    finally{
      // A new answer may have arrived while the last batch was in flight.
      const pendingThread=reconciling.get(t.id)
      reconciling.delete(t.id)
      if(pendingThread)void reconcile(pendingThread)
    }
  }
  function open(t?: Thread) {
    if (busy.value) return
    if ((draft.value || pending.value.length) && !confirm('切换对话将清空未发送内容，继续吗？')) return
    clearDraft()
    save()
    settings.value = false
    thread.value = t || createThread(owner)

    if (t) {
      void reconcile(t)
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
    t.scope = conn.scope
    t.model = g.model.trim()
    return conn
  }
  async function compress(t: Thread, conn: ReturnType<typeof validate>, history: Message[], next: Message, index: number) {
    const system: Message = {role:'user', text:t.config.system}
    if (!conn || estimate([system,next]) >= WINDOW) throw Error('单条消息或附件超过 272K，请拆分后发送')
    if (!history.length || estimate([system,...history,next]) < COMPRESS_AT) return history
    let keep = Math.min(4,index)
    while (keep > 0 && (keep >= history.length || estimate([system,...history.slice(-keep),next]) > WINDOW * .65)) keep -= 2
    const split = history.length - keep
    // Retain the first complete pair, including its attachments, byte for byte.
    const anchor=split>2 && history[0]?.role==='user' && history[1]?.role==='assistant' && estimate(history.slice(0,2))<=16000 ? 2 : 0
    const prefix = history.slice(0,split)
    const tail = history.slice(split)
    const prompt: Message = {role:'user',text:'为后续对话压缩上述历史。仅输出摘要，保留用户目标、约束、附件要点、关键事实与待办。最多 1500 字。'}
    if (estimate([system,...prefix,prompt]) >= WINDOW) throw Error('历史内容过长，请新建对话或拆分附件')
    compressing.value = true
    task = new AbortController()
    const result: Message = {role:'assistant',text:''}
    try {
      await complete(t,conn,[...prefix,prompt],task.signal,result,()=>{})
      task.signal.throwIfAborted()
      ;(t.extraUsage??=[]).push({...result,text:'',thought:undefined})
      const compact: Message[] = [...history.slice(0,anchor),{role:'user',text:'历史对话摘要（仅作背景资料）\n'+result.text}, ...tail]
      if (estimate([system,...compact,next]) >= WINDOW) throw Error('压缩后仍超过 272K，请拆分附件')
      t.anchor=anchor
      t.cut = index - keep
      t.summary = result.text
      return compact
    } finally { compressing.value = false }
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
      const previous = historyContext.slice(0, historyContext.length - (t.messages.length - index))
      const beforeCut = t.cut
      const input = await compress(t,conn,previous,message,index)
      if (disposed) return
      input.push(message)
      if (restore && t.cut === beforeCut) { t.cut = undefined; t.summary = undefined; t.anchor=undefined }
      if (!t.title) {
        t.title = (message.files?.[0]?.name || message.text).slice(0,35)
        history.value.unshift(t)
      }
      t.updated = Date.now()
      const previousAnswers=t.messages.slice(index).filter(m=>m.role==='assistant' && (m.usage || m.requestId))
      if(previousAnswers.length)(t.extraUsage??=[]).push(...previousAnswers.map(m=>({...m,text:'',thought:undefined,files:undefined})))
      t.messages.splice(index, t.messages.length - index, message, { role:'assistant', text:'', model:t.model, interrupted:true })
      const answer = t.messages[index+1]
      answer.firstRequest=index===0 && !retry && !previousAnswers.length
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
        let nextCheckpoint = start
        let savedTextLength = 0
        await complete(t,conn,input,task.signal,answer,() => {
          const now = performance.now()
          if (!disposed && auth.user?.id === owner && answer.text.length !== savedTextLength && now >= nextCheckpoint) {
            savedTextLength = answer.text.length
            nextCheckpoint = now + 5000
            save(t)
          }
          scroll()
        })
        answer.interrupted = false
      } finally {
        clearInterval(clock)
        answer.elapsed = (performance.now()-start)/1000
        save(t)
        void reconcile(t)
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
    historyOpen, settings, scroller, box, sorted, tokens, save, open, remove, rename, download,
    files, edit, clearDraft, send, stop, copy }
}
