import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import { i18n } from '../../i18n'
import { STATIC } from '../../mock/static'
import { canvasKey, type CanvasContext } from '../context'
import { kindPorts, portTable } from '../ports'
import NodeShell from './NodeShell.vue'

const TABLE = portTable(STATIC.blueprint_options)
const t = (key: string, named?: Record<string, unknown>) => (named ? i18n.global.t(key, named) : i18n.global.t(key))

const HandleStub = defineComponent({ name: 'Handle', setup: (_, { slots }) => () => h('i', { class: 'handle' }, slots.default?.()) })

const CONTEXT: CanvasContext = {
  errorCount: () => 0,
  warningCount: () => 0,
  nodeWarnings: () => [],
  portIssues: () => [],
  upstreamName: () => null,
  ports: () => ({ inputs: [{ name: 'in', kind: 'exec_in' }], outputs: [{ name: 'out', kind: 'exec_out' }] }),
  isValidConnection: () => false,
  dragState: () => null,
  link: () => undefined,
  readonly: () => true,
  walk: () => null,
}

function mountShell(props: Record<string, unknown>, context: Partial<CanvasContext> = {}) {
  return mount(NodeShell, {
    props: { id: 'k1', kind: 'decision', name: '金钱', refName: 'd1', ...props },
    slots: { default: () => '2 questions' },
    global: { plugins: [i18n], provide: { [canvasKey as symbol]: { ...CONTEXT, ...context } }, stubs: { Handle: HandleStub } },
  })
}

enableAutoUnmount(afterEach)

describe('NodeShell', () => {
  beforeEach(() => {
    i18n.global.locale.value = 'en'
  })

  it('shows the description under the name with the full text on hover', () => {
    const text = '看消息里有没有谈钱，谈了就交给后面的条件节点判断是不是广告，再决定删不删'
    const w = mountShell({ description: text })
    const desc = w.get('[data-testid="node-description-k1"]')
    expect(desc.text()).toBe(text)
    expect(desc.attributes('title')).toBe(text)
    const order = [...w.element.children].map((c) => c.className.split(' ')[0])
    expect(order.indexOf('bp-node-desc')).toBe(order.indexOf('bp-node-head') + 1)
    expect(order.indexOf('bp-node-desc')).toBeLessThan(order.indexOf('bp-ports'))
  })

  it.each([
    ['call_blueprint', 'cat-call'],
    ['decision', 'cat-condition'],
    ['kick', 'cat-action'],
    ['kv_read', 'cat-data'],
  ])('colours a %s node by its category %s', (kind, cls) => {
    expect(mountShell({ kind }).classes().filter((c) => c.startsWith('cat-'))).toEqual([cls])
  })

  it('renders no description line when there is none', () => {
    expect(mountShell({}).find('[data-testid="node-description-k1"]').exists()).toBe(false)
    expect(mountShell({ description: '' }).find('.bp-node-desc').exists()).toBe(false)
  })

  describe('an unlinked exec output', () => {
    const titles = (w: ReturnType<typeof mountShell>) => w.findAll('.bp-port-cell.out .handle').map((e) => e.attributes('title'))
    const linked = (ports: string[]) => (_: string, port: string, input: boolean) => (!input && ports.includes(port) ? {} : undefined)

    function callShell(inSub: boolean | undefined, links: string[]) {
      return mountShell(
        { id: 'c1', kind: 'call_blueprint' },
        { ports: () => kindPorts(TABLE, 'call_blueprint'), link: linked(links), ...(inSub === undefined ? {} : { inSub: () => inSub }) },
      )
    }

    // 接了线的端口只有端口名；没接的在端口名后面补上说明。端口名的文案不在这里比，只取接了线时的那段
    it('says the main blueprint ends there, and that a failed sub blueprint fails the call', () => {
      const [out, failed] = titles(callShell(false, ['out', 'failed']))
      expect(titles(callShell(false, []))).toEqual([
        t('blueprintNode.portIssue', { name: out, issue: t('blueprintNode.openEndMain') }),
        t('blueprintNode.portIssue', { name: failed, issue: t('blueprintNode.openFailed') }),
      ])
      expect(titles(callShell(undefined, ['failed']))).toEqual([t('blueprintNode.portIssue', { name: out, issue: t('blueprintNode.openEndMain') }), failed])
    })

    it('says a sub blueprint goes back to the main blueprint there', () => {
      const ports = () => kindPorts(TABLE, 'condition')
      const [yes, no] = titles(mountShell({ kind: 'condition' }, { ports, link: linked(['yes', 'no']), inSub: () => true }))
      expect(titles(mountShell({ kind: 'condition' }, { ports, link: linked(['no']), inSub: () => true }))).toEqual([
        t('blueprintNode.portIssue', { name: yes, issue: t('blueprintNode.openEndSub') }),
        no,
      ])
      expect(titles(mountShell({ kind: 'condition' }, { ports, link: linked(['no']), inSub: () => false }))).toEqual([
        t('blueprintNode.portIssue', { name: yes, issue: t('blueprintNode.openEndMain') }),
        no,
      ])
    })

    it('adds nothing to an exec input', () => {
      const w = mountShell({ id: 'c1', kind: 'call_blueprint' }, { ports: () => kindPorts(TABLE, 'call_blueprint'), inSub: () => true })
      expect(w.findAll('.bp-port-cell.in .handle').map((e) => e.attributes('title'))).toEqual([t('blueprintNode.execPort', { name: t('blueprintNode.execIn') })])
    })
  })
})
