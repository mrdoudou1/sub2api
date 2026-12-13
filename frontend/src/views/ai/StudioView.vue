<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ConnectionBar from './ConnectionBar.vue'
import StudioControls from './StudioControls.vue'
import { detail, useGateway } from './gateway'
import { generate, generateImages, type ImageResult } from './media'
import { defaults, hasAdvancedQuality, isGPT2, mediaRequest, sizes, type Kind, type MediaOptions, type Protocol } from './mediaOptions'

const g = useGateway()
const labels = {gpt:'GPT 图片',grok:'Grok 图片',video:'Grok 视频'}
const o = ref(defaults('gpt'))
const video = computed(()=>o.value.kind==='video')
const incompatible = computed(()=>{
  if(g.custom || !g.current?.group) return ''
  const group=g.current.group
  if(o.value.kind==='gpt' && !['openai','composite'].includes(group.platform)) return '请选择 OpenAI 生图分组的密钥'
  if(o.value.kind!=='gpt' && !['grok','composite'].includes(group.platform)) return '请选择 Grok 分组的密钥'
  if(!video.value && group.allow_image_generation===false) return '「'+group.name+'」未开启生图权限，请切换到已开通的密钥'
  return ''
})
const models = computed(()=>{
  const pattern={gpt:/gpt-image/i,grok:/grok.*image/i,video:/grok.*video/i}[o.value.kind]
  return g.models.filter(m=>pattern.test(m))
})
const busy=ref(false)
const readers=ref(0)
const locked=computed(()=>busy.value || readers.value>0)
const error=ref('')
const status=ref('')
const images=ref<ImageResult[]>([])
const partial=ref<ImageResult>()
const result=ref('')
const outputPanel=ref<HTMLElement>()
const id=ref('')
const dialog=ref<HTMLDialogElement>()
const active=ref<ImageResult>()
let task:AbortController|undefined
let saved: {options:MediaOptions;scope:string} | undefined
function clear() {
  if(result.value.startsWith('blob:')) URL.revokeObjectURL(result.value)
  result.value=''
  images.value=[]
  active.value=undefined
  partial.value=undefined
  status.value=''
  error.value=''
  id.value=''
  saved=undefined
}
function choose(kind:Kind, protocol:Protocol=kind==='gpt'?'xai':'grok2api') {
  if(locked.value) return
  if ((id.value && !result.value && !images.value.length) && !confirm('切换后将清空当前任务编号，仍要继续？')) return
  const current=o.value
  const prompt=current.prompt
  if ((current.images.length || current.first.length || current.last.length || current.keyframes.length || current.videoUrl)
    && !confirm('切换后将清空当前素材，提示词会保留。继续吗？')) return
  clear()
  o.value=defaults(kind,protocol)
  o.value.prompt=prompt
  if(kind==='grok' && protocol==='grok2api' && !g.custom) o.value.response='b64_json'
  o.value.model=models.value.find(m=>!/edit/i.test(m)) || o.value.model
}
watch(()=>g.custom,()=>{
  if (!g.custom && (['compat','legacy'].includes(o.value.protocol) || (o.value.kind==='grok' && o.value.delivery!=='sync'))) {
    const prompt=o.value.prompt
    o.value=defaults(o.value.kind,'grok2api')
    o.value.prompt=prompt
    clear()
  }
})
watch(()=>g.models,()=>{
  if(!busy.value && models.value.length) o.value.model=models.value.find(m=>!/edit/i.test(m)) || models.value[0]
})
watch(()=>o.value.model,()=>{
  const opts=o.value
  if(!hasAdvancedQuality(opts) && opts.overlayType==='markup') { opts.overlayType='mask';opts.overlay=[] }
  if(!g.custom && !isGPT2(opts) && !sizes.includes(opts.size)) opts.size='1024x1024'
  if(/mini/i.test(opts.model) && opts.fidelity==='high') opts.fidelity=''
})
function zoom(img:ImageResult) {
  active.value=img
  dialog.value?.showModal()
}
async function run(resume=false) {
  if(locked.value || incompatible.value) return
  error.value=''
  let timer:ReturnType<typeof setTimeout>|undefined
  try {
    const conn=g.connection()
    busy.value=true
    const controller=new AbortController()
    task=controller
    if (!resume && o.value.kind==='gpt' && o.value.images.length && o.value.overlay.length) {
      const [source,overlay]=await Promise.all([o.value.images[0],o.value.overlay[0]].map(async url=>{
        const img=new Image()
        img.referrerPolicy='no-referrer'
        img.src=url
        await img.decode()
        return img.naturalWidth+'×'+img.naturalHeight
      }))
      if(source!==overlay) throw Error('蒙版或标注尺寸为 '+overlay+'，须与主图 '+source+' 一致')
    }
    if(resume && (!saved || saved.scope!==conn.scope || !id.value)) throw Error('请切换回创建任务时的连接')
    const options:MediaOptions=resume && saved ? saved.options : JSON.parse(JSON.stringify(o.value))
    mediaRequest(options)
    if (!resume && conn.site && options.kind==='grok' && options.images.length>5) throw Error('本站 Grok 图片编辑最多支持 5 张参考图')
    if(!resume) {
      if(id.value && !result.value && !images.value.length && !confirm('原任务可能仍在计费。确定提交新任务？')) return
      clear()
      saved={options,scope:conn.scope}
    }
    controller.signal.throwIfAborted()
    status.value=resume?'正在查询原任务…':'正在提交…'
    timer=setTimeout(()=>controller.abort('timeout'),options.timeout*60000)
    if (window.innerWidth < 1024) outputPanel.value?.scrollIntoView({block:'center'})
    const progress=(job:string,message:string)=>{id.value=job;status.value=message}
    if(options.kind==='video') {
      result.value=await generate(options,conn,controller.signal,progress,resume?id.value:'')
      status.value='生成完成'
    } else {
      images.value=await generateImages(options,conn,controller.signal,progress,img=>{partial.value=img},resume?id.value:'')
      status.value='已返回 '+images.value.length+' / '+options.count+' 张图片'
    }
  } catch(e) {
    status.value=''
    const reason=detail(e)
    error.value=task?.signal.aborted ? (task.signal.reason==='timeout'?'等待超时。':'已停止等待。')+'上游可能仍会生成并计费。' :
      reason.includes('Image generation is not enabled')?'当前分组未开启生图权限。':reason
  } finally {clearTimeout(timer);task=undefined;busy.value=false;partial.value=undefined}
}
onUnmounted(()=>{task?.abort();clear()})
</script>

