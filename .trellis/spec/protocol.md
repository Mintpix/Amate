# Amated 协议规范

> 状态：M1–M4-B 契约。实现位于 `internal/protocol`（共享、无构建标签、
> 仅标准库）和 `internal/daemon` / `cmd/amated`
> （`//go:build !android && !ios`，仅宿主）。被 `main.go` 导入的
> 客户端包绝不能依赖 `internal/daemon`。

## 传输

局域网直连 HTTP/1.1 JSON API + 服务器发送事件（SSE）。设置
`--token` 时，**每个**端点都要求可选 Bearer 令牌认证，包括
`/healthz`（M0 契约：仅 GET，无令牌 401，其他方法 405）。`?token=`
仅在 SSE 流路由上被接受——`/api/v1/sessions/{id}/stream`、
`/api/v1/sessions/{id}/pty/stream` 和
`/api/v1/terminals/{id}/stream`——且仅限 GET 请求，要求严格的非空
单段 ID，不能是 `.` 或 `..`（编码斜杠、空/多余段、尾斜杠和点路径
永不匹配）。所有其他路由以 401 拒绝 `?token=`。

当 `--token` 为空时，认证完全禁用：任何能访问守护进程端口的客户端
都可以生成宿主 shell PTY、执行 Git 写操作（暂存/提交/丢弃）并读取
工作区文件。空令牌守护进程只应部署在回环或可信局域网；任何不可信
网络都应设置 `--token`。所有 JSON 字段为 `snake_case`。服务器设置
`ReadHeaderTimeout: 3s`（已接受但静默的连接会在 5s 关闭宽限期内被
回收；`Close()` 作为回退强制关闭）和 `IdleTimeout: 30s`。`--addr`
先绑定，`DaemonURL`（向代理环境通告）由绑定的 `ln.Addr()` 构建——
`:0` 和通配绑定映射为 `127.0.0.1:<port>`。

## 统一事件模型

每个会话都有持久的仅追加事件流，以 JSONL 持久化在
`<dataDir>/sessions/<id>/events.jsonl`（模式 `0600`，与 `meta.json`
和简报相同——代理状态包含秘密，绝不能全局可读）。`Event.seq` 是
Store 在追加时分配的每会话单调序列——仅在该行落盘后提交，因此失败
的写入绝不消耗 seq——Store 在重启后从文件本身恢复它。

| 事件 `type` | 使用的负载字段 | 含义 |
| --- | --- | --- |
| `session.created` | — | 会话已注册 |
| `status.changed` | `status`、`detail` | 状态值（见下） |
| `user.message` | `text` | 用户提示进入会话 |
| `text.delta`/`text.done` | `delta` / `text` | 助手文本流式 / 权威块 |
| `thinking.delta`/`thinking.done` | `delta` / `thinking` | 推理流式 / 权威块 |
| `tool.start`/`tool.update`/`tool.end` | 工具调用字段 | 工具生命周期 |
| `approval.requested` | `approval`（`ApprovalRequest`） | 代理阻塞在人类决定上 |
| `approval.resolved` | `decision`（`ApprovalDecision`） | 决定已回传给代理 |
| `queue.changed` | `queue`（`QueueState`） | 会话有序队列快照变化（入队/编辑/删除/暂停/派发） |
| `pty.snapshot` | `text` | 最近原始终端文本（PTY 会话） |
| `turn.done`/`turn.error` | `detail` | 代理轮次完成 / 失败 |

`status` 取值：`idle`、`running`、`needs_you`、`done`、`error`、
`stopped`。`tool.*` 字段：`tool_call_id`、`tool_name`、`tool_args`、
`tool_result`、`is_error`。

`SessionStatus` 落定集合：`done`、`needs_you`、`error`、`stopped`。
当 `turn.done`/`turn.error` 被持久化时，管理器也会把会话标记为
`done`/`error`（在适配器自己的 `status.changed` 之前），因此
`POST /wait` 在终端轮次事件后绝不会观察到 `running`。
`status.changed` 事件在其他情况下按原样记录——第二次代理轮次合法地
再次从 `done → running` 转换。过期恢复保护是结构性的：Pi 仅在
JSONL 尾随器读到真实 user message 后发出 `running`，agy 在 `Stop continue`
后发出；`approval.resolved` 上的 `needs_you → running` 恢复由管理器拥有
（仅当 `needs_you` 会话的最后一个待审批清除时触发），适配器在解决
时绝不重新发出。为已 `stopped`/已删除会话到达的 `status.changed`
仍被拒绝——记录已不存在。

- **默认工作目录**：`CreateSession`、`TerminalHub.Create` 与目录浏览
  的空路径解析共享默认工作目录 helper；优先使用经验证的
  `os.UserHomeDir()`，不可用时返回错误，绝不回退到守护进程进程 cwd
  （可能落在 shim 或安装目录）。
- **保留的 Pi RPC 适配器诊断**：内部兼容适配器持续读取 stderr 并保留有限尾部
  （8 KiB），记录解析后的可执行文件与 argv（含 Windows shim 命令）；
  stdout EOF 关闭 `done` 唤醒命令等待者，`Wait` 结果单独在
  `waited` 上；意外退出在 `Wait` 与 stderr 排空后发出
  `status.changed(error)` 与 `turn.error`，detail 包含解析路径、argv、
  退出状态与真实 stderr。生产 Pi 会话由交互 PTY runtime 运行，不使用此 RPC
  适配器。Windows 原生 CI 中的 `pi.cmd`/Node RPC shim 测试只覆盖该兼容实现。

交付模型：每个会话的持久化→记账→保存流水线串行化（`evMu`），
Store 串行化 seq 分配 + 文件追加，因此 `events.jsonl` 顺序始终严格
单调。订阅者不接收负载——每个获得合并唤醒并排空
`ReadEventsSince(lastSeq)`，因此无论消费者速度如何，事件都不会丢失
或重复。`DELETE` 和关闭在唤醒等待者/流之前持久化 `stopped`。

## HTTP API（`/api/v1`）

错误返回 `{"error": "<message>"}` 和适当状态码。

### 核心会话路由

- `GET /healthz`——存活。M0 契约：设置 `--token` 时需要 Bearer；
  仅 GET（否则 405）。
- `GET /api/v1/sessions`——默认只列出运行中的会话；
  `?include_stopped=1` 合并运行时 live 会话与持久化历史条目（live
  条目优先，按 `updated_at`/`created_at` 倒序），供历史列表与通知
  重开停止会话使用；非 live 持久化条目在列表与
  `GET /api/v1/sessions/{id}` 回退中都规范化为 `status: stopped` 并
  清空 `needs_you_reason`（即使最后磁盘快照仍是 `running`）。这是
  只读历史投影：非 lease 持有者（如测试或第二个 Manager）打开同一
  Store 时，读取/启动不得改写磁盘元数据。
- 会话目录 lease 与启动恢复：`ReconcileInterrupted` 的守护进程入口
  （`cmd/amated`、桌面进程内 daemon、detached 后台 daemon）在启动时
  通过永久锁文件 `<dataDir>/daemon.lock` 的 OS 层级独占锁独占目录
  （Unix `flock`，Windows `LockFileEx`，进程退出包括 SIGKILL 自动
  释放；锁文件不写入也不删除，避免 inode 竞争）。`<dataDir>/daemon.lease`
  只保存 pid/时间的元数据，由原子替换维护，正常关闭时在仍持有锁的
  情况下移除；兼容仍使用 `daemon.lease` 的旧守护进程：若其中记录的
  PID 仍存活则拒绝启动。锁路径或 lease 路径为符号链接时 fail closed。
  同进程的第二个 Manager 也无法同时持有；未获得锁的 Manager 记录
  `LeaseError()`，三个生产入口均拒绝启动（不对外提供写入）。
  只有 lease 持有者把磁盘上非 `stopped` 的会话改写为 `stopped`、清空
  `needs_you_reason`、置 `interrupted=true` 并更新时间；若严格读取或
  写入元数据失败则释放 lease 并报告启动错误。关闭流程先拒绝新写入、
  取消在途操作的 context 以唤醒挂起的审批/命令，再等待在途变更与
  runtime broadcast 持久化完成，然后保存 stopped 状态并最后释放 lease；
  入口在 Serve 失败返回时也必须执行清理。这避免重启后的残留 running
  元数据阻塞 worktree 清理，同时防止两个守护进程互相覆盖。
