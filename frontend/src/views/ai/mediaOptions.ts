export type Protocol = 'xai' | 'grok2api' | 'compat' | 'legacy'
export type Kind = 'gpt' | 'grok' | 'video'
export type VideoMode = 'generate' | 'edit' | 'extend'
export type ImageFormat = 'png' | 'jpeg' | 'webp' | 'gif' | 'svg'
export interface MediaOptions {
  kind: Kind
  model: string
  prompt: string
  protocol: Protocol
  aspect: string
  size: string
  width: number
  height: number
  count: number
  quality: string
  resolution: string
  response: string
  format: ImageFormat
  background: string
  compression: number
  moderation: string
  complexity: string
  fidelity: string
  delivery: 'sync' | 'stream' | 'deferred'
  partial: number
  frames: number
  delay: number
  svgModel: string
  svgEffort: string
  safetyId: string
  images: string[]
  overlay: string[]
  overlayType: 'mask' | 'markup'
  mode: VideoMode
  duration: number
  audio: string
  voices: string
  first: string[]
  last: string[]
  keyframes: {images: string[]; time: number}[]
  localVideo?:boolean
  videoUrl: string
  preset: string
  interval: number
  timeout: number
}
export const ratios = ['1:1','16:9','9:16','4:3','3:4','3:2','2:3']
export const wide = ['21:9','5:2']
export const extra = ['2:1','1:2','19.5:9','9:19.5','20:9','9:20']
export const sizes = ['1024x1024','1536x1024','1024x1536','auto']
export function sizeLabel(size:string) {
  if(size==='auto')return '自动'
  if(!/^[0-9]+x[0-9]+$/.test(size))return size
  const [w,h]=size.split('x').map(Number)
  const gcd=(a:number,b:number):number=>b?gcd(b,a%b):a
  const g=gcd(w,h)
  const tier=Math.max(w,h)>=3840?'4K':Math.max(w,h)>=2048?'2K':'1K'
  return [tier,w/g+':'+h/g,w+' × '+h].join(' · ')
}
export const largeSizes = ['1536x864','864x1536','2048x2048','2560x1440','1440x2560','3840x2160','2160x3840']
export const isV15 = (o: MediaOptions) => /video-1\.5/i.test(o.model)
export const advancedVideo = (o: MediaOptions) => isV15(o) && !/lite/i.test(o.model)
export const hasRefs = (o: MediaOptions) => !!(o.images.length || o.voices.trim() || o.last.length || o.keyframes.length)
export const isGPT2 = (o: MediaOptions) => /gpt-image-2/i.test(o.model)
export const hasAdvancedQuality = (o: MediaOptions) => /gpt-image-2\.[56]/i.test(o.model)
export const voices = (s: string) => s.split(/[\s,，]+/).filter(Boolean)
export const isClassic = (o: MediaOptions) => o.protocol==='legacy' || o.protocol==='compat'
export function defaults(kind:Kind, protocol:Protocol = 'xai'): MediaOptions {
  return {
    kind, model: {gpt:'gpt-image-2',grok:'grok-imagine-image',video:'grok-imagine-video'}[kind],
    prompt:'', protocol, aspect:kind==='video'?'16:9':'1:1', size:'1024x1024', width:1536, height:1024,
    count:1,quality:'', resolution:kind==='video'?'720p':'1k',response:'',format:'png',
    background:'',compression:100,moderation:'',complexity:'',fidelity:'',
    delivery:'sync',partial:1,frames:9,delay:200,svgModel:'',svgEffort:'',safetyId:'',
    images:[],overlay:[],overlayType:'mask',mode:'generate',duration:6,audio:'',voices:'',
    first:[],last:[],keyframes:[],videoUrl:'',preset:'normal',interval:4,timeout:12
  }
}

