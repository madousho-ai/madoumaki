// 条件表达式字段、KV 结果字段和限额的说明。字段和限额的列表来自 data.json（由代码生成），这里只补说明；
// 代码里加了新的而这里没写，构建会失败。
export const fieldDesc: Record<string, Record<string, string>> = {
  participant: {
    id: 'Telegram 用户 ID。试跑时手填的人没有真实 ID，读到的是 0。',
    name: '显示的名字。',
    username: '用户名，不带 @；没有用户名时是空字符串。',
    is_bot: '是不是 Bot。',
    is_premium: '是不是 Telegram Premium 用户。',
    is_channel: '是不是以频道身份发言。',
    is_admin: '是不是这个群的群主或群管理员。',
    bio: '个人简介；没有时是空字符串。',
    personal_channel: '挂在个人资料上的个人频道。表达式或文案模板读到它才去查；没挂个人频道时是空，要先和 nil 比较。',
  },
  personal_channel: {
    id: '频道 ID。',
    title: '频道名称。',
    username: '频道用户名，不带 @。',
    subscribers: '订阅人数。',
    description: '频道简介。',
  },
  message: {
    id: '消息 ID。',
    text: '消息正文；没有正文时是图片或文件的说明文字。',
    date: '发送时间，Unix 秒数。',
    link: '这条消息的链接。',
    is_forward: '是不是转发来的。',
    is_automatic_forward: '是不是关联频道的帖子自动转发进讨论群的那一条。',
    is_edited: '是不是编辑过的消息。',
    has_media: '是否带图片、视频、文件等媒体。',
    links: '正文和按钮里出现的链接。',
    mentions: '正文里出现的 @用户名。',
  },
  member_join: {
    method: '入群方式。',
    invite_link_name: '用的邀请链接的名字；不是通过邀请链接进来的，或链接没有名字时是空字符串。',
    added_by_admin: '是不是被群主或群管理员拉进来的（按已同步的群管理名单判断）。',
  },
  join_request: {
    bio: '申请人在申请里带的简介。',
    invite_link_name: '申请用的邀请链接的名字；没有时是空字符串。',
  },
}

export const kvFieldDesc: Record<string, string> = {
  exists: '键（或哈希字段）在不在。',
  value: '读到的值，或命令的结果。',
  number: '读到的值是十进制数时是这个数，否则为空。',
  bool: '读到的值是 true、false、1 或 0 时是对应的布尔值，否则为空。',
  ok: '这次设置有没有生效；带 NX 或 XX 条件而条件不满足时为 false。',
  full: '群KV库已满、这次写不进去时为 true。',
}

export const decisionFieldDesc: Record<string, string> = {
  answer: '模型给的答案。',
  prob: '模型选这个答案的概率。',
  probs: '每个选项各自的概率。',
  confidence: '模型给出的置信度。',
}

// data.json 的 other_limits：每个键都要在这里，参考页按键取值。
export const otherLimitDesc: Record<string, string> = {
  sub_blueprints_default: '每群子蓝图数量的默认上限',
  sub_blueprints_min: 'Root 能设的子蓝图上限最小值',
  sub_blueprints_max: 'Root 能设的子蓝图上限最大值',
  folders: '每群文件夹数量上限',
  workspace_bytes: '一次检查或提交的请求体最大字节数',
  check_rate: '每人每群在检查频率窗口内最多检查几次',
  check_rate_window: '检查频率窗口（秒）',
  traces_per_blueprint: '每张蓝图最多留几条临时执行日志',
  trace_ttl: '临时执行日志过期时间（秒）',
  commit_keep: '被取代的提交至少保留多久（秒）',
}