- 客户端完整列表分页：`GET /api/v1/sessions` 默认 50 条、最大
  `limit=200`；`client.ListConversations` 以 200 为页持续翻页直到
  `has_more=false`（不再于固定 offset 截断），按 ID 去重，校验每页
  `total` 与最终行数一致；翻页期间 `total` 变化（并发增删导致偏移移动）或
  出现重复/重叠页时从第一页整轮重试（最多 3 轮），仍不稳定或空
  `has_more` 页则返回错误；响应带 `incomplete=true` 时立即返回错误
  （不重试），因为损坏记录在同一次启动内不会自愈。任何失败都不会
  截断返回列表，因此 UI 刷新失败时保留旧会话、活动对话与草稿，不会
  把缺失行误判为删除。daemon 的 `LoadSessionsChecked` 对损坏或不可读的
  会话记录返回 `incomplete=true`，而不是静默省略。分页排序按
  `updated_at`（零值回退 `created_at`）降序，时间相同时按 ID 降序决胜，
  保证同时间戳跨页顺序稳定。
- `SessionInfo` 持久字段：`interrupted`（上次进程退出/重启打断）、
  `archived`（从默认会话列表隐藏、仍在历史搜索/详情中可见）、
  `native_conversation_id`（agy hook 捕获的原生 conversationId；pi 继续
  使用稳定的 Amate 会话 ID）、`queue`/`queue_paused`/
  `queue_paused_reason`（持久化的有序队列与暂停状态，随重启/重连恢复）。
  队列消息在会话落定（非 running/needs_you）且未暂停时按 FIFO 逐条
  以非 steer 方式派发；派发失败时消息回到队首、队列自动暂停并记录
  错误原因，等待人工恢复。每次队列变更先落盘 `meta.json` 再追加
  `queue.changed`，写入失败时内存与磁盘状态均不变。
- `POST /api/v1/sessions/{id}/resume`——原地恢复已停止会话，支持 pi 与
  已有原生 conversation ID 的 agy。pi 以稳定的会话 ID 启动单一交互式
  PTY 进程（`--session-id <id>`）；agy 以 hook 捕获并持久化的
  conversationId 启动 `--conversation <id>`。恢复保留会话 ID、转录与
  事件 seq，清除 `interrupted` 并取消 `archived`。有保存历史时，pi
  恢复前必须确认原生上下文：在目标 cwd 对应的精确 `--<cwd>--` 目录
  中找到 `_<id>.jsonl`，首行 session header 的 `type/version/id/cwd`
  与目标一致，全部 JSONL 行均可解析，至少包含一条结构有效的
  user/assistant `message`；启动后继续从该 JSONL 尾部跟踪新消息，不调用
  RPC `get_state`/`get_messages`。当保存历史为空（从未产生 user/assistant/
  文本/工具事件）时，允许直接用 `--session-id` 创建或恢复空会话。
  agy 必须存在已记录的 conversation ID；缺失或有历史但原生上下文复核
  失败时返回 409（错误同时包装 `ErrResumeUnsupported` 与
  `ErrNativeContextMissing`），提示用摘要新建会话，避免静默启动空上下文。
  测试专用选项
  `SkipNativeContextCheck` 可绕过该检查。恢复在 Start 必须成功且验证
  通过前保持私有 `starting` 状态，不进入 `GetSession`/`ListSessions`、
  不接受订阅或 prompt；期间 runtime 事件与 conversation ID 先缓冲且
  不写存储。失败会取消并关闭临时 runtime、丢弃缓冲，保持原
  stopped/interrupted/archived 元数据与事件 seq 不变；Start 成功后先
  落盘 `idle` 过渡（取消归档）并应用启动期间捕获的 conversation ID，
  再回放启动期间产生的真实状态/事件（seq 严格递增），最后才发布为
  live，因此迟到 `idle` 不会覆盖真实状态。live 会话幂等返回原 info；
  缺失会话返回 404。每个 runtime sink 绑定到创建它的实例，旧实例的
  迟到事件不能写入已恢复的同 ID 新实例。
- `Store.LoadSession(id)` 校验 `meta.json` 内的 ID 必须等于目录名，
  不匹配视为损坏记录（读取失败并在列表检查中报告 incomplete）。
- 恢复能力边界：pi 依赖稳定会话 ID 与原生 session 文件；agy 依赖 hook
  payload（SessionStart/PreInvocation/PostInvocation/Stop 等）中的
  `conversationId`/`rootConversationId` 经 `AgyConfig.OnConversation`
  持久化，再按 ID 恢复。子对话 hook（`conversationId != rootConversationId`）
  不属于该 Amate 会话，忽略且不能绑定转录；已绑定身份发生漂移时拒绝
  hook（PreToolUse 显式 deny）。从恢复的 `--conversation` 绑定转录时从
  当前文件尾开始，避免把旧转录行再次追加到事件日志。`--continue` 只选
  最近会话，绝不作为按会话恢复。无法确认原生上下文的历史保留为只读记录，
  并可由客户端生成可预览、可编辑、仅预填草稿且不自动发送的摘要新会话。
- `POST /api/v1/sessions/{id}/archive`——body `{"archived":bool}`，
  隐藏/恢复已停止会话（不删除转录）；live 会话返回 409；默认列表与
  搜索隐藏 `archived`，`?include_archived=1` 显式包含。
- `POST /api/v1/sessions`——创建会话（`agent`、`cwd`、`name`、
  `approval_mode`、`worktree_branch`、`base_ref`、`brief_id`、
  `parent_session_id`）。生产 Pi live PTY 的扩展审批由 Pi TUI 在 Terminal
  内处理，不发 Amate `approval.requested`；`approval_mode=manual` 只对
  agy 生效。
- `GET /api/v1/sessions/{id}`——会话元数据。
- `DELETE /api/v1/sessions/{id}`——停止运行时，保留历史
  （`status: stopped`）；不删除 session 目录或转录。
- 生命周期语义：`DELETE` 是停止代理（非永久删除）；`/abort` 只中断
  当前回合；关闭客户端视图只是本地行为；`/archive` 是可逆隐藏。
  当前 API 不提供永久删除对话转录的端点。
- `POST /api/v1/sessions/{id}/prompt`——用户文本消息。Pi 将文本写入该
  会话现有交互 PTY（多行使用 bracketed paste）；不合成 `user.message`，
  由原生 JSONL 尾随器读取用户/代理消息并按 Pi message ID 去重。PTY 没有单独
  的 steer 指令；Pi TUI 按自身流式状态把 Enter 解释为新回合或 steering。
  只有 transcript 出现真实 user 行后才发 `user.message` 与 `running`，空 Enter
  不改变会话状态。Pi 的 `/abort` 向 TUI 发 Esc。
- `POST /api/v1/sessions/{id}/images`——上传图片（base64；PNG/JPEG/GIF/
  WebP，≤8 MiB）：按魔数校验真实格式并拒绝与声明的 `mime_type` 冲突，
  上限尺寸 8192px 且总像素 ≤32M，PNG 完整解码校验截断/伪造块；文件名
  仅保留 base，扩展名按检测格式规范化。返回带 ID 的 `ImageAttachment`；
  发送附件要求 runtime 实现 `ImagePromptRuntime`，生产 Pi live PTY 与 agy
  runtime 均不实现，带图片的 prompt 返回 `ErrUnsupported`。Pi 的聊天 composer
  不显示附图入口并明确提示该限制；历史消息图片仍可预览。消息/队列/分叉只引用
  已存储附件 ID。
- `POST /api/v1/sessions/{id}/queue`——body `QueuePromptRequest`
  （`message` 必填非空、`images` 只带已存储附件元数据）；为会话追加
  一条有序排队消息，返回 `QueuedMessage`。运行中或队列暂停时不派发，
  只持久化并发出 `queue.changed`；单个队列上限 32 条、每条文本上限
  32 KiB，超限返回 400。
- `PUT /api/v1/sessions/{id}/queue/{item_id}`——body
  `EditQueuedMessageRequest`：替换排队消息文本；空文本或未知 ID 返回
  400，失败不改动原队列。
- `DELETE /api/v1/sessions/{id}/queue/{item_id}`——移除排队消息；
  未知 ID 返回 400。
- `POST /api/v1/sessions/{id}/queue/pause`——body
  `QueueControlRequest`（`paused`、可选 `reason`）：暂停/恢复派发，
  暂停期间落定不会派发下一条。
- `POST /api/v1/sessions/{id}/fork`——body `ForkSessionRequest`
  （`seq` 0 取最后一条 `user.message`，`message` 非空时替换原文，
  `name` 覆盖派生名）：从源会话某条用户消息处创建新会话并继承其图片
  附件；`seq` 不存在返回 400，源会话事件保持不变。启动/首条派发失败时
  回滚：停止并归档新会话，不留下 live 或活动列表条目。
