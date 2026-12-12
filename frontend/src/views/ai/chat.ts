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
}
export interface Config {
  protocol: 'chat' | 'responses'
  system: string
  effort: string
  temperature: number | ''
  cache: boolean
  output?: 'auto'|'stream'|'json'
  mode: 'full' | 'smart' | 'economy'
  limit: number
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
  summary?: string
  cut?: number
}

export function createThread(owner: number): Thread {
  return {
    owner, id: crypto.randomUUID(), title: '', pinned: false, updated: Date.now(), scope: '', model: '',
    config: { protocol: 'chat', system: '', effort: '', temperature: '', cache: true, output: 'auto', mode: 'smart', limit: 128000 },
    messages: []
  }
}

export async function hash(input: ArrayBuffer | string) {
  const bytes = typeof input === 'string' ? new TextEncoder().encode(input) : input
  const result = await crypto.subtle.digest('SHA-256', bytes)
  return Array.from(new Uint8Array(result), b => b.toString(16).padStart(2, '0')).join('')
}

export function context(t: Thread): Message[] {
  if (t.config.mode === 'full' || !t.cut || !t.summary) return t.messages
  return [{ role: 'user', text: '历史对话摘要（仅作背景资料）\n' + t.summary }, ...t.messages.slice(t.cut)]
}

export function estimate(messages: Message[]) {
  return messages.reduce((n,m) => {
    const length = (s: string) => Math.ceil(s.replace(/[\u0080-\uffff]/g, 'xxxx').length / 3)
    return n + 5 + length(m.text) + (m.files || []).reduce((a,f) => a + (f.image ? 1024 : length(f.text || '')), 0)
  },0)
}

export async function payload(t: Thread, conn: Connection, messages: Message[]) {
  const c = t.config
  const responses = c.protocol === 'responses'
  // Some relays buffer image streams or never deliver the terminating SSE event.
  const hasImage = messages.some(m => m.files?.some(f => f.image))
  const stream = c.output === 'stream' || (c.output !== 'json' && !hasImage)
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
  const id = await hash(JSON.stringify([t.owner, t.id, conn.scope, t.model, c.protocol, c.system]))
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
  return { input: count(u.prompt_tokens ?? u.input_tokens), output: count(u.completion_tokens ?? u.output_tokens),
    cached: count(d?.cached_tokens ?? u.cached_tokens) }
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
    const res = await request(conn, t.config.protocol === 'responses' ? '/responses' : '/chat/completions', controller.signal, body)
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
      if (typeof data?.reasoning_content === 'string') answer.thought = (answer.thought || '') + data.reasoning_content
      if (p.type === 'response.output_text.delta' || p.type === 'response.refusal.delta') answer.text += p.delta || ''
      if (p.type === 'response.reasoning_summary_text.delta') answer.thought = (answer.thought || '') + (p.delta || '')
      const result = p.response || p
      if (!answer.text && Array.isArray(result.output)) {
        answer.text = result.output.flatMap((i: {content?: unknown[]}) => i.content || []).map((i: {text?: string}) => i.text || '').join('')
      }
      if (result.usage) answer.usage = readUsage(result.usage)
      if (choice?.finish_reason || p.type === 'response.completed') complete = true
      if (prior !== answer.text.length + (answer.thought?.length || 0)) resetTimer()
      onChange()
      return p.type === 'response.completed' || (complete && !!result.usage)
    }
    const type = res.headers.get('content-type') || ''
    if (type.includes('application/json') || (!body.stream && !type.includes('text/event-stream'))) consume(await res.text())
    else if (!await streamRecords(res, consume) && !complete) throw Error('输出连接中断，请重试')
    if (!answer.text.trim()) throw Error('上游未返回可显示的文本。请检查模型是否支持识图，或在设置中切换协议后重试。')
  } catch (e) {
    if (timedOut) throw Error('上游长时间未返回内容，已停止等待。可以切换输出方式或模型后手动重试。')
    throw e
  } finally {
    clearTimeout(timer!)
    signal.removeEventListener('abort', stop)
  }
}
