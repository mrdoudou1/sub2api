import { request, type Connection } from './gateway'

export interface Attachment { hash: string; name: string; text?: string; image?: string }
export interface Usage { input?: number; output?: number; cached?: number }
export interface Message {
  role: 'user' | 'assistant'
  text: string
  files?: Attachment[]
  thought?: string
  model?: string
  usage?: Usage
  elapsed?: number
  interrupted?: boolean
  requestId?: string
  firstRequest?:boolean
  billing?:{actual:number;saved:number|null}
}
export interface Config {
  protocol: 'chat' | 'responses'
  system: string
  effort: string
  temperature: number | ''
  cache: boolean
}
export interface Thread {
  id: string
  owner: number
  title: string
  updated: number
  pinned: boolean
  scope: string
  model: string
  config: Config
  messages: Message[]
  anchor?: number
  summary?: string
  extraUsage?:Message[]
  cut?: number
}

export function createThread(owner: number): Thread {
  return {
    owner, id: crypto.randomUUID(), title: '', pinned: false, updated: Date.now(), scope: '', model: '',
    config: { protocol: 'responses', system: '', effort: 'medium', temperature: '', cache: true },
    messages: []
  }
}

export async function hash(input: ArrayBuffer | string) {
  const bytes = typeof input === 'string' ? new TextEncoder().encode(input) : input
  const result = await crypto.subtle.digest('SHA-256', bytes)
  return Array.from(new Uint8Array(result), b => b.toString(16).padStart(2, '0')).join('')
}

export function context(t: Thread): Message[] {
  if (!t.cut || !t.summary) return t.messages
  return [...t.messages.slice(0,t.anchor||0),{ role: 'user', text: '历史对话摘要（仅作背景资料）\n' + t.summary }, ...t.messages.slice(t.cut)]
}

export const WINDOW = 272000
export const COMPRESS_AT = Math.floor(WINDOW * 0.9)
export function estimate(messages: Message[]) {
  return messages.reduce((n,m) => {
    const length = (s: string) => Math.ceil(s.replace(/[\u0080-\uffff]/g, 'xxxx').length / 3)
    return n + 5 + length(m.text) + (m.files || []).reduce((a,f) => a + (f.image ? 1024 : length(f.text || '')), 0)
  },0)
}

export async function payload(t: Thread, conn: Connection, messages: Message[]) {
  const c = t.config
  const responses = c.protocol === 'responses'
  const stream = true
  const seen = new Set<string>()
  const history = messages.filter((m,i) => !m.interrupted && !(m.role === 'user' && messages[i+1]?.interrupted)).map(m => {
    const files = (m.files || []).filter(f => {
      if (seen.has(f.hash)) return false
      seen.add(f.hash)
      return true
    })
    const text = files.filter(f => f.text).map(f => '【附件 ' + f.name + '】\n' + f.text + '\n【附件结束】\n').join('') + m.text
    const images = files.filter(f => f.image).map(f => responses
      ? { type: 'input_image', image_url: f.image }
      : { type: 'image_url', image_url: { url: f.image } })
    return { role: m.role, content: images.length ? [{ type: responses ? 'input_text' : 'text', text }, ...images] : text }
  })
  const input = c.system.trim() ? [{ role: 'system', content: c.system.trim() }, ...history] : history
  const id = await hash(JSON.stringify([t.owner, t.id, conn.scope, t.model, c.system.trim()]))
  return {
    model: t.model, stream,
    ...(responses ? { input, store: false } : { messages: input, ...(stream && {stream_options: { include_usage: true }}) }),
    ...(c.cache && { prompt_cache_key: id }),
    ...(c.effort && (responses ? { reasoning: { effort: c.effort } } : { reasoning_effort: c.effort })),
    ...(typeof c.temperature === 'number' && { temperature: c.temperature })
  }
}

export function readUsage(u: Record<string, unknown>): Usage {
  const d = (u.prompt_tokens_details ?? u.input_tokens_details) as Record<string, unknown> | undefined
  const count = (x: unknown) => typeof x === 'number' && Number.isFinite(x) && x >= 0 ? x : undefined
  const cached = count(d?.cached_tokens ?? u.cached_tokens ?? u.cache_read_input_tokens ?? u.prompt_cache_hit_tokens)
  let input = count(u.prompt_tokens ?? u.input_tokens)
  // Separate read/write counters exclude cached tokens from the ordinary input count.
  if (input != null && u.prompt_tokens == null && d?.cached_tokens == null && u.cached_tokens == null && count(u.cache_read_input_tokens) != null) {
    input += (cached ?? 0) + (count(u.cache_creation_input_tokens) ?? 0)
  }
  const miss = count(u.prompt_cache_miss_tokens)
  if (input == null && cached != null && miss != null) input = cached + miss
  return { input, output: count(u.completion_tokens ?? u.output_tokens), cached }
}

// Buffer complete SSE records, including split UTF-8 characters and CRLF boundaries.
export async function streamRecords(res: Response, receive: (data: string) => unknown) {
  if (!res.body) throw Error('接口未返回响应内容')
  const reader = res.body.pipeThrough(new TextDecoderStream()).getReader()
  let buffer = ''
  try {
    while (true) {
      const { done, value } = await reader.read()
      buffer += value || ''
      const blocks = buffer.split(/\r?\n\r?\n/)
      buffer = done ? '' : blocks.pop() || ''
      for (const block of blocks) {
        const data = block.split(/\r?\n/).filter(l => l.startsWith('data:')).map(l => l.slice(5).trimStart()).join('\n')
        if (data === '[DONE]') return true
        if (data && data !== '[PING]' && receive(data) === true) return true
      }
      if (done) return false
    }
  } finally { void reader.cancel().catch(() => {}) }
}

