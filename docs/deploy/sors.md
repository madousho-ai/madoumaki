---
description: Sors-2B 是我们专门为 Telegram 场景优化的决策模型。这一页讲怎么部署它、训练时用了哪些问题。
---

# 自建决策模型：Sors-2B

[Sors-2B](https://huggingface.co/SakuraYuyuko/Sors-2B) 是我们为 Telegram 场景优化的 2B 决策模型，快、省资源，可以自己部署。代码和训练配方在 [madousho-ai/sors](https://github.com/madousho-ai/sors) 开源。

## 部署

需要一张 CUDA 显卡。第一次启动会从 Hugging Face 下载模型：

```bash
git clone https://github.com/madousho-ai/sors.git
cd sors
uv sync
SORS_API_KEY=<自己定一个密钥> PYTHONPATH=src .venv/bin/python scripts/serve.py \
  --init SakuraYuyuko/Sors-2B --max-tokens 16384 --warmup --port 8000
```

Docker 部署见 [docker/README.md](https://github.com/madousho-ai/sors/blob/main/docker/README.md)。

必须设 `SORS_API_KEY`：平台LLM上游没有平台密钥不能用，推理服务也不该无密钥对外开放。

## 额度怎么算

- 输入 token：按发过去的问题和材料算。
- 输出 token：每道题 1 个。
- 缓存 token：恒为 0。

按 token 设额度时，缓存一项填 -1（不限），不要填 0，否则一调用就算用完。也可以按调用次数设。

## 题目设计

下面四道是非题是 Sors-2B 训练时的原题，[官方示例：删广告蓝图](../examples/antispam)照原话用了它们。

| 题 | 看哪里 | 问什么 |
| --- | --- | --- |
| F1 资料推广 | 只看发送者资料 | 资料是不是在给一门图利的生意打广告 |
| F2 消息推广 | 只看这条消息 | 消息是不是在宣传、招人、求购或引流 |
| F3 黑灰产 | 资料和消息一起看 | 推的是不是违法、灰色或为犯罪服务的生意 |
| F4 成人向 | 资料和消息一起看 | 推的是不是成人向、色情的内容或服务 |

### 直接用原题

原话照抄答得最准：

- 标点、反引号、全角括号和「这条消息」「被回复的人」等说法都不要改。
- 在决策节点加一道**是 / 否题**，三段依次填「问题内容」、「什么情况算「是」」（以「是：」开头那段）、「什么情况算「否」」（以「不是：」开头那段）。
- 「发给LLM上游的材料」勾上发送者、被回复的消息和消息本身。题里的 `sender`、`message`、`reply` 等是材料字段名，见[发给LLM上游的材料](../reference/material)。

<!--ref:sors-questions-->

自己写题时，题里能点到哪些字段、各字段什么时候有，见[发给LLM上游的材料](../reference/material)。
