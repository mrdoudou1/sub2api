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
      <div v-for="(item,i) in items" :key="i" class="relative">
        <img :src="item" referrerpolicy="no-referrer" class="h-16 w-16 rounded-lg border object-cover dark:border-dark-600" :alt="title+(i+1)">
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
  </div>
</template>