<template>
  <AppLayout>
    <div class="mx-auto max-w-7xl space-y-4 text-sm text-gray-800 dark:text-gray-100">
      <div class="card p-4"><ConnectionBar :g="g" :busy="locked" media/></div>
      <div class="grid items-start gap-5 lg:grid-cols-[minmax(350px,420px)_minmax(0,1fr)]">
        <div class="card min-w-0 p-4 md:p-5">
          <fieldset :disabled="locked" class="min-w-0 space-y-4">
            <div class="flex rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
              <button v-for="(label,k) in labels" :key="k" class="flex-1 rounded-lg py-2.5 text-xs font-medium" :class="o.kind===k?'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-400':''" :aria-pressed="o.kind===k" @click="o.kind!==k && choose(k)">{{ label }}</button>
            </div>
            <label v-if="o.kind!=='gpt'" class="block">接口协议
              <select class="input mt-1.5" :value="o.protocol" @change="choose(o.kind,($event.target as HTMLSelectElement).value as Protocol); ($event.target as HTMLSelectElement).value=o.protocol">
                <option value="xai">xAI 官方兼容</option>
                <option value="grok2api">Grok2API · v3.2</option>
                <option v-if="g.custom" value="compat">兼容版 · {{ video?'/videos':'size' }}</option>
                <option v-if="video && g.custom" value="legacy">旧版 · /chat/completions</option>
              </select>
            </label>
            <div class="block">模型
              <span class="relative mt-1.5 block">
                <input v-model.trim="o.model" aria-label="模型" class="input !pr-10" placeholder="选择或输入模型 ID" @focus="($event.target as HTMLInputElement).select()">
                <span v-if="models.length" class="absolute inset-y-0 right-1 flex w-9 items-center justify-center">
                  <Icon name="chevronDown" size="sm"/>
                  <select v-model="o.model" aria-label="可用模型" class="absolute inset-0 w-full cursor-pointer opacity-0"><option v-for="m in models" :key="m" :value="m">{{ m }}</option></select>
                </span>
              </span>
            </div>
            <label class="block">提示词
              <textarea v-model="o.prompt" class="input mt-1.5" rows="4" :placeholder="video?'描述主体、动作、镜头运动和声音…':'描述画面、构图、光线和风格…'"/>
            </label>
            <StudioControls :key="o.kind+o.protocol" v-model="o" :custom="g.custom" @reading="value=>readers+=value?1:-1"/>
            <p v-if="incompatible" class="text-amber-600" role="alert">{{ incompatible }}</p>
          </fieldset>
          <div class="mt-4 space-y-2">
            <button v-if="busy" class="btn btn-secondary w-full" @click="task?.abort()">停止等待</button>
            <button v-else class="btn btn-primary w-full" :disabled="locked || !!incompatible || !o.model.trim()" @click="run()">
              <Icon name="sparkles"/>{{ readers?'读取素材中…':video?(o.mode==='edit'?'编辑视频':o.mode==='extend'?'延长视频':'生成视频'):'生成 '+o.count+' 张图片' }}
            </button>
            <p v-if="error" role="alert" class="break-words text-sm text-amber-600">{{ error }}</p>
            <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">按所选渠道计费，张数、质量、分辨率与时长可能影响费用。部分参数需要上游模型支持。</p>
          </div>
        </div>
        <section ref="outputPanel" class="card flex min-h-72 min-w-0 flex-col items-center justify-center gap-4 p-4 lg:sticky lg:top-20 lg:max-h-[calc(100dvh-6rem)] lg:min-h-[55vh] lg:overflow-y-auto">
          <div v-if="images.length" class="w-full space-y-3 overflow-auto">
            <div class="grid gap-4" :class="images.length>1?'sm:grid-cols-2':''">
              <figure v-for="(img,i) in images" :key="i" class="min-w-0">
                <button class="block w-full cursor-zoom-in rounded-xl bg-gray-100 dark:bg-dark-900" :aria-label="'放大第 '+(i+1)+' 张'" @click="zoom(img)">
                  <img :src="img.url" class="mx-auto max-h-[55vh] w-full rounded-xl object-contain" referrerpolicy="no-referrer" :alt="'生成结果 '+(i+1)">
                </button>
                <figcaption class="mt-2 flex items-center justify-between gap-2 text-xs">
                  <span class="text-gray-500">#{{ i+1 }} · {{ img.ext.toUpperCase() }}</span>
                  <a :href="img.url" :download="'image-'+(i+1)+'.'+img.ext" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-primary-600 dark:text-primary-400"><Icon name="download" size="sm"/>打开或下载</a>
                </figcaption>
                <details v-if="img.revised" class="my-2 text-xs"><summary class="cursor-pointer">实际提示词</summary><p class="mt-2 whitespace-pre-wrap break-words">{{ img.revised }}</p></details>
              </figure>
            </div>
          </div>
          <template v-else-if="result">
            <video :src="result" controls playsinline class="max-h-[62vh] max-w-full rounded-xl" @error="error='暂时无法预览，请打开原视频查看'"/>
            <a :href="result" target="_blank" rel="noreferrer noopener" download="video.mp4" class="btn btn-secondary"><Icon name="download"/>打开或下载视频</a>
          </template>
          <img v-else-if="partial" :src="partial.url" class="max-h-[55vh] rounded-xl object-contain" alt="生成中预览" referrerpolicy="no-referrer">
          <template v-else>
            <div class="rounded-2xl bg-primary-500/10 p-5 text-primary-500"><Icon :name="busy?'refresh':video?'play':'sparkles'" :class="{ 'animate-spin':busy }" size="xl"/></div>
            <strong v-if="!busy" class="text-base">{{ video?'视频预览':'图片预览' }}</strong>
            <p v-if="!busy" class="text-center text-gray-500">{{ error?'请检查参数和渠道后重试':'生成结果会显示在这里，请及时下载保存' }}</p>
          </template>
          <p v-if="status" role="status" class="text-center text-sm">{{ status }}</p>
          <p v-if="id" class="max-w-full break-all text-xs text-gray-500">任务编号 {{ id }}</p>
          <button v-if="id && !busy && !result && !images.length" class="btn btn-secondary" :disabled="locked" @click="run(true)">继续查询原任务</button>
        </section>
      </div>
    </div>
    <dialog ref="dialog" class="m-auto max-h-[95dvh] max-w-[96vw] rounded-2xl p-3 backdrop:bg-black/70 dark:bg-dark-900 dark:text-white">
      <button class="mb-2 ml-auto block p-2" aria-label="关闭预览" @click="dialog?.close()"><Icon name="x"/></button>
      <img v-if="active" :src="active.url" class="max-h-[82dvh] max-w-full object-contain" alt="大图预览" referrerpolicy="no-referrer">
    </dialog>
  </AppLayout>
</template>
