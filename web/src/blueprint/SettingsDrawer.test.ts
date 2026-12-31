import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia, type Pinia } from 'pinia'
import { defineComponent, h } from 'vue'
import { i18n } from '../i18n'
import type { BlueprintCommitDetail, BlueprintList, Graph } from '../api/gen/types.gen'
import { STATIC } from '../mock/static'
import SettingsDrawer from './SettingsDrawer.vue'
import { useWorkspaceStore } from './workspace'

const api = vi.hoisted(() => ({ setMainBlueprintDisabled: vi.fn(), listBlueprints: vi.fn(), getBlueprintCommit: vi.fn(), getBlueprintOptions: vi.fn() }))
vi.mock('../api/gen/sdk.gen', () => api)

const toast = vi.hoisted(() => ({ success: vi.fn(), info: vi.fn(), error: vi.fn(), warning: vi.fn() }))
const dialog = vi.hoisted(() => ({ warning: vi.fn(), error: vi.fn() }))
vi.mock('naive-ui', async (orig) => ({ ...(await orig<typeof import('naive-ui')>()), useMessage: () => toast, useDialog: () => dialog }))

const Show = defineComponent({
  props: { show: Boolean },
  setup(props, { slots }) {
    return () => (props.show ? h('div', slots.default?.()) : null)
  },
})
const Pass = defineComponent({ setup: (_, { slots }) => () => h('div', [slots.header?.(), slots.default?.()]) })

const t = (key: string) => i18n.global.t(key)

const MAIN: Graph = { schema: 4, nodes: [{ id: 'message', kind: 'event_source', name: '', ref: '', pos: [0, 0], config: { enrich: {} } }], edges: [] }

function list(mainDisabled: boolean): BlueprintList {
  return {
    head: { id: 31, changed: ['main'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' },
    blueprint_count: 0,
    blueprint_limit: 20,
    blueprint_limit_custom: false,
    folder_limit: 20,
    folders: [],
    bypasses: [],
    main_disabled: mainDisabled,
    blueprints: [],
  }
}

const COMMIT: BlueprintCommitDetail = {
  commit: { id: 31, changed: ['main'], committed_by: { telegram_id: 1, display_name: 'Alice' }, created_at: '2026-12-30T10:00:00Z' },
  folders: [],
  blueprints: [{ id: 1, key: 'main', name: '', folder: null, is_main: true, version: 1, graph: MAIN }],
}

function ok(data: unknown, status = 200) {
  return { data, response: new Response(null, { status }) }
}

function fail(status: number) {
  return { data: undefined, error: { status }, response: new Response(null, { status }) }
}

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => {
    resolve = r
  })
  return { promise, resolve }
}

let pinia: Pinia

async function workspace(mainDisabled = false) {
  api.listBlueprints.mockResolvedValue(ok(list(mainDisabled)))
  const ws = useWorkspaceStore()
  await ws.load(12, 7)
  return ws
}

function mountDrawer(props: { canManage?: boolean; isMain?: boolean } = {}) {
  const w = mount(SettingsDrawer, {
    props: { show: true, canManage: true, isMain: true, ...props },
    slots: { default: () => h('p', { 'data-testid': 'slotted' }, 'description') },
    global: { plugins: [i18n, pinia], stubs: { NDrawer: Show, Drawer: Show, NDrawerContent: Pass, DrawerContent: Pass } },
    attachTo: document.body,
  })
  return w
}

type Wrapper = ReturnType<typeof mountDrawer>

const toggle = (w: Wrapper) => w.get('[data-testid="toggle-main-disabled"]')
const box = (w: Wrapper) => toggle(w).element as HTMLInputElement

async function flip(w: Wrapper, checked: boolean) {
  await toggle(w).setValue(checked)
  await flushPromises()
}

// useConfirm 的 tone: 'danger' 走 dialog.error
async function confirmLast() {
  const r = (dialog.error.mock.calls.at(-1)![0] as { onPositiveClick: () => Promise<unknown> }).onPositiveClick()
  await flushPromises()
  return r
}

function wsKeys(): string[] {
  return Array.from({ length: localStorage.length }, (_, i) => localStorage.key(i)!).filter((k) => k.startsWith('rg.ws.'))
}

enableAutoUnmount(afterEach)

