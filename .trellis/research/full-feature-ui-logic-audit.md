# 全量功能、界面与逻辑逐文件审计：参考实现与 Amate

决策问题：在不改变 Amate 现有行为契约的前提下，参考实现与 Amate 在功能、界面和运行逻辑上到底有哪些差异，哪些应进入后续 SDD 节点，哪些是明确的架构边界而非缺陷。

当前结论：全量清册已 100% 逐行核对；Amate 不存在新的 P0 级安全或数据一致性缺口。剩余差距集中在 4 个 P1 域（对话队列与富请求、终端与聊天交接、终端图形与流式图片、通用文件传输）和 10 个 P2 能力域（任意窗格布局、回环端口转发、Git 图、运行配置、SSH 主机发现、出站代理、保持唤醒、移动端应用锁与隐私幕、守护进程自安装/升级、终端输入法预编辑）。建议由用户从本文第 5 节的行为保持型候选节点中选择实施顺序。

审计日期：2026-12-29  
范围：只读审计参考实现与 Amate 的源代码、界面、协议边界、构建与支持文件；不修改 Go 源码，不新增实施 todo 或提交。  
证据与限制：逐文件清册共 2347 行（参考实现 2038、Amate 309），全部核对并校验通过；Amate 对照来自当前工作树的具体文件、函数与测试，参考实现行为来自其源码与配置模式。未在真实 Android/iOS 设备上执行交互验收，因此移动端平台插件与真机输入仍属待验证项。文中统一使用“参考实现”和分层名称，不记录外部名称、源码路径或代码包标识。

## 1. 100% 文件清点与核对深度

状态语义：对参考实现文件，`Covered` / `Partial` / `Gap` / `Non-Goal` 表示与 Amate 的行为对应程度；对 Amate 文件，`Covered` 表示该仓库文件已纳入对照清册并核对存在性，`Non-Goal` 表示构建、资源、文档或工具支持文件。

### 1.1 参考实现逐层清点

| 层 | 文件数 | Covered | Partial | Gap | Non-Goal |
| --- | ---: | ---: | ---: | ---: | ---: |
| 核心域源码 | 155 | 6 | 106 | 8 | 35 |
| 服务端源码 | 170 | 0 | 72 | 10 | 88 |
| 宿主源码 | 17 | 0 | 13 | 3 | 1 |
| 客户端源码 | 29 | 0 | 13 | 2 | 14 |
| 桌面界面源码 | 246 | 0 | 155 | 17 | 74 |
| 终端视图源码 | 8 | 0 | 5 | 1 | 2 |
| 移动共享核心源码 | 18 | 0 | 12 | 1 | 5 |
| 移动原生界面文件 | 276 | 0 | 83 | 5 | 188 |
| 协议模式与内置技能文档 | 17 | 0 | 17 | 0 | 0 |
| 测试、夹具、资源、文档、站点、脚本、打包与代码生成支持 | 1102 | 0 | 0 | 0 | 1102 |
| **合计** | **2038** | **6** | **476** | **47** | **1509** |

校验结果：清册 2347 行全部为已核对状态；参考实现状态和精确为 2038；Amate 共 309 行全部存在；缺失对照路径 0；裸路径归一化 0；状态与 scope 不匹配 0。

### 1.2 核对深度

| 核对深度 | 文件数 | 说明 |
| --- | ---: | --- |
| 深读 | 67 | 核心运行时与代理、服务端聊天/存储/工作树、客户端连接与聊天模型、桌面关键聊天/终端/设置模块、移动共享核心与生命周期/终端画布等逐文件读取正文 |
| 头部与声明核对 | 20 | 桌面界面与终端视图模块读取模块文档、声明及关键片段，未声称全文逐行读取 |
| 目录与源码目录核对 | 696 | 逐文件目录清册、模块声明、接口和关键行为片段核对（含后续协议模式与技能文档 17 行） |
| 测试/夹具目录分类 | 153 | 在 7 个活动源码层内对测试源文件逐文件分类；其余 430 个测试、夹具、录制数据在最终对账阶段按路径与用途分类 |
| 支持/资源/文档分类 | 1102 | 最终对账阶段确认非产品运行逻辑：430 测试/夹具/录制、285 界面资源与本地化、164 设计与说明文档、102 站点与演示站、48 视觉资源、24 构建/迁移/元数据、20 开发/端到端/发布脚本、18 仓库元数据、9 代码生成工具、2 安装打包 |

