import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent } from 'vue'
import { expect, it, vi } from 'vitest'
import { complete, type Thread } from './chat'
import { persist } from './history'
import { useChat } from './useChat'

vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))
vi.mock('./attachments', () => ({}))
vi.mock('./gateway', () => ({
  detail: String,
  useGateway: () => ({
    model: 'test-model', custom: false,
    connection: () => ({ base: '/v1', key: 'demo', site: true, scope: 'local-1' })
  })
}))
vi.mock('./history', () => ({ loadThreads: () => Promise.resolve([]), persist: vi.fn() }))
vi.mock('./chat', async importOriginal => ({
  ...await importOriginal<typeof import('./chat')>(),
  complete: vi.fn()
}))

it('checkpoints partial output while streaming and persists the finished reply', async () => {
  const snapshots: Thread[] = []
  vi.mocked(persist).mockImplementation(async thread => {
    snapshots.push(JSON.parse(JSON.stringify(thread)))
  })
  let time = 0
  const now = vi.spyOn(performance, 'now').mockImplementation(() => time)
  vi.mocked(complete).mockImplementation(async (_thread, _connection, _messages, _signal, answer, onChange) => {
    answer.text = 'first'
    onChange()
    time = 1000
    answer.text += ' second'
    onChange()
    expect(snapshots.map(t => t.messages[1]?.text)).toEqual(['', 'first'])
    expect(snapshots.at(-1)?.messages[1].interrupted).toBe(true)
    time = 5000
    answer.text += ' third'
    onChange()
    expect(snapshots.at(-1)?.messages[1].text).toBe('first second third')
    answer.text += ' done'
  })
  let chat!: ReturnType<typeof useChat>
  const wrapper = mount(defineComponent({
    setup() { chat = useChat(); return () => null }
  }))
  try {
    await flushPromises()
    chat.draft.value = 'hello'
    await chat.send()
    expect(snapshots).toHaveLength(4)
    expect(snapshots.at(-1)?.messages[1]).toMatchObject({
      text: 'first second third done',
      interrupted: false
    })
  } finally {
    wrapper.unmount()
    now.mockRestore()
  }
})
