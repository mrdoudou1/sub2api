<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { apiClient } from '@/api/client'
import Icon from '@/components/icons/Icon.vue'
import { download, downloadWork, errorText, previewURL, readSettings, workFile, workPath, type Work } from './studioHistory'
import { sizeLabel } from './mediaOptions'

const props=defineProps<{admin?:boolean;locked?:boolean}>()
const emit=defineEmits<{restore:[row:Work,retry:boolean];reference:[row:Work,source:string];video:[source:string|File,mode:"generate"|"edit"|"extend"];resume:[row:Work]}>()
const base=workPath(!!props.admin)
const page=ref(1), pages=ref(0), total=ref(0)
const kind=ref(''), user=ref('')
const rows=ref<Work[]>([])
const covers=ref<Record<string,string>>({})
const loading=ref(false), pending=ref(false), error=ref('')
const gallery=ref<HTMLElement>()
const viewer=ref<HTMLDialogElement>()
const selected=ref<Work>()
const index=ref(0), src=ref(''), previewError=ref('')
const revised=ref('')
const originalImage=ref(''),compare=ref(false),divider=ref(50)
const videoEl=ref<HTMLVideoElement>()
const query=ref(''),category=ref(''),favorites=ref(false),categories=ref<string[]>([])
const selecting=ref(false),checked=ref<string[]>([])
const chosen=computed(()=>rows.value.filter(r=>checked.value.includes(r.id)))
const now=ref(Date.now())
let tick:ReturnType<typeof setInterval>
function phase(row:Work){
 const s=row.summary
 const label=s.state==='queued'?'排队中':s.state==='saving'?'正在保存':row.kind==='video'?'生成视频':'生成 '+s.count+' 张'
 const seconds=Math.max(0,Math.floor((now.value-Date.parse(row.created_at))/1000))
 return label+(s.state==='running'&&s.progress?' '+s.progress+'%':'')+' · '+Math.floor(seconds/60)+':'+String(seconds%60).padStart(2,'0')
}
async function loadCategories(){
 if(props.admin)return
 try{const {data}=await apiClient.get<string[]>('/studio/categories');categories.value=Array.isArray(data)?data:[]
   if(!categories.value.includes(category.value))category.value=''
 }catch{error.value='分类加载失败'}
}
async function organize(list:Work[],favorite?:boolean){
 if(props.admin || !list.length || pending.value)return
 const name=favorite==null?prompt('输入分类名称，留空可移出分类',list[0].category||''):undefined
 if(name===null)return
 pending.value=true
 try{
  await apiClient.patch('/studio/organize',{ids:list.map(r=>r.id),category:name,favorite})
  await loadCategories()
  await refresh(page.value)
 }catch(e){error.value=errorText(e)}
 finally{pending.value=false}
}
async function batch(remove=false){
 const list=chosen.value.slice()
 if(!list.length || (props.admin && !remove) || pending.value)return
 if(remove && !confirm('永久删除'+(props.admin?new Set(list.map(r=>r.user_id)).size+' 位用户的':'所选 ')+list.length+' 组作品（共 '+list.reduce((n,r)=>n+r.summary.files.length,0)+' 个文件）及配置？无法撤销。'))return
 pending.value=true
 try{
   if(remove){
     for(const r of list)await apiClient.delete(base+'/'+r.id)
     await loadCategories()
   }else{
     const {zipSync}=await import('fflate')
     let entries:Record<string,Uint8Array>={},bytes=0,part=1
     const flush=()=>{
       if(!bytes)return
       download(new Blob([zipSync(entries,{level:0}).slice().buffer],{type:'application/zip'}),'作品-'+(part++)+'.zip')
       entries={};bytes=0
     }
     for(const r of list)for(let i=0;i<r.summary.files.length;i++){
       const blob=await workFile(false,r.id,i,undefined,r.summary.slots?.[i]??i)
       if(bytes+blob.size>128*1024*1024)flush()
       entries[r.id+'/'+(i+1)+'.'+r.summary.files[i]]=new Uint8Array(await blob.arrayBuffer())
       bytes+=blob.size
     }
     flush()
   }
   checked.value=[]
   if(remove)await refresh(page.value)
 }catch(e){if(remove){await loadCategories();await refresh(page.value)}error.value='部分操作未完成，'+errorText(e)}
 finally{pending.value=false}
}
async function continueVideo(mode:'extend'|'edit'){
 const row=selected.value
 if(!row || props.admin)return
 pending.value=true
 try{
  const blob=viewedFile
  if(!blob)throw Error('请重新打开视频')
  if(blob.size>128*1024*1024 || row.summary.files[0]!=='mp4')throw Error('请选择 128 MB 以内的 MP4 作品')
  if(row===selected.value){viewer.value?.close();emit('video',new File([blob],'source.mp4',{type:'video/mp4'}),mode)}
 }catch(e){previewError.value=errorText(e)}
 finally{pending.value=false}
}
function capture(){
 const v=videoEl.value
 if(!v?.videoWidth)return
 const c=document.createElement('canvas')
 c.width=v.videoWidth;c.height=v.videoHeight
 c.getContext('2d')?.drawImage(v,0,0)
 c.toBlob(b=>{if(b)download(b,'frame.png')})
}
async function useImage(video=false){
  const row=selected.value
  if(props.admin || !row || !src.value || blocked.value)return
  const url=src.value
  pending.value=true
  try {
    const original=viewedFile
    if(!original)throw Error('请重新打开图片')
    const reader=new FileReader()
    const data=await new Promise<string>((resolve,reject)=>{
      reader.onload=()=>resolve(String(reader.result))
      reader.onerror=()=>reject(Error('读取图片失败'))
      reader.readAsDataURL(original)
    })
    if(src.value===url){
      viewer.value?.close()
      if(video)emit('video',data,'generate')
      else emit('reference',row,data)
    }
  }catch(e){previewError.value=errorText(e)}
  finally{pending.value=false}
}
async function showRevised(){
  const row=selected.value
  if(props.admin || !row)return
  const i=index.value
  try {
    const data=await readSettings(row.id)
    if(row.id===selected.value?.id && index.value===i)revised.value=data.revised?.[row.summary.slots?.[i]??i] || '上游未返回修改后的提示词'
  }catch(e){previewError.value=errorText(e)}
}
const blocked=computed(()=>props.locked || pending.value)
let poll:ReturnType<typeof setTimeout>|undefined
const running=(row:Work)=>['queued','running','saving'].includes(row.summary.state||'')
const hasResult=(row:Work)=>!running(row) && row.summary.files.length>0
let listTask:AbortController|undefined
let viewTask:AbortController|undefined
let viewedFile:Blob|undefined
function resetCovers(){
  Object.values(covers.value).forEach(url=>URL.revokeObjectURL(url))
  covers.value={}
}
async function cover(row:Work,signal:AbortSignal) {
  if(!hasResult(row) && !row.summary.preview || !row.summary.poster && row.kind==='video')return
  try {
    const blob=await workFile(!!props.admin,row.id,running(row)?'preview':row.summary.poster?'poster':0,signal)
    const url=await previewURL(blob)
    if(signal.aborted) URL.revokeObjectURL(url)
    else covers.value[row.id]=url
  } catch { /* Original remains available in the viewer. */ }
}
async function refresh(next=1,quiet=false) {
  clearTimeout(poll)
  listTask?.abort()
  const task=listTask=new AbortController()
  loading.value=!quiet
  error.value=''
  try {
    const {data}=await apiClient.get<{items:Work[];pages:number;total:number}>(base,{
      params:{q:query.value.trim(),category:category.value,favorite:favorites.value,kind:kind.value,page:next,user_id:props.admin?user.value:undefined},signal:task.signal
    })
    if(task.signal.aborted)return
    if(next>1 && !data.items.length) return void refresh(Math.max(1,data.pages))
    for(const [id,url] of Object.entries(covers.value)){
      const previous=rows.value.find(r=>r.id===id)
      const updated=data.items.find(r=>r.id===id)
      if(!quiet || !updated || previous?.summary.state!==updated.summary.state || previous?.summary.preview!==updated.summary.preview || (previous?.summary.slots?.[0]??0)!==(updated.summary.slots?.[0]??0)){
        URL.revokeObjectURL(url)
        delete covers.value[id]
      }
    }
    if(!quiet)checked.value=[]
    rows.value=data.items
    page.value=next
    pages.value=data.pages
    total.value=data.total
    if(!quiet)gallery.value?.scrollTo({top:0})
    for(const row of rows.value)if(!covers.value[row.id])void cover(row,task.signal)
  } catch(e) {if(!task.signal.aborted) error.value=errorText(e)}
  finally {
    if(!task.signal.aborted){
      loading.value=false
      if(rows.value.some(running))poll=setTimeout(()=>refresh(page.value,true),error.value?10000:3500)
    }
  }
}
function newest(){kind.value='';query.value='';category.value='';favorites.value=false;void refresh()}
defineExpose({newest})
function close(){
  viewTask?.abort()
  viewedFile=undefined
  if(src.value) URL.revokeObjectURL(src.value)
  src.value=''
  selected.value=undefined
  originalImage.value='';compare.value=false;divider.value=50
  previewError.value=''
  revised.value=''
}
async function view(row:Work,i=0){
  close()
  selected.value=row
  index.value=(i+row.summary.files.length)%row.summary.files.length
  if(!viewer.value?.open)viewer.value?.showModal()
  const task=viewTask=new AbortController()
  if(!props.admin && row.kind!=='video')void readSettings(row.id).then(data=>{
    if(!task.signal.aborted)originalImage.value=data.options.images?.[0]||''
  }).catch(()=>{})
  try {
    const blob=await workFile(!!props.admin,row.id,index.value,task.signal,row.summary.slots?.[index.value]??index.value)
    const url=await previewURL(blob)
    if(task.signal.aborted) URL.revokeObjectURL(url)
    else {viewedFile=blob;src.value=url}
  } catch(e){if(!task.signal.aborted)previewError.value=errorText(e)}
}
async function deleteCurrent(row:Work){
  if(!props.admin || blocked.value || running(row))return
  const i=index.value
  const group=row.summary.files.length===1
  const target=group?(row.kind==='video'?'此视频':'此图片')+'及配置':'第 '+(i+1)+' 张图片，保留同组其他图片'
  if(!confirm('确认永久删除用户 #'+row.user_id+'（'+row.email+'）的'+target+'？不可撤销。'))return
  pending.value=true
  try{
    const slot=row.summary.slots?.[i]??i
    await apiClient.delete(base+'/'+row.id+(group?'':'/files/'+slot))
    viewer.value?.close()
    await refresh(page.value)
  }catch(e){previewError.value=errorText(e)}
  finally{pending.value=false}
}
async function action(row:Work,op:'download'|'delete',i?:number){
  if(pending.value)return
  pending.value=true
  error.value=''
  try {
    if(op==='download') await downloadWork(!!props.admin,row,i)
    else if(!running(row) && confirm('确定永久删除'+(props.admin?'用户 #'+row.user_id+'（'+row.email+'）的':'')+(row.kind==='video'?'视频':'整组 '+row.summary.files.length+' 张图片')+'及配置？删除后无法恢复。')){
      await apiClient.delete(base+'/'+row.id)
      await loadCategories()
      await refresh(page.value)
    }
  } catch(e){if(selected.value)previewError.value=errorText(e);else error.value=errorText(e)}
  finally {pending.value=false}
}
const date=(d:string)=>new Date(d).toLocaleString('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false})
function info(row:Work){
  const s=row.summary
  const quality:Record<string,string>={low:'低',medium:'中',high:'高',xhigh:'超高',max:'最大'}
  return [sizeLabel(s.size),row.kind==='video'?(s.duration?s.duration+' 秒':''):(quality[s.quality] || s.quality),s.elapsed?'耗时 '+s.elapsed+'s':''].filter(Boolean)
}
onMounted(()=>{void refresh();void loadCategories();tick=setInterval(()=>{now.value=Date.now()},1000)})
onUnmounted(()=>{clearInterval(tick);clearTimeout(poll);listTask?.abort();resetCovers();close()})
</script>
<template>
  <section class="card flex min-h-0 min-w-0 flex-col overflow-hidden">
    <header class="flex flex-wrap items-center gap-2 border-b border-gray-200 px-4 py-3 dark:border-dark-700">
      <h2 class="mr-auto flex items-center gap-2 text-base font-semibold">{{ admin?'全部用户作品':'我的作品' }}<span class="rounded-md bg-gray-100 px-2 py-0.5 text-xs text-gray-500 dark:bg-dark-700 dark:text-gray-300">{{ total }}</span></h2>
      <form v-if="admin" class="flex gap-1" @submit.prevent="refresh()">
        <input v-model.trim="user" type="search" placeholder="用户 ID" pattern="[1-9][0-9]*" class="input !w-28 !py-1.5" @search="!user && refresh()">
        <button class="btn btn-secondary !py-1.5">筛选</button>
      </form>
      <form @submit.prevent="refresh()"><input v-model="query" type="search" class="input !w-36 !py-1.5 text-xs" placeholder="搜索提示词或模型" @search="refresh()"></form>
      <button v-if="!admin" class="text-xs" :aria-pressed="favorites" @click="favorites=!favorites;refresh()">{{ favorites?'★':'☆' }} 收藏</button>
      <select v-if="!admin && categories.length" v-model="category" aria-label="分类" class="input !w-auto max-w-36 !py-1.5 text-xs" @change="refresh()">
        <option value="">全部分类</option><option v-for="cat in categories" :key="cat">{{ cat }}</option>
      </select>
      <button class="text-xs" @click="selecting=!selecting;checked=[]">{{ selecting?'取消选择':'批量操作' }}</button>
      <select v-model="kind" class="input !w-auto !py-1.5 text-xs" aria-label="作品类型" @change="refresh()">
        <option value="">全部类型</option><option value="gpt">GPT 图片</option><option value="grok">Grok 图片</option><option value="video">Grok 视频</option>
      </select>
      <button class="p-1.5" aria-label="刷新作品" @click="refresh(page)"><Icon name="refresh" :class="{'animate-spin':loading}" size="sm"/></button>
      <div v-if="pages>1" class="flex items-center gap-1 text-xs">
        <button aria-label="上一页" class="p-1 disabled:opacity-30" :disabled="page<=1 || loading" @click="refresh(page-1)"><Icon name="chevronLeft" size="sm"/></button>
        {{ page }} / {{ pages }}
        <button aria-label="下一页" class="p-1 disabled:opacity-30" :disabled="page>=pages || loading" @click="refresh(page+1)"><Icon name="chevronRight" size="sm"/></button>
      </div>
    </header>
    <div v-if="selecting" class="flex flex-wrap gap-4 px-4 py-2 text-xs">
      <button @click="checked=rows.filter(hasResult).map(r=>r.id)">全选本页</button>
      <span>已选 {{ chosen.length }} 组</span>
      <button v-if="!admin" :disabled="pending || !chosen.length" @click="organize(chosen)">分类</button>
      <button v-if="!admin" :disabled="pending || !chosen.length" @click="batch()">批量下载</button>
      <button :disabled="pending || !chosen.length" class="text-red-500" @click="batch(true)">批量删除</button>
    </div>
    <div ref="gallery" class="gallery min-h-0 flex-1 overflow-y-auto p-3">
      <slot/>
      <p v-if="error" class="mb-3 text-amber-600" role="alert">{{ error }}</p>
      <div v-if="rows.length" class="tiles">
        <article v-for="row in rows" :key="row.id" class="relative flex min-w-0 flex-col overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900">
          <div v-if="(!admin || selecting) && hasResult(row)" class="absolute left-2 top-2 z-10 flex items-center gap-2 rounded-md bg-black/60 px-2 py-1 text-xs text-white">
            <input v-if="selecting" v-model="checked" type="checkbox" :value="row.id" aria-label="选择作品" class="h-4 w-4">
            <button v-if="!admin" :aria-pressed="!!row.favorite" title="收藏" class="text-base" :class="{'text-yellow-300':row.favorite}" @click="organize([row],!row.favorite)">{{ row.favorite?'★':'☆' }}</button>
            <button v-if="!admin" class="max-w-20 truncate" @click="organize([row])">{{ row.category || '分类' }}</button>
          </div>
          <div v-if="!hasResult(row)" class="relative flex aspect-[4/3] flex-col items-center justify-center gap-2 overflow-hidden bg-gray-100 p-3 text-center text-xs dark:bg-dark-800">
            <img v-if="covers[row.id]" :src="covers[row.id]" alt="生成中预览" class="absolute inset-0 h-full w-full object-cover">
            <span v-if="running(row)" role="status" class="relative inline-flex items-center gap-2 rounded-full bg-gray-950/75 px-3 py-2 text-white"><Icon name="refresh" size="sm" class="animate-spin"/>{{ phase(row) }}</span>
            <template v-else>
              <strong class="text-sm text-amber-700 dark:text-amber-400">生成失败</strong>
              <p class="leading-5">{{ row.summary.message || '请核对模型和参数' }}</p>
            </template>
          </div>
          <button v-else class="group relative flex aspect-[4/3] w-full items-center justify-center overflow-hidden bg-gray-100 dark:bg-black/30" :aria-label="'查看 '+row.summary.model" @click="view(row)">
            <img v-if="covers[row.id]" :src="covers[row.id]" alt="" class="absolute inset-0 h-full w-full object-cover transition-transform duration-200 group-hover:scale-[1.03]">
            <span v-else-if="row.kind!=='video'" class="text-xs text-gray-500">查看原图</span>
            <span v-if="row.kind==='video'" class="relative rounded-full bg-black/60 p-3 text-white"><Icon name="play"/></span>
            <span class="absolute right-2 top-2 rounded-md bg-black/65 px-2 py-1 text-xs text-white">{{ row.kind==='video'?'视频':row.summary.files.length+' 张' }}</span>
          </button>
          <div class="flex flex-1 flex-col gap-1.5 p-3">
            <p v-if="admin" class="truncate text-xs font-medium text-primary-600 dark:text-primary-400" :title="row.email">#{{ row.user_id }} · {{ row.email }}</p>
            <button :disabled="!hasResult(row)" class="line-clamp-2 min-h-10 break-words text-left text-[13px] leading-5" :title="row.summary.prompt" @click="view(row)">{{ row.summary.prompt || '使用参考素材生成' }}</button>
            <div class="flex flex-wrap items-center justify-between gap-1 text-xs text-gray-500 dark:text-gray-400">
              <span class="truncate font-medium text-gray-700 dark:text-gray-200" :title="row.summary.model">{{ row.summary.model }}</span>
              <time :datetime="row.created_at">{{ date(row.created_at) }}</time>
            </div>
            <p v-if="hasResult(row) && row.summary.message" class="text-xs text-amber-600">{{ row.summary.message }}</p>
            <p class="flex flex-wrap gap-1 text-[11px] text-gray-500 dark:text-gray-300"><span v-for="part in info(row)" :key="part" class="rounded bg-gray-100 px-1 py-0.5 dark:bg-dark-700">{{ part }}</span></p>
          </div>
          <footer class="flex items-center justify-between border-t border-gray-100 px-2 py-1.5 text-xs dark:border-dark-700">
            <template v-if="!admin">
              <button :disabled="blocked" @click="emit('restore',row,false)">载入</button>
              <button v-if="row.summary.resumable" :disabled="blocked" @click="emit('resume',row)">继续查询</button>
              <button v-else-if="!running(row)" :disabled="blocked" @click="emit('restore',row,true)"><Icon name="refresh" size="xs"/>重试</button>
            </template>
            <button v-if="hasResult(row)" :disabled="pending" @click="action(row,'download')"><Icon name="download" size="xs"/>{{ row.summary.files.length>1?'整组下载':'下载' }}</button>
            <button v-if="!running(row)" :disabled="blocked" class="hover:!text-red-500" :aria-label="row.kind==='video'?'删除视频':'删除整组'" @click="action(row,'delete')"><Icon name="trash" size="sm"/><span v-if="admin">{{ row.summary.files.length>1?'删除整组':'删除' }}</span></button>
          </footer>
        </article>
      </div>
      <div v-else-if="!loading && !error" class="flex min-h-56 flex-col items-center justify-center gap-3 py-12 text-center text-gray-500 dark:text-gray-400 lg:h-full">
        <div class="grid grid-cols-3 gap-1.5" aria-hidden="true"><i v-for="i in 9" :key="i" class="h-5 w-5 rounded-md bg-primary-500/15" :class="{'!bg-primary-500/50':i===5}"/></div>
        <strong class="font-medium">{{ admin || kind?'暂无匹配作品':'还没有作品' }}</strong>
        <p v-if="!admin && !kind" class="text-xs">生成后自动保存在服务器，同一批图片合为一组。</p>
      </div>
    </div>
    <dialog ref="viewer" class="m-auto max-h-[94dvh] w-[min(94vw,1080px)] overflow-auto rounded-2xl bg-white p-4 text-gray-900 backdrop:bg-black/75 dark:bg-dark-900 dark:text-white" @close="close" @keydown.left.prevent="selected && view(selected,index-1)" @keydown.right.prevent="selected && view(selected,index+1)">
      <template v-if="selected">
        <div class="mb-3 flex flex-wrap items-center gap-3">
          <strong class="mr-auto truncate">{{ selected.summary.model }}</strong>
          <button class="btn btn-secondary" :disabled="pending" @click="action(selected,'download',index)">下载当前{{ selected.kind==='video'?'视频':'图片' }}</button>
          <button v-if="admin" class="btn btn-secondary !text-red-500" :disabled="blocked || !src" @click="deleteCurrent(selected)">删除当前{{ selected.kind==='video'?'视频':'图片' }}</button>
          <button aria-label="关闭预览" @click="viewer?.close()"><Icon name="x"/></button>
        </div>
        <div class="relative flex min-h-48 items-center justify-center rounded-xl bg-black/90 text-white">
          <video ref="videoEl" v-if="src && selected.kind==='video'" :src="src" controls playsinline class="max-h-[65dvh] max-w-full" @error="previewError='视频无法预览，请下载后查看'"/>
          <div v-else-if="src && compare" class="relative">
            <img :src="src" class="max-h-[65dvh] max-w-full" alt="生成图">
            <img :src="originalImage" referrerpolicy="no-referrer" class="absolute inset-0 h-full w-full object-contain bg-black" :style="{clipPath:'inset(0 '+(100-divider)+'% 0 0)'}" alt="原图">
            <div class="pointer-events-none absolute inset-y-0 w-0.5 bg-white" :style="{left:divider+'%'}"/>
            <input v-model.number="divider" type="range" min="0" max="100" class="absolute inset-0 h-full w-full cursor-ew-resize opacity-0" aria-label="左右对比" @keydown.stop>
            <span class="pointer-events-none absolute left-2 top-2 rounded bg-black/50 p-1 text-xs">原图</span>
            <span class="pointer-events-none absolute right-2 top-2 rounded bg-black/50 p-1 text-xs">生成图</span>
          </div>
          <img v-else-if="src" :src="src" class="max-h-[65dvh] max-w-full object-contain" alt="原图预览">
          <span v-else>{{ previewError || '正在加载原件…' }}</span>
          <template v-if="selected.summary.files.length>1">
            <button aria-label="上一张" class="absolute left-2 rounded-full bg-black/60 p-2" @click="view(selected,index-1)"><Icon name="chevronLeft"/></button>
            <button aria-label="下一张" class="absolute right-2 rounded-full bg-black/60 p-2" @click="view(selected,index+1)"><Icon name="chevronRight"/></button>
            <span class="absolute bottom-2 rounded-full bg-black/60 px-3 py-1 text-xs">{{ index+1 }} / {{ selected.summary.files.length }}</span>
          </template>
        </div>
        <div v-if="src && selected.kind==='video'" class="mt-3 flex flex-wrap items-center gap-3">
          <select aria-label="播放速度" class="input !w-auto" @change="videoEl && (videoEl.playbackRate=Number(($event.target as HTMLSelectElement).value))"><option v-for="rate in [0.5,1,1.5,2]" :key="rate" :value="rate" :selected="rate===1">{{ rate }}×</option></select>
          <button @click="capture">截取当前帧</button>
          <button @click="videoEl?.requestFullscreen()">全屏</button>
          <template v-if="!admin">
            <button :disabled="blocked" @click="continueVideo('edit')">编辑视频</button>
            <button class="btn btn-primary" :disabled="blocked" @click="continueVideo('extend')">续写视频</button>
          </template>
        </div>
        <p v-if="src && previewError" class="text-amber-600">{{ previewError }}</p>
        <p class="my-3 text-xs text-gray-500">{{ new Date(selected.created_at).toLocaleString() }} · {{ info(selected).join(" · ") }}</p>
        <p class="whitespace-pre-wrap break-words">{{ selected.summary.prompt }}</p>
        <div v-if="!admin && selected.kind!=='video'" class="mt-3 flex flex-wrap items-center gap-3">
          <button v-if="['png','jpg','webp'].includes(selected.summary.files[index])" class="btn btn-secondary" :disabled="blocked || !src" @click="useImage()">用作参考图</button>
          <button v-if="['png','jpg','webp'].includes(selected.summary.files[index])" class="btn btn-secondary" :disabled="blocked || !src" @click="useImage(true)">图片转视频</button>
          <button v-if="originalImage" class="btn btn-secondary" @click="compare=!compare">{{ compare?'退出对比':'原图对比' }}</button>
          <button v-if="!revised" class="text-xs text-primary-600" @click="showRevised">查看实际提示词</button>
          <p v-else class="whitespace-pre-wrap break-words text-xs">{{ revised }}</p>
        </div>
      </template>
    </dialog>
  </section>
</template>
<style scoped>
.gallery { container-type:inline-size; }
.tiles { display:grid; grid-template-columns:minmax(0,1fr); gap:12px; }
@container (min-width:450px) { .tiles {grid-template-columns:repeat(2,minmax(0,1fr))} }
@container (min-width:680px) { .tiles {grid-template-columns:repeat(3,minmax(0,1fr))} }
@container (min-width:900px) { .tiles {grid-template-columns:repeat(4,minmax(0,1fr))} }
@container (min-width:1120px) { .tiles {grid-template-columns:repeat(5,minmax(0,1fr))} }
footer button { @apply inline-flex items-center gap-1 whitespace-nowrap rounded-lg px-1 py-2 hover:bg-gray-100 hover:text-primary-600 disabled:opacity-40 dark:hover:bg-dark-700 dark:hover:text-primary-400; }
</style>
