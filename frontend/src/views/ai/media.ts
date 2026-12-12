import { type Connection, request } from './gateway'

export type Protocol = 'grok2api' | 'xai' | 'legacy'
export type Kind = 'gpt' | 'grok' | 'video'
export interface MediaOptions {
  model: string
  kind: Kind
  protocol: Protocol
  prompt: string
  aspect: string
  duration: number
}

export function mediaRequest(o: MediaOptions) {
  const common = { model:o.model.trim(), prompt:o.prompt.trim() }
  const size = o.aspect === '1:1' ? '1024x1024' : o.aspect === '16:9' ? '1536x1024' : '1024x1536'
  if (o.kind !== 'video') {
    const shape = o.kind === 'gpt' || o.protocol === 'grok2api' ? {size} : {aspect_ratio:o.aspect}
    return { path:'/images/generations', body:{...common, n:1, ...shape} }
  }
  if (o.protocol === 'legacy') {
    return { path:'/chat/completions', body:{
      model:common.model, stream:false, messages:[{ role:'user',content:common.prompt }],
      video_config:{aspect_ratio:o.aspect,video_length:o.duration,resolution_name:'480p',preset:'normal'}
    }}
  }
  return o.protocol === 'xai'
    ? { path:'/videos/generations', body:{...common, duration:o.duration, aspect_ratio:o.aspect} }
    : { path:'/videos', body:{...common, seconds:String(o.duration), size:o.aspect === '9:16' ? '720x1280' : '1280x720'} }
}

export function mediaURL(raw: string, base: string) {
  if (!raw || typeof raw !== 'string') throw Error('结果中没有媒体地址')
  const url = new URL(raw,base + '/')
  if ((url.protocol !== 'https:' && url.origin !== location.origin) || url.username || url.password) throw Error('不支持的媒体地址')
  return url.href
}

export function jobInfo(p: Record<string,any>) {
  const d = p.data && !Array.isArray(p.data) ? p.data : p
  const status = String(d.status || d.state || p.status || '').toLowerCase()
  if (d.error || p.error || /^(failed|error|cancelled|canceled|expired|rejected|blocked)$/.test(status)) {
    throw Error('视频任务失败，请检查提示词、模型及渠道权限')
  }
  const id = String(d.request_id || d.task_id || d.id || d.video?.id || p.request_id || '')
  const text = String(p.choices?.[0]?.message?.content || '')
  const url = d.video?.url || d.video_url || d.url || d.output?.url || d.result?.url ||
    d.data?.[0]?.url || text.match(/https?:\/\/[^\s<>"')]+/)?.[0] || ''
  return { id, status, url, done:/^(completed|success|succeeded|done|finished)$/.test(status) }
}

export async function generate(o: MediaOptions, conn: Connection, signal: AbortSignal,
  progress: (id: string, text: string) => void, resumeId = ''): Promise<string> {
  const req = mediaRequest(o)
  const load = async (path: string, body?: object) => {
    const response = await request(conn,path,signal,body)
    return response.json()
  }
  if (o.kind !== 'video') {
    const result = await load(req.path,req.body)
    const item = result.data?.[0] || result.images?.[0] || result
    if (item.b64_json) return 'data:image/png;base64,' + item.b64_json
    if (/^data:image\/(png|jpeg|webp);base64,/.test(item.url)) return item.url
    return mediaURL(item.url,conn.base)
  }
  let job = resumeId ? jobInfo({id:resumeId}) : jobInfo(await load(req.path,req.body))
  const id = job.id
  if (id && !/^[a-zA-Z0-9_-]{1,256}$/.test(id)) throw Error('视频任务编号格式异常')
  const path = '/videos/' + id
  for (let i = 0; i <= 180; i++) {
    if (job.url || job.done) {
      const url = job.url && mediaURL(job.url,conn.base)
      if (url && (!id || ![conn.base+path+'/content',conn.base+'/videos/generations/'+id+'/content'].includes(url))) return url
      if (!id) throw Error('未返回视频地址')
      progress(id,'正在读取视频')
      const video = await (await request(conn,path+'/content',signal)).blob()
      if (!video.size || !/^(video\/|application\/octet-stream)/i.test(video.type)) throw Error('视频内容无效')
      return URL.createObjectURL(new Blob([video],{type:video.type.startsWith('video/') ? video.type : 'video/mp4'}))
    }
    if (!id) throw Error('未返回视频地址或任务编号，请核对接口格式')
    progress(id,'正在生成视频 · 第 ' + (i+1) + ' 次查询')
    if (!resumeId || i) await new Promise<void>((resolve,reject) => {
      const cancel = () => { clearTimeout(timer); reject(signal.reason) }
      const timer = setTimeout(() => { signal.removeEventListener('abort',cancel); resolve() },4000)
      signal.addEventListener('abort',cancel,{once:true})
    })
    signal.throwIfAborted()
    job = jobInfo(await load(path))
  }
  throw Error('等待超时，可继续查询原任务')
}