最终对账阶段的 1119 行明细：17 行 `Partial`（16 个二进制协议模式文件 + 1 个内置代理技能文档），1102 行 `Non-Goal`；无未知项。

### 1.3 Amate 逐层清点

| 目录/层 | 文件数 | Covered | Non-Goal |
| --- | ---: | ---: | ---: |
| 根目录（入口、平台文件、配置与文档） | 33 | 19 | 14 |
| `cmd/amate` 与 `cmd/amated` | 10 | 10 | 0 |
| `internal/daemon` | 88 | 88 | 0 |
| `internal/ui` | 87 | 87 | 0 |
| 其余 `internal/*` | 32 | 30 | 2 |
| `scripts` 与 `skills` | 4 | 3 | 1 |
| 资源与发布清单 | 2 | 0 | 2 |
| `.agents` / `.pi` / `.trellis` 项目记忆与代理工具 | 50 | 0 | 50 |
| `.github` 工作流 | 3 | 0 | 3 |
| **合计** | **309** | **237** | **72** |

Amate 的 237 个 `Covered` 文件包含实现源码、101 个 Go 测试文件和 2 个验收脚本；72 个 `Non-Goal` 是构建/发布/资源、项目记忆文档、工作流和工具配置。

## 2. 分层逻辑与界面对照

### 2.1 核心域、守护进程与持久化

- 参考实现以服务器持有的会话为单一权威：工作区、标签页、窗格、布局树、终端、代理、聊天、任务、团队、仓库快照和事件序列都在同一会话对象内，事件游标驱动多客户端视图；关系型数据库由去抖后台写入器持久化任务、审批、团队、运行记录和聊天行。
- Amate 的对应边界是 `internal/daemon/manager.go` 的 `NewManager`、`CreateSession`、`ResumeSession`、`ArchiveSession`、`finalizeStoppedSession`、`Abort`、`ResolveApproval`、`HandleAgyHook`、`Close`，`internal/daemon/store.go` 的 `AppendEvent`/`ReadEventsSince`/`LoadSessionsChecked`/`LoadSessionsStrict`，以及 `internal/daemon/lease.go` 的操作系统级独占锁。会话 ID 预留、单会话事件追加、稳定分页、损坏存储失败关闭、关闭时取消并排空受保护写入、审批取消与 Needs You 清理均有回归测试。
- 代理运行时由 `internal/daemon/pi_adapter.go`（原生 RPC）与 `internal/daemon/agy_adapter.go`、`internal/hookforward/forward.go`（PTY、工作区钩子、transcript 转发）实现；工作树由 `internal/daemon/worktree_ops.go`、`internal/daemon/worktree_settings.go` 和 `internal/ui/worktree_settings_ui.go` 承担；文件读写版本校验在 `internal/daemon/files.go`、`internal/daemon/file_ops.go`，图片上传在 `internal/daemon/images.go`，Git 操作在 `internal/daemon/git.go`。
- 结论：核心生命周期、恢复、安全关闭和审批语义为 `Covered` 或 `Partial`，无 P0。参考实现的聊天消息队列/替换编辑/分叉、任意布局树、任务与团队编排、多客户端共享终端焦点/选择权威、富聊天图片流水线与 SQL 后台写入器不在 Amate 现有实现中；前四项是明确差异，任务/团队属于 Non-Goal，关系型数据库写入器是持久化模型差异而非功能缺口。

### 2.2 协议、连接与状态流