- `POST /api/v1/sessions/{id}/abort`——中断当前运行。
- `POST /api/v1/sessions/{id}/keys`——向 PTY 会话发送原始/命名按键。
- `GET /api/v1/sessions/{id}/snapshot`——PTY 文本快照。
- `POST /api/v1/sessions/{id}/wait`——阻塞直到落定或 `timeout_ms`。
- `POST /api/v1/approvals/{request_id}`——解决待处理
  `ApprovalRequest`（`allow`、`value`、`answers`、`scope`、
  `cancelled`、`reason`）。`kind=form` 的请求按字段定义校验：
  必填、有限数字、选项集合与未知字段均拒绝且保持待处理；成功时回传
  按字段顺序规范化的答案。`scope=session` 的工具权限允许会记住该
  会话内的工具名，后续同工具请求由守护进程自动允许，其他工具仍需
  人类决定。plan review 以 `allow` 表示批准、以 `value`/`reason`
  携带修订说明，适配器将决定回传给代理。
- `GET /api/v1/needs-you`——聚合待审批。
- `POST /api/v1/hooks/agy`——`amate hook` 转发器入口。
- `GET/POST /api/v1/briefs`、`GET /api/v1/briefs/{id}`——简报 CRUD，
  位于 `<dataDir>/briefs/<id>.json`。
- `GET /api/v1/events`——全局 SSE 变更流，发送
  `event: sessions.changed`（空 data）与 `: ping` 保活；客户端在 45 秒
  无任何行时把半开连接视为空闲超时并重连/降级；会话创建、停止、
  归档/恢复、resume、状态或 needs-you 变化时由守护进程合并唤醒。通知只
  表示“列表可能变化”，客户端应重新读取权威列表而不是消费增量。
- `GET /api/v1/sessions/{id}/events?after_seq=N`——重放持久化事件。
- `GET /api/v1/sessions/{id}/stream?after_seq=N`——SSE 重放
  `seq>N`，然后实时 `id:`/`event:`/`data:` 帧加 `: ping` 保活。
  对已结束会话，它返回尊重 `after_seq` 的一次性重放（没有新内容时
  空正文）；仅对从未存在的会话返回 404。

### Git 路由（M4）

- `GET /api/v1/sessions/{id}/git/status`——结构化 `GitStatus`：
  分支、ahead/behind、暂存/未暂存/未跟踪/冲突桶。
- `GET /api/v1/sessions/{id}/git/log?limit=N`——提交日志
  （`GitLogResponse`，默认 30，上限 500）。
- `POST /api/v1/sessions/{id}/git/stage`——暂存路径
  （`GitPathsRequest`：`paths` 或 `all`）。
- `POST /api/v1/sessions/{id}/git/unstage`——取消暂存路径或全部。
- `POST /api/v1/sessions/{id}/git/discard`——从索引恢复已跟踪路径 /
  删除显式列出的未跟踪文件；仅显式 `paths`，拒绝 `all`。
- `POST /api/v1/sessions/{id}/git/commit`——提交暂存索引
  （`GitCommitRequest`：非空 `message`）→ `GitCommitResult`。
- `GET /api/v1/sessions/{id}/diff`——无查询参数：旧版组合差异。
  存在 `staged`（true/false）或 `path=<rel>` 时选择工作区或单个路径
  的作用域暂存/未暂存差异。

### 工作区文件路由（M4）

- `GET /api/v1/sessions/{id}/files/tree?path=<rel>`——工作区目录的
  直接子项。`.git` 和 `.amate-worktrees` 被隐藏，包括通过符号链接
  别名；悬空和逃逸的符号链接被跳过。
- `GET /api/v1/sessions/{id}/files/read?path=<rel>`——只读文件内容
  （`FileReadResponse`：二进制标志、默认 512 KiB 上限、截断标志、
  行数）。
- `POST /api/v1/sessions/{id}/files/transfers` 与同路径 `GET`，以及
  `GET .../transfers/{tid}`——创建、列出和读取会话范围的传输任务。上传分块走
  `PUT .../{tid}/chunk?offset=<n>`，提交走 `POST .../{tid}/commit`，取消走
  `DELETE .../{tid}`；下载内容走 `GET .../{tid}/content?offset=<n>`，支持
  `Range`、`ETag` 与 `Content-Range`。单文件上限 512 MiB，每块上限 8 MiB，
  最多 64 个任务。已提交的重叠分块可幂等重放；偏移或重叠字节不匹配返回 409。
  分块只写入守护进程暂存区；最终提交重新校验工作区路径、符号链接边界、目标类型、
  基础版本和可选 SHA-256，再原子替换目标。基础版本冲突返回 409 并保留暂存数据，
  只有客户端显式 `replace=true` 才覆盖。下载续传每次重核文件大小和 SHA-256，源文件
  变化返回 409，不会拼接不同版本。取消、Manager/Server 关闭会移除上传暂存文件。
- `GET /api/v1/port-forwards/probe?port=<n>` 与
  `GET /api/v1/port-forwards/tunnel?port=<n>`——只探测或连接守护进程主机的
  `127.0.0.1:<n>`。隧道要求标准 Bearer 认证和 `Upgrade: amate-tcp`；令牌只放在
  Authorization header，不接受 query token。Server 关闭时会关闭活跃隧道连接。

### 主机信息与目录浏览（v0.2.3）

- `GET /api/v1/skill/status` —— 报告主机上的捆绑代理技能状态
  （`status` = `installed|outdated|missing`，`path` 为
  `~/.agents/skills/amate/SKILL.md`）。
- `POST /api/v1/skill/install` —— 原子写入捆绑技能并刷新状态；目标为
  符号链接或非普通文件时返回 400 并拒绝跟随/截断。
- 更新交付契约：`mygo.json` 配置 `updates.publicKey`/`github`；发布
  workflow 仅在 CI 提供 `MYGO_UPDATER_PRIVATE_KEY` 时用
  `mygo build -upload` 上传签名 update manifest/archive/delta 与安装
  包，否则只发布安装包并让客户端走公共 Release API 检查（只显示版本
  说明并打开下载页，不提供自安装）。没有 manifest 时 MyGo 的
  `Updater.Check` 返回 HTTP/解析错误（不是 nil, nil）；manifest 存在
  但版本不高于当前版本时返回 nil, nil（视为已是最新），`desktopUpdater`
  只在 native 检查报错/未启用时回退 Release API，每次新检查先清除旧
  pending。
- `DELETE /api/v1/sessions/{id}/worktree` —— 只对已停止（从活动会话表
  移除）且带受管 worktree 的会话生效：调用 `git worktree remove`
  （不强制，脏 worktree 拒绝并返回 400），成功后把会话元数据的
  `worktree_path` 清空、`cwd` 改回仓库根并持久化，返回更新后的
  `SessionInfo`；默认的 `agent @ worktree_path` 会话名同步改为
  `agent @ repo_root`，自定义会话名保持不变。活动会话返回 400，
  再次移除返回 400；只移除 worktree，不删除对应 git 分支，脏
  worktree 不会被强制删除。守护进程在
  Manager 上用 checkout 锁串行化新会话检出准备/注册、`DeleteSession`
  的停止状态落盘与 worktree 移除；移除前要求磁盘元数据 Status 已是
  `stopped`（残留 running 元数据保持 worktree 不动，错误提示先在所属
  守护进程停止该会话），并先校验请求的 `cwd` 是存在的目录（包括创建 worktree 前），
  因此移除先赢时后续新会话会以 working directory 错误失败且不会重建
  已删除目录。占用检查把会话 `cwd`/`worktree_path` 经文件系统符号链接
  解析后比较，因此 worktree 的子目录、符号链接别名都会返回 400
  `in use`，移除与并发新会话创建/停止落盘不会同时成功或覆盖元数据。
  第二个 Manager 打开同一 Store 时不能证明第一个 Manager 的运行时已
  停止，因此不会改写元数据；除本 Manager 内存中的 live 会话外，移除
  前还会枚举 Store 中其他非 `stopped` 会话，按符号链接解析后的规范
  路径检查其 `cwd`/`worktree_path` 是否位于该 worktree 内（两者都按
  规范嵌套/别名包含判断，嵌套目录与别名同样拒绝），并使用严格枚举
  `Store.LoadSessionsStrict`（任一会话元数据损坏/不可读即失败）在
  枚举失败时 fail closed。历史视图中的 stopped 规范化不会授权清理。限制：`checkoutMu` 只序列化单个 Manager 进程内
  的操作，无法跨进程串行化；跨进程保护依赖持久化非 stopped 会话检查。
  启动时 lease 持有者的 reconcile 会把崩溃遗留的非 stopped 会话标为
  `stopped` + `interrupted`，因此重启后不会卡在“停止已不存在的守护进程
  会话”的死路。
