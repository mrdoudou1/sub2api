<script setup lang="ts">
import { ref } from 'vue'
const props=defineProps<{source:string}>()
const emit=defineEmits<{apply:[mask:string]}>()
const dialog=ref<HTMLDialogElement>(),canvas=ref<HTMLCanvasElement>()
const brush=ref(36),erase=ref(false),ready=ref(false),error=ref('')
let last:{x:number;y:number}|undefined
const strokes:{points:{x:number;y:number}[];width:number;erase:boolean}[]=[]
function open(){
  error.value=''
  ready.value=false
  strokes.length=0
  dialog.value?.showModal()
  const img=new Image()
  img.referrerPolicy='no-referrer'
  img.onload=()=>{
    if(!canvas.value || !dialog.value?.open)return
    if(img.naturalWidth*img.naturalHeight>24000000){error.value='请先缩小主图至 2400 万像素以内';return}
    canvas.value.width=img.naturalWidth
    canvas.value.height=img.naturalHeight
    ready.value=true
  }
  img.onerror=()=>{error.value='无法读取主图'}
  img.src=props.source
}
function draw(a:{x:number;y:number},b:typeof a,width:number,remove:boolean){
  const ctx=canvas.value!.getContext('2d')!
  ctx.globalCompositeOperation=remove?'destination-out':'source-over'
  ctx.strokeStyle='#14b8a6'
  ctx.lineWidth=width
  ctx.lineCap='round'
  ctx.beginPath();ctx.moveTo(a.x,a.y);ctx.lineTo(b.x+.001,b.y);ctx.stroke()
}
function paint(e:PointerEvent,start=false){
  if(!ready.value || (!start && !last))return
  const el=canvas.value!, bounds=el.getBoundingClientRect()
  const pos={x:(e.clientX-bounds.left)*el.width/bounds.width,y:(e.clientY-bounds.top)*el.height/bounds.height}
  if(start){
    el.setPointerCapture(e.pointerId)
    strokes.push({points:[],width:brush.value*el.width/bounds.width,erase:erase.value})
    last=undefined
  }
  const stroke=strokes[strokes.length-1]
  draw(last||pos,pos,stroke.width,stroke.erase)
  stroke.points.push(pos)
  last=pos
}
function undo(all=false){
  if(all)strokes.length=0
  else strokes.pop()
  const c=canvas.value!
  c.getContext('2d')!.clearRect(0,0,c.width,c.height)
  for(const s of strokes)s.points.forEach((p,i)=>draw(s.points[i-1]||p,p,s.width,s.erase))
}
function apply(){
  const c=canvas.value!
  const out=document.createElement('canvas')
  out.width=c.width;out.height=c.height
  const ctx=out.getContext('2d')!
  ctx.fillRect(0,0,out.width,out.height)
  ctx.globalCompositeOperation='destination-out'
  ctx.drawImage(c,0,0)
  if(!ctx.getImageData(0,0,c.width,c.height).data.some((v,i)=>i%4===3 && !v)){error.value='请涂抹要重绘的区域';return}
  emit('apply',out.toDataURL('image/png'))
  dialog.value?.close()
}
</script>
<template>
  <button type="button" class="text-sm font-medium text-primary-600 dark:text-primary-400" @click="open">局部重绘 · 绘制蒙版</button>
  <Teleport to="body">
    <dialog ref="dialog" class="m-auto max-h-[96dvh] max-w-[96vw] rounded-2xl bg-white p-4 text-sm backdrop:bg-black/70 dark:bg-dark-900 dark:text-white">
      <div class="mb-3 flex flex-wrap items-center gap-3">
        <strong>涂抹需要修改的区域</strong>
        <label>笔刷 <input v-model.number="brush" type="range" min="3" max="150" aria-label="笔刷大小"> {{ brush }}</label>
        <button class="btn btn-secondary" @click="erase=!erase">{{ erase?'切换画笔':'切换橡皮' }}</button>
        <button @click="undo()">撤销</button><button @click="undo(true)">清空</button>
      </div>
      <div v-show="ready" class="relative mx-auto w-fit">
        <img :src="source" class="block max-h-[65dvh] max-w-[86vw] select-none" referrerpolicy="no-referrer" alt="主图">
        <canvas ref="canvas" aria-label="重绘区域" class="absolute inset-0 h-full w-full touch-none cursor-crosshair opacity-60" @pointerdown.prevent="paint($event,true)" @pointermove.prevent="paint($event)" @lostpointercapture="last=undefined"/>
      </div>
      <div class="mt-3 flex items-center gap-3"><span class="mr-auto text-amber-600">{{ error }}</span><button @click="dialog?.close()">取消</button><button :disabled="!ready" class="btn btn-primary" @click="apply">应用蒙版</button></div>
    </dialog>
  </Teleport>
</template>