- 参考实现用统一的二进制服务/消息模式定义握手、调用和服务端流，客户端有独立的连接对象、权威标识（服务器/运行时/会话）、事件游标、缺失恢复、终端帧组装、可靠流控、回环转发和可恢复文件传输。
- Amate 使用 `internal/protocol/types.go` 的 HTTP JSON 契约与 `internal/client/client.go` 的 `New`/`ListSessions`/`Events`/`StreamEventsOpen`/`StreamSessionsChanged`/`SendPrompt`/`ResolveApproval`；`internal/ui/conn.go` 的 `Connect`/`connectAs`/`beginWith`/`applyConnectIntent` 管理单活动主机与 `connGen`，`internal/ui/connection_loop.go` 的 `connectionStateKey`、`startConnectionLoop`、`startSessionEvents` 管理健康探测、自适应轮询、全局会话变更订阅、1 至 30 秒退避和连续失败降级；`internal/ui/state.go` 的 `SessionThread.ApplyEvent` 用单调 `Seq` 去重并恢复最后游标。
- 协议模式 16 个文件核对为 `Partial`：参考实现覆盖完整二进制 RPC 领域与版本化拒绝语义；Amate 的 JSON/SSE 覆盖核心会话、聊天、文件、Git、终端和管理流程，但不含二进制编码、调用表、双向流控、任务/团队/配对消息。客户端层的回环端口转发与通用传输管理器为 `Gap`；连接握手与流控恢复为 `Partial`。
- 已修复并保留的不变量：重连按 `LastSeq` 续流不重复事件，历史回放不产生未读，主机切换按 `connGen` 隔离旧回调，鉴权失败不当作断网重试，事件流未确认或失败时由自适应轮询兜底。

### 2.3 桌面界面、聊天、终端与检查器

- 参考实现桌面壳层包含多窗口/停靠布局、层叠设备-工作区-窗格树、右侧栏文件/变更/Git 历史/Git 图页签、完整聊天输入区、富审批与问题表单、流式图片缓存、可重绑快捷键目录、终端图形与鼠标追踪、运行配置、端口转发、保持唤醒、出站代理与 SSH 加设备流程。
- Amate 桌面与平板共享 `internal/ui/app.go`、`chrome.go`、`sidebar.go`、`sessions.go`、`agents.go`、`panes.go`、`workspaces.go`、`dialogs.go`、`palette.go`、`history.go`、`dirbrowser.go`、`notify.go` 与 `theme.go`；手机/平板按 `internal/ui/app.go:530` 的 `Wide(width) = width >= narrowBelow`（720 DIP 断点）切换为抽屉与 Inspector Sheet。视觉与交互已完成前序重制并保留 32 DIP 触控目标与 390×600 窄屏行为。
- 聊天状态机在 `internal/ui/state.go` 的 `SessionThread`、`internal/ui/chat.go` 的 `composerBar`/`approvalBar`/`approvalSelectBody`/`approvalInputBody`、`internal/ui/threadview.go`、`internal/ui/chat_navigation.go`、`internal/ui/chat_format.go`、`internal/ui/completion.go`、`internal/ui/images.go`。已具备流式 Markdown、工具折叠、80 行有界窗口、匹配查找、仅实时未读、阅读位置持久化、停止后只读历史与草稿保留、基础审批卡和 `@` 补全。
- 与参考实现的差距：输入区只有单草稿与运行中 steer，没有有序消息队列的暂停/恢复/替换编辑/分叉；审批只有基础允许/拒绝/问答，没有多步问题表单、计划审查、规则作用域与拒绝原因；图片已有基础上传、按 id 拉取与缩略图（`internal/daemon/images.go:71` `saveImage`、`:133` `uploadImage`，`internal/client/client.go:365` `UploadImage`/`:373` `GetImage`，`internal/ui/images.go:67` `ensureImage`/`:141` `imageThumb`），但没有有界缓存淘汰、每主机并发拉取限制、PNG 格式归一化与远端剪贴板图片暂存；终端在纯 Go 路径没有图形图层、鼠标追踪/选择区和完整软键行；终端输入法预编辑也没有独立组合区间与终端内嵌预编辑状态，应用级 IME 仅依赖 MyGo 文本输入/平台层（Partial），终端预编辑为 Gap。
- 终端与检查器实现位于 `internal/ui/term.go` 的 `TerminalWorkspace`、`renderPureTerminal` 与键分发，`internal/ui/term_mobile.go` 的 `renderTerminalPlatform`，`internal/ui/term_desktop.go` 的桌面插件路径，`internal/termemu/emu.go` 的纯 Go 屏幕网格/滚动历史/CSI 与 OSC 解析；检查器位于 `internal/ui/files.go`、`file_edit.go`、`git.go`（`gitBranchBar`、`gitHistory`、`gitCommitDetail`）、`inspector.go`、`brief.go`、`worktree_settings_ui.go`。已具备基础文件浏览/编辑版本校验、Git 分支/状态/历史/提交详情、工作树设置与移除前检查；缺 Git 图车道/过滤视图、任意窗格/停靠布局、运行配置、端口转发、保持唤醒、出站代理与终端图形。
- 快捷键与设置：`internal/ui/shortcuts_custom.go` 提供可重绑动作表与录制器，`internal/ui/settings.go`、`settings_preferences.go`、`settings_admin.go`、`settings_search.go`、`preferences.go`、`i18n.go`、`internal/config/config.go` 提供外观/主题/语言/字号/通知/终端/草稿/主机配置；参考实现的完整本地化资源与部分桌面设置页范围更广，已按目录核对归入 Partial 或资源 Non-Goal。

