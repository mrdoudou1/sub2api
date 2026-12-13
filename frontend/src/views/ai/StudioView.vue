<script setup lang="ts">
import { onBeforeRouteLeave } from 'vue-router'
import { nextTick, computed, onUnmounted, ref, watch } from 'vue'
import Select from '@/components/common/Select.vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ConnectionBar from './ConnectionBar.vue'
import StudioControls from './StudioControls.vue'
import { detail, useGateway } from './gateway'
import PromptRefiner from './PromptRefiner.vue'
import { apiClient } from '@/api/client'
import { defaults, hasAdvancedQuality, isGPT2, mediaRequest, sizes, type Kind, type MediaOptions, type Protocol } from './mediaOptions'

import { useAuthStore } from '@/stores/auth'
import StudioGallery from './StudioGallery.vue'
import { errorText, readSettings, workFile, type Work } from './studioHistory'

const owner=useAuthStore().user?.id
const gallery=ref<InstanceType<typeof StudioGallery>>()
const editor=ref<HTMLElement>()
const sourceVideo=ref<File>()
const restoring=ref(false)
const note=ref('')
let approvedRelay=''
let keepModel=''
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
const modelOptions=computed(()=>models.value.map(value=>({value,label:value})))
const busy=ref(false)
const readers=ref(0)
const locked=computed(()=>busy.value || restoring.value || readers.value>0)
const error=ref('')
let task:AbortController|undefined
function clear() {
  sourceVideo.value=undefined
  note.value=''
  error.value=''
}
function choose(kind:Kind, protocol:Protocol='xai') {
  if(locked.value) return
  const current=o.value
  const prompt=current.prompt
  if ((current.images.length || current.first.length || current.last.length || current.keyframes.length || current.videoUrl || sourceVideo.value)
    && !confirm('切换后将清空当前素材，提示词会保留。继续吗？')) return
  clear()
  o.value=defaults(kind,protocol)
  o.value.prompt=prompt
  if(kind==='grok' && !g.custom) o.value.response='b64_json'
  o.value.model=models.value.find(m=>!/edit/i.test(m)) || o.value.model
}
watch(()=>g.custom,()=>{
  if (!g.custom && (['compat','legacy'].includes(o.value.protocol) || (o.value.kind==='grok' && o.value.delivery!=='sync'))) {
    const prompt=o.value.prompt
    o.value=defaults(o.value.kind,'xai')
    o.value.prompt=prompt
    clear()
  }
})
watch(()=>g.models,()=>{
  if(!locked.value && o.value.model!==keepModel && models.value.length) o.value.model=models.value.find(m=>!/edit/i.test(m)) || models.value[0]
})
watch(()=>o.value.model,()=>{
  const opts=o.value
  if(!hasAdvancedQuality(opts) && opts.overlayType==='markup') { opts.overlayType='mask';opts.overlay=[] }
  if(opts.kind==='gpt' && !g.custom && !isGPT2(opts) && !sizes.includes(opts.size)) opts.size='1024x1024'
  if(/mini/i.test(opts.model) && opts.fidelity==='high') opts.fidelity=''
})
function reference(row:Work,source:string){
  if(locked.value)return
  clear()
  const opts=defaults(row.kind)
  opts.images=[source]
  opts.model=row.summary.model
  if(row.kind==='grok' && !g.custom)opts.response='b64_json'
  keepModel=opts.model
  o.value=opts
  note.value='已载入当前图片，请描述需要修改的内容'
  editor.value?.scrollTo({top:0})
  if(window.innerWidth<1024)editor.value?.scrollIntoView({block:'start'})
}
async function restore(row:Work,retry:boolean) {
  if(locked.value)return
  restoring.value=true
  error.value=''
  let submit=false
  try {
    const data=await readSettings(row.id)
    if(!owner || data.owner!==owner)throw Error('登录状态已变化，请刷新页面')
    if(data.custom!==g.custom)throw Error('请先切换到'+(data.custom?'自定义中转站':'当前账号')+'，再载入作品')
    const key=g.keys.find(k=>k.id===data.keyId)
    const restored={...defaults(row.kind),...data.options}
    if(restored.protocol==='grok2api')restored.protocol='xai'
    if(retry && !confirm('将使用'+(data.custom?'当前自定义中转站':key?.name || '当前密钥')+'重新生成'+(row.kind==='video'?'视频':restored.count+' 张图片')+'，会产生新的费用。继续吗？'))return
    const local=restored.localVideo?new File([await workFile(false,row.id,'source')],'source.mp4',{type:'video/mp4'}):undefined
    clear()
    sourceVideo.value=local
    if(key && !data.custom)g.selected=key.id
    keepModel=restored.model
    o.value=restored
    await nextTick()
    editor.value?.scrollTo({top:0})
    if(window.innerWidth<1024)editor.value?.scrollIntoView({block:'start'})
    note.value='已载入提示词、参考素材和生成参数'+(!key&&!data.custom?'，请确认当前密钥':'')
    submit=retry
  }catch(e){error.value=errorText(e)}
  finally{restoring.value=false}
  if(submit)await run()
}
function selectGrok(){
  if(!g.custom && g.current?.group?.platform!=='grok'){
    const key=g.keys.find(k=>k.group?.platform==='grok')
    if(key)g.selected=key.id
  }
}
function toVideo(source:string|File,mode:'generate'|'edit'|'extend'){
  if(locked.value)return
  clear()
  selectGrok()
  const opts=defaults('video')
  if(typeof source==='string'){
    opts.first=[source]
    opts.model=g.models.find(m=>/grok.*video/i.test(m))||opts.model
  }else sourceVideo.value=source
  opts.mode=mode
  keepModel=opts.model
  o.value=opts
  editor.value?.scrollTo({top:0})
  if(window.innerWidth<1024)editor.value?.scrollIntoView({block:'start'})
  note.value=mode==='generate'?'已设为视频首帧，请描述动作和镜头。':'已载入源视频，请填写提示词。'
}
function authorize(base:string){
  if(approvedRelay===base)return true
  if(!confirm('本站服务器将向 '+base+' 提交任务。密钥在排队和执行期间加密暂存，任务结束后清除。是否继续？'))return false
  approvedRelay=base
  return true
}
async function resume(row:Work){
  if(locked.value)return
  restoring.value=true
  try{
    const data=await readSettings(row.id)
    if(data.custom && !g.custom)throw Error('请切换到创建任务时的中转站')
    const conn=data.custom?g.connection():undefined
    if(conn && !authorize(conn.base))return
    await apiClient.post('/studio/'+row.id+'/resume',conn?{base:conn.base,key:conn.key}:{})
    error.value=''
    note.value='已恢复原任务查询，不会再次提交生成。'
    gallery.value?.newest()
  }catch(e){error.value=errorText(e)}
  finally{restoring.value=false}
}
function warnLeave(e:BeforeUnloadEvent){
  if(busy.value){e.preventDefault();e.returnValue=''}
}
window.addEventListener('beforeunload',warnLeave)
onBeforeRouteLeave(()=>!(busy.value) || confirm('本次生成尚未保存。离开可能丢失结果，上游仍可能计费。确定离开？'))
async function run() {
  if(locked.value || incompatible.value) return
  error.value=''
  let timer:ReturnType<typeof setTimeout>|undefined
  try {
    const conn=g.connection()
    busy.value=true
    const controller=new AbortController()
    task=controller
    if (o.value.kind==='gpt' && o.value.images.length && o.value.overlay.length) {
      const [source,overlay]=await Promise.all([o.value.images[0],o.value.overlay[0]].map(async url=>{
        const img=new Image()
        img.referrerPolicy='no-referrer'
        img.src=url
        await img.decode()
        return img.naturalWidth+'×'+img.naturalHeight
      }))
      if(source!==overlay) throw Error('蒙版或标注尺寸为 '+overlay+'，须与主图 '+source+' 一致')
    }
    const options:MediaOptions=JSON.parse(JSON.stringify(o.value))
    options.localVideo=options.kind==='video' && options.mode!=='generate' && !!sourceVideo.value
    if(options.localVideo)options.videoUrl=''
    const request=mediaRequest(options)
    if(!conn.site && !authorize(conn.base))return
    if(conn.site && options.kind==='grok' && options.images.length>5)throw Error('本站 Grok 图片编辑最多支持 5 张参考图')
    const requestId=crypto.randomUUID()
    controller.signal.throwIfAborted()
    timer=setTimeout(()=>controller.abort('timeout'),180000)
      const body=JSON.stringify(request.body)
      if(new Blob([body]).size>48*1024*1024)throw Error('请求超过 48 MB，请压缩图片或减少素材数量')
      const form=new FormData()
      form.append('relay',JSON.stringify(conn.site?{}:{base:conn.base,key:conn.key}))
      form.append('settings',JSON.stringify({owner,request:requestId,options,custom:!conn.site,keyId:conn.site?g.selected:undefined}))
      form.append('body',body)
      if(options.localVideo && sourceVideo.value)form.append('source',sourceVideo.value)
      try{
        await apiClient.post('/studio/images',form,{headers:{'Content-Type':'multipart/form-data'},signal:controller.signal,timeout:180000})
      }catch(e){
        gallery.value?.newest()
        throw Error(errorText(e)+'。请先查看我的作品，确认任务是否已提交。')
      }
    note.value='任务已提交，可以关闭页面。在「我的作品」查看进度。'
    gallery.value?.newest()
    if(window.innerWidth<1024)gallery.value?.$el.scrollIntoView({block:'start'})
  } catch(e) {
    const reason=detail(e)
    error.value=task?.signal.aborted ? (task.signal.reason==='timeout'?'等待超时。':'已停止等待。')+'上游可能仍会生成并计费。' :
      reason.includes('Image generation is not enabled')?'当前分组未开启生图权限。':reason
  } finally {clearTimeout(timer);task=undefined;busy.value=false}
}
onUnmounted(()=>{window.removeEventListener('beforeunload',warnLeave);task?.abort();clear()})
</script>

