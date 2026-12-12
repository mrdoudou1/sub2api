import type { Thread } from './chat'


function database(): Promise<IDBDatabase> {
  return new Promise((resolve, reject) => {
    const r = indexedDB.open('sub2api-conversations', 1)
    r.onupgradeneeded = () => r.result.createObjectStore('threads', { keyPath: ['owner','id'] }).createIndex('owner', 'owner')
    r.onsuccess = () => resolve(r.result)
    r.onerror = () => reject(r.error)
  })
}
export async function loadThreads(owner: number): Promise<Thread[]> {
  const db = await database()
  try {
    return await new Promise<Thread[]>((resolve, reject) => {
      const r = db.transaction('threads').objectStore('threads').index('owner').getAll(owner)
      r.onsuccess = () => resolve(r.result)
      r.onerror = () => reject(r.error)
    })
  } finally { db.close() }
}
export async function persist(thread: Thread, remove = false) {
  const db = await database()
  try {
    await new Promise<void>((resolve, reject) => {
      const tx = db.transaction('threads','readwrite')
      const store = tx.objectStore('threads')
      tx.oncomplete = () => resolve()
      tx.onabort = () => reject(tx.error)
      if (remove) store.delete([thread.owner,thread.id])
      else store.put(JSON.parse(JSON.stringify(thread)))
    })
  } finally { db.close() }
}