### 2.4 移动端与跨端边界

- 参考实现移动端是独立原生界面与共享核心库：前台恢复连接、后台挂起并断开、网络变化重连、非活跃时显示隐私幕、自身锁屏、设备撤销态、45 秒超时/1 秒重试、三标签路由、原生聊天问题表单/队列编辑、终端软键行与图形画布；配对、设备密钥、点对点传输与云端推送构成另一套身份架构。
- Amate 采用单一 Go/MyGo 响应式代码库：`main.go:95-101` 仅接入通知点击与 `OnDidBecomeActive` 前台刷新；`internal/ui/connection_loop.go` 管理连接健康与 SSE 重试；`main_mobile.go` 在 Android/iOS 关闭本地守护进程启动，保持纯局域网客户端；`internal/androidnet/androidnet.go` 与原生资源允许局域网明文 HTTP 连接 `amated`；`updater_mobile.go` 只检查发布信息并提示到发布页更新；`internal/ui/term_mobile.go` 使用纯 Go 渲染器。
- 移动端已具备：共享响应式抽屉/Sheet、390×600 布局、会话/代理/Needs You、聊天有界窗口与查找、草稿/通知开关、工作区/目录/工作树/过去会话入口、终端文本与控制键子集、局域网主机连接和后台会话通知点击直达。相关回归见 `internal/ui/app_test.go` 的 `TestNarrowDrawerAndSheet`/`TestResizeAcrossBreakpoint` 与 `internal/ui/feature_gaps_test.go` 的 `TestBackgroundNotificationsToggleAndClick`。
- 差距：移动端没有生物识别/密码应用锁与隐私幕（参考实现移动端的应用锁与隐私幕为 Gap，Amate 侧没有对应设置或窗口遮罩）；没有终端↔聊天上下文交接；没有后台挂起、网络变化回调、焦点/尺寸归还与设备撤销专用连接态；终端软键缺少粘滞 Ctrl、Shift-Tab、Home/End/Page/Delete 等，且纯 Go 路径无鼠标/选择范围/图形图层；草稿只有文本，不含附件与富编辑状态。
- 跨端边界：Amate 保留共享 MyGo v1 单视图/信号架构、32 DIP 触控目标、窄屏抽屉/Sheet、纯 Go ConPTY（Windows）与纯 Go 移动终端；不引入独立原生移动界面、跨语言绑定层、设备密钥存储或云端推送。上述属于明确 Non-Goal 或保留边界。

