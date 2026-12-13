import { type Connection, request } from './gateway'
import { mediaRequest, type MediaOptions } from './mediaOptions'
import { streamRecords } from './chat'

type Progress = (id: string, text: string) => void
export interface ImageResult { url:string; ext:string; revised?:string }
interface ImageItem {
  url?:string; b64_json?:string; output_format?:string; revised_prompt?:string
}

function parseImage(item:ImageItem|string, o:MediaOptions, base:string): ImageResult {
  const value=typeof item==='string'?{url:item}:item
  const raw=value.url || ''
  const data=raw.match(/^data:image\/(png|jpeg|webp|gif|svg\+xml);base64,/i)
  const b64=value.b64_json || ''
  const detected=b64.startsWith('/9j/')?'jpeg':b64.startsWith('UklGR')?'webp':b64.startsWith('iVBOR')?'png':b64.startsWith('R0lG')?'gif':''
  const format=detected || data?.[1] || value.output_format || (o.kind==='grok'?'jpeg':o.format)
  const ext=format==='svg+xml'?'svg':format
  if (!['png','jpeg','jpg','webp','gif','svg'].includes(ext)) throw Error('暂不支持这种图片格式')
  const mime=ext==='svg'?'svg+xml':ext==='jpg'?'jpeg':ext
  const url=b64?'data:image/'+mime+';base64,'+b64:data?raw:mediaURL(raw,base)
  return {url,ext,revised:value.revised_prompt}
}
function wait(ms:number,signal:AbortSignal) {
  signal.throwIfAborted()
  return new Promise<void>((resolve,reject)=>{
    const cancel=()=>{clearTimeout(timer);reject(signal.reason)}
    const timer=setTimeout(()=>{signal.removeEventListener('abort',cancel);resolve()},ms)
    signal.addEventListener('abort',cancel,{once:true})
  })
}
function taskPath(id:string) {
  if (!/^[a-zA-Z0-9_-]{1,256}$/.test(id)) throw Error('任务编号格式异常')
  return encodeURIComponent(id)
}
function checkSize(body:object) {
  if (new Blob([JSON.stringify(body)]).size>48*1024*1024) throw Error('请求超过 48 MB，请压缩图片或减少素材数量')
}
function polling(o:MediaOptions) {
  if (!Number.isInteger(o.interval) || o.interval<2 || o.interval>60 || !Number.isInteger(o.timeout) || o.timeout<1 || o.timeout>60) throw Error('轮询间隔为 2–60 秒，最长等待为 1–60 分钟')
  return Date.now()+o.timeout*60000
}

export async function generateImages(o:MediaOptions,conn:Connection,signal:AbortSignal,
  progress:Progress,preview:(img:ImageResult)=>void,resumeId=''):Promise<ImageResult[]> {
  const req=mediaRequest(o)
  if (conn.site && o.delivery==='deferred') throw Error('本站未开放 xAI 异步查询')
  checkSize(req.body)
  const end=polling(o)
  const parse=(item:ImageItem|string)=>parseImage(item,o,conn.base)
  let id=resumeId
  for (;;) {
    const response=id ? await request(conn,'/images/'+taskPath(id),signal) : await request(conn,req.path,signal,req.body)
    if (response.headers.get('content-type')?.includes('text/event-stream')) {
      const results:ImageResult[]=[]
      await streamRecords(response,line=>{
        const event=JSON.parse(line)
        if (event.error || event.type==='error') throw Error('图片生成流中断，请检查模型参数')
        if (event.type?.includes('partial') || event.partial_image_index!=null) {
          if (event.b64_json || event.url) preview(parse(event))
          progress('', '正在细化图片…')
        } else if (event.b64_json || event.url) results.push(parse(event))
        else if (Array.isArray(event.data)) results.push(...event.data.map(parse))
        return results.length>=o.count
      })
      if (!results.length) throw Error('上游没有返回最终图片')
      return results
    }
    const data=await response.json()
    if (data.error || ['failed','expired','cancelled','canceled'].includes(data.status)) throw Error('生图任务失败，请检查模型与参数')
    const items=data.data || data.images || data.response?.data || data.result?.data
    if (Array.isArray(items) && items.length) return items.map(parse)
    if (data.b64_json || data.url) return [parse(data)]
    if (!id && data.request_id) id=taskPath(data.request_id)
    if (!id || o.delivery!=='deferred') throw Error('上游没有返回图片，请检查协议或模型')
    progress(id,'等待异步图片任务完成…')
    if (Date.now()>=end) throw Error('等待超时，可继续查询原任务')
    await wait(o.interval*1000,signal)
  }
}

export function mediaURL(raw: string, base: string) {
  if (!raw || typeof raw !== 'string') throw Error('结果中没有媒体地址')
  const url = new URL(raw,base + '/')
  if ((url.protocol !== 'https:' && !(url.protocol==='http:' && url.origin === location.origin)) || url.username || url.password) throw Error('不支持的媒体地址')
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
  progress: (id: string, text: string) => void, resumeId = '', capture?:(video:Blob)=>void): Promise<string> {
  const req = mediaRequest(o)
  checkSize(req.body)
  const end=polling(o)
  const load = async (path: string, body?: object) => {
    const response = await request(conn,path,signal,body)
    return response.json()
  }
  if (o.kind !== 'video') throw Error('请选择视频模型')
  let job = resumeId ? jobInfo({id:resumeId}) : jobInfo(await load(req.path,req.body))
  const id = job.id
  if (id && !/^[a-zA-Z0-9_-]{1,256}$/.test(id)) throw Error('视频任务编号格式异常')
  const path = '/videos/' + id
  for (let i = 0; Date.now() < end; i++) {
    if (job.url || job.done) {
      const url = job.url && mediaURL(job.url,conn.base)
      if (url && (!id || ![conn.base+path+'/content',conn.base+'/videos/generations/'+id+'/content'].includes(url))) return url
      if (!id) throw Error('未返回视频地址')
      progress(id,'正在读取视频')
      const video = await (await request(conn,path+'/content',signal)).blob()
      if (!video.size || !/^(video\/|application\/octet-stream)/i.test(video.type)) throw Error('视频内容无效')
      const blob=new Blob([video],{type:video.type.startsWith('video/') ? video.type : 'video/mp4'})
      capture?.(blob)
      return URL.createObjectURL(blob)
    }
    if (!id) throw Error('未返回视频地址或任务编号，请核对接口格式')
    progress(id,'正在生成视频 · 第 ' + (i+1) + ' 次查询')
    if (!resumeId || i) await wait(o.interval*1000,signal)
    signal.throwIfAborted()
    job = jobInfo(await load(path))
  }
  throw Error('等待超时，可继续查询原任务')
}
