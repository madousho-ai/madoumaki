<script setup lang="ts">
import { withBase } from 'vitepress'

type Cat = 'trigger' | 'condition' | 'action'

interface FlowNode {
  id: string
  cat: Cat
  icon: string
  name: string
  refName?: string
  op: string
  summary?: string
  mono?: boolean
  labels?: string[]
  ins: number
  outs: string[]
  x: number
  y: number
  w: number
}

const W = 1248
const H = 612
const HEAD = 32
const BODY = 38
const ROW = 20

const ICONS: Record<string, string> = {
  bolt: '<path d="M13 3 5 13.5h6L10 21l8-10.5h-6L13 3Z"/>',
  filter: '<path d="M4 5h16l-6 7.5V19l-4-2v-4.5L4 5Z"/>',
  decision: '<path d="M12 3 21 12l-9 9-9-9 9-9Z"/><path d="M10.2 10.2a1.9 1.9 0 1 1 2.6 1.7c-.5.3-.8.6-.8 1.1M12 15.4h.01"/>',
  switch: '<path d="M3 12h5"/><path d="M8 12c3 0 4-6 7-6h5m-3-3 3 3-3 3"/><path d="M8 12h12m-3-3 3 3-3 3"/><path d="M8 12c3 0 4 6 7 6h5"/>',
  branch: '<path d="M3.5 12h5.2M8.7 12l4.6-6h6.2M8.7 12l4.6 6h6.2"/><path d="m17 3.6 2.5 2.4L17 8.4M17 15.6l2.5 2.4-2.5 2.4"/>',
  tag: '<path d="M3 12.2V4a1 1 0 0 1 1-1h8.2a1 1 0 0 1 .7.3l7.8 7.8a1 1 0 0 1 0 1.4l-8.2 8.2a1 1 0 0 1-1.4 0l-7.8-7.8a1 1 0 0 1-.3-.7Z"/><circle cx="7.8" cy="7.8" r="1.6"/>',
  trash: '<path d="M4 7h16m-10 4v6m4-6v6M6 7l1 13h10l1-13M9 7V4h6v3"/>',
  record: '<path d="M6 3h12v18l-6-4-6 4V3Z"/>',
}

const R1 = 36
const R2 = 236

const nodes: FlowNode[] = [
  { id: 'evt', cat: 'trigger', icon: 'bolt', name: '消息事件', op: 'event_source', summary: '普通消息', ins: 0, outs: [''], x: 24, y: R1, w: 150 },
  { id: 'q1', cat: 'condition', icon: 'filter', name: '排除管理员和频道自动转发', refName: 'q1', op: 'quick_condition', summary: '不是群管理员发的、不是频道自动转发', ins: 1, outs: ['是', '否'], x: 222, y: R1, w: 220 },
  { id: 'd1', cat: 'condition', icon: 'decision', name: 'JEV：在不在推（F2 F1）', refName: 'd1', op: 'decision', summary: '2 个问题 · Sors-2B', ins: 1, outs: [''], x: 498, y: R1, w: 204 },
  { id: 'sw1', cat: 'condition', icon: 'switch', name: '推广分流', refName: 'sw1', op: 'switch', summary: '1 个分支', ins: 1, outs: ['没在推', '否则'], x: 750, y: R1, w: 150 },
  { id: 'd2', cat: 'condition', icon: 'decision', name: 'JEV：推的是什么（F3 F4）', refName: 'd2', op: 'decision', summary: '2 个问题 · Sors-2B', ins: 1, outs: [''], x: 972, y: R1 + 20, w: 216 },

  { id: 'sw2', cat: 'condition', icon: 'switch', name: '按群规分流', refName: 'sw2', op: 'switch', summary: '3 个分支', ins: 1, outs: ['黑灰产', '成人向', '拿不准', '否则'], x: 56, y: R2 + 56, w: 160 },
  { id: 'l2', cat: 'action', icon: 'tag', name: '标记黑灰产', refName: 'l2', op: 'add_labels', labels: ['spam', 'illicit'], ins: 1, outs: [''], x: 280, y: R2, w: 160 },
  { id: 'l3', cat: 'action', icon: 'tag', name: '标记成人向', refName: 'l3', op: 'add_labels', labels: ['spam', 'adult'], ins: 1, outs: [''], x: 280, y: R2 + 118, w: 160 },
  { id: 'd3', cat: 'condition', icon: 'decision', name: 'LLM 复核', refName: 'd3', op: 'decision', summary: '4 个问题 · 通用大模型', ins: 1, outs: [''], x: 280, y: R2 + 236, w: 170 },
  { id: 'c2', cat: 'condition', icon: 'branch', name: 'LLM 认定该删', refName: 'c2', op: 'condition', summary: 'd3.f3.answer == "yes" or …', mono: true, ins: 1, outs: ['是', '否'], x: 496, y: R2 + 236, w: 184 },
  { id: 'l4', cat: 'action', icon: 'tag', name: '标记 LLM 复核', refName: 'l4', op: 'add_labels', labels: ['spam', 'llm_review'], ins: 1, outs: [''], x: 716, y: R2 + 196, w: 166 },
  { id: 'del', cat: 'action', icon: 'trash', name: '删除消息', refName: 'a1', op: 'delete_message', ins: 1, outs: [''], x: 926, y: R2 + 30, w: 140 },
  { id: 'rec', cat: 'action', icon: 'record', name: '记录', refName: 'r1', op: 'record_sink', summary: '存图片', ins: 1, outs: [], x: 1100, y: R2 + 30, w: 124 },
]

