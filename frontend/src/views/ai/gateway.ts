import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { list } from '@/api/keys'
import { useAuthStore } from '@/stores/auth'
import type { ApiKey } from '@/types'

export interface Connection {
  base: string
  key: string
  site: boolean
  scope: string
}

export function relayBase(raw: string) {
  let url: URL
  try { url = new URL(raw.trim()) } catch { throw Error('请填写完整的中转站 HTTPS 地址') }
  if (url.protocol !== 'https:' || url.username || url.password || url.search || url.hash) {
    throw Error('仅支持不含账号、密码、参数或锚点的 HTTPS 地址')
  }
  const path = url.pathname.replace(/\/+$/, '').replace(/\/(models|chat\/completions|responses|images\/generations|videos)$/, '')
  return url.origin + (path || '/v1')
}

export function mediaErrorMessage(message:string) {
  if(/nudity|sexuality|erotic content|sexual content/i.test(message))return '内容审核未通过。提示词或参考图可能涉及裸露、性相关或色情内容。如有误判，请检查素材或修改提示词后重试。'
  if(/guardrail|content[_ ]policy|safety system|safety_violations|moderation_blocked|safety filter|safety policy|content filter|safety_block/i.test(message))return '内容审核未通过，请检查提示词和参考图后重试。'
  return message
}

export function detail(e: unknown) {
  return e instanceof TypeError ? '连接失败，请检查网络、中转地址及跨域（CORS）设置' :
    e instanceof Error ? e.message : '请求失败'
}

export async function request(conn: Connection, path: string, signal: AbortSignal, body?: object, session?: string) {
  if (!conn.key || (conn.site && conn.base !== location.origin + '/v1')) throw Error('无效的连接')
  const response = await fetch(conn.base + path, {
    method: body ? 'POST' : 'GET', signal, credentials: 'omit', redirect: 'error',
    referrerPolicy: 'no-referrer', cache: 'no-store',
    headers: { ...(conn.site && session && { 'session_id': session, 'X-Session-Id':session, 'conversation_id': session }), Authorization: 'Bearer ' + conn.key, ...(body && { 'Content-Type': 'application/json' }) },
    body: body ? JSON.stringify(body) : undefined
  })
  if (!response.ok) {
    const data = await response.json().catch(() => null)
    const msg = String(data?.error?.message || data?.message || response.statusText || '请求失败')
    throw Error('HTTP ' + response.status + ' · ' + mediaErrorMessage(msg.split(conn.key).join('***')).slice(0, 240))
  }
  return response
}

export async function listModels(conn: Connection, signal: AbortSignal) {
  const res = await request(conn, '/models', signal)
  const json = await res.json()
  const rows: unknown[] = Array.isArray(json) ? json : json.data || json.models || []
  return [...new Set(rows.map(row => typeof row === 'string' ? row : (row as {id:string}).id)
    .filter((id): id is string => !!id && typeof id === 'string'))]
}

export function isChatModel(id: string) {
  return !/(?:image|video|embedding|embed-|tts|whisper|realtime|moderation|audio|dall-e|sora-|imagine-|rerank)/i.test(id)
}

export function useGateway() {
  const auth = useAuthStore()
  const owner = auth.user?.id
  const keys = ref<ApiKey[]>([])
  const selected = ref<number | null>(null)
  const current = computed(() => keys.value.find(k => k.id === selected.value))
  const custom = ref(false)
  const address = ref('')
  const secret = ref('')
  const models = ref<string[]>([])
  const model = ref('')
  const status = ref('')
  const loading = ref(false)
  const ready = ref(false)
  const keyError = ref('')
  const account = new AbortController()
  let check: AbortController | undefined
  function connection(): Connection {
    if (!owner || auth.user?.id !== owner) throw Error('登录状态已变化，请刷新页面')
    if (custom.value) {
      const base = relayBase(address.value)
      const key = secret.value.trim()
      if (!key) throw Error('请填写中转站 API Key')
      if (keys.value.some(k => k.key === key)) throw Error('请使用当前账号模式连接本站')
      return { base, key, site: false, scope: base }
    }
    const k = current.value
    if (!k) throw Error('请选择有效的 API Key')
    return { base: location.origin + '/v1', key: k.key, site: true, scope: 'local-' + k.id }
  }
  function reset() {
    check?.abort()
    loading.value = false
    status.value = ''
    models.value = []
    model.value = ''
  }
  async function refresh() {
    check?.abort()
    const task = check = new AbortController()
    loading.value = true
    status.value = ''
    const timer = setTimeout(() => task.abort('timeout'), 20000)
    try {
      const list = await listModels(connection(), task.signal)
      if (task.signal.aborted) return
      models.value = list
      if (!model.value) model.value = models.value.find(isChatModel) || ''
      status.value = models.value.length ? '已获取 ' + models.value.length + ' 个模型' : '无可用列表，请手动填写模型'
    } catch (e) {
      if (check === task) status.value = (task.signal.aborted ? '连接超时' : detail(e)) + '，可手动填写模型'
    } finally {
      clearTimeout(timer)
      if (check === task) loading.value = false
    }
  }
  watch([custom, selected, address, secret], () => {
    reset()
    if (!custom.value && !selected.value && keys.value.length) selected.value = keys.value[0].id
    else if (!custom.value && selected.value) void refresh()
  }, { flush: 'sync' })
  watch(address, () => { secret.value = '' }, { flush: 'sync' })
  onMounted(async () => {
    try {
      const all: ApiKey[] = []
      for (let page = 1; ; page++) {
        const result = await list(page, 100, { status: 'active' }, { signal: account.signal })
        all.push(...result.items)
        if (!result.items.length || page >= result.pages || all.length >= result.total) break
      }
      if (account.signal.aborted || owner !== auth.user?.id) return
      keys.value = all.filter(k => k.user_id === owner && k.status === 'active' && k.key &&
        (!k.expires_at || Date.parse(k.expires_at) > Date.now()) && (!k.quota || k.quota_used < k.quota))
      if (selected.value === null && !custom.value) selected.value = keys.value[0]?.id ?? null
      else if (!custom.value && current.value) void refresh()
    } catch {
      keyError.value = '读取密钥失败，请刷新重试'
    } finally { ready.value = true }
  })
  onUnmounted(() => { account.abort(); check?.abort() })
  return reactive({ keys, selected, current, custom, address, secret, models, model, status, loading, ready, keyError, connection, refresh })
}
export type Gateway = ReturnType<typeof useGateway>