export const limitDesc: Record<string, [string, string]> = {
  nodes: ['一张蓝图（主蓝图或子蓝图）最多几个节点', '个'],
  switch_branches: ['一个分流节点最多几个分支（不算「否则」）', '个'],
  folder_name: ['文件夹名最长', '个字符'],
  name: ['蓝图名称、节点名称、问题 ID、选项名最长', '个字符'],
  description: ['蓝图简介最长', '个字符'],
  node_description: ['节点简介最长', '个字符'],
  ref: ['蓝图引用名最长', '个字符'],
  questions: ['一个决策节点最多几个问题', '个'],
  options: ['一道选择题最多几个选项', '个'],
  instructions: ['问题说明最长', '个字符'],
  label: ['标签最长', '个字符'],
  labels_per_node: ['一个添加标签节点最多几个标签', '个'],
  labels_per_record: ['一条执行记录最多几个标签', '个'],
  expr: ['条件表达式最长', '个字符'],
  template: ['文案模板最长', '个字符'],
  mentions: ['发送消息时最多 @ 几个指定的人', '个'],
  dm_recipients: ['私聊管理员最多发给几个人', '个'],
  delete_after: ['发出的消息最多多久后自动删除', '秒'],
  mute_seconds: ['禁言最长（0 是永久）', '秒'],
  kv_max_wait_min: ['读 KV、写 KV 的「最长等待」最少设', '秒'],
  kv_max_wait_max: ['读 KV、写 KV 的「最长等待」最多设', '秒'],
}

// 发给LLM上游的材料里各对象的字段说明。对象和字段的列表来自 data.json 的 material.structs（从 internal/material 的类型反射出来）。
const refLinks = '这段文字里出现的 @用户名、t.me 链接，以及各自指向的资料。要开「提及与链接的资料」。'