const byId = Object.fromEntries(nodes.map((n) => [n.id, n]))

const height = (n: FlowNode) => HEAD + BODY + Math.max(n.ins, n.outs.length, 1) * ROW + 10
const portY = (n: FlowNode, i: number) => n.y + HEAD + BODY + 4 + i * ROW + ROW / 2

const links: [string, number, string][] = [
  ['evt', 0, 'q1'],
  ['q1', 0, 'd1'],
  ['d1', 0, 'sw1'],
  ['sw1', 1, 'd2'],
  ['d2', 0, 'sw2'],
  ['sw2', 0, 'l2'],
  ['sw2', 1, 'l3'],
  ['sw2', 2, 'd3'],
  ['d3', 0, 'c2'],
  ['c2', 0, 'l4'],
  ['l2', 0, 'del'],
  ['l3', 0, 'del'],
  ['l4', 0, 'del'],
  ['del', 0, 'rec'],
]

function wire(from: FlowNode, port: number, to: FlowNode) {
  const x1 = from.x + from.w + 4
  const y1 = portY(from, port)
  const x2 = to.x - 4
  const y2 = portY(to, 0)
  if (x2 > x1) {
    const c = Math.max(36, (x2 - x1) * 0.5)
    return { d: `M${x1} ${y1}C${x1 + c} ${y1} ${x2 - c} ${y2} ${x2} ${y2}`, mx: (x1 + x2) / 2, my: (y1 + y2) / 2 }
  }
  const lane = R2 - 22
  const r = 22
  const d = [
    `M${x1} ${y1}`,
    `C${x1 + 40} ${y1} ${x1 + 40} ${lane} ${x1 - r} ${lane}`,
    `L${x2 + r} ${lane}`,
    `C${x2 - 34} ${lane} ${x2 - 34} ${y2} ${x2} ${y2}`,
  ].join('')
  return { d, mx: (x1 + x2) / 2, my: lane }
}

const wires = links.map(([a, p, b]) => ({ key: `${a}.${p}-${b}`, ...wire(byId[a], p, byId[b]) }))

const rune = (x: number, y: number) => `M${x} ${y - 3.6}L${x + 3.6} ${y}L${x} ${y + 3.6}L${x - 3.6} ${y}Z`
const linked = (n: FlowNode, i: number) => links.some(([a, p]) => a === n.id && p === i)
const refWidth = (s: string) => s.length * 6.2 + 9
const labelWidth = (s: string) => s.length * 6 + 10
const labelX = (n: FlowNode, i: number) => n.labels!.slice(0, i).reduce((x, l) => x + labelWidth(l) + 4, 9)

const href = withBase('/examples/antispam')
</script>

