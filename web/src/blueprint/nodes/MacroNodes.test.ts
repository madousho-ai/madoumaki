import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import { canvasKey, type CanvasContext } from '../context'
import type { NodeData } from '../flow'
import { nodePorts, portTable } from '../ports'
import QuickConditionNode from './QuickConditionNode.vue'
import SwitchNode from './SwitchNode.vue'

const TABLE = portTable(STATIC.blueprint_options)
const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const HandleStub = defineComponent({ name: 'Handle', setup: (_, { slots }) => () => h('i', { class: 'handle' }, slots.default?.()) })

const START = 'evt.message.text == "/start"'

// 端口按真实的 nodePorts 算；线都当接上了，悬停说明里就没有「到此为止」那一截
function context(config: Record<string, unknown>): Partial<CanvasContext> {
  return {
    ports: (id: string) => nodePorts(TABLE, { id, type: 'switch', data: { config } }),
    link: () => ({}),
  }
}

function mountNode(component: typeof SwitchNode, id: string, data: NodeData, canvas: Partial<CanvasContext> = {}) {
  return mount(component, {
    props: { id, data, selected: false } as never,
    global: {
      plugins: [i18n],
      stubs: { Handle: HandleStub },
      ...(Object.keys(canvas).length ? { provide: { [canvasKey as symbol]: { ...EMPTY_CANVAS, ...canvas } } } : {}),
    },
  })
}

const EMPTY_CANVAS: CanvasContext = {
  errorCount: () => 0,
  warningCount: () => 0,
  nodeWarnings: () => [],
  portIssues: () => [],
  upstreamName: () => null,
  ports: () => ({ inputs: [], outputs: [] }),
  isValidConnection: () => false,
  dragState: () => null,
  link: () => undefined,
  readonly: () => true,
  walk: () => null,
}

enableAutoUnmount(afterEach)

describe('macro nodes', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  describe('SwitchNode', () => {
    const CONFIG = {
      branches: [
        { id: 'b1x2y', name: '/help', expr: 'evt.message.text == "/help"' },
        { id: 'bk3f9', name: '', expr: START },
        { id: 'bq0q0', name: '', expr: '' },
      ],
    }

    it('counts the branches and the ones without a condition, blank ones too', () => {
      const config = { branches: [...CONFIG.branches.slice(0, 2), { id: 'bq0q0', name: '', expr: '' }, { id: 'bw1w1', name: 'x', expr: '  ' }] }
      const w = mountNode(SwitchNode, 'sw', { name: '', ref: 'sw1', config })
      expect(w.get('[data-testid="switch-summary-sw"]').text()).toBe(t('blueprintNode.switch.branches', { n: 4 }))
      expect(w.get('[data-testid="switch-empty-sw"]').text()).toBe(`· ${t('blueprintNode.switch.noExpr', { n: 2 })}`)
    })

    it('says it has no branch, without the empty count', () => {
      const w = mountNode(SwitchNode, 'sw', { name: '', ref: 'sw1', config: { branches: [] } })
      expect(w.get('[data-testid="switch-summary-sw"]').text()).toBe(t('blueprintNode.switch.none'))
      expect(w.find('[data-testid="switch-empty-sw"]').exists()).toBe(false)
      const full = mountNode(SwitchNode, 'sw2', { name: '', ref: 'sw2', config: { branches: [CONFIG.branches[0]] } })
      expect(full.find('[data-testid="switch-empty-sw2"]').exists()).toBe(false)
    })

    it('labels each branch output by name, then condition, then ID, and else last', () => {
      const w = mountNode(SwitchNode, 'sw', { name: '', ref: 'sw1', config: CONFIG }, context(CONFIG))
      const labels = w.findAll('.bp-port-cell.out .bp-port-label')
      expect(labels.map((l) => l.text())).toEqual(['/help', START, 'bq0q0', t('blueprintTerms.port.else')])
      expect(labels.map((l) => l.classes('mono'))).toEqual([false, false, true, false])
    })

    it('describes a branch output as that branch on hover', () => {
      const w = mountNode(SwitchNode, 'sw', { name: '', ref: 'sw1', config: CONFIG }, context(CONFIG))
      const titles = w.findAll('.bp-port-cell.out .handle').map((e) => e.attributes('title'))
      expect(titles.slice(0, 3)).toEqual([
        t('blueprintNode.execPort', { name: t('blueprintNode.branchPort', { name: '/help' }) }),
        t('blueprintNode.execPort', { name: t('blueprintNode.branchPort', { name: START }) }),
        t('blueprintNode.execPort', { name: t('blueprintNode.branchPort', { name: 'bq0q0' }) }),
      ])
    })
  })

  describe('QuickConditionNode', () => {
    it('lists the ticked items by name in config order', () => {
      const w = mountNode(QuickConditionNode, 'q1', { name: '', ref: 'q1', config: { not_bot: true, not_admin: false, not_edited: true } })
      const names = `${t('blueprintTerms.quick.not_bot')}${t('blueprintTerms.listSep')}${t('blueprintTerms.quick.not_edited')}`
      expect(w.get('[data-testid="quick-summary-q1"]').text()).toBe(names)
      expect(w.get('[data-testid="quick-summary-q1"]').attributes('title')).toBe(names)
    })

    it('shows the key of an item it has no name for', () => {
      const w = mountNode(QuickConditionNode, 'q1', { name: '', ref: 'q1', config: { not_premium: true } })
      expect(w.get('[data-testid="quick-summary-q1"]').text()).toBe('not_premium')
    })

    it('says nothing is ticked', () => {
      const w = mountNode(QuickConditionNode, 'q1', { name: '', ref: 'q1', config: { not_bot: false } })
      expect(w.get('[data-testid="quick-summary-q1"]').text()).toBe(t('blueprintNode.quick.none'))
    })
  })
})