- `GET /api/v1/host/info` —— 返回 `HostInfo`：`version`（守护进程版本，可选）、
  `os`、`arch`、
  `home_dir`、`default_root`、`pi_path`/`pi_found`/`pi_is_shim`、
  `agy_path`/`agy_found`/`agy_is_shim`（含 `pi_shim_resolved`/
  `agy_shim_resolved` 标志）、`warnings`、`capabilities` 及 `addresses`；
  新守护进程声明 `session-events` 表示支持全局 `/api/v1/events` 变更流；
  `addresses` 是守护进程主机的非回环、非链路本地接口地址（排序去重），
  供客户端展示候选局域网地址而无需扫描网络（不包含端口）。所有路径使用可选认证；
  `pi_path`/`agy_path` 是发现的源路径（若为 shim 即 shim 路径）。
  `cmd/amated` 启动时还会在 stderr 打印不含令牌的 LAN 地址提示行。
  `pi_found`/`agy_found` 只表示已解析到入口命令路径（直接可执行
  目标，或尚未解析成功的受控 shell 回退）；它不代表命令已实际
  启动或启动成功，需结合 `*_is_shim`/`*_shim_resolved`/`warnings`
  判断解析质量。Windows（支持 ConPTY 的版本）与 Unix 同样支持 `agy`
  会话；主机信息不再一律附加 Windows PTY 不可用警告，仅在旧版
  Windows 缺少 ConPTY 入口时列出对应能力警告。
- `amated --version` 只打印当前版本号并以 0 退出；
  `amated --check-update` 通过现有发布检查器（系统代理 HTTP 客户端）
  输出 JSON 状态 `{current, latest, available, url, notes}`，发现更新
  URL 时退出码为 1、当前最新为 0。不实现未签名 standalone 二进制
  自替换：本地守护进程随签名的 Amate 应用更新升级，独立部署由部署器
  或包管理器替换二进制。