<template>
  <section class="home-flow" aria-labelledby="home-flow-title">
    <div class="inner">
      <header class="intro">
        <h2 id="home-flow-title">一张删广告蓝图长这样</h2>
        <p class="lead">
          这是官方删广告示例里的「检测广告」子蓝图，省掉了查白名单的几个节点。先问 JEV 这条消息在不在推广，在推的再问推的是什么，分数不上不下的交给 LLM 复核，删掉的消息都进执行记录。
        </p>
      </header>

      <div class="stage" tabindex="0" role="img" aria-label="检测广告蓝图：消息事件，排除群管理员和频道自动转发，JEV 判断在不在推广，没在推就结束；在推的再判断推的是什么：黑灰产或成人向直接标记后删除消息并记录，拿不准的交给 LLM 复核，认定该删的标记 llm_review 后删除并记录；其他合法推广放过。">
        <svg class="canvas" :viewBox="`0 0 ${W} ${H}`" aria-hidden="true">
          <g class="wires">
            <g v-for="(w, i) in wires" :key="w.key">
              <path class="wire" :d="w.d" />
              <path class="pulse" :d="w.d" :style="{ animationDelay: `${-i * 0.37}s` }" />
              <path class="rune" :d="rune(w.mx, w.my)" />
            </g>
          </g>

          <g v-for="n in nodes" :key="n.id" class="node" :class="`cat-${n.cat}`" :transform="`translate(${n.x} ${n.y})`">
            <rect class="shell" :width="n.w" :height="height(n)" rx="4" />
            <path class="head" :d="`M0 4a4 4 0 0 1 4-4h${n.w - 8}a4 4 0 0 1 4 4v${HEAD - 4}h-${n.w}Z`" />
            <line class="head-line" x1="0" :x2="n.w" :y1="HEAD" :y2="HEAD" />
            <line class="head-glint" x1="8" :x2="n.w - 8" y1="0.5" y2="0.5" />
            <g class="icon" transform="translate(9 9) scale(0.5833)" v-html="ICONS[n.icon]" />
            <text class="name" x="29" y="20.5">{{ n.name }}</text>
            <g v-if="n.refName" :transform="`translate(${n.w - 9 - refWidth(n.refName)} 9)`">
              <rect class="ref" :width="refWidth(n.refName)" height="14" rx="2" />
              <text class="ref-text" :x="refWidth(n.refName) / 2" y="10.5" text-anchor="middle">{{ n.refName }}</text>
            </g>

            <text class="op" x="9" :y="HEAD + 14">{{ n.op }}</text>
            <text v-if="n.summary" class="summary" :class="{ mono: n.mono }" x="9" :y="HEAD + 30">{{ n.summary }}</text>
            <g v-for="(l, i) in n.labels" :key="l" :transform="`translate(${labelX(n, i)} ${HEAD + 20})`">
              <rect class="chip" :width="labelWidth(l)" height="14" rx="3" />
              <text class="chip-text" :x="labelWidth(l) / 2" y="10.5" text-anchor="middle">{{ l }}</text>
            </g>

            <g v-if="n.ins" :transform="`translate(0 ${portY(n, 0) - n.y})`">
              <path class="port linked" d="M-3 -4.2 3.6 0 -3 4.2Z" />
            </g>
            <g v-for="(p, i) in n.outs" :key="i" :transform="`translate(${n.w} ${portY(n, i) - n.y})`">
              <text v-if="p" class="port-label" x="-12" y="3.6" text-anchor="end">{{ p }}</text>
              <path class="port" :class="{ linked: linked(n, i) }" d="M-3 -4.2 3.6 0 -3 4.2Z" />
            </g>
          </g>
        </svg>
      </div>

      <p class="more">
        <span class="legend">空心的端口没接线，走到那里就结束了<span class="hint">。左右滑动看全图</span></span>
        <a :href="href">看完整示例<span aria-hidden="true">→</span></a>
      </p>
    </div>
  </section>
</template>

