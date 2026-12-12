<script setup lang="ts">
import { computed, onUnmounted, reactive, ref, watch } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import ConnectionBar from './ConnectionBar.vue'
import { detail, useGateway } from './gateway'
import { generate, type Kind, type MediaOptions } from './media'

const g = useGateway()
const labels = { gpt:'GPT 图片', grok:'Grok 图片', video:'Grok 视频' }
const options = reactive<MediaOptions>({kind:'gpt',prompt:'',protocol:'xai',model:'',duration:6,aspect:'1:1'})
const video = computed(() => options.kind==='video')
const ratios = computed(() => video.value ? ['16:9','9:16'] : ['1:1','16:9','9:16'])
const unavailable = computed(() => {
  if (g.custom || !g.current?.group) return ''
  const group = g.current.group
  if (options.kind === 'gpt' && !['openai','composite'].includes(group.platform)) return '请选择 OpenAI 生图分组的密钥'
  if (options.kind !== 'gpt' && !['grok','composite'].includes(group.platform)) return '请选择 Grok 分组的密钥'
  if (!video.value && group.allow_image_generation === false) return '「' + group.name + '」未开启生图权限，请切换到已开通的密钥'
  return ''
})
const error = ref('')
const status = ref('')
const result = ref('')
const busy = ref(false)
const id = ref('')
const scope = ref('')
let task: AbortController | undefined
function clearResult() {
  if (result.value.startsWith('blob:')) URL.revokeObjectURL(result.value)
  result.value = ''
  id.value = ''
  status.value = ''
  error.value = ''
}
function choose(kind: Kind) {
  clearResult()
  if (kind !== 'video' && options.protocol === 'legacy') options.protocol = 'grok2api'
  options.kind = kind
  options.aspect = video.value ? '16:9' : '1:1'
  setModel()
}
function setModel() {
  const preferred = {gpt:'gpt-image-1',grok:'grok-imagine-image',video:'grok-imagine-video'}[options.kind]
  const pattern = {gpt:/gpt-image/i,grok:/grok.*image/i,video:/grok.*video/i}[options.kind]
  options.model = g.models.find(m => pattern.test(m) && !/edit/i.test(m)) || preferred
}
watch(() => g.models, setModel, { immediate:true })
watch(() => g.custom, custom => { options.protocol = custom ? 'grok2api' : 'xai' })
async function run(resume = false) {
  if (busy.value || unavailable.value) return
  error.value = ''
  try {
    const conn = g.connection()
    if (resume && scope.value !== conn.scope) throw Error('请切换回创建任务时的连接')
    if (!resume) clearResult()
    busy.value = true
    status.value = resume ? '查询任务中' : '正在提交…'
    task = new AbortController()
    scope.value = conn.scope
    result.value = await generate({...options},conn,task.signal,(job,text) => {
      id.value = job
      status.value = text
    },resume ? id.value : '')
    status.value = '生成完成'
  } catch (e) {
    status.value = ''
    error.value = task?.signal.aborted ? '已停止等待，上游可能仍会生成和计费。' : detail(e)
  } finally { task = undefined; busy.value = false }
}
onUnmounted(() => { task?.abort(); clearResult() })
</script>