## 3. 优先级差距矩阵

### P0

无。已核对核心运行时所有权、租约互斥、关闭排空、审批取消、会话 ID 预留、持久化失败关闭、事件序号去重和模态/浮层优先级，未发现新的 P0 级数据损坏、双进程写锁或安全崩溃路径。

### P1

| 差距 | 参考行为 | Amate 证据与现状 | 影响 |
| --- | --- | --- | --- |
| 对话队列、消息编辑/分叉与富请求/问题表单 | 有界有序队列、暂停原因、替换编辑、分叉、问题表单分步校验、多选/自定义答案、审批选项作用域与拒绝原因 | `internal/ui/chat.go:942` `composerBar`、`:609` `approvalBar`；`internal/ui/state.go:69` `SessionThread`、`:253` `EventApprovalRequested`、`:415` `ApplyLocalApproval`；`internal/daemon/manager.go` `ResolveApproval`。当前只有单草稿/steer 与基础允许/拒绝问答 | 复杂代理交互受限，长回合并发输入易丢失意图 |
| 终端与聊天上下文交接 | 提供终端/聊天之间的交接协商、开始、取消、失败回滚和会话转换 | `internal/ui/term.go:124` `TerminalWorkspace.Mode`、`:946` `renderPureTerminal` 仅切换视图模式；`internal/ui/chat.go:942` `composerBar`、`:1017` `historySummaryReady` 只有停止后的摘要交接，不是双向运行中交接 | 无法把终端会话平滑转入富聊天或反向恢复 |
| 终端图形与流式聊天图片缓存/转换 | 终端图形图层、图片按 key 拉取与并发/缓存限制；聊天图片按 id 拉取、缩略图缓存、格式归一化与上传校验 | `internal/termemu/emu.go` 无图形/鼠标图层；`internal/ui/term_mobile.go:7` `renderTerminalPlatform` 与 `term.go:946` `renderPureTerminal` 只绘制文本网格；Amate 已有基础图片上传/按 id 拉取（`internal/daemon/images.go:71` `saveImage`/`:133` `uploadImage`，`internal/client/client.go:365` `UploadImage`/`:373` `GetImage`，`internal/ui/images.go:67` `ensureImage`/`:141` `imageThumb`），但缺有界缓存淘汰、每主机并发拉取上限、PNG 格式归一化与远端剪贴板图片暂存 | 纯 Go/移动端无法显示终端图形图像；长会话图片缓存无上限，大图/多图场景不可控 |
| 通用文件传输管理器 | 可恢复的上传/下载，进度、取消、重试、冲突替换与流式传输 | `internal/daemon/files.go:451` `ReadFile`、`internal/daemon/file_ops.go:32` `WriteFile`；`internal/client/client.go:365` `UploadImage`/`:373` `GetImage`；没有传输任务模型、进度/取消/续传或进度界面 | 大文件与跨设备文件流转只能靠单次读写，失败不可恢复 |

### P2