- `GET /api/v1/fs/dirs?path=<dir>` —— 主机目录浏览，返回规范化的
  `path`（符号链接解析后的真实路径）、`parent`、仅真实子目录的
  `entries`（`name`、`path`、`is_git`，隐藏 `.git`/`.amate-worktrees`）
  与快捷 `roots`（Home；Windows 枚举存在的盘符，Unix 附 `/`）。
  只有精确的空 `path` 回退到 `home_dir`，不裁剪合法目录名空白；
  只接受绝对本地路径，NUL、原始 `..` 遍历组件、相对路径、不存在/
  非目录/特殊文件以及受保护组件（含解析后的符号链接别名；Windows
  还包括尾随点/空格规范化别名与盘符外冒号）返回 400；Windows 拒绝
  UNC（正反斜杠形式）与 `\\?\`/`\\.\`/`\??\` 设备命名空间。
  打开前先 Lstat 确认非符号链接真实目录（Unix 同时以
  `O_NOFOLLOW|O_NONBLOCK` 原子拒绝最终符号链接并避免特殊文件阻塞；
  Windows 没有 `O_NOFOLLOW`/`O_NONBLOCK`，此 Lstat 守卫为尽力而为），
  打开后再 fstat 验证为真实目录；列举仅用 Lstat 检查子项并跳过
  符号链接项和特殊文件。仅接受 Bearer 认证，`?token=`
  不能替代。端点适用于本机 Local 模式与局域网远程 `amated`。
- 执行文件解析：`ManagerOptions.PiPath`/`AgyPath`（显式配置）优先
  于环境变量 `AMATE_PI_BIN`/`AMATE_AGY_BIN`，再查 PATH；显式/环境
  覆盖无效或不安全时直接失败，不回退到 PATH。Unix 只接受带可执行
  权限的普通文件，并在显式 PATH 之后追加确定性回退目录（已存在、
  绝对、去重）：`MISE_SHIMS_DIR`、`MISE_DATA_DIR/shims`、
  `$XDG_DATA_HOME/mise/shims`（默认 `~/.local/share/mise/shims`）、
  `/usr/local/share/mise/shims`，以及 Homebrew、`~/.local/bin`、
  `~/.asdf/shims`、Volta、Bun、Cargo、Nix 等常见用户工具目录；
  符号链接 shim 保留 shim 自身路径作为 argv[0]，不解析到真实目标。
  桌面进程从最小 GUI PATH（仅 `/usr/bin`、`/bin`、`/usr/sbin`、
  `/sbin`，以及现代 macOS 的 `/Library/Apple/usr/bin` 与
  `/var/run/com.apple.security.cryptexd/`、`/System/Cryptexes/`
  等 Apple Cryptex 系统路径）启动时，会以约 3 秒总预算探测登录+交互 shell 的 PATH
  （唯一首尾标记包裹 shell 内建 `printf` 输出 `$PATH`，不依赖外部
  `printenv`；仅探测 zsh/bash/sh/dash/ksh/ash/mksh 等 POSIX 兼容
  shell，非 POSIX 的 `$SHELL`（如 fish/csh/tcsh/nu）被跳过，避免
  污染 PATH；忽略 MOTD/启动输出，过滤空项与相对项）；探测成功时其
  路径排在最小 GUI 系统路径之前（避免
  `/usr/bin` 遮蔽 mise/Homebrew），并与确定性回退目录合并回进程 PATH；拉起的 `pi`/`agy`
  子进程通过 `withAgentEnv` 保留现有 PATH 在前并补充已解析可执行
  目录与回退目录，使 mise shim 及 `#!/usr/bin/env node` 后继查找
  在 macOS 桌面环境下可用。Windows PATH 只扫描绝对本地目录项（忽略空项、
  相对项与 UNC 项），跳过无效扩展名，未解析候选不会遮蔽后续可用
  程序。遇到 `.cmd`/`.bat`/`.ps1` shim 时只识别真正转发 `%*`/
  `$args`/`@args` 的调用语句，且该唯一完整转发标记必须在参数末尾
  （其后仅允许重定向）；`%1`/`$input` 等不视为完整转发，标记后出现
  固定参数或重复标记的调用一律拒绝。解析处理 `%~dp0`（含尾部分隔
  符）、`%dp0%`、`$basedir`、`$PSScriptRoot`，固定参数按原样保留、
  不做路径清理或重排；只接受可验证的绝对本地程序与脚本路径：
  `.exe` 目标须存在，Node 目标须为绝对本地可执行文件且第一个脚本
  参数为存在且绝对本地的 `.js`/`.mjs`/`.cjs` 入口；相对目标或缺失
  入口不按 daemon 当前目录猜测，走安全回退或明确失败，并优先解析
  已验证的真实 `.exe` 或 `node.exe <script>`（相邻 `node.exe` 优先
  于 PATH 中的 Node）。无法解析的 `.ps1` 明确失败，禁止使用
  PowerShell `-ExecutionPolicy Bypass` 回退；无法解析或读取的
  `.cmd`/`.bat` 才回退到可信 `%SystemRoot%\System32\cmd.exe /d /s /c`，
  命令通过 `SysProcAttr.CmdLine` 显式构造：所有 token 加引号并包裹
  `/s` 外层引号，路径或参数含 `"`、`%`、`!`、控制字符（含
  CR/LF/NUL）时拒绝执行，并记录警告；适配器启动统一使用解析结果。
  Windows PATH 项、shim 目标、Node 入口及覆盖路径均先按本地盘符
  绝对路径校验，拒绝相对路径、UNC（`\\` 与 `//` 两种形式）、
  `\\?\`/`\\.\`/`\??\` 设备命名空间及盘符外冒号，再执行 Stat。
  GUI 拉起的 `pi`/agent 与 Git 子进程在 Windows 设置
  `CREATE_NO_WINDOW`，不弹出控制台窗口；已解析的 cmd.exe shim
  继续使用显式 `SysProcAttr.CmdLine`，agy 的 ConPTY 子进程保留其
  pseudoconsole 启动属性。工作区文件与 Git 相对路径校验在 Windows
  拒绝大小写不敏感、尾随点/空格规范化后的 `.git`/`.amate-worktrees`
  别名以及前导反斜杠/盘符根目录逃逸。

### 终端路由（M4）

- `GET /api/v1/terminals`——列出独立交互终端。
- `POST /api/v1/terminals`——创建独立 PTY 终端（`CreateTerminalRequest`）。
  可选 `session_id` 关联会把 cwd 默认到会话的 cwd；可选 `kind` 仅接受
  空、`shell` 或 `pi`（其它值返回 400）。空/`shell` 创建普通 shell；
  `kind=pi` 且省略 `session_id` 时，daemon 解析配置的 Pi 可执行文件并在
  cwd 启动独立交互式 Pi（不传 `--session-id`，设置
  `TERM=xterm-256color`/`COLORTERM=truecolor`，默认名 `pi`，绝不接受
  客户端 argv）。`kind=pi` 带非空 `session_id` 返回 409；Pi 会话使用
  `/sessions/{id}/pty/*` 暴露其唯一 live 进程。`TerminalInfo` 回传 `kind`。
- `DELETE /api/v1/terminals/{id}`——终止并移除终端。
- `GET /api/v1/terminals/{id}/stream?after_seq=N`——SSE 终端块
  （`event: chunk`、`data: <TerminalChunk JSON>`），先重放 `seq>N`
  再实时。
- `POST /api/v1/terminals/{id}/input`——写输入
  （`TerminalInputRequest`：base64 `data` 或 UTF-8 `text`）。
- `POST /api/v1/terminals/{id}/resize`——调整 PTY 尺寸
  （`TerminalResizeRequest`：`cols`、`rows`）。
- `GET /api/v1/sessions/{id}/pty/stream?after_seq=N`——PTY 会话
  （`agy` 与 Pi）的 SSE 实时 PTY 流；不支持 PTY 的代理返回 400。
- `POST /api/v1/sessions/{id}/pty/input`——向会话实时 PTY 写原始
  输入。
- `POST /api/v1/sessions/{id}/pty/resize`——调整会话实时 PTY 尺寸。

## M4-A：Git、工作区文件与交互终端

DTO 位于 `internal/protocol/types.go`（纯标准库，无构建标签）。所有
执行位于 `internal/daemon`：`git.go`、`files.go`、`terminal.go`、
`server_m4.go`。本节定义宿主后端/协议契约；桌面/平板/手机的
聊天/终端切换和交互面板契约在 `.trellis/spec/ui.md`。

### Git

会话作用域端点解析会话的 `cwd`（创建了受管 worktree 时使用它），
会话停止后回退到持久化元数据。路径是工作区相对路径：当 `cwd` 是
仓库子目录时，只报告 `cwd` 下的变更，并修剪仓库根前缀。`GitStatus`
解析 `git status --porcelain=v1 -z -b --untracked-files=all -- .`，
用 `git diff --relative --cached/--numstat` 计数。桶**不是**互斥的：
有暂存内容又有进一步工作树编辑的路径会同时出现在 `Staged` 和
`Unstaged`。重命名从 porcelain `-z` 的 `new\0orig` 来（新路径在前，
原路径在后），填充 `Path`/`OrigPath`。分支解析对未出生 HEAD 回退到
`git symbolic-ref --short HEAD`；行计数在未出生 HEAD 上也工作
（无法计算暂存差异时为空）。Ahead/behind 来自 porcelain 分支头。
未跟踪行计数仅对工作区内常规非符号链接文件通过 `os.Root` 加
`O_NOFOLLOW` 计算；未跟踪符号链接和特殊文件被跳过且绝不打开，因此
外部目标或 FIFO 不能泄漏数据或阻塞请求。

`ReadWorkspaceDiffScoped` 在仓库外返回 `IsRepo: false`（nil 错误），
否则从 `git diff --relative [--cached] -- . [path]` 发出一致的
name-status、numstat 和补丁数据，作用域相同且可选到单个路径。特殊
（带引号）文件名对 `Patch` 回退到直接逐文件 diff。

每个用户提供的 Git 路径在任何变更或 git 调用之前校验：

- `validRelPath`：非空、仅相对（无绝对或卷路径）、无 NUL，且每个
  路径组件在任何深度拒绝 `.`/`..` 和 `.git`。
- `checkGitPaths` 还用 `EvalSymlinks` 解析最深的现有祖先，以拒绝
  逃逸工作区或解析进受保护目录的符号链接祖先。
- 所有用户路径参数使用 `git --literal-pathspecs`，因此 `*`、`?`、
  `[` 和 pathspec magic 按字面匹配，绝不扩大范围。

`git discard` 用 `git checkout -- <path>` 恢复已跟踪路径，这会从
索引恢复工作树并**保留**暂存内容（包括暂存的新文件）。未跟踪删除
仅允许对 `git ls-files --others --exclude-standard -z -- <path>`
返回的精确路径，并由 `os.Root.Lstat` 确认是常规文件或符号链接
（不是目录）。忽略文件、目录、非仓库路径、非常规文件、外部符号
链接以及任何经过符号链接祖先的路径都被拒绝。磁盘条目是目录的已
跟踪路径（文件被目录替换，或子模块/gitlink 目录）也被拒绝，以免
checkout 扰乱未跟踪目录内容。预检用 `git ls-files --stage -z`
检查索引，还拒绝未合并条目（stage 1-3）、gitlink（模式 160000）、
已跟踪路径上的特殊文件，以及现有祖先组件不是目录的已跟踪子路径。
每个路径在任何变更前分类，因此混合有效/无效批次中的预检拒绝不会
改变任何东西。这是预检保证，不是事务：执行已验证批次时发生的 Git
命令或文件系统错误可能使较早路径已变更。删除使用
`os.OpenRoot` + `Root.Remove`（绝不递归 `RemoveAll`），因此缺失的
子项绝不能删除其父项。`git stage`/`unstage` 使用
`--literal-pathspecs`；`all` 针对工作区子树（`-- .`）。空提交消息
被拒绝；`git log` 返回带父提交、作者、RFC3339 日期、主题和引用的
`GitLogEntry`。

当没有 `staged` 或 `path` 查询参数时，diff 路由保持旧版组合差异。
当 `staged` 存在（包括 `staged=false`）或设置了 `path` 时，它调用
`ReadWorkspaceDiffScoped`。客户端 `DiffScoped` 始终显式发送
`staged`（`true`/`false`）。

### 运行配置

仓库声明配置从会话 `cwd` 所属仓库根的 `.amate/run.json` 读取，可选的
本地配置从 Git common dir 的 `amate-run.json` 读取；本地条目按 `id`
覆盖仓库条目。文件上限 256 KiB，最多 64 条，`id` 仅允许字母、数字、
`-`、`_`、`.` 且最多 64 字节，`name` 最多 128 字节，`command` 最多
4096 字节，`cwd` 必须是仓库内相对路径（拒绝绝对路径、盘符、`..` 和
符号链接逃逸），`timeout_seconds` 默认 120、范围 1–600。每条的
SHA-256 指纹覆盖来源、`id`、名称、命令、`cwd` 与超时。

- `GET /api/v1/sessions/{id}/run-configs` → `RunConfigsResponse`
  （`repo_root` 与生效的 `configs`，每条带 `source`（`repo`/`local`）、
  `fingerprint` 与 `trusted`；`trusted` 仅在存储的指纹与该条当前指纹
  一致时为真）。
- `POST /api/v1/sessions/{id}/run-configs/run`（`RunConfigRunRequest`：
  `source`、`id`、`fingerprint`、`approve`、`trust`）→
  `RunConfigRunResult`（来源、`id`、实际命令、解析后的 `cwd`、最多
  64 KiB 的组合输出、`truncated`、退出码、`timed_out`、`canceled`、
  `duration_ms`）。未信任配置缺少 `approve` 返回 403；指纹过期返回
  409；`trust=true` 必须同时 `approve=true`（否则 400），成功后以原子
  0600 写入守护进程存储目录的指纹信任表；未知会话返回 404；无效
  配置/命令/`cwd` 返回 400。命令按无 shell 参数拆分后直接执行，超时、
  客户端取消或 `Server.Close` 都会取消并回收活动命令；任何会话打开、
  工作区加载或 worktree 创建都不会自动运行配置。

### 工作区文件

`ResolveSafePath`/`resolveSafePath` 拒绝绝对路径、遍历和 NUL；用
`EvalSymlinks` 解析最深的现有祖先（按词法追加不存在的尾部组件）；
验证包含在符号链接解析后的根中；并在词法层和解析后的目标路径中
拒绝 `.git` 或 `.amate-worktrees`（捕获符号链接别名）。实际列出和
打开由 `os.OpenRoot`/`os.Root` 限制，因此符号链接竞态不能逃逸
工作区。`ListFiles` 返回直接子项，目录优先然后按不区分大小写名称
排序，跳过受保护目录、悬空或逃逸的符号链接以及指向受保护目录的
符号链接别名。内部绝对符号链接通过 `os.Root` 打开已验证的符号
链接解析后 `realRel` 来支持，同时向用户返回原始词法路径。
`ReadFile` 是只读；通过 `os.Root.OpenFile` 以 `O_NONBLOCK` 打开，
并用 `fstat` 验证打开的描述符，因此目录和非常规文件（FIFO、设备、
套接字）被拒绝且不阻塞，检查/打开竞态不能替换为不同类型。
`ListFiles` 以相同非阻塞方式打开目录并验证描述符是目录。`ReadFile`
最多读取 `maxBytes`（默认 512 KiB，硬上限 8 MiB）；更大时标记
`Truncated`；只修剪由上限导致的不完整尾部 UTF-8 序列；然后进行
二进制检测（NUL、无效 UTF-8 或非文本内容类型），`Content` 为空。
`Content` 始终是修剪后的数据（文本为有效 UTF-8，绝不超过上限），
`posixRel` 原样保留文件名（不修剪空白）。

### 交互终端

`TerminalHub` 支持两种受限独立终端类型 `shell`（默认）与 `pi`：`shell`
通过 `Shell` 提供独立 shell PTY（测试覆盖；默认 `$SHELL`，否则
`/bin/sh`），`pi` 由 daemon 从当前代理路径配置解析 Pi 可执行文件并
启动独立交互式 TUI；两者 argv 都绝不经过 shell，也不接受客户端传入
任意参数。带 `session_id` 的 Pi 会话不经 `TerminalHub` 启动第二个 Pi，
而是复用 session runtime 的 PTY。输出流经
`ptyStream`：带序列的 base64 `TerminalChunk`、单调 `Seq`、256 KiB
重放缓冲，按整块淘汰最旧块。关闭追加一个最终 `closed: true` 空
数据块，且幂等。

启动时 PTY master 通过 `File.SyscallConn().Control` 和
`unix.SetNonblock` 进入非阻塞模式，避免 `File.Fd()`（它会把 Go
文件切回阻塞模式）。启动随后调用 `SetReadDeadline(time.Time{})` 和
`SetWriteDeadline(time.Time{})` 验证 Go 运行时轮询器截止时间支持；
Linux 可轮询 PTY 使用该截止时间，而 macOS PTY 返回
`os.ErrNoDeadline`，此时自动回退到 `unix.Poll` 传输（共享
`unixPTY`）：读写走非阻塞 `unix.Read`/`unix.Write`，遇 `EAGAIN` 时
分别 poll `POLLIN`/`POLLOUT` 并同时监视独立唤醒管道；
`cancelRead()`/`cancelWrite()` 通过关闭对应唤醒管道写端立即唤醒阻塞
中的 poll，返回 `os.ErrDeadlineExceeded`。两种传输均在失败时清理/
回收子进程，之后绝不清除 `O_NONBLOCK`；macOS 的 `EIO` 读按 EOF 处理。

终端读循环（`drain`）是流终止的唯一所有者：它追加每次读取，把零
字节成功读取或 macOS `EIO` 视为 EOF，然后调用 `stream.Close()`，
再关闭 PTY 描述符。在 Linux 传输中 `cancelRead()` 调用
`SetReadDeadline(time.Now())`；在 poll 传输中关闭读唤醒管道，即使
后代仍持有 PTY 从端且没有数据到达，也会唤醒阻塞的 `Read`。
`wait()` 回收子进程并等待 drain 完成；2s 宽限期后它取消读并等待
drain 完成，因此 drain 未完成时绝不关闭 `done`。因此自然退出和
终止都会在单个 Closed 块之前严格发出所有输出并释放 PTY 描述符。
`terminate` 对已启动进程不自行关闭流（drain 拥有它）；重复终止
等待同一完成，而不是超时。终端关闭或不再存活后，输入和尺寸被拒绝。

PTY 写由 `writeMu` 与生命周期互斥锁分开串行化，因此阻塞在满 PTY
输入缓冲上的写绝不会阻塞 `Delete`/`CloseAll`；终止和子进程退出通过
`cancelWrite()`（Linux 使写截止时间过期，macOS 关闭写唤醒管道）使
阻塞的写有界返回，不等待描述符关闭；`Close` 在 poll 传输中先取消
读写并等待在途操作退出，再关闭描述符和唤醒管道。终止向子进程
发信号（SIGTERM），最多
等待 3s（受上下文截止时间限制），然后 SIGKILL。生产尺寸调整由
`terminal.resize` 持有 `fdMu` 串行化：Linux 截止时间传输的
`unixPTY.setSize` 调用 `ptySetSize`，通过 `SyscallConn().Control`
执行 `unix.IoctlSetWinsize`；macOS poll 传输在 `opMu.RLock` 下检查
终端未关闭后直接对仍打开的 fd 调用 `unix.IoctlSetWinsize`，而
`Close` 先取得 `opMu.Lock` 再关闭描述符和唤醒管道，因此尺寸调整
不能与描述符关闭/复用竞态，同时在调整前后保留 `O_NONBLOCK`，
两条路径都绝不调用 `File.Fd()`。尺寸探测
直接通过 `SyscallConn().Control` 使用 `unix.IoctlGetWinsize`
（不使用生产尺寸互斥锁，也绝不 `File.Fd()`），同样保留
`O_NONBLOCK`。尺寸范围是 20–500 列 × 5–300 行。重复终止安全。
`Delete` 在从 hub 映射移除终端之前终止它，因此并发的 `CloseAll`
仍能看到它并等待回收。`TerminalHub.Create` 和 `CloseAll` 通过 hub
状态协调（`closed` 加在途创建计数和条件变量）：生成前检查 closed，
`CloseAll` 等待在途创建注册或中止并回收，因此已关闭的 hub 绝不
启动子进程，`CloseAll` 返回时绝不留下存活或未回收的子进程。关闭后
创建失败且不生成。

代理 PTY 挂接：`agy` 会话通过同一 `ptyStream`（`PTYStream`、
`WriteRawPTY`、`ResizePTY`）路由其**现有**实时 PTY，因此
`GET/POST /api/v1/sessions/{id}/pty/{stream,input,resize}` 直接
挂接到真实 agy TUI。`agy` 与 Pi PTY 写都和各自生命周期锁分开串行化，原因
相同（非阻塞关闭），尺寸调整通过共享 fd 互斥锁与 PTY 描述符关闭
同步，该锁覆盖截止时间更新、生产尺寸调整和关闭路径。它们的 master
使用与独立终端相同的共享 `unixPTY` 传输：启动 `O_NONBLOCK` 建立、
Linux 截止时间或 macOS poll 读写与取消、零字节/`EIO` EOF 处理；
尺寸调整与独立终端共用 `fdMu` 加 poll `opMu` 的关闭保护（Linux
经 `SyscallConn().Control` 调用 `IoctlSetWinsize`，macOS poll 传输
在 `opMu.RLock` 下直接 ioctl），测试尺寸探测直接使用
`SyscallConn().Control` 而不使用 `File.Fd()`。对已启动的 agy 进程，
只有 drain 循环追加最终 Closed 块并关闭 master；`Close` 终止/回收
子进程，等待 drain 完成（若读取器停滞则使读截止时间过期），只有
从未启动的进程才直接关闭流，因此缓冲输出绝不会因流关闭竞态而丢失。
Pi 与 agy 会话都通过 `SessionRuntime` 暴露已有实时 PTY：Pi 的唯一
交互进程启动参数为 `--session-id <id>`，聊天与终端只是同一个 PTY 的
两种 UI 视图。Pi Chat 输入直接写入该 PTY；Pi 原生 JSONL 尾随器仅消费
完整行，按 message ID 去重，并把 user、assistant、toolResult 映射到
Amate 事件。恢复时尾随器从文件末尾开始并预先登记历史 ID，避免重放
旧消息。关闭 runtime 时同时排空 PTY 与尾随器。Pi 的 `Abort` 向 TUI
发送 Esc，避免 Ctrl-C 退出进程；独立 `+ Shell` 仍创建普通 shell。
会话 PTY 端点对不支持 PTY 的代理返回 `ErrUnsupported`（400）。

会话 PTY 端点和终端流共享 `servePTYStream`：SSE 帧是
`id: <seq>`、`event: chunk`、`data: <TerminalChunk JSON>`，以空行
分隔，先重放 `seq > after_seq`，然后实时块加 `: ping` 保活。处理器
使用 `http.NewResponseController(w).Flush()`，对数据帧和 ping 检查
返回错误（Write 成功但 `FlushError()` 失败会结束处理器），并检查
写错误。如果 Close 在 `ReadSince` 和 closed 检查之间追加最终块，
处理器再排空一次，因此绝不漏掉 Closed 块；它在 closed 块或客户端
断开后结束。管理器 `Close` 终止 hub 以及会话运行时。

`internal/client` 为每个 Git、文件和终端端点暴露纯 Go 类型化方法
（`m4.go`），包括带游标去重、畸形记录中止和截断尾部不交付的
`StreamTerminal` 和 `StreamSessionPTY`。

## 代理映射

### `pi`——单一交互式 PTY + JSONL transcript

生产会话由 `piPTYAdapter` 启动唯一交互式进程，参数为
`--session-id <id>`，并通过既有 SessionPTY API 暴露其 PTY。Chat 文本
写入同一进程的输入端：多行消息使用 bracketed paste 后提交，单行以回车
提交；这里不合成用户事件。`piTranscriptTailer` 每 100ms 检查会话 JSONL，
只处理换行完整的 `message` 行，按 message ID 去重，并把 user、assistant、
toolResult 消息映射为 Amate 用户、文本、思考、工具与回合状态事件。截断
尾行保留到下一次轮询；文件更换或缩小时重置字节游标，已见 ID 仍防止重复。
恢复已有会话时从文件尾开始并登记历史 ID。运行时关闭会终止并回收 Pi、
排空 PTY 输出并停止 JSONL 尾随器；`Abort` 发送 Esc。Pi 的原生扩展审批提示
只在 Terminal TUI 内交互，Amate 不生成 `approval.requested`/Needs You，
也不能用 `/api/v1/approvals` 回答；创建 Pi 会话时的手动审批设置不生效。

下面的 JSON-RPC 映射只描述保留的 `piAdapter` 内部实现，不是 Manager
创建与恢复 Pi 会话时使用的运行时。

| 守护进程侧 | Pi 侧 |
| --- | --- |
| `SendPrompt(msg, steer)` | `{"type":"prompt","message":...,"streamingBehavior"?:"steer"}` |
| `Abort` | `{"type":"abort"}` |
| `agent_start` | `status.changed` → `running`，并重新发布当前进度 |
| `message_update.assistantMessageEvent` | `assistantMessageEvent` 映射（见下） |
| `message_end`（assistant） | 权威 thinking/text + 错误/中止落定（见下） |
| `tool_execution_start/update/end` | `tool.start`/`tool.update`/`tool.end` |
| `extension_ui_request` 对话框方法 | `approval.requested`（见下） |
| `extension_ui_request` 即发即忘方法 | 空 `status` 的 `status.changed` 进度（见下） |
| `agent_end` | `willRetry` 保持运行；否则 `turn.done` + `status.changed` → `done` |
| `agent_end`（此前已报错） | 不覆盖错误；保持 `error` |
| `agent_settled` | 幂等兜底落定；已由 `agent_end` 落定时不重复 |
| `agent_settled`（`aborted`） | `turn.error`，状态仍为 `done` |
| `auto_retry_start/end` | 进度提示；失败时 `turn.error` + `error` |
| `Close` | 关闭 stdin → SIGTERM → 等待 → SIGKILL |

`assistantMessageEvent` 映射：`text_delta`→`text.delta`、
`text_end`→`text.done`、`thinking_delta`→`thinking.delta`、
`thinking_end`→`thinking.done`、`toolcall_end`→`tool.start`
（携带 `id`/`name`/`args`）；`text_start`/`thinking_start` 重置
对应内容索引的完成标记，`error` 立即发出错误落定。空内容的
`text_end`/`thinking_end` 不发出空 `text.done`/`thinking.done`，也
不覆盖已有的流式 delta。

`message_end` 只处理 `role=assistant`：按内容块索引跟踪已发出的
`text_end`/`thinking_end`，仅对尚未发出的权威内容块提取并发出
`text.done`/`thinking.done`（支持无 delta、仅 delta、多块和混合
流式/权威内容）；`stopReason=="aborted"` 优先于普通错误处理，发出
`turn.error` 后状态为 `done`；否则 `stopReason=="error"` 或
`errorMessage` 非空时立即发出 `status.changed` → `error` 与完整
`errorMessage` 的 `turn.error`，并锁定本回合已落定，后续
`agent_end`/`agent_settled` 不得改写为 `done`。普通
`stop`/`toolUse` 不落定。`agent_end.messages` 只兜底解析最后一条
assistant 消息（早先回合的回复已经通过流事件交付，绝不重复），
`willRetry=true` 时不落定。

对话框方法只有 `select`/`confirm`/`input`/`editor`：适配器先注册
待决请求，再发出 `approval.requested`，pi 阻塞等待携带匹配 `id`
的 `extension_ui_response`；其余 `extension_ui_request` 方法
（`notify`/`setStatus`/`setWidget`/`setTitle` 等）是即发即忘，不回复也
不阻塞，绝不改变会话生命周期状态。适配器把 `setStatus` 按
`statusKey` 聚合、缺失/空 `statusText` 清除该键、剥离 ANSI 转义，
把 `notify` 的 `message`（按 `notifyType` 标注 warning/error）与活跃
状态合成为空 `status` 的 `status.changed` 进度事件；`setWidget`
仅记录摘要。`agent_start` 时重新发布当前进度；回合落定后的迟到
进度只更新适配器内部状态，不重新发出，避免覆盖 `done`/`error`。

`ResolveApproval` 写
`extension_ui_response`：`confirm` 用 `confirmed`，
`select`/`input`/`editor` 用 `value`（可为空），取消用 `cancelled`；先交付
给代理，成功后才发出 `approval.resolved`——写失败恢复待决项供
重试，绝不发出虚假 resolved。恢复 `running` 由管理器独占：
`needs_you` 会话的最后一个待审批清除时管理器自己恢复，适配器
绝不自行发出 `running`。

RPC 模式没有会话头部记录；会话 id / 文件来自 `get_state`。适配器
始终发送 `prompt`，需要 steer 时携带 `streamingBehavior:"steer"`
（pi 1.9+/1.12 均支持）：空闲时它正常启动运行，流式进行中则入队
steer，因此不再存在“界面以为是 running 但实际空闲”或反向的
空闲/活跃竞态；真正运行或启动中的并发输入仍保持 steer 语义，
`prompt`/`steer` 命令被拒绝时不清写当前活跃运行状态。
`prompt` 的成功响应、`user.message` 发射和 disposition 处理在
stdout 读取器的关联响应处同步完成（在唤醒命令等待者及读取下一条
记录之前），所以即使 pi 把响应和整个回合一次性刷出，
`user.message` 仍严格先于首个 assistant 事件和 `turn.done`/
状态落定；被拒绝或 `handled` 的响应会清理未启动的 pending 状态。
新回合的 `turnSettled`/`turnFailed`/内容索引状态由 `agent_start`
重置，不在 `SendPrompt` 发出命令前提前清除：上一回合迟到的
`agent_settled` 不能落定下一回合，快速 `agent_end` 也不会留下过期的
`runActive`。`agent_start` 还会重新发布当前进度，避免启动阶段的
`notify`/`setStatus` 文本丢失。`Abort` 发送 `abort` 并等待会话
回到空闲（以 `agent_settled` 为准，而非仅 `agent_end`）；但正常回合
完成由 `agent_end` 立即落定，避免只依赖 `agent_settled` 而卡在
`running`。

`prompt` 响应 `data.disposition == "handled"` 表示没有启动运行——
适配器发出 `turn.done`（"prompt handled, no run started"），因此
调用者绝不会等待不会到来的 `agent_settled`；`queued` 表示已入队到
活跃运行，不落定本回合。

### `agy`——PTY + hook + transcript

未修改的 `agy` 二进制在真实 PTY（Unix `creack/pty`，Windows 纯 Go
ConPTY）中，子环境携带 `AMATE_DAEMON_URL`、`AMATE_SESSION_ID`、
`AMATE_TOKEN`。一个小的 hook 转发器（见下文“Hook 接线”）注册到会话的 hook 配置，
把每个 hook 负载 POST 到 `POST /api/v1/hooks/agy`，并按 agy 的
hook 结果 schema 把守护进程的 JSON 答案打印到 stdout。

| agy hook（`hookEventName`） | 守护进程行为 |
| --- | --- |
| `SessionStart` | 校验/绑定 conversation 身份与 `transcriptPath`，启动跟踪器，`status.changed` → `idle` |
| `PreInvocation` | `status.changed` → `running` |
| `PreToolUse` | `tool.start`；manual 阻塞等审批；始终显式决定（见下） |
| `PostToolUse` | `tool.end`；`error` 置 `is_error`/`tool_result`；轮询 transcript |
| `Stop` | 轮询；`error` → `turn.error`/`error`，否则 `turn.done`/`done`；`stop` |

Hook 语义细化：`PreToolUse` 在 auto 模式返回
`{"decision":"allow"}`，manual 模式发出 `approval.requested` 并
阻塞等待 `ResolveApproval`；请求取消、会话关闭或其他失败一律
显式 `deny`（带 `reason`），并向赢家发出取消的
`approval.resolved`，绝不让 agy 得到省略结果而默认放行。
`PostToolUse` 把 `error` 记入 `tool.end`（`is_error` 且写入
`tool_result`），然后立即轮询 transcript。`Stop` 先做同步的最终
轮询——保证 transcript 片段绝不排在 `turn.done` 之后——`error`
非空时发出 `turn.error` + `status.changed` → `error`，否则
`turn.done` + `status.changed` → `done`；统一返回 `stop`。

实时跟踪器在 `SessionStart` 及之后携带 `transcriptPath` 的
hook 上 `bind`：优先解析为同目录的 `transcript_full.jsonl`
（不存在时退回报告路径），按字节偏移增量读取、不完整尾行
保留到下次轮询，按 `step_index` 去重，并映射：
`USER_INPUT`→`user.message`、`PLANNER_RESPONSE.thinking`→
`thinking.done`、`tool_calls[]`→`tool.start`（调用 ID 形如
`step-<step_index>-<序号>`）、`PLANNER_RESPONSE.content`→
`text.done`、`error`/状态 `ERROR`→`turn.error`。`GENERIC` 结果行
按 FIFO 与 transcript 自身的待决调用配对，发出独立的
`tool.end` 事件（携带 `tool_result`，`status: ERROR` 置
`is_error`，调用 ID 同为 `step-<step_index>-<序号>`）；没有
待决调用时忽略。hook 发出的 `tool.start`/`tool.end` 携带 agy 的
`toolCall.id`，与 transcript 生成的 ID 不互通，两条来源各自独立
关联到自己的调用项。

输入经过 PTY：`SendPrompt` 写 `prompt + "\r"`；`SendKeys` 映射
命名键（`Enter`、`Esc`、`Ctrl-C`、`y`、`n`、`1`、`2`，否则字面
文本）；`Abort` 写 `\x03`。`Snapshot()` 返回最近终端文本的有界
（64 KiB）环形缓冲——transcript 数据不可用时的回退 UI。

Windows 适配器与 Unix 共享同一生命周期（hook 注册/释放、transcript、
审批、输入/尺寸/快照/关闭与并发互斥），仅 PTY 传输由 ConPTY 实现：
通过 `CreatePseudoConsole`/`ResizePseudoConsole`/`ClosePseudoConsole`
与 `UpdateProcThreadAttribute(PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE)`
创建子进程，使用同步管道与经校验/去重/排序的显式双 NUL UTF-16
环境块；子进程自然退出后立即关闭 pseudoconsole 让输出排空并到达
EOF，最终流回放携带 `Closed` 标记。pseudoconsole 句柄的 resize 与
关闭互斥并在关闭前清零，避免复用已关闭句柄；重复 `Start` 明确
拒绝；关闭路径先终止进程，再关闭写入端并限定时间等待排空，避免
阻塞写阻止终止。旧版 Windows 缺少 ConPTY 入口时 `Start` 明确报错
而不是 panic，且仅在能力探测失败时由 HostInfo 提示警告。独立 shell
终端在 Windows 复用同一 ConPTY 传输（`startWindowsConPTYProcess`/
`winAgyProcess`），实现真实交互输入、Ctrl+C、`ResizePseudoConsole`
resize 与 bounded 删除；退出/终止通过 `termProcess` 的
Wait/Terminate/Kill/ProcessExited 接入，不再使用普通 stdin/stdout
管道，也不再是无窗口尺寸的 no-op resize。

### Hook 接线（agy）

`agy` 运行 hook 命令，每个事件在 stdin/stdout 上交换一个 JSON 文档
（输入携带 `hookEventName`、`conversationId`、`transcriptPath`、
`toolCall`、`error`、`cwd`、...；输出是事件的结果 schema）。转发器
入口是 `amate hook`，或桌面可执行文件的专用 `hook` 参数（stdin JSON
→ 带 `Authorization: Bearer $AMATE_TOKEN` 的
`POST /api/v1/hooks/agy` → stdout JSON）。桌面入口在 MyGo/Local
初始化前分派，直接复用 `internal/hookforward`；Windows 上 GUI 与 CLI
文件名大小写不敏感相同，因此 Local 显式以带平台引号的
`ManagerOptions.AgyHookCommand` 指向当前桌面可执行文件。

注册：会话 `Start` 时，适配器把单个 `"amate"` 条目合并进
`<workspace>/.agents/hooks.json`（按 agy 的 `agy-customizations`
技能文档，这是工作区定制根）。注册是**硬性要求**——没有它 `Start`
失败，因为没有 hook 的 agy 是没有审批门的代理。转发器命令解析顺序：
`cfg.HookCommand`（测试/Local 显式设置）；Unix 默认先找守护进程可
执行文件旁的 `amate`、PATH 上的 `amate`；Windows 默认找同目录的
`amate.exe`、PATH 上的 `amate.exe`。两者都不回退当前可执行文件，
因为守护进程本身没有 `hook` 分派；桌面 Local 显式设置带平台引号的
当前可执行文件 + `hook`（避免误调用同名 GUI）。无可用入口时明确
失败，没有静默回退。

注册由**一个**覆盖整个注册表操作的全局锁协调——查找、引用计数、
文件 IO 和释放——因此同一工作区的并发会话绝不能拆分注册或交错
写入/恢复。凭据（`hookReg`）快照原始文件字节+模式，拒绝符号链接/
非常规 `.agents` 或文件、不可解析 JSON、JSON `null` 文档、不是
Amate 生成结构的既有 `"amate"` 键（错误提示用户移除或改名该键），
以及另一个会话存活时不同的转发器命令。既有 `"amate"` 键若精确匹配
Amate 自管结构（六个事件、固定 timeout、扁平/分组 handler，且命令
以 `amate`/`Amate`/`amate.exe`/`Amate.exe` 的 `hook` 转发器形式
结尾），视为异常退出残留并安全覆盖；快照中先剥离该残留条目，最后
一个 `Close` 绝不写回死转发器：若只剩该键则删除 `hooks.json`（保留
`.agents` 目录），若还有其它用户条目则恢复剥离后的内容与模式。最后
一个 `Close` 精确恢复原始字节/模式——但**仅当**文件仍持有 amate
写入的内容：如果期间被编辑（另一个工具、用户），释放只剥离我们的
条目并保留外来编辑，或如果无法再解析则保持文件不动。当 amate
同时创建了 `.agents` 和 `hooks.json` 时，它删除文件和目录——同样
仅当它们只持有 amate 写入的内容。已知限制：两个独立守护进程（例如
Local 桌面与 `amated`）共享同一工作区时没有跨进程租约，一方可能
接管另一方正在使用的自管条目，任一方退出都可能移除另一方的 hook
（agy 因而 fail open）；当前不引入租约或 sidecar 文件。`SessionStart`/`PreInvocation`/
`PostInvocation`/`Stop` 是扁平处理器列表；
`PreToolUse`/`PostToolUse` 是 `matcher: "*"` 分组处理器。
`PreToolUse` 设置 `timeout: 600`，因为手动审批会阻塞在人类上，远超
agy 默认 30s。

转发器退出契约（agy 文档）：非零退出或不可解析 stdout 会**失败
开放**，因此 `amate hook` 始终以 0 退出。对 `PreToolUse`，守护进程
不可达 / 非 200 / 无效或缺失 `decision` 都打印显式
`{"decision":"deny",...}`；其他事件降级为 `{}`。守护进程结果仅在
可解析为有效 hook 结果时回显（PreToolUse 的 `decision` ∈
allow|deny|ask|force_ask）。转发器 HTTP 超时是 120s。

## 隔离

- `internal/protocol`：无构建标签，仅标准库——所有目标安全。
- `internal/daemon`、`cmd/amated`、`cmd/amate`：仅宿主
  （`//go:build !android && !ios`）。
- 此协议的客户端消费者位于 `internal/client`（M1 后），只使用
  `internal/protocol` 类型。
