import { defineStore } from 'pinia'
import { onBeforeUnmount, watch } from 'vue'
import { reportBlueprintPresence } from '../api/gen/sdk.gen'
import type { BlueprintCommitRef, BlueprintEditor, BlueprintPresence } from '../api/gen/types.gen'
import { unwrap } from '../api/result'

// 正在编辑提示：编辑器开着时定时上报打开的蓝图和没提交的蓝图，响应带回别人的状态和服务器最新的提交。只是提示，不拦任何操作
export const PRESENCE_INTERVAL_MS = 30_000
// 后端 60 秒没上报就丢；前端自己上报失败时，上次拿到的名单过了这么久也不再显示
export const PRESENCE_STALE_MS = 60_000
// 打开另一张、未提交的集合变了，稍等一下再报，连着几次变化只报一次
export const PRESENCE_SOON_MS = 1_000

const TAB_CHARS = 'abcdefghijklmnopqrstuvwxyz0123456789'

// 后端要求 ^[A-Za-z0-9_-]{1,32}$；每次载入页面一个，同一用户开两个标签页是两条
export function newTabId(random: () => number = Math.random): string {
  let id = 't'
  for (let i = 0; i < 11; i++) id += TAB_CHARS[Math.floor(random() * TAB_CHARS.length) % TAB_CHARS.length]
  return id
}

export interface PresenceUser {
  id: number
  name: string
  // 自己在另一个标签页里
  self: boolean
}

export interface PresenceOfKey {
  open: PresenceUser[]
  dirty: PresenceUser[]
}

export interface PresenceLine {
  user: PresenceUser
  // 按出现的先后，打开的那张在前
  keys: { key: string; dirty: boolean }[]
}

function userOf(e: BlueprintEditor, me: number): PresenceUser {
  return { id: e.user.telegram_id, name: e.user.display_name || String(e.user.telegram_id), self: e.user.telegram_id === me }
}

function addUser(list: PresenceUser[], u: PresenceUser) {
  if (!list.some((x) => x.id === u.id)) list.push(u)
}

export const usePresenceStore = defineStore('blueprintPresence', {
  state: () => ({
    tab: newTabId(),
    groupId: null as number | null,
    me: 0,
    editors: [] as BlueprintEditor[],
    // 上次收到名单、上次计时器走一格的时刻（毫秒，取自注入的时钟）；两者差太多就当名单过期
    receivedAt: 0,
    tickAt: 0,
    head: null as BlueprintCommitRef | null,
    dismissed: null as number | null,
  }),
  getters: {
    live(s): BlueprintEditor[] {
      return s.receivedAt > 0 && s.tickAt - s.receivedAt <= PRESENCE_STALE_MS ? s.editors : []
    },
    byKey(): Map<string, PresenceOfKey> {
      const out = new Map<string, PresenceOfKey>()
      const entry = (k: string) => {
        let e = out.get(k)
        if (!e) out.set(k, (e = { open: [], dirty: [] }))
        return e
      }
      for (const e of this.live) {
        const u = userOf(e, this.me)
        if (e.open) addUser(entry(e.open).open, u)
        for (const k of e.dirty ?? []) addUser(entry(k).dirty, u)
      }
      return out
    },
    // 页面顶部一人一行；同一个人的几个标签页并成一行
    lines(): PresenceLine[] {
      const byUser = new Map<number, PresenceLine>()
      for (const e of this.live) {
        const u = userOf(e, this.me)
        let line = byUser.get(u.id)
        if (!line) byUser.set(u.id, (line = { user: u, keys: [] }))
        const add = (key: string, dirty: boolean) => {
          const at = line.keys.find((x) => x.key === key)
          if (at) at.dirty ||= dirty
          else line.keys.push({ key, dirty })
        }
        if (e.open) add(e.open, (e.dirty ?? []).includes(e.open))
        for (const k of e.dirty ?? []) add(k, true)
      }
      return [...byUser.values()].filter((l) => l.keys.length).sort((a, b) => Number(a.user.self) - Number(b.user.self) || a.user.name.localeCompare(b.user.name))
    },
  },
  actions: {
    enter(groupId: number, me: number) {
      if (this.groupId === groupId && this.me === me) return
      this.groupId = groupId
      this.me = me
      this.editors = []
      this.receivedAt = 0
      this.head = null
      this.dismissed = null
    },
    received(groupId: number, body: BlueprintPresence, at: number) {
      if (groupId !== this.groupId) return
      this.editors = body.editors ?? []
      this.receivedAt = at
      this.tickAt = at
      this.seeHead(body.head)
    },
    tick(at: number) {
      this.tickAt = at
    },
    // 上报和检查的响应都带 head；只往新里换，旧响应晚到不倒退
    seeHead(head: BlueprintCommitRef | null | undefined) {
      if (head && (!this.head || head.id > this.head.id)) this.head = head
    },
    dismiss() {
      this.dismissed = this.head?.id ?? null
    },
  },
})

