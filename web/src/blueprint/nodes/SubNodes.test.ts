import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { defineComponent, h } from 'vue'
import type { BlueprintList, Graph } from '../../api/gen/types.gen'
import { i18n } from '../../i18n'
import type { NodeData } from '../flow'
import { useWorkspaceStore } from '../workspace'
import CallNode from './CallNode.vue'
import StartNode from './StartNode.vue'
import StopNode from './StopNode.vue'

const HandleStub = defineComponent({ name: 'Handle', setup: (_, { slots }) => () => h('i', { class: 'handle' }, slots.default?.()) })

const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const SUB: Graph = { schema: 4, nodes: [{ id: 'start', kind: 'start', pos: [0, 0], config: { event: 'message', inputs: [] } }], edges: [] }

function list(bypasses: string[]): BlueprintList {
  return { blueprint_count: 1, blueprint_limit: 10, blueprint_limit_custom: false, folder_limit: 20, folders: [], bypasses, main_disabled: false, blueprints: [] }
}

// NodeProps 里画布才填的那些（位置、尺寸、拖动状态）节点摘要都不读
function mountNode(component: typeof CallNode, id: string, data: NodeData) {
  return mount(component, {
    props: { id, data, selected: false } as never,
    global: { plugins: [i18n], stubs: { Handle: HandleStub } },
  })
}

enableAutoUnmount(afterEach)

describe('sub blueprint nodes', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    i18n.global.locale.value = 'en'
  })

  describe('StartNode', () => {
    it('shows the event and the plain inputs by name', () => {
      const w = mountNode(StartNode, 'start', {
        name: '',
        ref: '',
        config: {
          event: 'member_join',
          inputs: [
            { id: 'i_target', name: '目标', type: 'message', required: true, help: '' },
            { id: 'i_kw', name: '关键词', type: 'text', required: false, help: '' },
          ],
        },
      })
      expect(w.get('[data-testid="start-event-start"]').text()).toBe(t('blueprintTerms.event.member_join'))
      const names = `目标${t('blueprintTerms.listSep')}关键词`
      expect(w.get('[data-testid="start-inputs-start"]').text()).toBe(`· ${t('blueprintNode.start.inputs', { n: 2, names })}`)
      expect(w.get('[data-testid="start-inputs-start"]').attributes('title')).toBe(names)
    })

    it('says when there is no event or no plain input, and falls back to the input ID for an empty name', () => {
      const none = mountNode(StartNode, 'start', { name: '', ref: '', config: {} })
      expect(none.get('[data-testid="start-event-start"]').text()).toBe(t('blueprintNode.start.noEvent'))
      expect(none.get('[data-testid="start-inputs-start"]').text()).toBe(`· ${t('blueprintNode.start.noInputs')}`)
      const unnamed = mountNode(StartNode, 's', { name: '', ref: '', config: { event: 'message', inputs: [{ id: 'i_x', name: '', type: 'text', required: false, help: '' }] } })
      expect(unnamed.get('[data-testid="start-inputs-s"]').text()).toBe(`· ${t('blueprintNode.start.inputs', { n: 1, names: 'i_x' })}`)
    })
  })

  describe('CallNode', () => {
    function workspace(bypasses: string[] = []) {
      const ws = useWorkspaceStore()
      ws.committed = { main: { name: '主蓝图', folder: null, graph: { schema: 4, nodes: [], edges: [] } }, k3f9a2: { name: '广告检测', folder: null, graph: SUB } }
      ws.list = list(bypasses)
      return ws
    }

    it('names the sub blueprint it calls and follows a rename at once', async () => {
      const ws = workspace()
      const w = mountNode(CallNode, 'c1', { name: '', ref: 'call1', config: { blueprint: 'k3f9a2' } })
      expect(w.get('[data-testid="call-target-c1"]').text()).toBe('广告检测')
      expect(w.find('[data-testid="call-missing-c1"]').exists()).toBe(false)
      ws.setBlueprint('k3f9a2', { name: '广告检测 v2' })
      await flushPromises()
      expect(w.get('[data-testid="call-target-c1"]').text()).toBe('广告检测 v2')
    })

    it('says which key is missing, and says so differently when no sub blueprint is chosen', () => {
      workspace()
      const gone = mountNode(CallNode, 'c1', { name: '', ref: '', config: { blueprint: 'k77xq1' } })
      expect(gone.get('[data-testid="call-missing-c1"]').text()).toBe(t('blueprintNode.call.missing', { key: 'k77xq1' }))
      expect(gone.find('[data-testid="call-target-c1"]').exists()).toBe(false)
      const none = mountNode(CallNode, 'c2', { name: '', ref: '', config: {} })
      expect(none.get('[data-testid="call-missing-c2"]').text()).toBe(t('blueprintNode.call.none'))
    })

    it('treats a deleted sub blueprint as missing', async () => {
      const ws = workspace()
      const w = mountNode(CallNode, 'c1', { name: '', ref: '', config: { blueprint: 'k3f9a2' } })
      ws.remove('k3f9a2')
      await flushPromises()
      expect(w.get('[data-testid="call-missing-c1"]').text()).toBe(t('blueprintNode.call.missing', { key: 'k3f9a2' }))
    })

    it('marks the node bypassed only while the server lists it', async () => {
      const ws = workspace(['c9'])
      const w = mountNode(CallNode, 'c1', { name: '', ref: '', config: { blueprint: 'k3f9a2' } })
      expect(w.find('[data-testid="call-bypassed-c1"]').exists()).toBe(false)
      ws.setBypass('c1', true)
      await flushPromises()
      expect(w.get('[data-testid="call-bypassed-c1"]').text()).toBe(t('blueprintNode.call.bypassed'))
      expect(w.get('[data-testid="call-bypassed-c1"]').attributes('title')).toBe(t('blueprintNode.call.bypassedHint'))
      ws.setBypass('c1', false)
      await flushPromises()
      expect(w.find('[data-testid="call-bypassed-c1"]').exists()).toBe(false)
    })
  })

  describe('StopNode', () => {
    it('says what a stop node does', () => {
      const w = mountNode(StopNode, 'x1', { name: '', ref: 's1', config: {} })
      expect(w.get('[data-testid="stop-summary-x1"]').text()).toBe(t('blueprintNode.stop'))
    })
  })
})
