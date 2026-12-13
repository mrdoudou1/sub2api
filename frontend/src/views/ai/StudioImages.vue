<script setup lang="ts">
import { ref } from 'vue'
import Icon from '@/components/icons/Icon.vue'
import { validURL } from './mediaOptions'

const items=defineModel<string[]>({required:true})
const props=defineProps<{title:string;max:number;png?:boolean}>()
const emit=defineEmits<{reading:[active:boolean]}>()
const error=ref('')
const url=ref('')
const showURL=ref(false)
const input=ref<HTMLInputElement>()
const loading=ref(false)
const viewer=ref<HTMLDialogElement>()
const current=ref(0)
function preview(i:number){
  current.value=(i+items.value.length)%items.value.length
  if(!viewer.value?.open)viewer.value?.showModal()
}

async function add(files:File[]) {
  if (!files.length || loading.value) return
  loading.value=true
  emit('reading',true)
  error.value=''
  try {
    if (items.value.length+files.length>props.max) throw Error('最多 '+props.max+' 张图片')
    const selected:string[]=[]
    for (const f of files) {
      if (!(props.png?f.type==='image/png':/^image\/(png|jpeg|webp)$/.test(f.type))) throw Error(props.png?'仅支持 PNG':'仅支持 PNG、JPEG 或 WebP')
      if (!f.size || f.size>20*1024*1024) throw Error('文件为空或超过 20 MB')
      const bitmap=await createImageBitmap(f)
      bitmap.close()
      selected.push(await new Promise<string>((resolve,reject)=>{
        const reader=new FileReader()
        reader.onload=()=>resolve(String(reader.result))
        reader.onerror=()=>reject(Error('图片读取失败'))
        reader.readAsDataURL(f)
      }))
    }
    items.value=[...items.value,...selected]
  } catch (e) { error.value=e instanceof Error?e.message:'图片读取失败' }
  finally { loading.value=false;emit('reading',false) }
}
function pick(e: Event) {
  const picker=e.target as HTMLInputElement
  void add(Array.from(picker.files||[]))
  picker.value=''
}
const dragged=ref<number>()
function move(index:number,to:number){
  if(index===to || to<0 || to>=items.value.length)return
  const copy=items.value.slice()
  copy.splice(to,0,...copy.splice(index,1))
  items.value=copy
}
function drop(e:DragEvent,to:number){
  if(dragged.value!=null){move(dragged.value,to);dragged.value=undefined}
  else void add(Array.from(e.dataTransfer?.files||[]))
}
function attach() {
  if (!validURL(url.value) || items.value.length>=props.max) {error.value='请填写有效的 HTTPS 地址';return}
  items.value=[...items.value,url.value]
  url.value=''
  showURL.value=false
  error.value=''
}
</script>
<template>
  <div class="min-w-0 space-y-2">
    <div class="flex items-center gap-2">
      <span>{{ title }}</span><span class="text-xs text-gray-500">{{ items.length }} / {{ max }}</span>
      <button v-if="!png && items.length<max" type="button" class="ml-auto text-xs text-primary-600 dark:text-primary-400" @click="showURL=!showURL">{{ showURL?'收起':'使用链接' }}</button>
    </div>
    <div class="flex flex-wrap gap-2" @dragover.prevent @drop.prevent="add(Array.from($event.dataTransfer?.files||[]))">
      <div v-for="(item,i) in items" :key="i" class="relative" :draggable="items.length>1" @dragstart="dragged=i" @dragend="dragged=undefined" @dragover.prevent @drop.stop.prevent="drop($event,i)">
        <button v-if="items.length>1" type="button" class="absolute bottom-0 left-0 z-10 rounded bg-black/70 px-1 text-[10px] text-white" :title="i?'置为主图':'拖拽调整顺序'" @click="move(i,0)">{{ i?'置顶':'主图' }}</button>
        <button type="button" class="block cursor-zoom-in rounded-lg" :aria-label="'放大预览'+title+(i+1)" @click="preview(i)">
          <img draggable="false" :src="item" referrerpolicy="no-referrer" class="h-16 w-16 rounded-lg border object-cover dark:border-dark-600" :alt="title+(i+1)">
        </button>
        <button type="button" class="absolute right-0 top-0 rounded-full bg-black/70 p-1 text-white" :aria-label="'移除'+title+(i+1)" @click="items=items.filter((_,idx)=>idx!==i)"><Icon name="x" size="xs"/></button>
      </div>
      <input ref="input" hidden type="file" :multiple="max>1" :aria-label="title" :accept="png?'image/png':'image/png,image/jpeg,image/webp'" @change="pick">
      <button v-if="items.length<max" type="button" class="flex min-h-14 items-center justify-center gap-1.5 rounded-xl border border-dashed border-gray-300 px-3 text-xs text-gray-500 hover:border-primary-500 dark:border-dark-500 dark:text-gray-300" :class="items.length?'':'w-full'" :disabled="loading" @click="input?.click()">
        <Icon name="plus" size="sm"/>{{ loading?'读取中…':items.length?'添加':'选择或拖入图片' }}
      </button>
    </div>
    <div v-if="showURL && items.length<max" class="flex gap-2">
      <input v-model.trim="url" type="url" class="input min-w-0" :aria-label="title+'链接'" placeholder="https://…" @keydown.enter.prevent="attach">
      <button type="button" class="btn btn-secondary shrink-0" @click="attach">添加</button>
    </div>
    <p v-if="error" role="alert" class="text-xs text-red-500">{{ error }}</p>
    <Teleport to="body">
      <dialog ref="viewer" :aria-label="title+'预览'" class="m-auto max-h-[96dvh] max-w-[96vw] rounded-2xl bg-gray-950 p-3 text-white backdrop:bg-black/75"
        @click.self="viewer?.close()" @keydown.left.prevent="preview(current-1)" @keydown.right.prevent="preview(current+1)">
        <header class="mb-2 flex items-center gap-3 text-sm">
          <span class="mr-auto">{{ title }} · {{ current+1 }} / {{ items.length }}</span>
          <template v-if="items.length>1">
            <button type="button" aria-label="上一张参考图" class="p-2" @click="preview(current-1)"><Icon name="chevronLeft"/></button>
            <button type="button" aria-label="下一张参考图" class="p-2" @click="preview(current+1)"><Icon name="chevronRight"/></button>
          </template>
          <button type="button" aria-label="关闭参考图预览" class="p-2" @click="viewer?.close()"><Icon name="x"/></button>
        </header>
        <img v-if="items[current]" :src="items[current]" :alt="title+(current+1)" referrerpolicy="no-referrer" class="mx-auto max-h-[82dvh] w-[min(90vw,1100px)] cursor-zoom-out object-contain" @click="viewer?.close()">
      </dialog>
    </Teleport>
  </div>
</template>