describe('SettingsDrawer main blueprint switch', () => {
  beforeEach(() => {
    pinia = createPinia()
    setActivePinia(pinia)
    localStorage.clear()
    i18n.global.locale.value = 'en'
    for (const fn of [...Object.values(api), ...Object.values(toast), dialog.warning, dialog.error]) fn.mockReset()
    dialog.error.mockReturnValue({})
    dialog.warning.mockReturnValue({})
    api.getBlueprintOptions.mockResolvedValue(ok(STATIC.blueprint_options))
    api.getBlueprintCommit.mockResolvedValue(ok(COMMIT))
  })

  it('asks before disabling, then sends exactly {disabled: true}, updates the store and says so', async () => {
    const ws = await workspace()
    api.setMainBlueprintDisabled.mockResolvedValue(ok({ disabled: true }))
    const w = mountDrawer()
    expect(box(w).checked).toBe(false)
    await flip(w, true)
    expect(api.setMainBlueprintDisabled).not.toHaveBeenCalled()
    expect(dialog.error).toHaveBeenCalledTimes(1)
    const opts = dialog.error.mock.calls[0][0] as { title: string; content: string; positiveText: string }
    expect([opts.title, opts.content, opts.positiveText]).toEqual([t('blueprintSettings.disableTitle'), t('blueprintSettings.disableConfirm'), t('blueprintSettings.disable')])

    await confirmLast()
    expect(api.setMainBlueprintDisabled.mock.calls).toEqual([[{ path: { group_id: 12 }, body: { disabled: true } }]])
    expect(ws.list?.main_disabled).toBe(true)
    expect(box(w).checked).toBe(true)
    expect(w.get('[data-testid="main-disabled-state"]').text()).toBe(t('blueprintSettings.mainDisabledOn'))
    expect(toast.success.mock.calls).toEqual([[t('blueprintSettings.disabledDone')]])
    expect(w.find('[data-testid="main-disabled-error"]').exists()).toBe(false)
  })

  it('enables again without asking', async () => {
    const ws = await workspace(true)
    api.setMainBlueprintDisabled.mockResolvedValue(ok({ disabled: false }))
    const w = mountDrawer()
    expect(box(w).checked).toBe(true)
    await flip(w, false)
    expect(dialog.error).not.toHaveBeenCalled()
    expect(dialog.warning).not.toHaveBeenCalled()
    expect(api.setMainBlueprintDisabled.mock.calls).toEqual([[{ path: { group_id: 12 }, body: { disabled: false } }]])
    expect(ws.list?.main_disabled).toBe(false)
    expect(box(w).checked).toBe(false)
    expect(w.find('[data-testid="main-disabled-state"]').exists()).toBe(false)
    expect(toast.success.mock.calls).toEqual([[t('blueprintSettings.enabledDone')]])
  })

  it('sends nothing and leaves the switch off when the confirmation is cancelled', async () => {
    const ws = await workspace()
    const w = mountDrawer()
    await flip(w, true)
    ;(dialog.error.mock.calls[0][0] as { onNegativeClick: () => unknown }).onNegativeClick()
    await flushPromises()
    expect(api.setMainBlueprintDisabled).not.toHaveBeenCalled()
    expect(box(w).checked).toBe(false)
    expect(ws.list?.main_disabled).toBe(false)
    expect(toast.success).not.toHaveBeenCalled()
  })

  it('locks the switch while the request is in flight, so it cannot be flipped again', async () => {
    await workspace(true)
    const pending = deferred<unknown>()
    api.setMainBlueprintDisabled.mockReturnValue(pending.promise)
    const w = mountDrawer()
    await flip(w, false)
    expect(box(w).disabled).toBe(true)
    expect(toggle(w).attributes('aria-busy')).toBe('true')
    await flip(w, true)
    expect(api.setMainBlueprintDisabled).toHaveBeenCalledTimes(1)
    expect(dialog.error).not.toHaveBeenCalled()

    pending.resolve(ok({ disabled: false }))
    await flushPromises()
    expect(box(w).disabled).toBe(false)
    expect(toggle(w).attributes('aria-busy')).toBe('false')
  })

  it('locks the switch while a confirmed disable is in flight', async () => {
    await workspace()
    const pending = deferred<unknown>()
    api.setMainBlueprintDisabled.mockReturnValue(pending.promise)
    const w = mountDrawer()
    await flip(w, true)
    void confirmLast()
    await flushPromises()
    expect(box(w).disabled).toBe(true)
    pending.resolve(ok({ disabled: true }))
    await flushPromises()
    expect(box(w).disabled).toBe(false)
    expect(box(w).checked).toBe(true)
  })

  it('puts the switch back off and says so when a confirmed disable fails', async () => {
    const ws = await workspace(false)
    api.setMainBlueprintDisabled.mockResolvedValue(fail(500))
    const w = mountDrawer()
    await flip(w, true)
    await confirmLast()
    expect(api.setMainBlueprintDisabled.mock.calls).toEqual([[{ path: { group_id: 12 }, body: { disabled: true } }]])
    expect(box(w).checked).toBe(false)
    expect(ws.list?.main_disabled).toBe(false)
    expect(w.get('[data-testid="main-disabled-error"]').text()).toBe(t('blueprintSettings.mainDisabledFailed'))
    expect(toast.success).not.toHaveBeenCalled()
    expect(box(w).disabled).toBe(false)
  })

  it('puts the switch back on and says so when enabling fails', async () => {
    const ws = await workspace(true)
    api.setMainBlueprintDisabled.mockResolvedValue(fail(500))
    const w = mountDrawer()
    await flip(w, false)
    expect(api.setMainBlueprintDisabled.mock.calls).toEqual([[{ path: { group_id: 12 }, body: { disabled: false } }]])
    expect(box(w).checked).toBe(true)
    expect(ws.list?.main_disabled).toBe(true)
    expect(w.get('[data-testid="main-disabled-error"]').text()).toBe(t('blueprintSettings.mainDisabledFailed'))
    expect(toast.success).not.toHaveBeenCalled()
    expect(box(w).disabled).toBe(false)
  })

  it('says the service is unavailable on 503', async () => {
    await workspace(true)
    api.setMainBlueprintDisabled.mockResolvedValue(fail(503))
    const w = mountDrawer()
    await flip(w, false)
    expect(w.get('[data-testid="main-disabled-error"]').text()).toBe(t('common.unavailable'))
    expect(box(w).checked).toBe(true)
  })

  it('clears the error when the drawer opens again and when the next try starts', async () => {
    await workspace(true)
    api.setMainBlueprintDisabled.mockResolvedValueOnce(fail(500))
    const pending = deferred<unknown>()
    api.setMainBlueprintDisabled.mockReturnValueOnce(pending.promise)
    const w = mountDrawer()
    await flip(w, false)
    expect(w.find('[data-testid="main-disabled-error"]').exists()).toBe(true)
    await flip(w, false)
    expect(w.find('[data-testid="main-disabled-error"]').exists()).toBe(false)
    pending.resolve(fail(500))
    await flushPromises()
    expect(w.find('[data-testid="main-disabled-error"]').exists()).toBe(true)
    await w.setProps({ show: false })
    await w.setProps({ show: true })
    expect(w.find('[data-testid="main-disabled-error"]').exists()).toBe(false)
  })

  it('shows the state to a user who cannot manage, with the switch disabled', async () => {
    await workspace(true)
    const w = mountDrawer({ canManage: false })
    expect(box(w).checked).toBe(true)
    expect(box(w).disabled).toBe(true)
    expect(w.get('[data-testid="main-disabled-state"]').text()).toBe(t('blueprintSettings.mainDisabledOn'))
  })

  it('has no main blueprint section on a sub blueprint, but keeps the rest of the settings', async () => {
    await workspace(true)
    const w = mountDrawer({ isMain: false })
    expect(w.find('[data-testid="settings-main"]').exists()).toBe(false)
    expect(w.find('[data-testid="toggle-main-disabled"]').exists()).toBe(false)
    expect(w.get('[data-testid="slotted"]').text()).toBe('description')
  })

  it('makes no commit and no workspace change, and writes nothing to the browser', async () => {
    const ws = await workspace()
    const setItem = vi.spyOn(Storage.prototype, 'setItem')
    try {
      api.setMainBlueprintDisabled.mockResolvedValue(ok({ disabled: true }))
      const w = mountDrawer()
      await flip(w, true)
      await confirmLast()
      expect(ws.list?.main_disabled).toBe(true)
      expect(ws.dirty).toBe(false)
      expect(ws.changedKeys).toEqual([])
      expect(ws.base).toBe(31)
      expect(wsKeys()).toEqual([])
      expect(setItem).not.toHaveBeenCalled()
    } finally {
      setItem.mockRestore()
    }
  })

  it('puts the focus on the switch when asked to', async () => {
    await workspace(true)
    const w = mountDrawer()
    expect(document.activeElement).not.toBe(box(w))
    await (w.vm as unknown as { focusMainDisabled: () => Promise<void> }).focusMainDisabled()
    expect(document.activeElement).toBe(box(w))
  })
})