function integer(v: number, min: number, max: number, name: string) {
  if (!Number.isInteger(v) || v<min || v>max) throw Error(name+'需为 '+min+'–'+max+' 的整数')
  return v
}
function source(url: string) {
  if (!url || !(/^data:image\/(?:jpeg|png|webp);base64,/i.test(url) || validURL(url))) throw Error('请使用 HTTPS 图片或上传 PNG、JPEG、WebP')
  return url
}
export function validURL(v:string) {
  try {
    const u=new URL(v)
    return u.protocol==='https:' && !u.username && !u.password
  } catch { return false }
}
function image(url:string) { return {type:'image_url',url:source(url)} }
function gptSize(o:MediaOptions) {
  if (o.size==='custom') {
    const {width:w,height:h}=o
    if (![w,h].every(n=>Number.isInteger(n)&&n>=16&&n<=3840&&n%16===0) ||
      w*h>3840*2160 || Math.max(w,h)>3*Math.min(w,h)) throw Error('宽高须为 16 的倍数，长边不超过 3840，比例不超过 3:1，总像素不超过 3840 × 2160')
    return w+'x'+h
  }
  return o.size
}
function imageRequest(o:MediaOptions, common: {model:string;prompt:string}) {
  const edit=o.images.length>0
  const gpt=o.kind==='gpt'
  const n=integer(o.count,1,10,'图片张数')
  const path=edit?'/images/edits':'/images/generations'
  const body:Record<string,unknown>={...common,n}
  if (edit) {
    integer(o.images.length,1,gpt?16:o.protocol==='grok2api'?8:5,'参考图数量')
    if (gpt) body.images=o.images.map(url=>({image_url:source(url)}))
    else if (o.images.length===1) body.image=image(o.images[0])
    else body.images=o.images.map(image)
  }
  if (o.kind==='grok' && /image-edit/i.test(o.model) && !edit) throw Error('编辑模型需要至少一张参考图')
  if (o.delivery==='stream') {
    if (n!==1 || (!gpt && o.protocol!=='grok2api')) throw Error('当前协议或数量不支持渐进预览')
    body.stream=true
    body.partial_images=integer(o.partial,0,3,'预览张数')
  }
  if (o.quality) body.quality=o.quality
  if (!gpt) {
    if (o.protocol==='compat') body.size=o.size
    else {
      if (o.aspect!=='auto') body.aspect_ratio=o.aspect
      if (o.resolution) body.resolution=o.resolution
    }
    if (o.response) body.response_format=o.response
    if (o.delivery==='deferred') {
      if (o.response==='b64_json' || o.protocol!=='xai') throw Error('异步任务仅支持 xAI 的 URL 结果')
      body.deferred=true
    }
    return {path,body}
  }
  if (o.background==='transparent' && !['png','webp'].includes(o.format)) throw Error('透明背景请使用 PNG 或 WebP')
  if (o.format==='gif' || o.format==='svg') {
    if (o.delivery!=='sync' || n!==1) throw Error('GIF 和 SVG 请选择单张、普通生成')
    if (o.format==='gif') {
      body.frame_count=integer(o.frames,2,16,'帧数')
      body.frame_duration_ms=integer(o.delay,10,655350,'每帧时长')
    } else if (o.svgModel.trim()) {
      body.svg={model:o.svgModel.trim(),...(o.svgEffort && {reasoning:{effort:o.svgEffort}})}
    }
  }
  body.size=gptSize(o)
  body.output_format=o.format
  if (o.background) body.background=o.background
  if (o.moderation) body.moderation=o.moderation
  if (o.complexity) body.complexity=o.complexity
  if (o.format==='jpeg' || o.format==='webp') body.output_compression=integer(o.compression,0,100,'压缩质量')
  if (o.safetyId.trim()) body.safety_identifier=o.safetyId.trim()
  if (edit && !isGPT2(o) && o.fidelity) body.input_fidelity=o.fidelity
  if (edit && o.overlay.length) {
    if (o.format==='gif') throw Error('GIF 不能使用蒙版或标注')
    if (!o.overlay[0].startsWith('data:image/png;')) throw Error('蒙版或标注须上传 PNG 文件')
    body[o.overlayType]={image_url:o.overlay[0]}
  }
  return {path,body}
}

