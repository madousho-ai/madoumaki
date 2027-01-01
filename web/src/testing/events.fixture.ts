import type { Scope } from '../blueprint/expr/complete'

// graph.md §3.1 的属性表（名字 → 可能是空），手抄的期望值，不从 static.gen.json 取
export const EVT_FIELDS: Record<'message' | 'member_join' | 'join_request', Record<string, boolean>> = {
  message: { message: false, sender: true, reply_message: true, reply_sender: true },
  member_join: { member_join: false, member: false, inviter: true },
  join_request: { join_request: false, applicant: false },
}

// 作用域里 evt 的属性名和各自是不是可能为空；没有 evt 时是 null
export function evtFields(scope: Scope | undefined): Record<string, boolean> | null {
  const evt = scope?.evt
  if (!evt) return null
  return Object.fromEntries(Object.entries(evt.fields ?? {}).map(([k, v]) => [k, !!v.nullable]))
}
