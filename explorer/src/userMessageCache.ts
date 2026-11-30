export interface MessageRecord {
  owner?: string; kind: string; height: number; tx_id?: string; amount?: string; token?: string; ref?: string; note?: string
}
export interface CachedMessage { key: string; seq: number; record: MessageRecord }
export interface MessageGroup { kind: string; first: number; last: number }
export interface MessagePage {
  address: string; network_id: string; indexed_height: number; items: CachedMessage[]; groups: MessageGroup[]; partial: boolean
}
interface GroupMeta { id: string; last: number; gap: boolean }
let database: Promise<IDBDatabase> | undefined
function open(): Promise<IDBDatabase> {
  if (!database) database = new Promise((resolve, reject) => {
    const request = indexedDB.open('frostbit-message-history-v1', 1)
    request.onupgradeneeded = () => {
      const rows = request.result.createObjectStore('messages', { keyPath: 'id' })
      rows.createIndex('ordered', ['scope', 'order'])
      rows.createIndex('kind', ['scope', 'kind', 'order'])
      request.result.createObjectStore('groups', { keyPath: 'id' })
    }
    request.onerror = () => { database = undefined; reject(request.error) }
    request.onsuccess = () => {
      const db = request.result
      db.onversionchange = () => { db.close(); database = undefined }
      resolve(db)
    }
  })
  return database
}
function done(tx: IDBTransaction): Promise<void> {
  return new Promise((resolve, reject) => { tx.oncomplete = () => resolve(); tx.onerror = tx.onabort = () => reject(tx.error || new Error('Message cache transaction aborted')) })
}
function result<T>(request: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => { request.onsuccess = () => resolve(request.result); request.onerror = () => reject(request.error) })
}
export function messageScope(network: string, address: string): string { return `${network}/${address.toLowerCase()}` }
export async function cachedGroup(scope: string, kind: string): Promise<GroupMeta | undefined> {
  const db = await open()
  return result(db.transaction('groups').objectStore('groups').get(`${scope}/${kind}`))
}
export async function cacheMessagePage(page: MessagePage, completeGroup?: MessageGroup): Promise<boolean> {
  if (!page.network_id || !page.address) throw new Error('Missing message network identity')
  const scope = messageScope(page.network_id, page.address)
  const db = await open()
  const tx = db.transaction(['messages', 'groups'], 'readwrite')
  const finished = done(tx)
  let gap = page.partial
  const rows = tx.objectStore('messages')
  for (const item of page.items) {
    if (!Number.isSafeInteger(item.seq) || item.seq < 1 || !Number.isSafeInteger(item.record.height)) { tx.abort(); await finished; throw new Error('Invalid message sequence') }
    if (item.record.owner && item.record.owner.toLowerCase() !== page.address.toLowerCase()) { tx.abort(); await finished; throw new Error('Message owner mismatch') }
    const order = `${String(item.record.height).padStart(20, '0')}/${item.record.kind}/${String(item.seq).padStart(20, '0')}`
    rows.put({ ...item, id: `${scope}/${item.key}`, scope, kind: item.record.kind, order })
  }
  if (completeGroup) {
    const group = completeGroup
                                                                             
                                                               
    const seqs = page.items.filter(item => item.record.kind === group.kind).map(item => item.seq).sort((a, b) => a - b)
    if (seqs.length !== group.last - group.first + 1 || seqs.some((seq, i) => seq !== group.first + i)) {
      tx.abort(); await finished; throw new Error('Incomplete message window')
    }
    const store = tx.objectStore('groups')
    const id = `${scope}/${group.kind}`
    const request = store.get(id)
    request.onsuccess = () => {
      const previous = request.result as GroupMeta | undefined
      gap ||= !!previous?.gap || group.first > (previous?.last ?? 0) + 1
      store.put({ id, last: Math.max(previous?.last ?? 0, group.last), gap })
    }
  }
  await finished
  return gap
}
export async function readCachedMessages(scope: string, kind: string, offset: number, limit: number): Promise<{ items: CachedMessage[]; total: number }> {
  const db = await open()
  const store = db.transaction('messages').objectStore('messages')
  const index = store.index(kind ? 'kind' : 'ordered')
  const lower = kind ? [scope, kind, ''] : [scope, '']
  const upper = kind ? [scope, kind, '\uffff'] : [scope, '\uffff']
  const range = IDBKeyRange.bound(lower, upper)
  const total = result(index.count(range))
  const items = new Promise<CachedMessage[]>((resolve, reject) => {
    const output: CachedMessage[] = []
    let skipped = false
    const request = index.openCursor(range, 'prev')
    request.onerror = () => reject(request.error)
    request.onsuccess = () => {
      const cursor = request.result
      if (!cursor || output.length >= limit) { resolve(output); return }
      if (!skipped && offset > 0) { skipped = true; cursor.advance(offset); return }
      const { key, seq, record } = cursor.value as CachedMessage
      output.push({ key, seq, record }); cursor.continue()
    }
  })
  return { items: await items, total: await total }
}