export function mediaRequest(o: MediaOptions): {path:string; body: Record<string,unknown>} {
  const common={model:o.model.trim(),prompt:o.prompt.trim()}
  if (!common.model) throw Error('请选择模型')
  if (o.kind==='gpt' && common.prompt.length>32000) throw Error('提示词不能超过 32000 个字符')
  if (!common.prompt && !(o.kind==='video' && o.mode==='generate' && !isClassic(o) &&
    (o.first.length || o.images.length || o.last.length || o.keyframes.length))) throw Error('请输入提示词')
  if (o.kind!=='video') return imageRequest(o,common)
  const duration=o.mode==='edit'?undefined:integer(o.duration,o.mode==='extend'?2:1,
    o.mode==='extend'||(!isV15(o)&&o.images.length>0)?10:15,'视频时长')
  if (o.mode!=='generate') {
    if (o.protocol==='grok2api' && isV15(o)) throw Error('Grok2API 编辑和延长请使用 grok-imagine-video 模型')
    if (!o.localVideo && !validURL(o.videoUrl)) throw Error('请提供 HTTPS 源视频地址')
    return {path:o.mode==='edit'?'/videos/edits':'/videos/extensions',
      body:{...common,video:{url:o.videoUrl},...(duration && {duration})}}
  }
  const first=o.first[0]
  if (o.protocol==='grok2api' && hasRefs(o) && !common.prompt) throw Error('参考图或音色视频需要提示词')
  const videoImage=(url:string)=>o.protocol==='grok2api'?{url:source(url)}:image(url)
  if (o.protocol==='legacy') {
    const content=first?[{type:'text',text:common.prompt},{type:'image_url',image_url:{url:source(first)}}]:common.prompt
    return {path:'/chat/completions',body:{model:common.model,stream:false,messages:[{role:'user',content}],
      video_config:{aspect_ratio:o.aspect,video_length:duration,resolution_name:o.resolution,preset:o.preset}}}
  }
  if (o.protocol==='compat') {
    const [w,h]=o.resolution==='1080p'?[1920,1080]:o.resolution==='720p'?[1280,720]:[854,480]
    const size=o.aspect==='9:16'?h+'x'+w:o.aspect==='1:1'?h+'x'+h:w+'x'+h
    return {path:'/videos',body:{...common,seconds:String(duration),size,...(first && {input_reference:source(first)})}}
  }
  const body:Record<string,unknown>={...common,duration,resolution:o.resolution}
  const pinned=o.last.length>0 || o.keyframes.length>0
  const speakers=voices(o.voices)
  if (hasRefs(o) && o.resolution==='1080p') throw Error('参考素材模式最高支持 720p')
  if (!isV15(o) && o.resolution==='1080p') throw Error('1080p 需要视频 1.5 系列模型')
  if (first && hasRefs(o) && (!advancedVideo(o)||o.protocol==='grok2api')) throw Error('当前协议不能同时使用首帧和参考素材')
  if (first) body.image=videoImage(first)
  if (!first || hasRefs(o)) body.aspect_ratio=o.aspect
  if (o.images.length) {
    integer(o.images.length,1,advancedVideo(o)&&o.protocol==='xai'?14:7,'视频参考图数量')
    body.reference_images=o.images.map(videoImage)
  }
  if (speakers.length) {
    if (!advancedVideo(o) || speakers.length>3 || o.audio==='off') throw Error('请使用支持声音参考的 1.5 模型，最多 3 个音色，不能同时静音')
    body.reference_audios=speakers.map(voice_id=>({voice_id}))
  }
  if (pinned) {
    if (!advancedVideo(o) || o.protocol!=='xai') throw Error('尾帧和关键帧需要 xAI 视频 1.5 模型')
    if (o.last.length) body.last_frame=image(o.last[0])
    if (o.keyframes.length) {
      integer(o.keyframes.length,1,4,'关键帧数')
      body.keyframes=o.keyframes.map((f,i)=>{
        if (!f.images.length || !(f.time>0 && f.time<duration!) || (i && f.time<=o.keyframes[i-1].time) ||
            Math.abs(f.time*3-Math.round(f.time*3))>0.001) throw Error('请为每个关键帧添加图片，时间须递增、位于片中并按 1/3 秒对齐')
        return {image:image(f.images[0]),timestamp_s:Math.round(f.time*3)/3}
      })
    }
  }
  if (o.audio && o.protocol==='xai') body.generate_audio=o.audio==='on'
  return {path:'/videos/generations',body}
}