| 差距 | 参考行为 | Amate 证据与现状 | 影响 |
| --- | --- | --- | --- |
| 任意窗格/停靠布局 | 标签页、窗格拆分、移动、缩放、交换、停靠/合并/还原和布局命令 | `internal/ui/panes.go:37` `openSheet`、`internal/ui/workspaces.go:15` `openWorkspaceDialog`、`internal/daemon/manager.go` `CreateSession`；当前为侧栏 + 聊天/终端 + 检查器固定布局 | 多窗格并排工作流受限 |
| 回环端口转发 | 本地监听、端口探测、2 至 30 秒重试、运行状态返回 | `internal/client/client.go` 只有请求/SSE 客户端；`internal/daemon/workspace_http.go` 只有工作区 HTTP 操作；无本地监听与转发命令 | 无法把远端服务临时映射到本机回环 |
| Git 图视图 | 分支/提交图、车道、作者/日期过滤、选中提交文件与详情 | `internal/ui/git.go:889` `gitBranchBar`、`:939` `gitHistory`、`:979` `gitCommitDetail` 有分支/历史/详情，但无图车道与过滤界面 | 历史可视化与分支关系理解较弱 |
| 运行配置与仓库自动化 | 仓库声明的 setup/teardown/include 与可运行配置/脚本库、审批执行 | `internal/daemon/worktree_settings.go:45` `ReadWorktreeSettings`/`:66` `WriteWorktreeSettings`、`internal/ui/worktree_settings_ui.go:24` `worktreeLoadSettings`/`:51` `worktreeSaveSettings`；只有工作树设置，无运行配置 | 仓库级任务需手动执行 |
| SSH 主机发现与接入 | 发现 SSH 配置/主机、认证与远端会话启动 | `internal/ui/conn.go:58` `Connect`/`:144` `connectAs`、`internal/ui/host_transfer.go` 仅支持局域网 URL + 令牌；`internal/daemon/manager.go` 无 SSH 远端启动路径 | 不能通过 SSH 管理远端主机 |
| 出站代理设置 | 系统/无/手动代理 URL 设置页与连接应用 | `internal/client/client.go:51` `httpClient`/`:58` `streamClient`、`internal/ui/conn.go:58` `Connect`；配置只有局域网主机地址，无代理设置页 | 受限网络环境需外部系统代理 |
| 操作系统保持唤醒 | 持有/释放保持唤醒请求，失败回退开关 | `internal/ui/settings_preferences.go` 仅聊天/快捷键/重置偏好；`main_desktop.go` 无保持唤醒调用；无对应设置项 | 长回合时宿主可能休眠 |
| 移动端生物识别应用锁与隐私幕 | 启动/回前台解锁，切后台立即遮挡应用切换快照，失活时隐藏内容 | `main.go:98` `OnDidBecomeActive` 只清通知并刷新；`internal/ui/app.go` 无锁屏/遮罩信号；`internal/config/config.go` 无应用锁配置；`internal/ui/feature_gaps_test.go` 也无锁屏覆盖 | 移动端隐私保护不足 |
| 守护进程自安装/升级 | 服务安装、版本检查、替换安装与重启流程 | `internal/appupdate/appupdate.go:45` `Check`、`updater_desktop.go`、`updater_mobile.go` 只做客户端更新检查/发布页跳转；`cmd/amated/main.go` 无自升级路径 | 守护进程升级仍需人工安装 |
| 终端输入法预编辑与组合区间 | 终端预编辑合成状态、组合区间和候选处理；应用级 IME 与终端内嵌预编辑分层 | `internal/ui/term.go:946` `renderPureTerminal`、`internal/ui/term_mobile.go:7` `renderTerminalPlatform` 只处理文本网格与按键；Amate 无终端预编辑/组合区间状态，应用级 IME 依赖 MyGo 文本输入/平台层（Partial），终端预编辑对应 Gap | 复杂输入法在终端内无法正确组合与预编辑 |

清册中 47 个参考实现 `Gap` 文件全部映射到上述 4 个 P1 与 10 个 P2 能力簇；`Non-Goal` 是第 4 节单列的 1509 个文件边界，不与 `Gap` 重叠。桌面应用级 IME 另按 `Partial` 记录，终端预编辑按 `Gap` 记录。

## 4. Non-Goal 与架构边界

下表是明确不移植或不属于 Amate 产品缺口的范围，而不是遗漏项。

