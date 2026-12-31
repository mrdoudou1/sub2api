// @vitest-environment node
import { describe, expect, it, vi } from 'vitest'
vi.mock('@/api/keys', () => ({}))
vi.mock('@/stores/auth', () => ({}))
import { cacheTotals,cacheLabel,complete, payload, context, createThread, readUsage, streamRecords, type Message } from './chat'
import { relayBase } from './gateway'

const c = { base: 'https://relay.example/v1', key: 'demo', site: false, scope: 'test' }
describe('chat', () => {
  it('handles split counters without double counting or rates above 100%',()=>{
    expect(readUsage({input_tokens:100,cache_read_input_tokens:700,cache_creation_input_tokens:200})).toMatchObject({input:1000,cached:700})
    expect(readUsage({prompt_cache_miss_tokens:300,prompt_cache_hit_tokens:700})).toMatchObject({input:1000,cached:700})
    expect(readUsage({prompt_tokens:1000,cache_read_input_tokens:700})).toMatchObject({input:1000,cached:700})
    const t=createThread(1)
    const m:Message={role:'assistant',text:'',usage:{input:20,cached:250}}
    expect(cacheLabel(m)).not.toContain('%')
    t.messages=[m,{...m,usage:{cached:100}},{...m,usage:{input:1000,cached:700}}]
    expect(cacheTotals(t)).toMatchObject({rate:'70.0%',hit:1050})
  })
  it('separates cache states and weights totals by tokens, including paid summaries',()=>{
    const t=createThread(3)
    const m:Message={role:'assistant',text:'',firstRequest:true,usage:{input:120,cached:0},billing:{actual:1,saved:0}}
    expect(cacheLabel(m)).toContain('首次请求')
    expect(cacheLabel({...m,firstRequest:false})).toContain('未命中')
    expect(cacheLabel({...m,usage:undefined})).toContain('未返回')
    t.messages=[m,{...m,usage:{input:2000},billing:undefined}]
    t.extraUsage=[{...m,usage:{input:880,cached:500},billing:{actual:1,saved:.3}}]
    expect(cacheTotals(t)).toEqual({saved:.3,known:2,unknown:1,rate:'50.0%',hit:500})
  })
  it('preserves the attachment prefix and routing header across compaction',async()=>{
    const t=createThread(2)
    t.model='grok-4'
    t.messages=[{role:'user',text:'hello',files:[{name:'a',hash:'1',text:'data'}]},{role:'assistant',text:'ok'},{role:'user',text:'old'},{role:'assistant',text:'old'}]
    const conn={...c,site:true,base:'https://example.org/v1'}
    vi.stubGlobal('location',{origin:'https://example.org'})
    const mock=vi.fn().mockImplementation(()=>Promise.resolve(Response.json({output_text:'ok'})))
    vi.stubGlobal('fetch',mock)
    try{
      const run=()=>complete(t,conn,context(t),new AbortController().signal,{role:'assistant',text:''},()=>{})
      await run()
      t.anchor=2;t.cut=4;t.summary='summary'
      await run()
      const [a,b]=mock.mock.calls.map(call=>call[1])
      expect(a.headers.session_id).toBeTruthy()
      expect(a.headers.session_id).toBe(b.headers.session_id)
      expect(JSON.parse(a.body).input.slice(0,2)).toEqual(JSON.parse(b.body).input.slice(0,2))
      expect(JSON.parse(b.body).input).toHaveLength(3)
    }finally{vi.unstubAllGlobals()}
  })
  it('keeps the first turn stable and avoids duplicating attachments', async () => {
    const t = createThread(7)
    expect(t.config.protocol).toBe('responses')
    t.config.protocol = 'chat'
    t.model = 'gpt'
    t.config.system = 'System'
    const files = [{hash:'a',name:'test',text:'only once'},{hash:'b',name:'photo',image:'data:image/png;base64,abc'}]
    const input: Message[] = [{role:'user',text:'first',files}]
    const a = await payload(t,c,input)
    const b = await payload(t,c,[...input,{role:'assistant',text:'answer'},{role:'user',text:'again',files}])
    expect(a.stream).toBe(true)
    expect(a.stream_options?.include_usage).toBe(true)
    expect(b.prompt_cache_key).toEqual(a.prompt_cache_key)
    expect(b.messages?.slice(0,2)).toEqual(a.messages)
    expect(b.messages?.[3].content).toEqual('again')
    expect(JSON.stringify(b)).not.toContain(c.key)
    expect((await payload(t,{...c,scope:'other'}, input)).prompt_cache_key).not.toBe(a.prompt_cache_key)
    t.config.protocol = 'responses'
    expect((await payload(t,c,input)).prompt_cache_key).toEqual(a.prompt_cache_key)
    t.model = 'other'
    expect((await payload(t,c,input)).prompt_cache_key).not.toBe(a.prompt_cache_key)
    t.config.protocol = 'responses'
    t.config.cache = false
    const r = await payload(t,c,input)
    expect(r.stream).toBe(true)
    expect(r.input?.[1].content).toContainEqual({type:'input_image',image_url:files[1].image})
    expect(r.prompt_cache_key).toBeUndefined()
  })
  it('can restore original history after compression', () => {
    const t = createThread(1)
    t.messages = [{role:'user',text:'original'},{role:'assistant',text:'answer'},{role:'user',text:'next'}]
    t.summary = 'summary'
    t.cut = 2
    expect(context(t)).toHaveLength(2)
    t.cut = undefined
    expect(context(t)).toHaveLength(3)
  })
  it('returns a full reply for an image plus text, including array content', async () => {
    const t = createThread(1)
    expect(t.config.protocol).toBe('responses')
    t.config.protocol = 'chat'
    t.model = 'gpt'
    t.config.effort = 'high'
    const input: Message[] = [{ role:'user', text:'Describe', files:[{name:'test.png',hash:'img',image:'data:image/png;base64,AA=='}] }]
    const mock = vi.fn().mockResolvedValue(Response.json({ choices:[{ message:{ content:[{type:'text',text:'visible'}] } }] }))
    vi.stubGlobal('fetch',mock)
    try {
      const result: Message = {role:'assistant',text:''}
      await complete(t,c,input,new AbortController().signal,result,()=>{})
      expect(result.text).toBe('visible')
      const data = JSON.parse(mock.mock.calls[0][1].body)
      expect(data).toMatchObject({stream:true, reasoning_effort:'high'})
      expect(data.messages[0].content.map((x:{type:string})=>x.type)).toEqual(['text','image_url'])
      t.config.protocol='responses'
      expect((await payload(t,c,input)).stream).toBe(true)
    } finally { vi.unstubAllGlobals() }
  })
  it('displays a Responses refusal delivered only in the final snapshot', async () => {
    const response = { output: [{ type: 'message', content: [{ type: 'refusal', refusal: '无法处理这个请求' }] }],
      usage: { input_tokens: 123, input_tokens_details: { cached_tokens: 0 } } }
    const event = { type: 'response.completed', response }
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response('data: ' + JSON.stringify(event) + '\n\n', {
      headers: { 'Content-Type': 'text/event-stream' }
    })))
    try {
      const answer: Message = { role: 'assistant', text: '' }
      await complete(createThread(1), c, [{ role: 'user', text: 'hello' }], new AbortController().signal, answer, () => {})
      expect(answer.text).toBe('无法处理这个请求')
      expect(answer.usage).toMatchObject({ input: 123, cached: 0 })
    } finally { vi.unstubAllGlobals() }
  })
  it('ends a stalled response and never retries a paid request automatically', async () => {
    vi.useFakeTimers()
    const mock = vi.fn((_url,init)=>new Promise((_,reject)=>init.signal.addEventListener('abort',()=>reject(Error('abort')))))
    vi.stubGlobal('fetch',mock)
    try {
      const task = complete(createThread(1),c,[{role:'user',text:'hello'}],new AbortController().signal,{role:'assistant',text:''},()=>{})
      const rejected = expect(task).rejects.toThrow('长时间未返回')
      await vi.waitFor(()=>expect(mock).toHaveBeenCalledTimes(1))
      await vi.advanceTimersByTimeAsync(121000)
      await rejected
      expect(mock).toHaveBeenCalledTimes(1)
    } finally { vi.unstubAllGlobals(); vi.useRealTimers() }
  })
  it('does not infer missing usage', () => {
    expect(readUsage({prompt_tokens:10}).cached).toBeUndefined()
    expect(readUsage({input_tokens:5000,input_tokens_details:{cached_tokens:0}}).cached).toBe(0)
    expect(readUsage({prompt_tokens:5000,prompt_tokens_details:{cached_tokens:2048}}).cached).toBe(2048)
  })
  it('handles fragmented SSE, comments and non-ASCII data', async () => {
    const data = new TextEncoder().encode(': ping\r\n\r\ndata: 你好\r\n\r\ndata: [DONE]\n\n')
    const stream = new ReadableStream({start(controller) {
      for (const byte of data) controller.enqueue(Uint8Array.of(byte))
      controller.close()
    }})
    const records:string[]=[]
    expect(await streamRecords(new Response(stream), s => records.push(s))).toBe(true)
    expect(records).toEqual(['你好'])
  })
  it('normalizes HTTPS bases and rejects URL credentials', () => {
    expect(relayBase('https://host.example/v1/chat/completions')).toBe('https://host.example/v1')
    expect(relayBase('https://host.example')).toBe('https://host.example/v1')
    for (const bad of ['http://example.com','https://user@host','https://example.com?key=x','javascript:foo']) {
      expect(() => relayBase(bad)).toThrow()
    }
  })
})