<template>
  <AppLayout>
    <div class="space-y-3 text-sm text-gray-800 dark:text-gray-100 lg:-m-5 lg:grid lg:h-[calc(100dvh-5.5rem)] lg:grid-cols-[clamp(360px,23vw,440px)_minmax(0,1fr)] lg:grid-rows-[minmax(0,1fr)] lg:gap-3 lg:space-y-0">
        <div class="card flex min-h-0 min-w-0 flex-col overflow-hidden">
          <div ref="editor" class="min-h-0 space-y-4 overflow-y-auto p-4">
          <ConnectionBar :g="g" :busy="locked" media background-images/>
          <fieldset :disabled="locked" class="min-w-0 space-y-4">
            <div class="flex rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
              <button v-for="(label,k) in labels" :key="k" class="flex-1 rounded-lg py-2.5 text-xs font-medium" :class="o.kind===k?'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-400':''" :aria-pressed="o.kind===k" @click="o.kind!==k && choose(k)">{{ label }}</button>
            </div>
            <label v-if="o.kind!=='gpt' && g.custom" class="block">接口协议
              <select class="input mt-1.5" :value="o.protocol" @change="choose(o.kind,($event.target as HTMLSelectElement).value as Protocol); ($event.target as HTMLSelectElement).value=o.protocol">
                <option value="xai">xAI 官方兼容</option>
                <option v-if="g.custom" value="compat">兼容版 · {{ video?'/videos':'size' }}</option>
                <option v-if="video && g.custom" value="legacy">旧版 · /chat/completions</option>
              </select>
            </label>
            <div>
              <label for="studio-model" class="mb-1.5 block">模型</label>
              <Select id="studio-model" v-model="o.model" aria-label="模型" :options="modelOptions"
                :disabled="locked" searchable creatable :loading="g.loading"
                placeholder="选择或输入模型 ID" search-placeholder="搜索或输入模型 ID"
                creatable-prefix="使用" empty-text="暂无可用模型，请手动输入模型 ID"/>
            </div>
            <div class="flex items-center justify-between"><label for="studio-prompt">提示词</label><PromptRefiner v-model="o.prompt" :g="g" :video="video"/></div>
            <div>
              <textarea id="studio-prompt" v-model="o.prompt" class="input mt-1.5" rows="4" :placeholder="video?'描述主体、动作、镜头运动和声音…':'描述画面、构图、光线和风格…'"/>
            </div>
            <StudioControls v-model:source-video="sourceVideo" :key="o.kind+o.protocol" v-model="o" :custom="g.custom" @reading="value=>readers+=value?1:-1"/>
            <p v-if="incompatible" class="text-amber-600" role="alert">{{ incompatible }}</p>
          </fieldset>
          </div>
          <div class="mt-auto space-y-2 border-t border-gray-200 p-3 dark:border-dark-700">
            <button v-if="busy" disabled class="btn btn-secondary w-full">正在提交，请稍候…</button>
            <button v-else class="btn btn-primary w-full" :disabled="locked || !!incompatible || !o.model.trim()" @click="run()">
              <Icon name="sparkles"/>{{ readers?'读取素材中…':video?(o.mode==='edit'?'编辑视频':o.mode==='extend'?'延长视频':'生成视频'):'生成 '+o.count+' 张图片' }}
            </button>
            <p v-if="note && !error" role="status" class="text-xs text-primary-600 dark:text-primary-400">{{ note }}</p>
            <p v-if="error" role="alert" class="break-words text-sm text-amber-600">{{ error }}</p>
            <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">按所选渠道计费。作品和配置保存在本站，管理员可查看作品。</p>
          </div>
        </div>
        <StudioGallery ref="gallery" :locked="locked" @restore="restore" @reference="reference" @video="toVideo" @resume="resume"/>
    </div>
  </AppLayout>
</template>