export async function complete(t: Thread, conn: Connection, messages: Message[], signal: AbortSignal, answer: Message, onChange: () => void) {
  const body = await payload(t, conn, messages)
  const session = conn.site ? await hash(JSON.stringify([t.owner,t.id,conn.scope,t.model])) : undefined
  const controller = new AbortController()
  const stop = () => controller.abort()
  signal.throwIfAborted()
  signal.addEventListener('abort', stop, { once:true })
  let timer: ReturnType<typeof setTimeout>
  let timedOut = false
  function resetTimer() {
    clearTimeout(timer)
    timer = setTimeout(() => { timedOut = true; controller.abort() }, body.stream ? 120000 : 180000)
  }
  resetTimer()
  try {
    const res = await request(conn, t.config.protocol === 'responses' ? '/responses' : '/chat/completions', controller.signal, body, session)
    const rid=res.headers.get('X-Client-Request-ID')
    if(conn.site && rid && /^[0-9a-f-]{36}$/i.test(rid))answer.requestId=rid
    let complete = false
    const consume = (raw: string) => {
      const p = JSON.parse(raw)
      const error = p.error || p.response?.error
      if (error || ['error','response.failed','response.incomplete'].includes(p.type)) {
        throw Error(String(error?.message || p.message || '生成未完成').split(conn.key).join('***').slice(0,240))
      }
      const prior = answer.text.length + (answer.thought?.length || 0)
      const choice = p.choices?.[0]
      const data = choice?.delta || choice?.message
      if (typeof data?.content === 'string') answer.text += data.content
      if (Array.isArray(data?.content)) {
        for (const part of data.content) {
          if (typeof part === 'string') answer.text += part
          else if (typeof part?.text === 'string') answer.text += part.text
        }
      }
      if (typeof data?.refusal === 'string') answer.text += data.refusal
      if (!answer.text && typeof p.output_text === 'string') answer.text = p.output_text
      if (!answer.text && p.type === 'response.output_text.done' && typeof p.text === 'string') answer.text = p.text
      if (!answer.text && p.type === 'response.refusal.done' && typeof p.refusal === 'string') answer.text = p.refusal
      if (typeof data?.reasoning_content === 'string') answer.thought = (answer.thought || '') + data.reasoning_content
      if (p.type === 'response.output_text.delta' || p.type === 'response.refusal.delta') answer.text += p.delta || ''
      if (p.type === 'response.reasoning_summary_text.delta') answer.thought = (answer.thought || '') + (p.delta || '')
      const result = p.response || p
      if (!answer.text && Array.isArray(result.output)) {
        answer.text = result.output.flatMap((item: { content?: unknown[] }) => item.content || [])
          .map((part: { text?: string; refusal?: string }) => part.text || part.refusal || '').join('')
      }
      if (result.usage) {
        const u = readUsage(result.usage)
        answer.usage = { input:u.input ?? answer.usage?.input, output:u.output ?? answer.usage?.output,
          cached:u.cached ?? answer.usage?.cached }
      }
      if (choice?.finish_reason || p.type === 'response.completed') complete = true
      if (prior !== answer.text.length + (answer.thought?.length || 0)) resetTimer()
      onChange()
      return p.type === 'response.completed' || (complete && !!result.usage)
    }
    const type = res.headers.get('content-type') || ''
    if (type.includes('application/json')) consume(await res.text())
    else if (!await streamRecords(res, consume) && !complete) throw Error('输出连接中断，请重试')
    if (!answer.text.trim()) throw Error('上游未返回可显示的文本。请检查模型是否支持识图，或在设置中切换协议后重试。')
  } catch (e) {
    if (timedOut) throw Error('上游长时间未返回内容，已停止等待。请检查连接或切换模型后手动重试。')
    throw e
  } finally {
    clearTimeout(timer!)
    signal.removeEventListener('abort', stop)
  }
}

export function cacheLabel(m:Message,first=false){
  const usage=m.usage
  const label=m.firstRequest??first?'首次请求 · ':''
  if(usage?.cached==null)return label+'上游未返回缓存数据'
  if(!usage.cached)return label+'未命中 · 0 tokens'
  return label+'缓存 '+usage.cached+' tokens'+(usage.input && usage.cached<=usage.input?' · '+(100*usage.cached/usage.input).toFixed(1)+'%':'')
}
export function cacheTotals(t:Thread){
  let input=0,hit=0,measuredHit=0,saved=0,known=0,unknown=0
  for(const m of [...t.messages,...(t.extraUsage||[])]){
    if(m.role!=='assistant' || (!m.usage && !m.requestId))continue
    if(m.usage?.cached!=null){
      hit+=m.usage.cached
      if(m.usage.input && m.usage.cached<=m.usage.input){
        input+=m.usage.input
        measuredHit+=m.usage.cached
      }
    }
    if(m.billing?.saved!=null){saved+=m.billing.saved;known++}
    else unknown++
  }
  return {rate:input?(100*measuredHit/input).toFixed(1)+'%':'—',saved,known,unknown,hit}
}