| 范围 | 不是缺口的原因 | Amate 边界与证据 |
| --- | --- | --- |
| 二维码/邀请码/设备密钥/点对点加密握手/云端中继/系统与云端推送 | Amate 明确采用可信局域网内的 URL + Bearer 令牌模型；身份配对与云中继超出当前产品边界 | `internal/ui/conn.go:58` `Connect`/`:144` `connectAs`、`internal/ui/host_transfer.go`、`internal/config/config.go`、`internal/ui/settings_admin.go` |
| 其他代理的通用聊天协议与额外代理适配器 | Amate 只支持 `pi` 原生 RPC 与 `agy` PTY+hook+transcript，不扩展其他代理或通用协议 | `internal/daemon/pi_adapter.go`、`internal/daemon/agy_adapter.go`、`internal/hookforward/forward.go` |
| Team/Swarm/Army/Tasks 等编排与任务面 | 项目约束明确只有扁平会话与六个协作原语，不递归生成子团队或自动循环军团 | `cmd/amate/main.go`、`cmd/amate/cli_session.go`、`internal/mcp/server.go`、`skills/amate/SKILL.md` |
| 关系型数据库迁移脚本与专用后台写入器 | Amate 使用线程安全文件存储：单会话追加日志、元数据原子写入、每会话序号恢复与独占租约；对应行为已按文件存储契约验证 | `internal/daemon/store.go`、`internal/daemon/lease.go`、`internal/daemon/manager.go` |
| 独立原生移动界面与跨语言绑定层 | Amate 有意维持单一 Go/MyGo 响应式代码库，桌面/平板/手机共享视图、信号与状态机 | `main_mobile.go`、`internal/ui/app.go:530` `Wide`、`internal/ui/term_mobile.go:7` `renderTerminalPlatform`、`internal/androidnet/androidnet.go` |
| 非纯 Go 的 Windows 伪终端与移动终端实现 | Amate 保持纯 Go 构建与移动端无原生终端依赖；桌面真实窗口可选用 MyGo 桌面终端插件，无头与移动使用纯 Go 模拟器 | `internal/daemon/terminal_windows.go`、`internal/termemu/emu.go`、`internal/ui/term_desktop.go`、`internal/ui/term_mobile.go` |
| 参考实现的测试、夹具、录制数据、设计文档、营销站点、发布脚本、安装打包、界面资源与代码生成工具（1102 行） | 这些不是 Amate 产品运行行为；其中视觉资源用于对照证据，测试/录制用于行为验证 | 全部记录在最终清册的 `Non-Goal` 行，按 1.2 节分类核对 |
| 单活动主机/单会话流模型 | Amate 以当前连接与活动会话为中心，支持多主机保存与主机切换，但不同时展开参考实现的多设备并行连接与多客户端共享终端焦点/尺寸 | `internal/ui/conn.go:239` `beginWith`、`internal/ui/connection_loop.go`、`internal/ui/state.go`、`internal/ui/sessions.go` |

## 5. 行为保持型候选 SDD 节点

以下节点均要求保持 MyGo v1 单视图/信号架构、现有关闭与租约安全、`SessionThread` 事件归约、80 行有界窗口/查找/未读/草稿、32 DIP 触控目标与 390×600 窄屏行为；不引入配对、云端推送、额外代理或任务编排。

### 候选节点 1：对话队列、编辑、分叉与富请求表单

- 范围：在协议、守护进程、客户端与共享聊天界面中增加有界有序消息队列、运行中 steer/暂停/继续、替换编辑与分叉；把审批扩展为问题表单（多题、选项、自定义答案、必填/数字校验）和计划审查/选项作用域/拒绝原因。
- 目标文件：`internal/protocol/types.go`、`internal/daemon/manager.go`、`pi_adapter.go`、`agy_adapter.go`、`internal/client/client.go`、`internal/ui/state.go`、`chat.go`、`threadview.go`、`completion.go`、`chat_navigation.go`。
- 验收：队列在重连和重启后可恢复，编辑/分叉失败可回滚；问题表单键盘与 390×600 可用；审批乐观回答与迟到解决事件不重复/不回归；现有会话、查找、未读、草稿、race 与 `go vet` 全部通过。

### 候选节点 2：终端图形、输入法预编辑、流式图片缓存与终端↔聊天交接

