import type { BlueprintOptions } from '../api/gen/types.gen'
import { STATIC } from '../mock/static'

// 旧后端（或没重新 make gen 的生成物）的 options 没有普通输入的上限和类型清单，前端这时不拦、靠后端问题码。
// 生成类型里这几项已是必填，造这种 options 只能在这里收窄一次
export function optionsWithoutPlainLimits(): BlueprintOptions {
  const { plain_inputs: _a, plain_input_name: _b, plain_input_help: _c, text_const: _d, ...limits } = STATIC.blueprint_options.limits
  const { plain_types: _e, ...rest } = STATIC.blueprint_options
  return { ...rest, limits } as unknown as BlueprintOptions
}
