---
description: Sors-2B 是我们专门为 Telegram 场景优化的决策模型。这一页讲怎么部署它、怎么接进 Madoumaki。
---

# 用 Sors-2B 做判断

[Sors-2B](https://huggingface.co/SakuraYuyuko/Sors-2B) 是我们专门为 Telegram 场景优化的决策模型。只有 2B 参数，判断快、占用少，可以自己部署。代码、推理服务和训练配方都在 [madousho-ai/sors](https://github.com/madousho-ai/sors) 开源。

## 部署

推理服务需要一张 CUDA 显卡。按 [Sors 的说明](https://github.com/madousho-ai/sors#deployment)启动，第一次启动会从 Hugging Face 下载模型：

```bash
git clone https://github.com/madousho-ai/sors.git
cd sors
uv sync
SORS_API_KEY=<自己定一个密钥> PYTHONPATH=src .venv/bin/python scripts/serve.py \
  --init SakuraYuyuko/Sors-2B --max-tokens 16384 --warmup --port 8000
```

也可以用仓库里的 Docker 镜像，见 [docker/README.md](https://github.com/madousho-ai/sors/blob/main/docker/README.md)。

一定要设 `SORS_API_KEY`：Madoumaki 的平台LLM上游没有平台密钥时不能用，而且推理服务不该在没有密钥的情况下对外开放。

## 接进 Madoumaki

1. Root 在「LLM上游」页新建一个平台LLM上游：
   - 协议选 **JEV/Decision**（决策协议）
   - base URL 填推理服务的地址，不带 `/v1`，比如 `http://sors.internal:8000`
   - 平台密钥填上面设的 `SORS_API_KEY`
   - 要让它看图，打开「允许图片」
2. 保存后新建一个模型预设，模型 ID 填 `Sors-2B`（推理服务默认的模型名）。
3. 在主蓝图或子蓝图的决策节点里选这个LLM上游和模型预设，写好问题，就能试跑了。试跑没问题后提交，本群的事件马上按它处理。

主蓝图会收到群里的每一条消息，包括群管理员和 bot 发的，以及每一次编辑。决策节点前面先放一个快捷条件，把不需要判断的消息挡在前面，每条消息就不会都花一次调用。

问题怎么写、阈值怎么定，可以先拿试跑和执行记录看它在你的群里答得怎么样，再决定删消息还是只记录。

## 训练过的四道反广告题

Sors-2B 专门在下面四道是非题上训练过，用来判断一条 Telegram 消息是不是广告、推的是什么。用原话提问，它答得最准。[示例：反广告蓝图](./antispam)就是用这四道题搭的。

| 题 | 看哪里 | 问什么 |
| --- | --- | --- |
| F1 资料在推 | 只看发送者资料 | 资料是不是在给一门图利的生意打广告 |
| F2 消息在推 | 只看这条消息 | 消息是不是在宣传、招人、求购或引流 |
| F3 黑灰产 | 资料和消息一起看 | 推的是不是违法、灰色或为犯罪服务的生意 |
| F4 成人向 | 资料和消息一起看 | 推的是不是成人向、色情的内容或服务 |

用的时候注意：

- **一个字都不要改。** 标点、反引号、全角括号都照抄，「这条消息」「被回复的人」这些说法也别换。改了措辞，就是模型没训练过的问法，概率会不准。
- 在决策节点里加一道**是 / 否题**：「问题内容」填下面的「问题」，「什么情况算「是」」「什么情况算「否」」分别填「是」「否」两段。
- 「发给LLM上游的材料」勾上发送者、被回复的消息和消息本身。问题里点到的 `sender`、`message`、`reply`、`profile`、`links` 等，都是发给模型的材料里的字段名。
- 问题里说的是头像的文字描述 `avatar_desc`，训练时头像都是文字。Madoumaki 目前把头像当图片发（开始节点或消息源打开「图片」时），这是模型没见过的情况：头像上的广告它未必认得出，头像以外的判断不受影响。

<!--ref:sors-questions-->
