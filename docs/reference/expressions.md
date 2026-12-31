---
description: 条件表达式和文案模板里能读的变量、字段、函数，以及可能为空、取值固定、时间等规则。
---

# 条件表达式

条件表达式写在条件节点和分流节点里：条件节点算出 `true` 走「是」，算出 `false` 走「否」；分流节点从上往下算每个分支的表达式，走第一个为 `true` 的分支，都不是走「否则」。发送消息、私聊管理员的文案，以及读 KV、写 KV 的键，也能用 `{{ 表达式 }}` 插入同样的表达式。

表达式的语法来自 [Expr](https://expr-lang.org/docs/language-definition)。下面列的名字、字段和函数都从 Madoumaki 的代码生成，和当前版本一致。

## 能读到什么

表达式里能出现四类名字：

- `evt`：这条执行线带的事件。它有哪些属性取决于事件种类，见[事件的属性](#事件的属性)；这次事件里没有的属性是空。
- `input`：子蓝图的普通输入，按名字读，如 `input.keyword`。只能在子蓝图里用。
- `run`：这次执行本身。`run.at` 是执行开始的时间，Unix 秒数。
- 其他节点的蓝图引用名：决策节点的答案（如 `d1.ad.answer`）和读 KV、写 KV 的结果（如 `kvdb1.value`）。

<!--ref:reserved-roots--> 是固定的根名字，不能拿来当蓝图引用名。

```
hasPrefix(evt.message.text, "/warn") and evt.sender != nil and evt.sender.is_admin and evt.reply_sender != nil
```

### 引用路径

节点上要消息、参与者、事件的数据输入是一个引用输入框，填的是引用路径，不是表达式。引用路径只有三种写法：

- `evt`：这次事件本身（普通消息是 `evt.message`，成员入群是 `evt.member_join`，入群申请是 `evt.join_request`）。
- `evt.属性`：事件的一个属性，如 `evt.sender`、`evt.reply_message`。
- `input.名字`：子蓝图的一个普通输入。

引用的类型要和数据输入要的对得上，否则是结构错误。必填的数据输入读到空时，节点失败；可选的读到空时，节点不做那一部分。

### 事件的属性

<!--ref:events-->

### 各类型的字段

<!--ref:types-->

### 决策节点的答案

决策节点的结果按问题 ID 分开读，`d1.<问题 ID>.<字段>`。有哪些字段取决于问题类型和LLM上游的协议：

<!--ref:decision-->

### 群KV库的结果

读 KV、写 KV 节点的结果字段随命令不同，见[群KV库命令](./kv)。

## 可能为空的值

标着「可能为空」的属性和字段（比如普通消息里的 `evt.reply_sender`，没回复别人时就是空；匿名群管理员发的消息 `evt.sender` 也是空），读它的字段之前要先和 `nil` 比较，否则表达式通不过检查：

```
evt.reply_sender != nil and evt.reply_sender.is_admin
```

不能写 `?.`。在文案模板里，读到空的地方输出空白；想给空一个替代的字，用三元运算，`??` 不管用：

```
{{ evt.reply_sender != nil ? evt.reply_sender.name : "某人" }}
```

## 快捷条件的勾选项

快捷条件节点上的每个勾选项都等价于一条条件表达式，勾上的几项都满足走「是」，否则走「否」：

<!--ref:quick-->

快捷条件查群管理名单失败时，这一步失败，不会当作「不是群管理员」。

## 取值固定的字段

有些字段只会是几个固定的值之一，比如成员入群的 `evt.member_join.method`，或决策节点的 `answer`。拿它和字符串比较时，只能写它可能取到的值，写错会直接报错，不会悄悄永远为 false。

## 时间

表达式里没有 `now()`、`date()`、`duration()` 这些时间函数。要用时间，读 `run.at`（这次执行开始的时间）或 `evt.message.date`（消息发送的时间），两者都是 Unix 秒数：

```
run.at - evt.message.date > 60
```

## 函数

可以用的内置函数共 <!--ref:function-count--> 个，用法见 [Expr 的函数文档](https://expr-lang.org/docs/language-definition)：

<!--ref:functions-->

函数名和 Expr 的关键字不能拿来当蓝图引用名。

## 长度与复杂度

一个条件表达式最多 <!--ref:expr-max-len--> 个字符，语法树最多 <!--ref:expr-max-nodes--> 个节点；超过时编辑器会提示「太长」或「太复杂」。
