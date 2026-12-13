import { apiClient } from '@/api/client'
import type { Kind, MediaOptions } from './mediaOptions'
import type { ImageResult } from './media'
import DOMPurify from 'dompurify'

export interface Work {
  favorite?:boolean; category?:string
  id: string
  kind: Kind
  created_at: string
  user_id: number
  email?: string
  summary: {
    slots?:number[]
    state?:'queued'|'running'|'saving'|'done'|'failed'; progress?:number; resumable?:boolean; message?:string; count?:number; preview?:number
    model: string; prompt: string; files: string[]; poster: boolean
    size: string; duration: number; quality: string; elapsed: number
  }
}
export interface Snapshot {
  owner: number
  request: string
  options: MediaOptions
  revised: string[]
  elapsed: number
  keyId?: number
  custom: boolean
}
export function errorText(e:unknown) {
  return String((e as {message?:string})?.message || '无法访问作品库')
}
export function workPath(admin:boolean) { return admin?'/admin/studio':'/studio' }
export async function readSettings(id:string) {
  return (await apiClient.get<Snapshot>('/studio/'+id+'/settings',{timeout:90000})).data
}
export async function workFile(admin:boolean,id:string,index:number|'poster'|'preview'|'source',signal?:AbortSignal,slot?:number) {
  return (await apiClient.get<Blob>(workPath(admin)+'/'+id+'/files/'+index,{responseType:'blob',timeout:120000,signal,params:{slot}})).data
}
export async function previewURL(blob: Blob) {
  if(blob.type.includes('svg')) {
    const clean=DOMPurify.sanitize(await blob.text(),{USE_PROFILES:{svg:true,svgFilters:true},FORBID_TAGS:['foreignObject','style','a']})
    blob=new Blob([clean],{type:'image/svg+xml'})
  }
  return URL.createObjectURL(blob)
}
async function videoPoster(blob:Blob) {
  const el=document.createElement('video')
  el.muted=true
  el.playsInline=true
  const url=URL.createObjectURL(blob)
  try {
    return await new Promise<Blob|null>(resolve=>{
      const timer=setTimeout(()=>resolve(null),4000)
      el.onloadeddata=()=>{
        clearTimeout(timer)
        const canvas=document.createElement('canvas')
        const factor=Math.min(1,640/Math.max(el.videoWidth,el.videoHeight))
        canvas.width=el.videoWidth*factor
        canvas.height=el.videoHeight*factor
        canvas.getContext('2d')?.drawImage(el,0,0,canvas.width,canvas.height)
        canvas.toBlob(resolve,'image/jpeg',0.82)
      }
      el.onerror=()=>{clearTimeout(timer);resolve(null)}
      el.src=url
    })
  } finally {el.removeAttribute('src');URL.revokeObjectURL(url)}
}
export async function saveWork(snapshot:Snapshot,images:ImageResult[],video:string,signal:AbortSignal,original?:Blob) {
  const form=new FormData()
  form.append('settings',JSON.stringify(snapshot))
  for(const url of video?[video]:images.map(i=>i.url)) {
    let content:Blob|undefined
    if (url.startsWith('data:')) {
      const bytes=atob(url.slice(url.indexOf(',')+1))
      content=new Blob([Uint8Array.from(bytes,c=>c.charCodeAt(0))],{type:url.slice(5,url.indexOf(';'))})
    } else if (url.startsWith('blob:')) content=original
    else {
      // Signed links may be readable only from the user's network or only by the server.
      try {
        const response=await fetch(url,{signal:AbortSignal.any([signal,AbortSignal.timeout(45000)]),credentials:'omit',referrerPolicy:'no-referrer'})
        if(response.ok) content=await response.blob()
      } catch {signal.throwIfAborted()}
    }
    if(content) {
      form.append('file',content,'result')
      if(video) {
        const poster=await videoPoster(content)
        if(poster) form.append('poster',poster,'poster.jpg')
      }
    } else form.append('url',url)
  }
  await apiClient.post('/studio',form,{headers:{'Content-Type':'multipart/form-data'},signal,timeout:180000})
}
export function download(blob:Blob,name:string) {
  const a=document.createElement('a')
  a.href=URL.createObjectURL(blob)
  a.download=name
  a.click()
  setTimeout(()=>URL.revokeObjectURL(a.href),60000)
}
export async function downloadWork(admin:boolean,row:Work,index?:number) {
  const files=row.summary.files
  const base='studio-'+row.id.slice(0,8)
  if(files.length===1 || index!=null) {
    const i=index??0
    download(await workFile(admin,row.id,i,undefined,row.summary.slots?.[i]??i),base+'-'+(i+1)+'.'+files[i])
    return
  }
  const {zipSync}=await import('fflate')
  const entries:Record<string,Uint8Array>={}
  for(let i=0;i<files.length;i++) entries[(i+1)+'.'+files[i]]=new Uint8Array(await (await workFile(admin,row.id,i,undefined,row.summary.slots?.[i]??i)).arrayBuffer())
  download(new Blob([zipSync(entries,{level:0}).slice().buffer],{type:'application/zip'}),base+'.zip')
}
