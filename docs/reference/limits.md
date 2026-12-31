---
description: 蓝图、节点、表达式、文案和群KV库的各项上限。
---

# 限额

这些上限写在代码里，所有实例都一样，管理面板的输入框也按它们校验。

<!--ref:limits-->

## 其他上限

下面几项不在上表里：

- **子蓝图数量**：每个群最多几张子蓝图，主蓝图不算。默认 <!--ref:sub-blueprints-default--> 张，Root 在系统设置里改默认值（<!--ref:sub-blueprints-min-->–<!--ref:sub-blueprints-max-->），也可以给单个群单独设。超出上限时已有的照常运行，只是不能新建。
- **文件夹数量**：每个群最多 <!--ref:folders--> 个文件夹，只有一层。
- **一次提交**：改动的蓝图最多是子蓝图上限加 1 张（主蓝图那张），每张不超过 <!--ref:max-nodes--> 个节点，请求体不超过 <!--ref:workspace-mib--> MiB；超了检查和提交都被拒绝。
- **检查频率**：编辑器停止编辑 800 毫秒后把工作区发去检查；每人每群 <!--ref:check-rate-window--> 秒内最多 <!--ref:check-rate--> 次，超了要等几秒。
- **临时执行日志**：主蓝图、每张子蓝图各最多留 <!--ref:traces-per-blueprint--> 条，<!--ref:trace-ttl-hours--> 小时后过期。
- **提交历史**：清理旧提交只删被取代超过 <!--ref:commit-keep-days--> 天、又没有执行记录指着的提交；最新的提交一直保留。
