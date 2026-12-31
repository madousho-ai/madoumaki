import { markRaw } from 'vue'
import { ACTION_KINDS } from '../context'
import ActionNode from './ActionNode.vue'
import AddLabelsNode from './AddLabelsNode.vue'
import CallNode from './CallNode.vue'
import ConditionNode from './ConditionNode.vue'
import DecisionNode from './DecisionNode.vue'
import EventSourceNode from './EventSourceNode.vue'
import KVNode from './KVNode.vue'
import QuickConditionNode from './QuickConditionNode.vue'
import RecordSinkNode from './RecordSinkNode.vue'
import StartNode from './StartNode.vue'
import StopNode from './StopNode.vue'
import SwitchNode from './SwitchNode.vue'

export const nodeTypes = {
  event_source: markRaw(EventSourceNode),
  start: markRaw(StartNode),
  call_blueprint: markRaw(CallNode),
  decision: markRaw(DecisionNode),
  condition: markRaw(ConditionNode),
  switch: markRaw(SwitchNode),
  quick_condition: markRaw(QuickConditionNode),
  add_labels: markRaw(AddLabelsNode),
  kv_read: markRaw(KVNode),
  kv_write: markRaw(KVNode),
  record_sink: markRaw(RecordSinkNode),
  stop: markRaw(StopNode),
  ...Object.fromEntries(ACTION_KINDS.map((k) => [k, markRaw(ActionNode)])),
}
