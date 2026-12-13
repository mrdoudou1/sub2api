<script setup lang="ts">
import { computed, watch, ref, onUnmounted } from 'vue'
import MaskEditor from './MaskEditor.vue'
import StudioImages from './StudioImages.vue'
import { advancedVideo, extra, hasAdvancedQuality, hasRefs, isClassic, isGPT2, isV15,
  largeSizes, sizeLabel, ratios, sizes, wide, type MediaOptions } from './mediaOptions'

const o=defineModel<MediaOptions>({required:true})
const props=defineProps<{custom:boolean}>()
const sourceVideo=defineModel<File>('sourceVideo')
const sourceURL=ref('')
const sourceError=ref('')
watch(sourceVideo,file=>{
  if(sourceURL.value)URL.revokeObjectURL(sourceURL.value)
  sourceURL.value=file?URL.createObjectURL(file):''
},{immediate:true})
onUnmounted(()=>{if(sourceURL.value)URL.revokeObjectURL(sourceURL.value)})
function chooseSource(e:Event){
 const input=e.target as HTMLInputElement
 const file=input.files?.[0]
 input.value=''
 if(!file)return
 if(file.size>128*1024*1024 || !file.name.toLowerCase().endsWith('.mp4')){sourceError.value='请选择不超过 128 MB 的 MP4';return}
 sourceError.value=''
 sourceVideo.value=file
 o.value.videoUrl=''
}
const emit=defineEmits<{reading:[active:boolean]}>()
const video=computed(()=>o.value.kind==='video')
const gpt=computed(()=>o.value.kind==='gpt')
const classic=computed(()=>isClassic(o.value))
const modern=computed(()=>advancedVideo(o.value))
const hasSource=computed(()=>o.value.images.length>0)
const special=computed(()=>gpt.value && ['svg','gif'].includes(o.value.format))
const streamable=computed(()=>!special.value && o.value.count===1 && (gpt.value || (props.custom && o.value.protocol==='grok2api')))
const native=computed(()=>o.value.protocol==='xai')
const maxSeconds=computed(()=>o.value.mode==='extend'||(!isV15(o.value)&&hasSource.value)?10:15)
const aspects=computed(()=>{
  if (o.value.protocol==='compat') return ['16:9','9:16','1:1']
  if (o.value.protocol==='legacy') return ['16:9','9:16','1:1','3:2','2:3']
  if (video.value) return native.value?[...ratios,...wide]:ratios
  return ['auto',...ratios,...extra,...(native.value?wide:[])]
})
const qualities=computed(()=>gpt.value?['low','medium','high',...(hasAdvancedQuality(o.value)?['xhigh','max']:[])]:['low','medium'])
const qualityNames:Record<string,string>={low:'低',medium:'中',high:'高',xhigh:'超高',max:'最大'}
const resolutions=computed(()=>['480p','720p',...(isV15(o.value)&&!hasRefs(o.value)&&o.value.protocol!=='legacy'?['1080p']:[])])
const allowFirst=computed(()=>!hasRefs(o.value)||classic.value||(modern.value&&native.value))
const canGuide=computed(()=>!classic.value && (!o.value.first.length || (modern.value&&native.value)))
const formats=[{id:'png',name:'PNG'},{id:'jpeg',name:'JPEG'},{id:'webp',name:'WebP'},{id:'gif',name:'GIF · 预览版'},{id:'svg',name:'SVG · 预览版'}]
function reading(value:boolean) { emit('reading',value) }
watch(special,on=>{if(on) o.value.count=1})
watch(streamable,on=>{if(!on && o.value.delivery==='stream') o.value.delivery='sync'})
watch(()=>o.value.format,format=>{
  if (!['png','webp'].includes(format) && o.value.background==='transparent') o.value.background=''
  if (format==='gif') o.value.overlay=[]
})
watch(()=>[o.value,o.value.images[0]] as const,([current,v],[prior,prev])=>{if(current===prior && prev && v!==prev)o.value.overlay=[]})
watch(hasSource,on=>{if(!on) o.value.overlay=[]})
watch(qualities,list=>{if(!list.includes(o.value.quality)) o.value.quality=''})
watch(aspects,list=>{if(!list.includes(o.value.aspect)) o.value.aspect=list[0]})
watch(resolutions,list=>{if(video.value&&!list.includes(o.value.resolution)) o.value.resolution='720p'})
watch(maxSeconds,max=>{if(o.value.duration>max) o.value.duration=max})
watch(()=>o.value.delivery,value=>{ if(value==='deferred') o.value.response='url' })
watch(()=>o.value.mode,mode=>{
  if (mode!=='generate' && o.value.protocol==='grok2api' && isV15(o.value)) o.value.model='grok-imagine-video'
  if(mode==='extend') o.value.duration=Math.max(2,Math.min(10,o.value.duration))
})
watch(modern,on=>{
  if(!on) {
    o.value.last=[]
    o.value.keyframes=[]
    o.value.voices=''
  }
})
function addFrame() {
  const rows=o.value.keyframes
  const last=rows.length?Number(rows[rows.length-1].time):0
  rows.push({images:[],time:Math.round((last+o.value.duration)*1.5)/3})
}
</script>