// 计时都从这里走，测试可以换成假的；默认用全局的（vi.useFakeTimers 也能驱动）
export interface PresenceClock {
  now: () => number
  setTimeout: (fn: () => void, ms: number) => unknown
  clearTimeout: (id: unknown) => void
}

const realClock: PresenceClock = {
  now: () => Date.now(),
  setTimeout: (fn, ms) => setTimeout(fn, ms),
  clearTimeout: (id) => {
    clearTimeout(id as ReturnType<typeof setTimeout>)
  },
}

export interface PresenceReporterOptions {
  groupId: () => number
  me: () => number
  open: () => string | null
  dirty: () => string[]
  // 没有「管」、工作区没载入或不是这个群时为 false：不上报，后端对没有「管」的人回 404
  enabled: () => boolean
  clock?: PresenceClock
  hidden?: () => boolean
}

export function usePresenceReporter(o: PresenceReporterOptions) {
  const store = usePresenceStore()
  const clock = o.clock ?? realClock
  const hidden = o.hidden ?? (() => typeof document !== 'undefined' && document.visibilityState === 'hidden')
  let timer: unknown = null
  let running = false
  let inflight = false
  let again = false

  const active = () => o.enabled() && !hidden()

  function schedule(ms: number) {
    if (timer !== null) clock.clearTimeout(timer)
    timer = clock.setTimeout(() => {
      timer = null
      void send()
    }, ms)
  }

  async function send() {
    if (!running || !active()) return
    if (inflight) {
      again = true
      return
    }
    inflight = true
    const groupId = o.groupId()
    try {
      const body = unwrap(await reportBlueprintPresence({ path: { group_id: groupId }, body: { tab: store.tab, open: o.open(), dirty: [...o.dirty()] } }))
      store.received(groupId, body, clock.now())
    } catch {
      // 只是提示：失败不打断编辑、不提示，名单过期后自然不显示
      store.tick(clock.now())
    } finally {
      inflight = false
    }
    if (!running) return
    if (again) {
      again = false
      schedule(PRESENCE_SOON_MS)
    } else schedule(PRESENCE_INTERVAL_MS)
  }

  function start() {
    store.enter(o.groupId(), o.me())
    running = true
    void send()
  }

  function stop() {
    running = false
    again = false
    if (timer !== null) clock.clearTimeout(timer)
    timer = null
  }

  function soon() {
    if (!running) return
    if (inflight) again = true
    else schedule(PRESENCE_SOON_MS)
  }

  function onVisibility() {
    if (!o.enabled()) return
    if (hidden()) stop()
    else start()
  }

  watch(
    () => [o.enabled(), o.groupId(), o.me()] as const,
    ([on]) => {
      stop()
      if (on && !hidden()) start()
    },
    { immediate: true },
  )
  watch(
    () => `${o.open() ?? ''}|${[...o.dirty()].sort().join(',')}`,
    () => {
      soon()
    },
  )

  if (typeof document !== 'undefined') document.addEventListener('visibilitychange', onVisibility)
  onBeforeUnmount(() => {
    stop()
    if (typeof document !== 'undefined') document.removeEventListener('visibilitychange', onVisibility)
  })

  return { send, stop }
}
