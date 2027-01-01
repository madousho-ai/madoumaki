---
layout: home

hero:
  name: Madoumaki
  text: Telegram 群 Bot 托管平台
  tagline: 使用<span class="hero-hint" title="抄 UE 的">类 UE 蓝图</span>的方式实现删广告、审入群、迎新人、LLM 自动评论等。
  image:
    light: /images/blueprint-light.webp
    dark: /images/blueprint-dark.webp
    alt: Madoumaki 的蓝图编辑器
  actions:
    - theme: brand
      text: 快速上手
      link: /guide/getting-started
    - theme: alt
      text: 在线演示
      link: /demo/
      target: _self
    - theme: alt
      text: 功能一览
      link: /guide/tour

features:
  - title: 蓝图
    details: 一张主蓝图作为群里所有事件的入口，常用的逻辑做成子蓝图调用；决策、条件、动作、KV 读写等节点用执行线拼起来。
    link: /reference/nodes
  - title: 用 LLM 判断
    details: 决策节点把消息和材料增强查到的资料交给你选的LLM上游，按答案分支。
  - title: 群KV库
    details: 每个群一个键值库，蓝图能记住发生过什么，/warn 这类命令也能拼出来。
    link: /reference/kv
  - title: 先试跑，再提交
    details: 对还没提交的蓝图试跑；上线后每次执行都能在执行记录里一步步回看。
---