<template>
  <section class="controls space-y-4">
    <template v-if="!video">
      <div class="pair" :class="{'!grid-cols-[minmax(0,1fr)_6.25rem]':gpt || o.protocol==='compat'}">
        <label v-if="gpt || o.protocol==='compat'">图片尺寸
          <select v-model="o.size" class="input">
            <option v-for="s in sizes" :key="s" :value="s">{{ sizeLabel(s) }}</option>
            <template v-if="gpt && (isGPT2(o) || custom)">
              <option v-for="s in largeSizes" :key="s" :value="s">{{ sizeLabel(s) }}</option>
              <option v-if="gpt" value="custom">自定义尺寸</option>
            </template>
          </select>
        </label>
        <label v-else>画面比例<select v-model="o.aspect" class="input"><option v-for="v in aspects" :key="v" :value="v">{{ v==='auto'?'自动':v }}</option></select></label>
        <label>生成张数<select v-model="o.count" class="input" :disabled="special"><option v-for="n in 10" :key="n" :value="n">{{ n }} 张</option></select></label>
      </div>
      <div v-if="gpt && o.size==='custom'" class="pair">
        <label>宽度（px）<input v-model.number="o.width" class="input" type="number" min="16" max="3840" step="16"></label>
        <label>高度（px）<input v-model.number="o.height" class="input" type="number" min="16" max="3840" step="16"></label>
      </div>
      <div class="pair">
        <label v-if="gpt || /image-2\.0/i.test(o.model) || o.protocol==='grok2api'">生成质量
          <select v-model="o.quality" class="input"><option value="">自动</option><option v-for="q in qualities" :key="q" :value="q">{{ qualityNames[q] }}</option></select>
        </label>
        <label v-if="gpt">输出格式<select v-model="o.format" class="input"><option v-for="fmt in formats" :key="fmt.id" :value="fmt.id">{{ fmt.name }}</option></select></label>
        <template v-else>
          <label v-if="o.protocol!=='compat'">图片尺寸<select v-model="o.resolution" class="input"><option value="1k">1K</option><option value="2k">2K</option></select></label>
          <label>返回格式<select v-model="o.response" class="input" :disabled="o.delivery==='deferred'"><option value="">默认</option><option value="url">URL</option><option value="b64_json">Base64</option></select></label>
        </template>
      </div>
      <StudioImages v-model="o.images" title="参考图（可选）" :max="gpt?16:custom && o.protocol==='grok2api'?8:5" @reading="reading"/>
      <p v-if="hasSource" class="hint">已切换到图片编辑接口，第一张为主图。请使用支持编辑的模型。</p>
      <div v-if="gpt && hasSource && o.format!=='gif'" class="space-y-3">
        <MaskEditor :source="o.images[0]" @apply="mask=>{o.overlayType='mask';o.overlay=[mask]}"/>
        <div class="pair">
          <label v-if="!isGPT2(o)">输入保真度<select v-model="o.fidelity" class="input"><option value="">默认</option><option value="low">低</option><option v-if="!o.model.includes('mini')" value="high">高</option></select></label>
          <label v-if="hasAdvancedQuality(o)">叠加方式<select v-model="o.overlayType" class="input"><option value="mask">局部蒙版</option><option value="markup">图片标注</option></select></label>
        </div>
        <StudioImages v-model="o.overlay" :title="o.overlayType==='mask'?'蒙版（可选）':'标注（可选）'" :max="1" png @reading="reading"/>
        <p class="hint">使用与主图尺寸一致、带透明区域的 PNG。</p>
      </div>
      <div v-if="gpt && o.format==='gif'" class="pair">
        <label>帧数（2–16）<input v-model.number="o.frames" type="number" min="2" max="16" class="input"></label>
        <label>每帧毫秒数<input v-model.number="o.delay" type="number" min="10" step="10" class="input"></label>
      </div>
      <div v-if="gpt && o.format==='svg'" class="pair">
        <label>SVG 绘制模型<input v-model.trim="o.svgModel" class="input" placeholder="可选"></label>
        <label>绘制推理强度<select v-model="o.svgEffort" :disabled="!o.svgModel" class="input"><option value="">默认</option><option v-for="s in ['none','minimal','low','medium','high','xhigh','max']" :key="s">{{ s }}</option></select></label>
      </div>
      <p v-if="special" class="hint">需要渠道开通对应预览功能。仅支持普通生成单张结果。</p>
    </template>
    <template v-else>
      <label v-if="!classic">视频任务
        <select v-model="o.mode" class="input"><option value="generate">生成视频</option><option value="edit">编辑视频</option><option value="extend">延长视频</option></select>
      </label>
      <div v-if="o.mode!=='generate'" class="space-y-2">
        <label v-if="!sourceVideo">源视频地址<input v-model.trim="o.videoUrl" type="url" class="input" placeholder="https://…/video.mp4"></label>
        <video v-if="sourceURL" :src="sourceURL" controls playsinline class="max-h-52 w-full rounded-xl"/>
        <div class="flex items-center gap-2">
          <label class="btn btn-secondary cursor-pointer">{{ sourceVideo?'替换视频':'上传本地 MP4' }}<input hidden type="file" accept="video/mp4,.mp4" @change="chooseSource"></label>
          <button v-if="sourceVideo" class="text-xs" @click="sourceVideo=undefined">移除视频</button>
        </div>
        <p v-if="sourceError" role="alert">{{ sourceError }}</p>
        <p class="hint">本地 MP4 最多 128 MB，随作品保存，生成期间通过限时链接提供给上游。延长时只设置新增秒数。</p>
      </div>
      <div class="pair">
        <label v-if="o.mode!=='edit'">{{ o.mode==='extend'?'延长时长':'视频时长' }}
          <select v-model="o.duration" class="input"><option v-for="n in maxSeconds" :key="n" :value="n" :disabled="o.mode==='extend' && n<2">{{ n }} 秒</option></select>
        </label>
        <label v-if="o.mode==='generate'">分辨率<select v-model="o.resolution" class="input"><option v-for="res in resolutions" :key="res">{{ res }}</option></select></label>
      </div>
      <template v-if="o.mode==='generate'">
        <div class="pair">
          <label v-if="classic || !o.first.length || hasRefs(o)">画面比例<select v-model="o.aspect" class="input"><option v-for="v in aspects" :key="v">{{ v }}</option></select></label>
          <label v-if="native">音轨<select v-model="o.audio" class="input"><option value="">模型默认</option><option value="on">生成声音</option><option value="off" :disabled="!!o.voices">静音</option></select></label>
          <label v-if="o.protocol==='legacy'">视频预设<select v-model="o.preset" class="input"><option v-for="p in ['normal','fun','custom']" :key="p">{{ p }}</option></select></label>
        </div>
        <div class="grid gap-3" :class="{'sm:grid-cols-2':modern && native}">
          <StudioImages v-if="allowFirst || o.first.length" v-model="o.first" title="首帧（可选）" :max="1" @reading="reading"/>
          <StudioImages v-if="modern && native" v-model="o.last" title="尾帧（可选）" :max="1" @reading="reading"/>
        </div>
        <StudioImages v-if="canGuide || o.images.length" v-model="o.images" title="参考图（可选）" :max="modern && native?14:7" @reading="reading"/>
        <p class="hint">首帧决定起始画面，参考图用于保持主体和风格。{{ hasRefs(o)?'参考模式最高 720p。':'' }}</p>
        <label v-if="modern && canGuide && o.audio!=='off'">参考音色（最多 3 个）<input v-model.trim="o.voices" class="input" placeholder="音色 ID，用逗号分隔，如 eve, leo"></label>
        <div v-if="modern && native" class="space-y-3">
          <div v-for="(frame,i) in o.keyframes" :key="i" class="space-y-2 rounded-xl border p-3 dark:border-dark-600">
            <StudioImages v-model="frame.images" :max="1" :title="'关键帧 '+(i+1)" @reading="reading"/>
            <div class="flex items-end gap-3"><label class="flex-1">出现时间（秒）<input v-model.number="frame.time" type="number" class="input" min="0" :max="o.duration" step="0.3333333333333333"></label>
              <button class="btn btn-secondary" @click="o.keyframes.splice(i,1)">移除</button></div>
          </div>
          <button v-if="o.keyframes.length<4" class="text-sm text-primary-600 dark:text-primary-400" @click="addFrame">＋ 添加关键帧（最多 4 帧）</button>
        </div>
      </template>
    </template>
    <details v-if="video || gpt || streamable || (custom && native)" class="border-t pt-3 dark:border-dark-600">
      <summary class="cursor-pointer font-medium">高级参数</summary>
      <div class="mt-3 space-y-4">
        <template v-if="gpt">
          <div class="pair">
            <label>背景<select v-model="o.background" class="input"><option value="">自动</option><option value="opaque">不透明</option><option v-if="['png','webp'].includes(o.format)" value="transparent">透明</option></select></label>
            <label>构图复杂度<select v-model="o.complexity" class="input"><option value="">默认</option><option value="low">低</option><option value="medium">中</option><option value="high">高</option></select></label>
            <label>内容审核<select v-model="o.moderation" class="input"><option value="">默认</option><option value="auto">自动</option><option value="low">低</option></select></label>
            <label v-if="['jpeg','webp'].includes(o.format)">压缩质量 {{ o.compression }}%<input v-model.number="o.compression" type="range" min="0" max="100" class="mt-3 w-full accent-primary-600"></label>
          </div>
          <label>安全标识（可选）<input v-model.trim="o.safetyId" class="input" maxlength="64" placeholder="使用匿名标识，不填个人信息"></label>
        </template>
        <div v-if="!video && (streamable || (custom && native))" class="pair">
          <label>返回方式<select v-model="o.delivery" class="input"><option value="sync">普通生成</option><option v-if="streamable" value="stream">渐进预览</option><option v-if="!gpt && custom && native" value="deferred">异步任务</option></select></label>
          <label v-if="o.delivery==='stream'">中间预览张数<select v-model="o.partial" class="input"><option v-for="n in [0,1,2,3]" :key="n" :value="n">{{ n }}</option></select></label>
        </div>
        <div v-if="video || o.delivery==='deferred'" class="pair">
          <label>查询间隔（秒）<input v-model.number="o.interval" class="input" type="number" min="2" max="60"></label>
          <label>等待上限（分钟）<input v-model.number="o.timeout" class="input" type="number" min="1" max="60"></label>
        </div>
      </div>
    </details>
  </section>
</template>
<style scoped>
.pair { @apply grid grid-cols-2 gap-3; }
label { @apply block min-w-0 text-xs font-medium text-gray-600 dark:text-gray-300; }
.input { @apply mt-1.5 py-2 pl-3 pr-2; }
.hint { @apply text-xs leading-5 text-gray-500 dark:text-gray-400; }
</style>