- 范围：在纯 Go 终端模拟器与移动/桌面渲染器中加入终端图形图层、完整软键/选择能力以及终端输入法预编辑与组合区间处理；聊天图片支持按 id 拉取、并发限制、缓存淘汰、PNG 归一化与上传校验；实现终端与聊天之间的交接协商、取消和失败回滚。
- 目标文件：`internal/termemu/emu.go`、`internal/ui/term.go`、`term_mobile.go`、`term_desktop.go`、`internal/daemon/images.go`、`manager.go`、`pi_adapter.go`、`agy_adapter.go`、`internal/ui/images.go`、`chat.go`、`internal/client/client.go`。
- 验收：大图/多图场景缓存上限生效，断线重拉不泄漏 goroutine；交接失败不覆盖原会话与草稿；终端查找/复制/键盘焦点不回归；终端输入法预编辑与组合区间在桌面/移动可正确提交与取消，应用级 IME 不回归；既有图片上传与草稿测试、race 全部通过。

### 候选节点 3：通用文件传输与回环端口转发

- 范围：增加可恢复的上传/下载任务（进度、取消、重试、冲突替换、断线续传）与本地回环端口转发（监听、探测、2 至 30 秒退避、取消清理），并在客户端/守护进程/检查器暴露状态。
- 目标文件：`internal/protocol/types.go`、`internal/client/client.go`、`internal/daemon/files.go`、`file_ops.go`、`workspace_http.go`、`cmd/amated/main.go`、`internal/ui/files.go`、`workspaces.go`、`conn.go`。
- 验收：断线后续传不重复写入，取消删除监听并释放端口，冲突替换遵循显式确认；不泄露令牌，保持现有文件路径保护与版本校验；race 与跨平台构建通过。

### 候选节点 4：工作区窗格布局、Git 图与运行配置

- 范围：在固定响应式布局之上增加可序列化/可恢复的窗格拆分、移动、缩放与交换命令；评估并实现 Git 图车道/过滤/提交详情增强；增加仓库声明的运行配置与审批执行。
- 目标文件：`internal/protocol/types.go`、`internal/daemon/manager.go`、`git.go`、`worktree_ops.go`、`worktree_settings.go`、`internal/ui/panes.go`、`workspaces.go`、`git.go`、`worktree_settings_ui.go`。
- 验收：布局变更可保存并在重启/重连后恢复，窄屏降级不破坏 390×600；Git 大仓历史渲染有界；运行配置默认不自动执行，必须显式批准/信任；现有快捷键、抽屉/Sheet 与工作树保护测试通过。

### 候选节点 5：宿主接入、出站代理与移动端防护

- 范围：按产品确认决定是否加入 SSH 主机发现/连接与出站代理设置；实现操作系统保持唤醒持有/释放；在移动端增加生物识别应用锁、隐私幕、后台挂起/网络变化与连接恢复语义。
- 目标文件：`main.go`、`main_desktop.go`、`main_mobile.go`、`internal/ui/conn.go`、`host_transfer.go`、`settings_preferences.go`、`internal/config/config.go`、`internal/client/client.go`、`internal/androidnet/androidnet.go`。
- 验收：应用切后台立即遮挡且恢复需解锁，锁屏不影响网络重连；保持唤醒失败回退设置；代理/SSH 配置与现有局域网主机隔离；真机 Android/iOS 至少完成锁屏、后台恢复与窄屏交互验证；现有测试与 race 通过。

## 6. 待用户决策

1. 第 5 节 5 个候选节点优先实施哪些，是否按 1→2→3→4→5 顺序推进。
2. 任意窗格/停靠布局是否进入 Amate 产品范围，还是在固定响应式布局上只补必要窗格操作。
3. SSH 主机发现与出站代理是否保留在 Amate 的本地局域网模型之外；若保留为 Non-Goal，需在规格中明确。
4. 移动端应用锁采用原生平台能力还是仅应用内遮罩，以及是否需要后台挂起/撤销连接状态。
5. 后续实施是否继续遵守当前边界：不加入配对/云推送、额外代理、任务/团队编排，并保持本地不推送、不发版直到单独确认。