<template>
  <AppLayout>
    <div class="mx-auto max-w-6xl space-y-5 text-sm text-gray-800 dark:text-gray-100">
      <div class="card p-4"><ConnectionBar :g="g" :busy="busy" media/></div>
      <div class="grid gap-5 xl:grid-cols-[380px_minmax(0,1fr)]">
        <fieldset class="card min-w-0 space-y-5 p-5" :disabled="busy">
          <div class="flex rounded-xl bg-gray-100 p-1 dark:bg-dark-900">
            <button v-for="(label,k) in labels" :key="k" class="flex-1 rounded-lg py-2 text-xs font-medium" :class="options.kind===k ? 'bg-white text-primary-600 shadow-sm dark:bg-dark-700 dark:text-primary-400' : ''" @click="choose(k)">{{ label }}</button>
          </div>
          <label v-if="options.kind!=='gpt'" class="block">Grok 接口
            <select v-model="options.protocol" class="input mt-2">
              <option value="xai">本站 / xAI 兼容</option>
              <option value="grok2api">Grok2API {{ video ? '· /videos' : '· /images/generations' }}</option>
              <option v-if="video" value="legacy">旧版 · /chat/completions</option>
            </select>
          </label>
          <label class="block">模型
            <input v-model.trim="options.model" list="ai-models" class="input mt-2" placeholder="选择或输入模型 ID" @focus="($event.target as HTMLInputElement).select()">
          </label>
          <label class="block">提示词
            <textarea v-model="options.prompt" class="input mt-2" rows="6" :placeholder="video ? '描述主体、动作、镜头运动和氛围…' : '描述想要的画面、光影和风格…'"/>
          </label>
          <div class="flex gap-3">
            <label class="flex-1">画幅
              <select v-model="options.aspect" class="input mt-2">
                <option v-for="ratio in ratios" :key="ratio" :value="ratio">{{ ratio==='1:1' ? '方形' : ratio==='16:9' ? '横向' : '竖向' }} {{ options.kind==='gpt'||(!video&&options.protocol==='grok2api') ? ({'16:9':'3:2','9:16':'2:3'}[ratio] || ratio) : ratio }}</option>
              </select>
            </label>
            <label v-if="video" class="flex-1">时长
              <select v-model="options.duration" class="input mt-2"><option v-for="s in [6,10]" :key="s" :value="s">{{ s }} 秒</option></select>
            </label>
          </div>
          <p v-if="unavailable" class="text-amber-600" role="alert">{{ unavailable }}</p>
          <button class="btn btn-primary w-full" :disabled="!!unavailable || !options.prompt.trim() || !options.model" @click="run()"><Icon name="sparkles"/>生成{{ video ? '视频' : '图片' }}</button>
          <p class="text-xs leading-5 text-gray-500 dark:text-gray-400">请选用已开通对应模型的密钥。费用由所选渠道结算，生成结果请及时保存。</p>
        </fieldset>
        <section class="card flex min-h-72 min-w-0 flex-col items-center justify-center gap-4 p-5 text-center">
          <template v-if="result">
            <video v-if="video" :src="result" controls playsinline class="max-h-[62vh] max-w-full rounded-xl" @error="error='暂时无法预览，请打开原视频查看'"/>
            <img v-else :src="result" class="max-h-[62vh] max-w-full rounded-xl object-contain" referrerpolicy="no-referrer" alt="生成结果">
            <a :href="result" target="_blank" rel="noreferrer noopener" :download="video?'video.mp4':'image.png'" class="btn btn-secondary"><Icon name="download"/>打开或下载{{ video ? '视频' : '图片' }}</a>
          </template>
          <template v-else>
            <div class="rounded-2xl bg-primary-500/10 p-5 text-primary-500"><Icon :name="busy?'refresh':video?'play':'sparkles'" :class="{ 'animate-spin':busy }" size="xl"/></div>
            <strong class="text-base">{{ status || (video?'视频预览':'图片预览') }}</strong>
            <p v-if="!busy && !error" class="text-gray-500">输入提示词后，生成结果将显示在这里</p>
          </template>
          <p v-if="id" class="max-w-full break-all text-xs text-gray-500">任务编号 {{ id }}</p>
          <p v-if="error" role="alert" class="break-all text-sm text-amber-600">{{ error }}</p>
          <button v-if="busy" class="btn btn-secondary" @click="task?.abort()">停止等待</button>
          <button v-else-if="id && !result" class="btn btn-secondary" @click="run(true)">继续查询原任务</button>
        </section>
      </div>
    </div>
  </AppLayout>
</template>
