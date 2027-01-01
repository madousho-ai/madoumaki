---
description: 不用部署，先看看管理面板长什么样：登录、搭蓝图、看执行记录、群自己的资源和 Root 的设置。
---

# 功能一览

不想先部署，也能在这一页看看 Madoumaki 的管理面板长什么样、能做哪些事。下面按谁会用到分开放：群主或群管理员管自己的群，Root 管整个实例，每个用户还有自己的 Bot 和用户设备。截图来自管理面板的演示数据，里面的群、人和消息都是编的。

想自己点点看，可以打开[在线演示](/demo/){target="_self"}：同一套演示数据，跑在浏览器里，不连 Telegram，改动不会保存。

## 登录

### 用 Telegram 登录

<div class="shot">
  <img class="light-only" alt="登录页：登录验证码、登录链接的二维码和「打开 Telegram」按钮" src="../images/tour/login-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="登录页：登录验证码、登录链接的二维码和「打开 Telegram」按钮" src="../images/tour/login-dark.webp" width="1440" height="900" loading="lazy">
</div>

管理面板没有密码。点「用 Telegram 登录」后，网页给出一个两位数的登录验证码和登录链接（按钮和二维码）。在 Telegram 里打开链接，Bot 会给出三个数字，点和网页上一样的那个就登录好了。只有发起这次登录的浏览器能完成登录。详见[快速上手](./getting-started#_3-登录管理面板)。

## 群主或群管理员：搭蓝图

群里的页面群主都能用。有几项操作，比如改群服务 Bot、管理群自带LLM上游、导出执行记录，群管理员要群主打开对应的开关才能做。

### 我的群

<div class="shot">
  <img class="light-only" alt="我的群：四个群，带群 ID、群管理类型和群服务状态" src="../images/tour/my-groups-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="我的群：四个群，带群 ID、群管理类型和群服务状态" src="../images/tour/my-groups-dark.webp" width="1440" height="900" loading="lazy">
</div>

列出你是群主或群管理员的群，带群管理类型和群服务状态：服务中、未服务，或者主 Bot 已经不在群内。点进去就是这个群的群首页。

### 群首页

<div class="shot">
  <img class="light-only" alt="群首页：基本信息、主 Bot 和本群服务 Bot" src="../images/tour/group-home-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="群首页：基本信息、主 Bot 和本群服务 Bot" src="../images/tour/group-home-dark.webp" width="1440" height="900" loading="lazy">
</div>

一个群的总览：基本信息、主 Bot 和群服务 Bot、群管理名单、群设置和保留期限。群主可以在这里刷新群信息；最近有蓝图失败时，顶上会提示是哪张蓝图、哪一步。

### 蓝图

<div class="shot">
  <img class="light-only" alt="蓝图页：左边是文件夹树，主蓝图和反垃圾、欢迎两个文件夹里的子蓝图；顶上是工作区状态和谁正在编辑；右边是主蓝图的编辑器" src="../images/tour/blueprints-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="蓝图页：左边是文件夹树，主蓝图和反垃圾、欢迎两个文件夹里的子蓝图；顶上是工作区状态和谁正在编辑；右边是主蓝图的编辑器" src="../images/tour/blueprints-dark.webp" width="1440" height="900" loading="lazy">
</div>

每个群有一张主蓝图和任意张子蓝图。群里所有事件都从主蓝图进来；子蓝图像一个方法，只有被主蓝图调用时才执行。蓝图页左边是文件夹树：最上面是主蓝图，下面是子蓝图，标着未提交、有结构错误、调试中、未被主蓝图调用；右边是打开的那张蓝图的编辑器。顶上一行是工作区的状态：有几张蓝图没提交、工作区从哪次提交开始，可以丢弃改动或打开提交历史。

主蓝图可以整张停用：在蓝图设置里打开主蓝图停用后，本群的事件都不处理，页面顶上一直提示，直到取消停用。停用立即生效，不进提交。

群主和群管理员都能改蓝图，包括发送消息、私聊管理员的文案，改了提交后马上生效，不需要群主再确认。管理蓝图的权限没有开关：群主不想让某人改蓝图，只能不把他设为群管理员。

### 蓝图编辑器

<div class="shot">
  <img class="light-only" alt="蓝图编辑器：左边是节点面板，画布上是主蓝图里审入群申请的那一段" src="../images/tour/editor-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="蓝图编辑器：左边是节点面板，画布上是主蓝图里审入群申请的那一段" src="../images/tour/editor-dark.webp" width="1440" height="900" loading="lazy">
</div>

左边是节点面板，点击或拖到画布上就添加一个节点。图上只有执行线，管先后顺序；节点要读消息、参与者时，在它的引用输入框里填 `evt.sender`、`evt.reply_message` 这样的引用路径，要读决策节点的答案时，在条件表达式里写蓝图引用名。顶上有蓝图设置、临时执行日志、试跑和提交。图里是主蓝图审入群申请的那一段：先让决策节点看一眼入群申请，再由条件节点决定直接批准，还是私聊管理员请他们看看。每种节点能做什么见[节点](../reference/nodes)。

主蓝图会收到群里的每一个事件：群管理员和 bot 发的消息、每一次编辑都会进来。消息源后面先放一个快捷条件，勾上「不是群管理员发的」「不是 bot」「没编辑过」这些项，再接决策节点，免得每条消息都花一次 LLM 调用；不然开着调试模式时，临时执行日志也很快就被冲掉。消息源后面不经过任何判断就到决策节点时，编辑器会给一条提示。

平台自带两个宏节点：分流节点把一串「如果……否则如果……否则」装在一个节点里，快捷条件把常用的判断做成勾选项。

### 子蓝图和文件夹

在文件夹树上新建一张子蓝图，它有一个开始节点：选它接哪种事件种类，声明普通输入（名字、类型、必填或可选、默认值），开材料增强。子蓝图里用 `input.名字` 读普通输入，用 `evt` 读这次事件。

从节点面板把「子蓝图引用」拖进主蓝图，点开它，在右边的检查器里选调用哪张子蓝图（按文件夹分组）。子蓝图引用按子蓝图的普通输入长出输入框，只能接同一种事件的执行线。子蓝图走完（没接线的执行输出）就回到主蓝图，接着走子蓝图引用的执行输出；走到停止节点时，这个子蓝图引用后面的都不再执行；子蓝图里失败时走「失败」输出。子蓝图不能再调用别的子蓝图。

子蓝图引用上有直通开关：打开后执行线直接穿过，子蓝图里什么都不执行，执行链里标「已直通」。直通立即生效，不进提交。

子蓝图可以放进文件夹整理。文件夹只有一层，没有顺序和开关，不影响执行；删掉文件夹时，里面的子蓝图移到「不放文件夹」。

### 提交和合并

改动先存在这个浏览器的工作区里，每张蓝图都记着它基于哪次提交；关掉页面再打开还在，换一个浏览器就看不到。编辑器停下来 800 毫秒后会把工作区发去检查，结构错误标在节点和连线上。点「提交」，写一句可选的提交说明，改过的蓝图一起作为一次提交发上去，本群的事件马上按它处理。

别人在你之后先提交了：两边改的不是同一处时，提交时自动合在一起，生成一个合并提交。两边把同一处改成了不同的样子，就是冲突：这次没有提交，工作区换到别人最新的提交上，能合的已经合进来，冲突处在画布、检查器和冲突面板上标出，写着原来的、他的和我的。每一处冲突，要么直接改掉那一项，要么点「已处理」保留现在的样子；都处理完、检查也通过后再提交。合并时如果你新加的节点和别人的撞了 ID、蓝图引用名或子蓝图名，会自动换一个，冲突面板里列出改了哪些。

### 正在编辑

别人开着这个群的蓝图时，页面顶上和文件夹树上显示谁在编辑哪几张、有没有没提交的改动。别人刚提交了你也在改的蓝图，会马上提醒你。这只是提示，不加锁，两个人可以同时改同一张，提交时按上面的规则合并。

### 检查器

<div class="shot-pair">
  <div class="shot">
    <img class="light-only" alt="决策节点的检查器：材料、LLM上游、模型预设、发给LLM上游的材料和两个问题" src="../images/tour/node-decision-light.webp" width="440" height="869" loading="lazy">
    <img class="dark-only" alt="决策节点的检查器：材料、LLM上游、模型预设、发给LLM上游的材料和两个问题" src="../images/tour/node-decision-dark.webp" width="440" height="869" loading="lazy">
  </div>
  <div class="shot">
    <img class="light-only" alt="条件节点的检查器：一行条件表达式 d2.human.prob < 0.8" src="../images/tour/node-condition-light.webp" width="440" height="869" loading="lazy">
    <img class="dark-only" alt="条件节点的检查器：一行条件表达式 d2.human.prob < 0.8" src="../images/tour/node-condition-dark.webp" width="440" height="869" loading="lazy">
  </div>
</div>

点一个节点，右边的检查器里改它的配置。左图是决策节点：选LLM上游和模型预设，勾上要发给LLM上游的材料，再写问题，可以是是 / 否题，也可以是选项题。右图是条件节点：写一行条件表达式。能写什么见[条件表达式](../reference/expressions)。

<div class="shot">
  <img class="light-only" alt="条件表达式输入框：打出 d2.reason. 后列出 answer、confidence、prob、probs 和它们的类型" src="../images/tour/node-condition-complete-light.webp" width="440" height="151" loading="lazy">
  <img class="dark-only" alt="条件表达式输入框：打出 d2.reason. 后列出 answer、confidence、prob、probs 和它们的类型" src="../images/tour/node-condition-complete-dark.webp" width="440" height="151" loading="lazy">
</div>

写条件表达式时，打出蓝图引用名和一个点，输入框会列出这里能读的字段和它们的类型。比如 d2 是决策节点，reason 是它的一个选项题，打出 d2.reason. 就会列出 answer、confidence、prob 和 probs。

### 试跑

<div class="shot">
  <img class="light-only" alt="试跑窗口：在子蓝图广告检测上单独试跑，先填普通输入，再从普通消息的执行记录里挑一条样例" src="../images/tour/dry-run-pick-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="试跑窗口：在子蓝图广告检测上单独试跑，先填普通输入，再从普通消息的执行记录里挑一条样例" src="../images/tour/dry-run-pick-dark.webp" width="1440" height="900" loading="lazy">
</div>

<div class="shot">
  <img class="light-only" alt="试跑结果：主蓝图跑一条入群申请，私聊管理员标着没有真做" src="../images/tour/dry-run-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="试跑结果：主蓝图跑一条入群申请，私聊管理员标着没有真做" src="../images/tour/dry-run-dark.webp" width="1440" height="900" loading="lazy">
</div>

试跑拿一条执行记录、临时执行日志或者手填的样例，对工作区里还没提交的图跑一遍：在主蓝图上试跑整条路，在子蓝图上单独试跑时要自己填普通输入。决策节点会真的调用LLM上游，处理节点不真做，只显示会做什么，结果也不存。跑完画布上标出走过的节点，右边是每一步的输入和输出；处理节点标着「没有真做」，下面写着它本来会做什么，比如会私聊哪几位管理员、发什么话。

### 提交历史

<div class="shot">
  <img class="light-only" alt="提交历史：#41 是最新提交，更早的提交可以看改了什么或回到这里，其中有回到某次、合并和导入生成的提交" src="../images/tour/versions-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="提交历史：#41 是最新提交，更早的提交可以看改了什么或回到这里，其中有回到某次、合并和导入生成的提交" src="../images/tour/versions-dark.webp" width="1440" height="900" loading="lazy">
</div>

每次提交是整套蓝图的一个状态：主蓝图、每张子蓝图各是哪一版，加上文件夹。提交历史按时间列出每次提交，带提交人、提交说明和这次改了什么；执行记录上也标着当时跑的是哪次提交。点一个旧提交的「回到这里」，会用它的内容生成一个新提交，历史不改写。

群主可以清理旧提交：删掉被取代超过 7 天、又没有执行记录指着的提交，以及只有它们用到的蓝图版本。最新的提交一直保留。

### 导出和导入

<div class="shot">
  <img class="light-only" alt="导入蓝图：bundle 文件里有广告检测和入群欢迎词两张子蓝图，选放进哪个文件夹" src="../images/tour/import-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="导入蓝图：bundle 文件里有广告检测和入群欢迎词两张子蓝图，选放进哪个文件夹" src="../images/tour/import-dark.webp" width="1440" height="900" loading="lazy">
</div>

蓝图导出成一个 bundle 文件，拿到别的群导入。有三种：勾选几张子蓝图导出；在主蓝图上框选一组节点，导出成主蓝图片段，连带它调用到的子蓝图；整群导出主蓝图、所有子蓝图和文件夹。导出的是工作区基于的那次提交，没提交过的不导出。和群绑定的配置（选的LLM上游、私聊的指定收件人、指定要 @ 的人）不导出；导出时可以给所有 KV 节点的键加同一个前缀，免得和对方群KV库里已有的键撞上。

导入的内容只进工作区，提交后才生效。导入时可以勾选只导入文件里的某几张子蓝图，被选中的子蓝图或片段调用到的会自动一起导入；带主蓝图片段的文件也可以不要片段、只要子蓝图。导入时给决策节点选本群的LLM上游和模型；同名的子蓝图名字后面加「(2)」；同一个文件以前导入过时，选「替换」（只换那几张子蓝图的图）或「另存一份」。带主蓝图片段的 bundle 导入后进入导入模式：在主蓝图画布上点一下放下片段，片段内部的线已经连好，入口和出口的执行线自己接上。整群导出的文件可以选「替换整群」：替换主蓝图和文件夹、删掉工作区里现有的子蓝图，要再确认一次；也可以选「只导入选中的子蓝图」，主蓝图和文件夹不动。

## 群主或群管理员：看效果

### 执行记录

<div class="shot">
  <img class="light-only" alt="执行记录列表：按事件种类、标签、时间和子蓝图筛选" src="../images/tour/records-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="执行记录列表：按事件种类、标签、时间和子蓝图筛选" src="../images/tour/records-dark.webp" width="1440" height="900" loading="lazy">
</div>

执行过记录节点的执行都留在这里，带当时的执行链和节点图。可以按事件种类、标签和时间筛选，也可以只看经过某张子蓝图的执行，还可以导出或删除。

### 执行记录详情

<div class="shot">
  <img class="light-only" alt="执行记录 #1003：事件快照、节点图、每一步的结果和取过的资料" src="../images/tour/record-detail-light.webp" width="1440" height="1674" loading="lazy">
  <img class="dark-only" alt="执行记录 #1003：事件快照、节点图、每一步的结果和取过的资料" src="../images/tour/record-detail-dark.webp" width="1440" height="1674" loading="lazy">
</div>

一条执行记录里能看到当时的事件快照、材料增强开了哪几项、取过哪些资料；节点图上标着执行顺序，右边是每一步，调用的子蓝图里的步骤嵌在子蓝图引用下：决策节点每个问题的答案和概率，条件节点读到的值、走了「是」还是「否」，私聊管理员发出的文字和每个收件人。判错了就能找到是哪一步出的问题。

### 动作日志

<div class="shot">
  <img class="light-only" alt="动作日志：删除消息、禁言、踢出、封禁，每条带来源、执行的 Bot、对象和结果" src="../images/tour/action-logs-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="动作日志：删除消息、禁言、踢出、封禁，每条带来源、执行的 Bot、对象和结果" src="../images/tour/action-logs-dark.webp" width="1440" height="900" loading="lazy">
</div>

Bot 对 Telegram 做的每一次动作和结果：删除消息、禁言、踢出、封禁……每条带来源的蓝图和节点、执行的 Bot 和对象。不管蓝图有没有接记录节点，都会留动作日志。

### 群KV库

<div class="shot">
  <img class="light-only" alt="群KV库：按键名前缀分组，带类型、占几项和剩余时间" src="../images/tour/kv-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="群KV库：按键名前缀分组，带类型、占几项和剩余时间" src="../images/tour/kv-dark.webp" width="1440" height="900" loading="lazy">
</div>

本群所有蓝图共用的键值数据，读 KV、写 KV 节点读写的就是这里。可以按键名的开头查，看每个键的类型、占几项和剩余时间，也能手动新建键、删除或清空。用法见[群KV库命令](../reference/kv)。

## 群主或群管理员：群自己的资源

### 群LLM上游页

<div class="shot">
  <img class="light-only" alt="群LLM上游页：上面是平台LLM上游，下面是两个群自带LLM上游" src="../images/tour/group-llm-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="群LLM上游页：上面是平台LLM上游，下面是两个群自带LLM上游" src="../images/tour/group-llm-dark.webp" width="1440" height="900" loading="lazy">
</div>

上面是本群能用的平台LLM上游，花的是平台额度；下面是群自带LLM上游（BYOK）：基于 Root 建的LLM上游模板，填上本群自己的密钥，花的是本群自己的额度。可以测试连接、覆盖密钥，每个群自带LLM上游单独开关允许图片。

### 用量

<div class="shot">
  <img class="light-only" alt="群用量：按天列出每个LLM上游的请求数、成功数、失败率和 token" src="../images/tour/group-usage-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="群用量：按天列出每个LLM上游的请求数、成功数、失败率和 token" src="../images/tour/group-usage-dark.webp" width="1440" height="900" loading="lazy">
</div>

按天列出本群在每个LLM上游上的请求数、成功数、失败率和 token 用量，试跑用掉的单独标出来。

### 群服务 Bot

<div class="shot">
  <img class="light-only" alt="选择群服务 Bot：本实例 Bot、一个可用的用户 Bot，和两个不能用的" src="../images/tour/service-bot-light.webp" width="1188" height="445" loading="lazy">
  <img class="dark-only" alt="选择群服务 Bot：本实例 Bot、一个可用的用户 Bot，和两个不能用的" src="../images/tour/service-bot-dark.webp" width="1188" height="445" loading="lazy">
</div>

选由哪个 Bot 替本群执行蓝图：本实例 Bot，或者有人登记的用户 Bot。主 Bot 负责登记群、刷新群信息和网页登录，不一定是执行蓝图的那个。不能选的会写明原因，比如登记人未允许、token 失效。

### 群设置

<div class="shot">
  <img class="light-only" alt="群设置：自动删除服务消息的开关、频道身份的禁言改为封禁、允许群管理员导出执行记录" src="../images/tour/group-settings-light.webp" width="1188" height="315" loading="lazy">
  <img class="dark-only" alt="群设置：自动删除服务消息的开关、频道身份的禁言改为封禁、允许群管理员导出执行记录" src="../images/tour/group-settings-dark.webp" width="1188" height="315" loading="lazy">
</div>

自动删除服务消息：打开后，Bot 收到入群提示、置顶提示这类服务消息就直接删掉，不经过蓝图。另外还有「频道身份的禁言改为封禁」和「允许群管理员导出执行记录」两个开关。

## Root

这一部分只有 Root 能看到。

### 全部群

<div class="shot">
  <img class="light-only" alt="全部群：每个群的在群状态、群服务 Bot、数量上限、群KV库已用和拉入者" src="../images/tour/root-groups-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="全部群：每个群的在群状态、群服务 Bot、数量上限、群KV库已用和拉入者" src="../images/tour/root-groups-dark.webp" width="1440" height="900" loading="lazy">
</div>

Bot 进过的所有群，可以按主 Bot 在群状态和群服务状态筛选，看每个群的蓝图和群自带LLM上游用了多少、群KV库用了多少，给单个群调整上限。

### 准入设置

<div class="shot">
  <img class="light-only" alt="准入设置：实例准入模式、Bot加群白名单和准入待批准列表" src="../images/tour/root-access-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="准入设置：实例准入模式、Bot加群白名单和准入待批准列表" src="../images/tour/root-access-dark.webp" width="1440" height="900" loading="lazy">
</div>

切换实例准入模式：开放模式下任何群都能把主 Bot 拉进群；白名单模式下只有Bot加群白名单里的群能用，Root 可以先填好群 ID。白名单模式下 Bot 被拉进别的群，会先退出，再记一条 Bot准入申请进准入待批准列表，Root 批准或拒绝；批准后要重新把 Bot 拉进群。

### 按群设材料增强

<div class="shot">
  <img class="light-only" alt="群首页里只有 Root 看得到的「材料增强与图片存储」：每一项跟随默认值、允许或不允许" src="../images/tour/group-grants-light.webp" width="1188" height="719" loading="lazy">
  <img class="dark-only" alt="群首页里只有 Root 看得到的「材料增强与图片存储」：每一项跟随默认值、允许或不允许" src="../images/tour/group-grants-dark.webp" width="1188" height="719" loading="lazy">
</div>

Root 打开一个群的群首页，会多看到几块：材料增强与图片存储、查询预算、能不能用本实例 Bot、平台LLM上游额度、保留期限的例外和群KV库的上限。每一项可以跟随默认值，也可以给这个群单独设。

### 平台LLM上游

<div class="shot">
  <img class="light-only" alt="Root 的 LLM上游页：平台LLM上游、LLM上游模板和群 BYOK 上游设置" src="../images/tour/root-llm-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="Root 的 LLM上游页：平台LLM上游、LLM上游模板和群 BYOK 上游设置" src="../images/tour/root-llm-dark.webp" width="1440" height="900" loading="lazy">
</div>

建平台LLM上游：填好 base URL、平台密钥和模型预设，所有群直接用。建LLM上游模板：只有名称、协议和 base URL，群在模板上填自己的密钥。下面的群 BYOK 上游设置管每个群最多建几个群自带LLM上游、允许群自填 base URL，以及 BYOK 代理。

### 用量

<div class="shot">
  <img class="light-only" alt="全实例用量：按群和LLM上游筛选" src="../images/tour/root-usage-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="全实例用量：按群和LLM上游筛选" src="../images/tour/root-usage-dark.webp" width="1440" height="900" loading="lazy">
</div>

各个群在各个LLM上游上发了多少请求、用了多少 token，可以按群和LLM上游筛选。

### 用户 Bot

<div class="shot">
  <img class="light-only" alt="用户 Bot：两个登记的 Bot，带登记人、服务的群和状态" src="../images/tour/root-bots-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="用户 Bot：两个登记的 Bot，带登记人、服务的群和状态" src="../images/tour/root-bots-dark.webp" width="1440" height="900" loading="lazy">
</div>

所有人登记到本实例的用户 Bot，能看到登记人、服务的群、状态和最后收到更新的时间。可以停用单个 Bot，也可以按登记人禁止、调数量上限。

### 系统设置

<div class="shot">
  <img class="light-only" alt="系统设置：蓝图默认限制、材料增强与图片存储" src="../images/tour/root-settings-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="系统设置：蓝图默认限制、材料增强与图片存储" src="../images/tour/root-settings-dark.webp" width="1440" height="900" loading="lazy">
</div>

整个实例的默认值和维护操作：蓝图默认限制、材料增强与图片存储、保留期限、执行记录导出、群KV库、用户 Bot、清理所有群的旧提交和资料缓存。部署时的配置项见[配置项](../deploy/config)。

## 每个用户都有的

### 我的 Bot

<div class="shot">
  <img class="light-only" alt="我的 Bot：添加 Bot 的三步，和两个已登记的 Bot" src="../images/tour/my-bots-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="我的 Bot：添加 Bot 的三步，和两个已登记的 Bot" src="../images/tour/my-bots-dark.webp" width="1440" height="900" loading="lazy">
</div>

把你在 BotFather 建的 Bot 登记到这里：打开主 Bot 的私聊，把 BotFather 发给你的 token 消息转发过去就行。登记好的 Bot，群主或群管理员可以选为群服务 Bot，替群执行蓝图。

### 用户设备

<div class="shot">
  <img class="light-only" alt="用户设备：三台已登录的浏览器，当前用户设备排在第一" src="../images/tour/devices-light.webp" width="1440" height="900" loading="lazy">
  <img class="dark-only" alt="用户设备：三台已登录的浏览器，当前用户设备排在第一" src="../images/tour/devices-dark.webp" width="1440" height="900" loading="lazy">
</div>

看自己在哪些浏览器上登录着，退出不再用的用户设备，或者一次全部退出。30 天没用过的会话会自动过期。