<style scoped>
.home-flow {
  --hf-coral: #a2402a;
  --hf-wire: color-mix(in srgb, var(--mm-ink) 78%, var(--mm-bg));
  --hf-canvas: color-mix(in srgb, var(--mm-side) 70%, var(--mm-bg));
  --hf-canvas-from: var(--mm-surface);
  --hf-grid: color-mix(in srgb, var(--mm-edge-strong) 38%, transparent);
  --hf-node-shadow: drop-shadow(0 5px 10px #3a2c1424);
  padding: 40px 24px 40px;
}
:global(.dark) .home-flow {
  --hf-coral: #f7a98a;
  --hf-wire: #f3eee2;
  --hf-canvas: #090a18;
  --hf-canvas-from: #161a3a;
  --hf-grid: #2f3562;
  --hf-node-shadow: drop-shadow(0 6px 12px #02030c8c);
}
@media (min-width: 640px) {
  .home-flow {
    padding: 48px 48px 48px;
  }
}
@media (min-width: 960px) {
  .home-flow {
    padding: 64px 64px 56px;
  }
}
.inner {
  max-width: 1152px;
  margin: 0 auto;
}
.intro h2 {
  margin: 0;
  font-size: 20px;
  font-weight: 650;
  line-height: 1.35;
  color: var(--mm-ink);
}
.lead {
  margin: 8px 0 0;
  max-width: 760px;
  font-size: 14px;
  line-height: 1.7;
  color: var(--mm-soft);
}

.stage {
  position: relative;
  margin-top: 18px;
  overflow: hidden;
  border: 1px solid var(--mm-edge);
  border-radius: var(--mm-radius);
  background:
    radial-gradient(circle, var(--hf-grid) 1px, transparent 1.4px) 0 0 / 22px 22px,
    radial-gradient(ellipse 70% 60% at 42% 42%, var(--hf-canvas-from), var(--hf-canvas) 78%);
  scrollbar-width: thin;
  scrollbar-color: var(--mm-edge-strong) transparent;
}
.stage::before,
.stage::after {
  content: '';
  position: absolute;
  width: 16px;
  height: 16px;
  border: solid color-mix(in srgb, var(--mm-accent) 70%, transparent);
  pointer-events: none;
  z-index: 1;
}
.stage::before {
  top: -1px;
  left: -1px;
  border-width: 1px 0 0 1px;
  border-top-left-radius: var(--mm-radius);
}
.stage::after {
  right: -1px;
  bottom: -1px;
  border-width: 0 1px 1px 0;
  border-bottom-right-radius: var(--mm-radius);
}
.canvas {
  display: block;
  width: 100%;
  height: auto;
  font-family: var(--mm-sans);
}

.wire {
  fill: none;
  stroke: var(--hf-wire);
  stroke-width: 2;
  filter: drop-shadow(0 0 3px color-mix(in srgb, var(--hf-wire) 30%, transparent));
}
.pulse {
  fill: none;
  stroke: var(--mm-accent);
  stroke-width: 2.4;
  stroke-linecap: round;
  stroke-dasharray: 0.1 26;
  animation: hf-flow 1.1s linear infinite;
  opacity: 0.9;
}
@keyframes hf-flow {
  to {
    stroke-dashoffset: -26.1;
  }
}
.rune {
  fill: var(--hf-canvas);
  stroke: var(--hf-wire);
  stroke-width: 1.3;
}

.node {
  --cat: var(--mm-accent);
  filter: var(--hf-node-shadow);
}
.cat-condition {
  --cat: var(--mm-violet);
}
.cat-action {
  --cat: var(--hf-coral);
}
.shell {
  fill: var(--mm-surface);
  stroke: color-mix(in srgb, var(--cat) 38%, var(--mm-edge));
}
.head {
  fill: color-mix(in srgb, var(--cat) 15%, var(--mm-surface));
  stroke: none;
}
.head-line {
  stroke: color-mix(in srgb, var(--cat) 26%, var(--mm-edge));
}
.head-glint {
  stroke: var(--cat);
}
.icon {
  fill: none;
  stroke: var(--cat);
  stroke-width: 1.9;
  stroke-linecap: round;
  stroke-linejoin: round;
}
.name {
  fill: var(--mm-ink);
  font-size: 12px;
  font-weight: 650;
}
.ref {
  fill: none;
  stroke: color-mix(in srgb, var(--cat) 30%, var(--mm-edge));
}
.ref-text,
.op,
.mono {
  font-family: var(--mm-mono);
}
.ref-text {
  fill: var(--mm-soft);
  font-size: 10px;
}
.op {
  fill: var(--mm-muted);
  font-size: 10px;
}
.summary {
  fill: var(--mm-soft);
  font-size: 11px;
}
.summary.mono {
  font-size: 10.5px;
}
.chip {
  fill: color-mix(in srgb, var(--mm-accent) 10%, var(--mm-surface));
  stroke: color-mix(in srgb, var(--mm-accent) 30%, var(--mm-edge));
}
.chip-text {
  fill: var(--mm-accent);
  font-family: var(--mm-mono);
  font-size: 10px;
  font-weight: 550;
}
.port {
  fill: var(--mm-surface);
  stroke: var(--hf-wire);
  stroke-width: 1.5;
  stroke-linejoin: round;
}
.port.linked {
  fill: var(--hf-wire);
}
.port-label {
  fill: var(--mm-soft);
  font-size: 10.5px;
}

.more {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 12px;
  margin: 12px 0 0;
  font-size: 13px;
}
.legend {
  margin-right: auto;
  color: var(--mm-muted);
  font-size: 12px;
  line-height: 1.6;
}
.hint {
  display: none;
}
@media (max-width: 1127px) {
  .hint {
    display: inline;
  }
  .stage {
    overflow-x: auto;
    overscroll-behavior-x: contain;
  }
  .canvas {
    min-width: 1000px;
  }
}
.more a {
  flex: none;
  color: var(--mm-accent);
  font-weight: 600;
  text-decoration: underline;
  text-decoration-color: color-mix(in srgb, var(--mm-accent) 45%, transparent);
  text-underline-offset: 3px;
  transition: text-decoration-color 0.16s;
}
.more a:hover {
  text-decoration-color: var(--mm-accent);
}
.more a span {
  margin-left: 4px;
}
</style>
