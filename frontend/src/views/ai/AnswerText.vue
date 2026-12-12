<script setup lang="ts">
import { computed } from 'vue'
import { marked } from 'marked'
import DOMPurify from 'dompurify'
import hljs from 'highlight.js/lib/common'
import 'highlight.js/styles/github-dark.css'
import katex from 'katex'
import 'katex/dist/katex.min.css'

const props = defineProps<{ text: string }>()
function render() {
  const raw = marked.parse(props.text, {async: false, breaks: true})
  const frag = DOMPurify.sanitize(raw, {
    RETURN_DOM_FRAGMENT: true,
    ALLOWED_TAGS: ['p','br','hr','b','em','i','strong','del','pre','code','blockquote','ol','ul','li','table','tbody','thead','tr','th','td','a','h1','h2','h3','h4','h5','h6'],
    ALLOWED_ATTR: ['href','class'], ALLOW_DATA_ATTR: false
  })
  if (!frag) return ''
  for (const el of frag.querySelectorAll('a')) {
    if (!/^https?:\/\//i.test(el.getAttribute('href') || '')) el.removeAttribute('href')
    el.target = '_blank'
    el.rel = 'noreferrer noopener'
  }
  for (const el of frag.querySelectorAll('pre code')) {
    const lang = el.className.replace(/^language-/, '')
    const code = el.textContent || ''
    if (lang && hljs.getLanguage(lang) && code.length < 50000) {
      el.innerHTML = hljs.highlight(code, {language: lang, ignoreIllegals: true}).value
    }
    const b = document.createElement('button')
    b.textContent = '复制代码'
    el.before(b)
  }
  const walker = document.createTreeWalker(frag, NodeFilter.SHOW_TEXT)
  const nodes: Text[] = []
  while (walker.nextNode()) nodes.push(walker.currentNode as Text)
  for (const node of nodes) {
    if (node.parentElement?.closest('pre,code,a')) continue
    const parts = node.data.split(/(\$\$[\s\S]+?\$\$|\$[^\s$][^$\n]*?\$)/g)
    if (parts.length < 2) continue
    node.replaceWith(...parts.map((part,i) => {
      if (!(i%2)) return part
      const span = document.createElement('span')
      const n = part.startsWith('$$') ? 2 : 1
      katex.render(part.slice(n,-n),span,{displayMode:n===2,throwOnError:false,trust:false,maxSize:12,maxExpand:300})
      return span
    }))
  }
  const div = document.createElement('div')
  div.append(frag)
  return div.innerHTML
}
const html = computed(() => {
  try { return render() } catch { return '' }
})
async function copy(event: MouseEvent) {
  const button = event.target as HTMLElement
  if (button.tagName !== 'BUTTON') return
  try {
    await navigator.clipboard.writeText(button.nextElementSibling?.textContent || '')
    button.textContent = '已复制'
  } catch { button.textContent = '请手动复制' }
  setTimeout(() => { button.textContent = '复制代码' }, 1600)
}
</script>
<template>
  <div v-if="html" class="answer" @click="copy" v-html="html"></div>
  <div v-else class="whitespace-pre-wrap [overflow-wrap:anywhere]">{{ text }}</div>
</template>
<style scoped>
.answer { overflow-wrap:anywhere; line-height:1.8; }
.answer :deep(p),.answer :deep(ul),.answer :deep(ol),.answer :deep(blockquote) { margin:.6em 0 }
.answer :deep(ul) { list-style:disc; padding-left:1.5em }
.answer :deep(ol) { list-style:decimal; padding-left:1.5em }
.answer :deep(blockquote) { border-left:3px solid #94a3b8; padding-left:1em }
.answer :deep(:is(h1,h2,h3,h4)) { font-size:1.12em; font-weight:650; margin-top:1em }
.answer :deep(pre) { background:#111827; color:#e5e7eb; padding:14px; border-radius:14px; overflow:auto; margin:.75em 0; font-size:13px }
.answer :deep(pre button) { float:right; color:#a5b4fc; font-size:12px }
.answer :deep(:not(pre)>code) { background:#94a3b829; padding:.15em .3em; border-radius:5px }
.answer :deep(a) { color:#3b82f6; text-decoration:underline }
.answer :deep(table) { display:block; overflow:auto }
.answer :deep(:is(td,th)) { border:1px solid #94a3b85c; padding:6px 12px }
</style>
