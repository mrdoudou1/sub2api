<script setup lang="ts">
import { ref, computed, onUnmounted } from 'vue'
import { complete, createThread, type Message } from './chat'
import { detail, isChatModel, type Gateway } from './gateway'
const props=defineProps<{g:Gateway;video:boolean}>()
const prompt=defineModel<string>({required:true})
const dialog=ref<HTMLDialogElement>()
const selected=ref<number>(),model=ref(''),style=ref('润色')
const busy=ref(false),error=ref(''),output=ref('')
let task:AbortController|undefined
const keys=computed(()=>props.g.keys.filter(k=>k.group?.allow_image_generation!==true || k.group?.platform==='openai'))
function open(){
  selected.value??=keys.value[0]?.id
  model.value||=props.g.models.find(isChatModel)||''
  error.value='';output.value=''
  dialog.value?.showModal()
}
async function refine(){
  error.value=''
  output.value=''
  try{
    const key=props.g.keys.find(k=>k.id===selected.value)
    if(!props.g.custom && !key)throw Error('请选择可用的问答密钥')
    const conn=props.g.custom?props.g.connection():{base:location.origin+'/v1',site:true,key:key!.key,scope:'local-'+key!.id}
    const t=createThread(key?.user_id||0)
    t.model=model.value.trim()
    t.config.effort=''
    t.config.cache=false
    t.config.system='你是创作提示词编辑。请'+style.value+'一段'+(props.video?'视频':'图片')+'生成提示词。保留原意、主体和约束，使用原语言，仅输出修改后的提示词。'
    const answer:Message={role:'assistant',text:''}
    task=new AbortController()
    busy.value=true
    await complete(t,conn,[{role:'user',text:prompt.value}],task.signal,answer,()=>{output.value=answer.text})
  }catch(e){if(!task?.signal.aborted)error.value=detail(e)}
  finally{busy.value=false}
}
onUnmounted(()=>task?.abort())
</script>
<template>
  <button class="text-xs font-medium text-primary-600 disabled:opacity-50 dark:text-primary-400" :disabled="!prompt.trim()" @click="open">✦ 优化提示词</button>
  <Teleport to="body">
    <dialog ref="dialog" class="m-auto w-[min(92vw,540px)] space-y-4 rounded-2xl p-5 text-sm backdrop:bg-black/70 dark:bg-dark-900 dark:text-white" @close="task?.abort()">
      <strong class="text-base">优化提示词</strong>
      <fieldset :disabled="busy" class="space-y-3">
        <select v-if="!g.custom" v-model="selected" class="input" aria-label="问答密钥"><option v-for="k in g.keys" :key="k.id" :value="k.id">{{ k.name }} · {{ k.group?.name }}</option></select>
        <input v-model.trim="model" class="input" list="ai-models" placeholder="输入支持文本问答的模型 ID" aria-label="问答模型">
        <select v-model="style" class="input" aria-label="优化方式"><option>润色</option><option>扩写</option></select>
      </fieldset>
      <p class="text-xs text-gray-500">仅向{{ g.custom?'当前中转站':'所选问答渠道' }}发送提示词，按文本模型计费。确认采用后才会替换原文。</p>
      <textarea v-if="output" v-model="output" class="input" rows="7" :disabled="busy"/>
      <p v-if="error" class="text-amber-600">{{ error }}</p>
      <div class="flex gap-2">
        <button class="btn btn-secondary mr-auto" @click="dialog?.close()">取消</button>
        <button class="btn btn-secondary" :disabled="busy || !model" @click="refine">{{ busy?'优化中…':'开始优化' }}</button>
        <button class="btn btn-primary" :disabled="busy || !output.trim() || !!error" @click="prompt=output.trim();dialog?.close()">采用</button>
      </div>
    </dialog>
  </Teleport>
</template>
