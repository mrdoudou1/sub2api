<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { apiClient } from '@/api/client'
import Icon from '@/components/icons/Icon.vue'
import { downloadWork, errorText, previewURL, readSettings, workFile, workPath, type Work } from './studioHistory'
import { sizeLabel } from './mediaOptions'

const props=defineProps<{admin?:boolean;locked?:boolean}>()
const emit=defineEmits<{restore:[row:Work,retry:boolean];reference:[row:Work,source:string]}>()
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
async function useImage(){
  const row=selected.value
  if(props.admin || !row || !src.value || blocked.value)return
  const url=src.value
  pending.value=true
  try {
    const original=await workFile(false,row.id,index.value)
    const reader=new FileReader()
    const data=await new Promise<string>((resolve,reject)=>{
      reader.onload=()=>resolve(String(reader.result))
      reader.onerror=()=>reject(Error('读取图片失败'))
      reader.readAsDataURL(original)
    })
    if(src.value===url){
      viewer.value?.close()
      emit('reference',row,data)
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
    if(row.id===selected.value?.id && index.value===i)revised.value=data.revised?.[i] || '上游未返回修改后的提示词'
  }catch(e){previewError.value=errorText(e)}
}
const blocked=computed(()=>props.locked || pending.value)
let poll:ReturnType<typeof setTimeout>|undefined
const running=(row:Work)=>row.summary.state==='running'
const hasResult=(row:Work)=>!running(row) && row.summary.files.length>0
let listTask:AbortController|undefined
let viewTask:AbortController|undefined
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
      params:{kind:kind.value,page:next,user_id:props.admin?user.value:undefined},signal:task.signal
    })
    if(task.signal.aborted)return
    if(next>1 && !data.items.length) return void refresh(Math.max(1,data.pages))
    for(const [id,url] of Object.entries(covers.value)){
      const previous=rows.value.find(r=>r.id===id)
      const updated=data.items.find(r=>r.id===id)
      if(!quiet || !updated || previous?.summary.state!==updated.summary.state || previous?.summary.preview!==updated.summary.preview){
        URL.revokeObjectURL(url)
        delete covers.value[id]
      }
    }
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
function newest(){kind.value='';void refresh()}
defineExpose({newest})
function close(){
  viewTask?.abort()
  if(src.value) URL.revokeObjectURL(src.value)
  src.value=''
  selected.value=undefined
  previewError.value=''
  revised.value=''
}
async function view(row:Work,i=0){
  close()
  selected.value=row
  index.value=(i+row.summary.files.length)%row.summary.files.length
  if(!viewer.value?.open)viewer.value?.showModal()
  const task=viewTask=new AbortController()
  try {
    const url=await previewURL(await workFile(!!props.admin,row.id,index.value,task.signal))
    if(task.signal.aborted) URL.revokeObjectURL(url)
    else src.value=url
  } catch(e){if(!task.signal.aborted)previewError.value=errorText(e)}
}
async function action(row:Work,op:'download'|'delete',i?:number){
  if(pending.value)return
  pending.value=true
  error.value=''
  try {
    if(op==='download') await downloadWork(!!props.admin,row,i)
    else if(!props.admin && confirm('确定从服务器删除本次生成的全部作品及配置？删除后无法恢复。')){
      await apiClient.delete(base+'/'+row.id)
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
onMounted(()=>refresh())
onUnmounted(()=>{clearTimeout(poll);listTask?.abort();resetCovers();close()})
</script>
<template>
  <section class="card flex min-h-0 min-w-0 flex-col overflow-hidden">
    <header class="flex flex-wrap items-center gap-2 border-b border-gray-200 px-4 py-3 dark:border-dark-700">
      <h2 class="mr-auto flex items-center gap-2 text-base font-semibold">{{ admin?'全部用户作品':'我的作品' }}<span class="rounded-md bg-gray-100 px-2 py-0.5 text-xs text-gray-500 dark:bg-dark-700 dark:text-gray-300">{{ total }}</span></h2>
      <form v-if="admin" class="flex gap-1" @submit.prevent="refresh()">
        <input v-model.trim="user" type="search" placeholder="用户 ID" pattern="[1-9][0-9]*" class="input !w-28 !py-1.5" @search="!user && refresh()">
        <button class="btn btn-secondary !py-1.5">筛选</button>
      </form>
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
    <div ref="gallery" class="gallery min-h-0 flex-1 overflow-y-auto p-3">
      <slot/>
      <p v-if="error" class="mb-3 text-amber-600" role="alert">{{ error }}</p>
      <div v-if="rows.length" class="tiles">
        <article v-for="row in rows" :key="row.id" class="flex min-w-0 flex-col overflow-hidden rounded-xl border border-gray-200 bg-white dark:border-dark-700 dark:bg-dark-900">
          <div v-if="!hasResult(row)" class="relative flex aspect-[4/3] flex-col items-center justify-center gap-2 overflow-hidden bg-gray-100 p-3 text-center text-xs dark:bg-dark-800">
            <img v-if="covers[row.id]" :src="covers[row.id]" alt="生成中预览" class="absolute inset-0 h-full w-full object-cover">
            <span v-if="running(row)" role="status" class="relative inline-flex items-center gap-2 rounded-full bg-gray-950/75 px-3 py-2 text-white"><Icon name="refresh" size="sm" class="animate-spin"/>正在生成 {{ row.summary.count }} 张</span>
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
              <button v-if="!running(row)" :disabled="blocked" @click="emit('restore',row,true)"><Icon name="refresh" size="xs"/>重试</button>
            </template>
            <button v-if="hasResult(row)" :disabled="pending" @click="action(row,'download')"><Icon name="download" size="xs"/>{{ row.summary.files.length>1?'整组下载':'下载' }}</button>
            <button v-if="!admin && !running(row)" :disabled="blocked" class="hover:!text-red-500" aria-label="删除整组" @click="action(row,'delete')"><Icon name="trash" size="sm"/></button>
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
        <div class="mb-3 flex items-center gap-3">
          <strong class="mr-auto truncate">{{ selected.summary.model }}</strong>
          <button class="btn btn-secondary" :disabled="pending" @click="action(selected,'download',index)">下载当前{{ selected.kind==='video'?'视频':'图片' }}</button>
          <button aria-label="关闭预览" @click="viewer?.close()"><Icon name="x"/></button>
        </div>
        <div class="relative flex min-h-48 items-center justify-center rounded-xl bg-black/90 text-white">
          <video v-if="src && selected.kind==='video'" :src="src" controls playsinline class="max-h-[65dvh] max-w-full" @error="previewError='视频无法预览，请下载后查看'"/>
          <img v-else-if="src" :src="src" class="max-h-[65dvh] max-w-full object-contain" alt="原图预览">
          <span v-else>{{ previewError || '正在加载原件…' }}</span>
          <template v-if="selected.summary.files.length>1">
            <button aria-label="上一张" class="absolute left-2 rounded-full bg-black/60 p-2" @click="view(selected,index-1)"><Icon name="chevronLeft"/></button>
            <button aria-label="下一张" class="absolute right-2 rounded-full bg-black/60 p-2" @click="view(selected,index+1)"><Icon name="chevronRight"/></button>
            <span class="absolute bottom-2 rounded-full bg-black/60 px-3 py-1 text-xs">{{ index+1 }} / {{ selected.summary.files.length }}</span>
          </template>
        </div>
        <p v-if="src && previewError" class="text-amber-600">{{ previewError }}</p>
        <p class="my-3 text-xs text-gray-500">{{ new Date(selected.created_at).toLocaleString() }} · {{ info(selected).join(" · ") }}</p>
        <p class="whitespace-pre-wrap break-words">{{ selected.summary.prompt }}</p>
        <div v-if="!admin && selected.kind!=='video'" class="mt-3 flex flex-wrap items-center gap-3">
          <button v-if="['png','jpg','webp'].includes(selected.summary.files[index])" class="btn btn-secondary" :disabled="blocked || !src" @click="useImage">用作参考图</button>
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