export const materialDesc: Record<string, Record<string, string>> = {
  participant: {
    name: '显示的名字。以频道身份发言时是频道名称。',
    name_links: '名字里出现的 @用户名、t.me 链接，以及各自指向的资料。要开「提及与链接的资料」。',
    username: '用户名，不带 @。没有用户名时是 null。',
    is_bot: '是不是 Bot。以频道身份发言时是 null。',
    is_premium: '是不是 Telegram Premium 用户。以频道身份发言时是 null。',
    bio: '个人简介。查不到时省略。入群申请里的人，这里是申请时带的简介。',
    description: '以频道身份发言时，频道的简介。',
    links: '简介里出现的 @用户名、t.me 链接，以及各自指向的资料。要开「提及与链接的资料」。',
    avatar: '头像的图片引用名，头像本身作为图片随请求发出。只有发送者有，要开「图片」，LLM上游也要允许图片。',
    personal_channel: '挂在资料上的个人频道。要开「个人频道」；开了但没挂个人频道时是 null。',
    emoji_status_pack: 'Premium 用户的表情状态所在的表情包。要开「提及与链接的资料」。',
  },
  reply: {
    sender: '被回复的人，字段同上面的参与者，但只有名字、用户名和身份，没有简介、链接和图片。',
    message: '被回复的消息，分段和 message 相同，但不带任何材料增强的内容。',
    quote: '回复时引用的那一段文字。没有引用时省略。',
  },
  segment: {
    type: '这一段是什么，见下面的分段种类。',
    text: '这一段的文字。',
    url: 'link 段的链接地址。',
    source: '值为 `"caption"` 时，这段文字来自图片、视频或文件的说明文字。正文里的段省略这一项。',
    media: 'media 段里的媒体，一条消息一般只有一个。',
    buttons: 'buttons 段里的按钮。文字和链接都相同的按钮合成一个。',
    links: 'buttons 段里按钮链接的编号表，按钮的 `link` 写的是这里的编号。同一个链接只出现一次。',
    via_bot: 'source 段：通过哪个 inline bot 发出，形如 `名字 (@用户名)`。',
    forwarded_from: 'source 段：从哪里转发来，形如 `名字 (@用户名)`。',
    profile: 'mention、link 段指向的账号、群或频道的资料。要开「提及与链接的资料」；查不到时是 null。',
    profiles: 'buttons 段：按链接编号列出 t.me 链接指向的资料。要开「提及与链接的资料」。',
    via_bot_links: refLinks,
    forwarded_from_links: refLinks,
    text_links: refLinks,
    packs: 'emoji_packs 段：消息里用到的贴纸包和自定义表情包。要开「提及与链接的资料」。',
  },
  media: {
    type: '媒体种类，如 `photo`、`video`、`animation`、`document`、`sticker`、`voice`、`poll`、`contact`。',
    file_name: '文件名。',
    file_name_links: refLinks,
    title: '音频或地点的标题。',
    title_links: refLinks,
    performer: '音频的表演者。',
    performer_links: refLinks,
    mime_type: '文件的 MIME 类型。',
    emoji: '贴纸对应的 emoji。',
    set_name: '贴纸所在贴纸包的短名。',
    set_title: '贴纸包的名称。要开「提及与链接的资料」，查不到时省略。',
    set_title_links: refLinks,
    duration: '时长，单位秒。',
    question: '投票的问题。',
    name: '联系人的名字。',
    name_links: refLinks,
    user_id: '联系人的 Telegram 用户 ID。',
    phone_number: '联系人的电话号码。',
    image: '图片的引用名。要开「图片」。',
    image_source: '值为 `"thumbnail"` 时，发出的是缩略图，不是原图。',
    frames: '动图、视频和动态贴纸发首帧和末帧两张图，按顺序列在这里。',
  },
  frame: {
    position: '`"first"` 是首帧，`"last"` 是末帧。',
    image: '这一帧的图片引用名。',
  },
  button: {
    text: '按钮上的文字。',
    link: '按钮链接的编号，对应同一段的 `links`。没有链接的按钮省略。',
    count: '一模一样的按钮有几个。',
    text_links: refLinks,
  },
  profile: {
    kind: '`"user"`、`"bot"`、`"group"` 或 `"channel"`。',
    name: '名字或标题。',
    bio: '用户和 Bot 的简介。',
    description: '群和频道的简介。',
    audience: 't.me 公开页上写的人数，原样照抄，如 `"1 280 subscribers"`。要开「t.me 公开页」。',
    links: '简介里出现的 @用户名、t.me 链接和它们的资料。只展开这一层，里面的资料不再带 `links`。',
  },
  link: {
    text: '出现在文字里的原样写法，如 `@name` 或 `t.me/name`。',
    profile: '它指向的资料。查不到时是 null。',
  },
  channel: {
    title: '频道名称。',
    title_links: refLinks,
    username: '频道用户名，不带 @。',
    subscribers: '订阅人数。',
    description: '频道简介。',
    description_links: refLinks,
    latest_post: '最新的一条帖子。没有时是 null。',
    avatar: '频道头像的图片引用名。要开「图片」。',
  },
  channel_post: {
    date: '发帖时间，UTC，RFC 3339 格式。',
    text: '帖子正文。',
    text_links: refLinks,
    image: '帖子配图的图片引用名。要开「图片」。',
  },
  pack: {
    set_name: '贴纸包或表情包的短名。',
    set_title: '包的名称。查不到时省略。',
    set_title_links: refLinks,
  },
  join: {
    method: '入群方式：`"self"` 自己进群，`"invite_link"` 用邀请链接，`"added"` 被人拉进来，`"join_request"` 申请被批准。',
    invite_link_name: '用的邀请链接的名字。没有时省略。',
    added_by: '拉人进群的人。只有 `method` 是 `"added"` 时才有。',
  },
  added_by: {
    name: '拉人的人的名字。',
    username: '拉人的人的用户名，不带 @。没有时是 null。',
  },
  join_request: {
    invite_link_name: '申请用的邀请链接的名字。没有时省略。',
  },
}

export const segmentDesc: Record<string, string> = {
  text: '普通文字。',
  mention: '@用户名，或者点名到某个人。',
  link: '链接，包括文字链接。',
  media: '图片、视频、文件、贴纸、投票等媒体。',
  buttons: '消息下方的按钮。',
  source: '消息的来源：通过哪个 inline bot 发出，或从哪里转发来。两样都没有时没有这一段。',
  emoji_packs: '消息里用到的贴纸包和自定义表情包。',
}

// 材料对象在参考页上的标题，顺序就是页面上的顺序。
export const materialTitle: Record<string, string> = {
  participant: '参与者',
  reply: '被回复的消息',
  segment: '消息分段',
  media: '媒体',
  frame: '帧',
  button: '按钮',
  profile: '资料',
  link: '链接',
  channel: '个人频道',
  channel_post: '频道帖子',
  pack: '表情包',
  join: '入群方式',
  added_by: '拉人的人',
  join_request: '入群申请',
}
