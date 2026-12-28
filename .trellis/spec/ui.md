# Amate 客户端 UI

MyGo 客户端是单代码库原生应用（`main.go` + `internal/ui`），通过
`internal/client` 以局域网 HTTP+SSE 与 amated 通信。目标平台
`darwin/universal`、`windows/amd64`、Android；**无二维码配对**——
端点为连接弹窗中的 URL + 可选令牌，或 `AMATE_DAEMON_URL` /
`AMATE_TOKEN`。桌面端另有**内置零配置 Local 模式**：进程内
`127.0.0.1:0` 随机令牌 amated，首启自动连上 `Local (This Machine)`。
桌面/平板（≥720 DIP）与手机（<720 DIP）共享同一视图代码，窄屏
只是响应式呈现差异。

客户端面向 MyGo v1（`github.com/egoist/mygo@v1.0.0-beta.16`）：
视图只运行一次，变化状态用 `ui.Signal`，变化子树用
`ui.Show`/`ui.For`/`ui.Dynamic`/`ui.DynamicOn`；后台工作经
`Context.Post` 回 UI 线程。外壳采用 Amate 自有视觉体系；令牌推导
与尺寸研究见 `.trellis/research/ui-design-tokens.md`。

## 分层

| 包 | 角色 | 约束 |
| --- | --- | --- |
| `internal/protocol` | 共享线上类型 | 仅标准库 |
| `internal/client` | HTTP+SSE 客户端 | 仅标准库 |
| `internal/termemu` | 纯 Go VT100 模拟器 | 仅标准库 |
| `internal/ui` | 状态机 + 视图 | protocol、client、mygo |
| `internal/config` | 跨平台配置/主机持久化（0700/0600、原子写、memory-only 降级） | 仅标准库 |
| `main.go` | 窗口 + 环境接线 | 仅 MyGo |
| `main_desktop.go` | 桌面进程内 Local daemon 启动/回收 | `!android && !ios`，可导入 daemon |
| `main_mobile.go` | 移动空实现（零 daemon 依赖） | `android || ios` |

仅宿主代码（`internal/daemon`、`cmd/`）带 `!android && !ios`；
`internal/daemon` 支持 Windows 编译：共享 agy 生命周期在
`agy_adapter.go`，PTY 传输按平台拆分（Unix `creack/pty`，Windows 纯 Go
ConPTY 且 `CGO_ENABLED=0`）。Windows 上 agy 与独立 shell 终端共用同一
ConPTY 传输（`startWindowsConPTYProcess`/`winAgyProcess`），通过
`termProcess` 把 Wait/Terminate/Kill/ProcessExited 接入终端生命周期；
独立 shell 真实支持交互输入、Ctrl+C、resize（`ResizePseudoConsole`）
与 bounded 删除，旧版系统缺少 ConPTY 入口时明确报错而不 panic。
`internal/androidnet` 是 Android 原生模块，仅由 `main_android.go` 引入，
贡献 `usesCleartextTraffic=true` 与允许明文的 `networkSecurityConfig`，
使 APK 可直连局域网 HTTP amated。桌面入口在启动 UI 前分派 `hook` 参数，
Local 显式传入带平台引号的 agy hook 命令。

## 主题与图标（`theme.go`、`icons.go`）

- 全部界面使用 MyGo v1 原生 Go 视图与样式，不新增外部运行时或
  脚本层。视觉方向是克制的编码工作台：以紧凑的中性表面阶梯
  区分画布、外框、卡片与浮层，配 1 DIP 细描边、柔和多层阴影和
  低饱和语义 tint，而不是给每个区域都铺同一种灰卡片。
- 五套 Amate 风格方案（GitHub Dark 默认、Tokyo Night、
  Catppuccin Mocha、Gruvbox Dark、GitHub Light）由
  `themeForScheme(sc, density)` 生成 `ui.Theme`；`ApplyTheme` 即时
  更新全局 token、`Context.SetTheme` 并 bump `themeKey` 重建视图；
  侧栏底栏日/月图标保留为暗/亮快捷切换（GitHub Dark/GitHub Light），
  完整五套与字号/密度在 Settings → Appearance。
- 表面阶梯：暗色画布 `#0d1117`、chrome `#090c10`、raised
  `#161c24`、popover `#1d2430`；亮色画布 `#f7f8fa`、chrome
  `#eef0f3`、raised/popover 为白色。标题栏、侧栏、图标轨、检查器
  外壳用 chrome；工作区画布用背景色；聊天卡片、工具卡、审批卡、
  Settings 分组卡与输入条用 raised；弹窗/浮层/激活 pill 用 popover
  并配 `shadowFloating`/`shadowCard`/`shadowSoft` 三级柔和阴影
  （按主题明暗重建）。`accentSoftColor`、`successSoftColor`、
  `warningSoftColor`、`dangerSoftColor` 由当前方案语义色派生，用于
  徽章、运行条、错误卡、成功反馈和选中态，避免整块高饱和色块。
  外壳几何保持不变：标题栏 38 DIP、手机顶栏 48 DIP、图标轨
  40 DIP、检查器头 28 DIP。
- 密度 `comfortable|compact` 除主题 `Spacing`（4/3）外，还真实改变
  侧栏内边距、分区头高度（32→28）、工作区组行高（34→30）与会话
  行高（40→34），切换后立即可见；字号 12–18 通过 `SetZoom(fs/14)`
  生效并持久化。
- 语义色：chrome（侧栏/标题栏）、raised（气泡/卡片/芯片）、
  popover（弹窗）、hover/selected 淡色层、`inputBorderColor`、
  `deepTerminalBg`+`terminalFg`（两模式同深的工具输出/终端面）。
  文字/弱化文字对比度 ≥4.5:1（`theme_test.go` 直接断言主题结构）。
- 图标为 16×16、`stroke-width 1.5` Lucide 风 `ui.SVG`，
  `currentColor`；纯图标按钮一律带无障碍 `Label`。`iconDot`
  的圆填满 viewBox，元素尺寸即实际圆点直径。
- **控件原语（`primitives.go`）**：所有次级交互走
  `ui.ButtonBase` 的 ghost 系列（`ghostButton`/`ghostPillButton`/
  `ghostIconButton`/`ghostIconButtonNarrow` + `ghostStyle`/
  `ghostPillStyle`/`ghostIconStyle`/`ghostIconActive`/
  `ghostIconNarrow`）——透明底、无默认灰框、无双层边框，
  hover/pressed/focus 统一；禁用态沿用主题自动减淡。
  容器内嵌输入用 `borderlessInputStyle()` 去自身边框/背景，
  由容器 `FocusWithin` 画焦点环。分段控件统一使用
  `segmentControl`（`ui.SegmentedBase` 原生 radio 语义 + 内凹
  chrome 轨道 + popover 激活 pill + 小阴影，保留方向键/Home/End
  与无障碍标签；长度按内容收紧，填满模式只用于 Git 视图切换）。
  共享视觉原语还有 `surfaceCard`（raised 底 + 细边 + `shadowCard`）、
  `softBadge`/`neutralBadge`（语义 tint 胶囊标签）、`iconTile`
  （柔和色底图标块）。Chat 用户气泡为右侧 accent tint 气泡；
  工具/审批/错误卡用 raised 或语义 tint 卡面；composer 为圆角
  浮起输入条与圆形主发送按钮。Settings 七段导航、分组开关卡、
  主机/主题卡和弹窗统一走上述表面与阴影层级；Brief 阅读视图用
  紧凑统一的 Markdown 标题字号；Files 文件元信息行允许换行，
  避免窄检查器中 `Preview Markdown` 等操作被挤出可点击区域。

## 连接状态机与 Local 模式（`conn.go`、`settings.go`）

- `connState`：`setup`（未配置，首启卡）| `connecting` |
  `offline`（有存档主机不可达，或桌面端远程拨号失败时 Local
  可用）| `online`。**首启绝不自动拨号默认
  `127.0.0.1:7777`**；桌面端即使没有存档主机，远程失败也进入
  Offline 卡以提供 `Switch to Local`，移动端首启失败仍留在
  setup 内联报错。
- 启动优先级：`AMATE_DAEMON_URL`（transient，不落盘、令牌不进
  表单）→ 已保存 `ActiveHostID`（成功才重选）→ 桌面内置
  `SetLocalEndpoint`（Local 自动连接，不落盘、不覆盖存档选择）
  → `setup`。移动端无 Local，落 `setup` 首启卡。
- 拨号请求不可变（`connectReq` 捕获 name/url/token/hostID/intent），
  `RetryHost` 原样重放最后请求；`intentSave` 仅健康成功后一次
  原子 `UpsertAndActivate`；`intentHost` 连上即用请求身份，写盘
  失败不改显示主机。`connectedURL` 信号记录当前成功连接的 URL，
  `isConnectedURL` 是 Active 标记与 Local 状态点的唯一依据（不读
  持久化 `ActiveHost`，所以 Local 与已存档远程不会同时 Active）；
  侧栏/设置点击已激活的 Local 是纯 no-op（不重拨）。
- `hostsVer` 版本信号在 `SetConfigStore`、保存成功、删除后
  `reloadHosts()` 自增，Settings 通过 `ui.DynamicOn(hostsVer)`
  从 store 重建已保存主机列表（不再在视图创建时一次性读取，
  也不把令牌放进列表 key）。
- Settings 的增/改主机表单使用独立于连接弹窗/首启卡的
  `hostFormName/URL/Token` 信号；取消编辑、关闭 Settings、切换
  主机、删除当前编辑主机或保存成功都会清空表单与 `editHostID`，
  旧令牌/编辑 id 不会泄漏到后续提交。`connectHost` 只按请求
  拨号，不改写连接表单字段；新提交的 Connect 永不带
  `editHostID`。
- `persistErr`：连接成功但写盘/选择失败时，在线工作区顶部显示
  一条极细可关闭的琥珀色提示条（`chatPane` 顶部，空时不占
  空间），Settings 页底部同步显示。
- `actionErr`/`actionCanRetry`/`actionRetry`：核心操作失败（发送
  提示、停止/按键、审批、删除会话、移除终端、SSE 流失联）在聊天
  模式 composer 上方、终端模式 `terminalBody` 顶部/Settings 顶部
  持久显示可读错误（含实际错误原因），带
  `Retry`（重放原操作）与 `Dismiss error`。错误按操作 scope 隔离，
  `callError` 用每 scope 操作序号与有效性谓词丢弃迟到回调；切换
  会话会使旧会话的 Retry 失效，新的成功提交会清除过时 Retry，新的
  失败会替换同 scope 旧错误。发送提示失败恢复 composer 草稿；若
  用户在重试前编辑了草稿，Retry 仍只重放原失败请求并保留已编辑
  草稿，重试成功后才清空对应草稿。`callError` 仅在当前连接代数存活
  且非取消时写入，切换主机时清空；Directory Browser 失败保留实际
  原因并提供 `Retry`；会话列表刷新失败在侧栏显示实际错误详情并在
  后续成功刷新后清除。新建会话错误仍在弹窗内持久显示与重试。
- 首启卡（`firstRunCard`）：主机名/URL/Token 表单 + Connect &
  Save + “Use localhost (127.0.0.1:7777)”；错误摘要内联，
  技术细节默认折叠（`safeDetail` 仅给安全原因，暴露
  userinfo/query 的 URL 与令牌绝不上屏）。卡片位于全高可滚动
  容器内并垂直/水平居中，窄屏仍可滚动到全部操作。
- Offline 卡：`Offline · 主机`（`connHost` 脱敏）、错误摘要、
  折叠 Details、`Retry` / `Open Settings`，桌面端另有
  `Switch to Local`。离线/关于页只显示 `connHost` 的 host:port，
  不显示原始端点 URL。Offline 卡与首启卡共用居中可滚动容器。
- **Settings 中心**（整列替换工作区）：固定七分区左导航
  `Connections` / `Appearance` / `Agents` / `Chat & Composer` /
  `Sidebar` / `Shortcuts` / `About`（窄屏改为自动换行的分段
  导航，390 DIP 常规字号下两行、18 DIP 字号下三行，全部标签可见）；
  `← Back` 与右上角 `×` 均可关闭并清理编辑态。Connections 顶置只读 **`Local (This Machine)`**（带
  `Built-in` 标记，不可删，非激活时提供 `Switch to Local`），其下
  为已保存局域网主机（唯一 Active 标记 / 非激活时 Connect / Edit /
  Test / Delete）与新增/编辑表单（保存也走 intentSave）；完整
  分区细节见下文“Settings 中心”一节。
- 侧栏 Host 区：顶行仅显示状态点（绿/琥珀/灰）+ 主机名 + 连接/
  刷新图标。**Local 已连接时合并为唯一可点击的当前主机行**
  （标签 `Local host: Local (This Machine)`，点击已激活 Local 为
  no-op）；连接远程/离线/未配置时保留当前主机行，并在其下
  置顶只读 **Local (This Machine)** 切换入口（点击拨 Local，
  不可删，不落盘；Local 随机令牌绝不出现在 UI/表单/配置文件
  中）。**红色错误文本不进侧栏**。底栏为设置入口 + 连接状态
  词（online 绿 / offline 琥珀 / 其余弱化）。

## 外壳布局（断点 `Wide(w)=w≥720`）

**宽屏**：38 DIP chrome 标题栏（侧栏折叠、标题+分支芯片、
`Chat|Terminal` ghost 分段、`+` 新建会话、检查器折叠、关闭会话）
＋三列 `ui.Split`：可拖拽/折叠左侧栏（180–360，默认 248）、
中央工作区、可拖拽/折叠右侧检查器（220–480，默认 320）＋最右
固定 40 DIP 图标轨道（Files/Git/Diff/Brief + agy PTY；点击已开
项折叠，轨道保留；激活项柔和底+左侧 2 DIP 强调竖条）。**Host
区归属左侧栏**（状态点+主机名+Connect+Refresh 图标，桌面端
Local 已连接时合并为单行、远程时置顶切换行），标题栏不重复；`+` 新建会话为顶栏唯一入口
（宽屏 Sessions 分区头不重复，仅手机抽屉保留）；空工作区（在线
无会话）显示“Choose a session, or create a new one.” + New
session，Offline/Setup 卡替换整个工作区容器。侧栏底部 36 DIP
footer（顶边分隔线：设置/主题切换/连接状态词）。检查器
首行统一 28 DIP `viewer_header`（图标+名称+分支/路径元信息+刷
新+关闭）。连接与新建会话表单为 `ui.Dialog` 弹窗。

**720 宽度不变量**：外层 `Split.Second()`
`FirstMin:421`（侧栏180+线1+工作区240 取定保底）、
`SecondMin:220/SecondMax:480`；内层
`FirstMin:180/FirstMax:360/SecondMin:240`；两栏同开实测
180+1+240+1+258+40=720，fit 的最小值优先保证永不溢出。
**窄宽屏折让**：宽屏但 `<960` 时打开检查器自动折叠左侧栏
（`openPane` 读 `winSize`），保证阅读区与检查器空间；用户可
手动重开。

**窄屏**：48 DIP 单行顶栏（抽屉、标题、可点击的 Needs-you 铃铛
（打开抽屉）、`Chat|Terminal`、连接状态点（32 DIP 触控目标，主机名
在抽屉）、Inspector、关闭会话）；侧栏在 `mobile.Drawer`（内含完整
host/Connect/新建入口）；Inspector 开 `mobile.Sheet`——顶行为横
向图标面板选择器 + 共享刷新 + 关闭，内容与宽屏检查器共享。

## Chatbox 呈现与 Q&A 契约（`chat.go`、`chat_format.go`、`state.go`）

- **代理提问与工具权限分离**：`select`/`confirm`/`input`/`editor`
  统一标为蓝色 `Agent question`（副标题按 kind 显示），
  `tool_permission` 标为琥珀色 `Tool permission`；不得笼统显示
  `Approval needed`。四种代理提问与工具权限在 UI 上有独立卡片。
- **Select**：选项必须纵向堆叠为全宽、带序号的可点卡片（不得用
  横向 `ScrollX` 胶囊），点击选项立即提交；同时提供 `Custom answer`
  输入框与 `Send answer` 按钮，允许不选预设项直接输入回复。
- **Confirm / Input / Editor**：`confirm` 显示标题、说明与
  `Yes`/`No`/`Cancel`；`input`/`editor` 显示提示文案、
  `Your answer` 输入区、`Submit`/`Cancel`；`editor` 为多行输入并
  支持 Cmd/Ctrl+Enter 提交。
- **Tool Permission**：显式显示 `Tool` 名称与格式化后的等宽参数/
  命令预览（限高可滚动），再提供 `Allow`/`Deny`/`Cancel`。
- **回答留痕**：任何提问或审批解决后，卡片不得凭空消失；时间线
  追加一条简洁的 `Answered`（或 `Cancelled`）记录，包含问题摘要
  （`Agent question`/`Tool permission` + 标题）与用户选择/决定。
  本地成功解决立即记录，随后到达的 `approval.resolved` 按
  `RequestID` 幂等，绝不重复追加；选择/拒绝/取消都必须留下记录。
- **状态与工具卡**：`StatusRunning` 显示实时状态条
  （等待首 token、流式回复、思考中、工具执行），并实时展示 pi
  `setStatus`/`notify` 进度（剥离 ANSI，按 `statusKey` 清除；空
  `status` 的 `status.changed` 只更新 `Progress`，绝不改变生命周期
  状态或让空闲会话误发 `steer`；仅真实的 `StatusIdle` 会话可用
  `Idle` 状态条展示启动进度（待审批等非 idle 状态绝不误标为
  `Idle`，也不显示 `Running…`/`waiting for the first token`）。
  pi 的 `message_end` 错误
  （`stopReason=error`/`errorMessage`）立即结束 `StatusRunning` 并
  展示完整错误卡片，`agent_end` 也立即落定并展示完整回复，绝不
  无限停在 `waiting for the first token`。Thinking 卡片
  流式时显示 `Thinking...`、结束后显示 `Thinking` 并可折叠。
  折叠工具卡用人类可读摘要（命令/路径/pattern，不直接吐原始
  JSON）；展开后的参数与输出在限高滚动容器内，保留 `Raw`
  切换。
- **回复与错误**：Assistant 回复完成后提供 `Copy` 按钮与 `Copied`
  反馈，过滤空占位行；Markdown 代码块使用 MyGo 内置复制按钮并
  自动换行长行（`WrapCode`），不会在窄屏/检查器内裁切；错误
  卡片显示可读原因（运行时错误含解析路径、argv、退出码与 stderr），
  并在适用时提供 `Retry` 与 agy 的 `Open Terminal`。
- **Composer 与发送失败**：Composer 为增长受限的多行 `TextArea`
  （`Lines(1,8)`、`MinHeight(0)`）：`Enter` 发送、`Shift+Enter`
  插入换行、Cmd/Ctrl+Enter 也提交；运行中发送保持 steer 语义并显示
  `Steer — interject while running…` 等随发送模式变化的短占位提示
  （避免平板窄栏换行裁切）与 `Stop`；发送
  失败必须在输入框上方持久显示错误（含实际原因、`Retry`、
  `Dismiss error`），恢复草稿而不是静默丢弃。
- **长对话导航**：线程 `ScrollView` 绑定 `ChatScroll`；离底部超过
  阈值时在消息区与审批/输入区之间显示 `Scroll to bottom` 按钮，
  点击平滑滚动到最新消息。
- **适配器链路**：pi 的 `extension_ui_request`
  `select`/`confirm`/`input`/`editor` 与响应 JSON（`value`、
  `confirmed`、`cancelled`）完整往返；`notify`/`setStatus` 进度不影响
  生命周期状态且空闲首条消息发送 `prompt`；`message_end` 错误与
  `agent_end` 落定立即展示完整错误/回复；agy `PreToolUse` 人工审批
  携带 `ToolName` 与 `ToolArgs` 并支持 allow/deny/cancel。
- **回归测试与截图**：`chat_qa_test.go`、`chat_more_test.go` 以
  真实 `ui.NewTester` 覆盖上述点击提交、自定义回答、取消留痕、
  工具权限、运行状态与实时进度、异步 SSE 重连/replay、流式气泡
  打开期间的纯进度更新、复制、多行发送与回到底部；适配器测试覆盖
  pi `prompt`+`streamingBehavior` 空闲/活跃语义、`user.message` 与
  响应同批到达时的顺序、`message_end`/`agent_end`/仅错误/迟到
  settled、多 assistant 内容与空 `text_end`、stderr/秒退诊断、
  Windows `.cmd` shim RPC 与 agy 人工审批参数；
  `TestRenderChatShotsV027` 与 `TestRenderFullShots`
  （`AMATE_SCREENSHOT_DIR` 驱动）渲染桌面、平板与手机关键状态。

## 工作区侧栏与目录选择器（`sidebar.go`、`dirbrowser.go`）

- **Workspace 分组**：`config.Workspaces []WorkspaceConfig`（`Host`、
  `Path`、`Name`、`Collapsed`）原子持久化；`Host` 是稳定无凭据的
  端点身份（Local 固定 `local`，不受随机端口重启影响；其余为规范化
  `endpoint:<scheme>://<host:port><path>`，删除重建或编辑 URL 后复用
  主机 ID 也不会继承）。`hostKey` 为响应式信号，切换连接与 Health 成
  功后立即刷新分组；未连接时为空，绝不回退到 Local。侧栏只显示当前
  主机的分组，切换主机清空目录浏览器与旧主机 cwd，即使新主机无会话
  也不残留旧组。`Store.AddWorkspace` 与侧栏共用 `internal/hostpath`
  路径身份去重（同主机 Windows 忽略大小写/分隔符，Unix 区分大小写与
  尾随空格），保留首次记录原始路径字节供请求使用，每个会话最多归属
  第一个匹配组。
  默认按工作区文件夹分组，组头显示 12×12 居中 SVG chevron、文件夹
  名、分支与状态摘要（会话数/running/needs you），点击组头折叠并
  落盘；组头 `+` 以该路径预填 cwd 新建会话（请求保留原始字节），
  `×` 移除分组（会话回落到 Sessions 列表，不删除后端会话）。未匹配
  分组的会话列在常规 `Sessions (N)` 下；分组开启且没有未分组会话时
  不渲染 `Sessions` 标题（手机抽屉的新会话入口并入 Workspaces 标题
  动作），仅平铺模式或存在未分组会话时显示对应标题。
  `SidebarGrouped` 关闭时全部平铺。结构刷新显式订阅
  `sessionsVer`/`workspacesVer`/`sidebarGrouped`；流式文本增量不递增
  `sessionsVer`，仅标题/分支/状态变化时重建侧栏。
- **主机路径语义**：`internal/hostpath` 按主机 OS 做词法处理（不依赖
  客户端 `filepath`）：Windows 盘符/UNC/反斜杠/大小写不敏感，Unix
  大小写敏感；路径原始字节（包括尾随空格）不被 `TrimSpace` 改写。
  目录 API 仍拒绝 UNC/设备命名空间请求，UNC 仅作为本地词法工具兼容。
- **Needs you 聚合**：`needsYouKey` 必须区分同一会话的多条待处理项
  （不能只用 `SessionID`）；点击条目选中会话并切回 `Chat` 模式。
  `refreshNeedsYou` 失败在侧栏显示 `Could not refresh Needs you: …`
  与 `Retry`，后续成功清除；审批解决/提示发送/中断成功及轮询后立即
  刷新列表。手机顶栏铃铛可点击打开抽屉。
- **目录选择器**：`ui.Dialog` 模态，调用 `Backend.FSDirs`
  （`GET /api/v1/fs/dirs`）浏览主机目录；含面包屑/当前路径、`Up`、
  `Home`/盘符快捷位置、过滤框、仅子目录列表（Git 仓库带图标/徽
  章）、`Select Folder` 主按钮、`Cancel` 与右上角 `×`。加载中、
  失败或已关闭时清空旧路径/列表并禁用 `Select Folder`；序号使迟到
  响应失效；导航（Up/面包屑/快捷位置/子目录）清空上一层过滤词；
  `×`/Cancel/Esc/遮罩关闭走同一清理（从 `Browse…` 进入时回到 New
  session 并保留原输入）。弹窗宽度随窗口收敛，390/720/1280 下输入
  框、面包屑、快捷位置与按钮均有非零尺寸且在窗口内。`+ New Workspace` 选择后持久化
  当前主机工作区；New session 的 `Browse…` 选择后回填 cwd 并返回
  新建会话弹窗。
- **统一关闭入口**：Connect / New session / Directory Browser 弹窗
  均有右上角 `×` + `Cancel`（保留 Esc/遮罩关闭）；Settings 视图
  除 `← Back` 外有右上角 `×`；侧栏每个会话行末尾有 `GroupHover`
  （无悬停/触屏常显）的 `×` 关闭会话按钮（`Close session: …`）；
  每个工作区组头有 `+`/`×`；检查器头部保持刷新与 `×`。

## Settings 中心（`settings.go`、`settings_preferences.go`、
`preferences.go`、`agents.go`、`theme.go`）

- **七分区导航**：`Connections` / `Appearance` / `Agents` /
  `Chat & Composer` / `Sidebar` / `Shortcuts` / `About`；桌面/平板
  为左侧导航 + 可滚内容两栏，窄屏为自动换行的分段导航（390 DIP
  常规字号下两行、18 DIP 字号下三行，七个标签全部可见且不截断）；
  `← Back` 与右上角 `×` 均可关闭并清理编辑态/确认态；所有新增偏好字段持久化到
  `internal/config`（`config.json`），重启后完整恢复。
- **Connections**：置顶只读 `Local (This Machine)`，已保存 LAN
  主机支持添加/编辑/删除/连接（`Active` 仅由 `connectedURL` 判
  定）与 `Test` 健康检查；测试结果按主机名回显 `Connected · N ms`
  （附真实延迟）或失败详情，不暴露令牌；删除主机会清理该端点的
  上次工作目录记忆。
- **Appearance**：五套持久化主题 `github-dark`（默认）、
  `tokyo-night`、`catppuccin-mocha`、`gruvbox-dark`、
  `github-light`，每张主题卡带色块预览；点击即时调用
  `Context.SetTheme`、更新全局颜色/终端底色并重建 UI，同时原子
  写盘（兼容旧 `dark`/`light`）。界面字号 12–18（默认 14）、
  密度 `compact`/`comfortable`/`spacious`（默认 comfortable，
  行高/控件内边距/卡片间距按密度切换）均用 `ui.SegmentedBase`
  单选组渲染为可换行分段（保留方向键/Home/End 与无障碍
  radio 语义，每项触控目标 ≥32 DIP，390 DIP 大字号下不裁切）、终端/代码字号 10–22
  （默认 13，实际驱动 Markdown 代码块、文件编辑器 `editor.Font`、
  纯 Go 终端渲染与已打开桌面终端的 `SetFont`）；`Reduce motion`
  持久化并调用 `Context.SetMotion(MotionReduced|MotionSystem)`，
  缩短/移除过渡、呼吸动画与平滑滚动。五套方案均满足正文/弱文案
  在四类表面上的对比度门禁（正文 ≥4.5:1，状态色在页面底色
  ≥3:1，终端 ≥4.5:1）。
- **Agents**：进入时刷新 `Backend.HostInfo`（`GET /api/v1/host/info`），
  显示 `pi`/`agy` 探测路径与 `found`/`not found`/`shim resolved`
  徽章（主机 OS/arch 显示在 About）；`info.Warnings` 全部作为独立警告文本展示（不
  仅在未找到时显示，也不把 pi 的警告归到 agy）。可保存 `pi`/`agy` 可执行路径覆盖：
  desktop 回调在现有 `daemon.Manager` 上原子更新加锁的路径快照，
  **不重启 daemon、不改变端点/令牌、不中断已有会话**；`HostInfo` 与
  新建会话读取同一份快照，已有适配器保持原配置；启动时从配置载入，
  清空后恢复 PATH 探测，持久化失败不调用回调/不改变运行中 daemon；
  界面明确提示覆盖仅作用于桌面 Local，远程 daemon 与移动端保持
  自己的路径。`Reset pi to default` / `Reset agy to default` 一键
  清空对应覆写并同步回调与落盘。保存成功在 Agents 分区显示
  `Agent paths saved`，失败显示 `Could not save agent paths: …`
  （不再写到 Connections 专用信号）。可设默认 Agent `pi|agy` 与
  审批模式 `auto|manual`（持久化）；默认新会话工作目录策略
  `Home` / `Last directory` / `Custom`（自定义目录输入持久化），
  新建会话弹窗按策略预填 `cwdIn`，成功创建后把实际 cwd 记入当前
  主机的 `LastCwds`；`Refresh detection` 重新拉取主机信息并显示
  加载态。
- **Chat & Composer**：发送快捷键 `Enter` / `Ctrl+Enter`（默认
  Enter 发送；Ctrl/Cmd+Enter 在任何模式都发送；Shift+Enter 始终
  换行；Ctrl+Enter 模式下普通 Enter 仅换行且保留草稿）、自动滚动
  到底部（关闭时仅保留手动 `Scroll to bottom`）、新会话默认展开
  思考卡片、默认展开工具卡片、显示运行中实时进度条开关；以上
  全部持久化并即时驱动 `SessionThread`/composer/运行条行为。
- **微动效与反馈**：ghost 控件、主题卡、Settings 导航、侧栏行
  使用 MyGo 原生 `ui.Animate` 过渡（悬停/选中/按下）；运行/思考
  指示点用 `ui.Loop` 呼吸；弹窗/抽屉/Sheet 使用 MyGo 原生过渡；
  Copy→Copied、保存/连接成功/错误均带图标与颜色反馈且受
  Reduce Motion 约束。
- **Shortcuts 与全局快捷键**：`Shortcuts` 展示可读快捷键表
  （Enter、Ctrl/Cmd+Enter、Shift+Enter、Esc、Ctrl/Cmd+,、
  Ctrl/Cmd+B、Ctrl/Cmd+I、Ctrl/Cmd+N）；全局快捷键真实打开
  Settings（Connections）、切换侧栏/检查器、新建会话，Esc 关闭
  顶层弹窗/抽屉/Sheet。
- **新建会话草稿与错误恢复**：New session 弹窗使用独立的
  `newAgentSel`/`newManualAppr` 草稿信号，打开时从持久化默认值
  初始化；临时切换 Agent/审批后取消或提交都不会写回默认值，
  `CreateSessionRequest` 使用草稿值；从 `Browse…` 返回保留草稿，
  重新打开从保存的默认值重置。选择 `pi`/`agy` 分段选项绝不会关闭
  弹窗；提交只触发创建请求，成功后才关闭并选中新会话。创建失败
  （例如 agy 启动失败）时弹窗保持打开，保留 cwd/agent/审批草稿，
  在弹窗内持久显示可读错误并允许重试；请求进行中禁用重复提交和
  `Browse…`，关闭/取消/重开/切换主机递增请求序号并取消在途上下文，
  迟到的回调不得改写 UI 或会话列表。
- **Sidebar**：分组/平铺（`SidebarGrouped`）、显示分支与状态
  徽章（`ShowBranchStatus`，隐藏时侧栏元信息只保留会话计数）、
  显示 Needs You 区块/手机顶栏提醒（`ShowNeedsYou`）与
  `Reset split widths`（重置为 248/320）均即时生效、落盘并更新
  几何；宽度记忆仍走原有 `PaneWidths`。
- **About**：显示 `Amate 0.2.12`（与 CLI/MCP 共享
  `internal/version.Number` 常量）、主机 OS/arch、home、daemon
  workspace root、经 `connHost` 脱敏的 `Daemon: host:port — healthy`
  状态、连接模式、当前偏好摘要与项目链接
  `https://github.com/Mintpix/Amate`；不展示任何令牌或完整 URL。
  `Restore defaults` 为二次确认（先出现 `Confirm reset` / `Cancel`
  警告条），确认后调用 `Store.ResetPreferences` 重置主题、密度、
  字体、聊天/侧栏/代理偏好与路径覆写并显示 `Defaults restored`，
  保留已保存主机、工作区、当前激活主机与 `LastCwds`。
- **真实交互截图**：`AMATE_SCREENSHOT_DIR` 驱动
  `TestRenderScreenshots`、`TestRenderChatShotsV027`、
  `TestRenderFullShots` 与 `TestRenderSettingsV0210Shots`，全部经真实
  `NewApp`/`View→Start`/`SetBackend` 生命周期与真实点击生成
  （桌面 Local、目录浏览器、Settings 七分区桌面/平板/390 手机
  全量、主题 swatches、连接延迟、二次确认、运行状态/复制反馈、
  Tokyo Night 工作台、Chatbox 与运行时诊断、终端、Files/Markdown、
  Git/Patch、Brief 读写、Needs you 多项、平板工作台与 390 手机
  抽屉/Chat/终端/Inspector/设置导航，移动端不注册 Local）。

## 检查器契约

- 面板：`paneFiles`/`paneGit`/`paneDiff`/`paneBrief`/`panePTY`；
  刷新统一走 `loadPane`（viewer_header 与 Sheet 共用），**面板内
  不得有第二刷新入口**。Files 刷新同时重读打开的文件。
- **切会话保留**（已确认规则）：宽屏面板跨会话保留并立即为新
  会话重载，所有序号（`inspSeq`/`ptySeq`/`gitSeq`/`gitDiffSeq`/
  `filesSeq`）递增使旧会话在途响应作废；非 agy 会话 PTY 降级为
  Git（`prunePanes`）；手机 Sheet 切会话关闭。
- **Git 写入不变量**：另一写入在途时忽略变更（`Writing` 与读取
  `Busy` 分离）；Discard 确认按暂存态+路径键控，刷新/变更/选择/
  切会话即失效；提交草稿仅在字段仍持该草稿时清除；分区批量
  Stage/Unstage 传该分区确切路径，不用 `git add -A`。
- **Files 不变量**：刷新重读打开文件时仅当当前仍打开同一文件
  才交付，Back 后迟到的重读不得重开查看器。
- **游标不变量**：SSE 恢复游标只在 `ApplyEvent` 内推进（已应用
  seq），绝不推进到仅已交付未应用的 seq。
- **Git**：`Changes|History` `ui.Segmented`；分区顺序 Conflicted
  → Staged → Changes → Untracked；28 DIP 文件行（状态 glyph +
  红/绿 `+N −N` + 行内图标 Stage/Unstage/Discard（两步确认）+
  Patch；路径按钮本身也可点开 Patch）；分区头为名称+计数胶囊+
  批量图标。**冲突行只读仅留 Patch**（daemon 编码
  `"conflicted"`）。分支显示在 `viewer_header` 元信息。写入成功后
  显示可关闭的成功提示（`Staged/Unstaged/Discarded/Committed …`），
  读取错误带 `Retry`；Patch 区头部可 `Dismiss patch` 清除选择。
- **Diff**：`Workspace diff` 明确标注
  `Combined staged + worktree changes`，逐文件卡片显示增减计数与
  Show/Hide 补丁预览。
- **Files**：Up 图标 + 横向可滚动可点击面包屑 + 文件过滤框
  （无匹配显示 Clear filter）+ 目录/文件图标行；查看器头部提供
  `Copy path`/`Copied path` 反馈，Markdown 默认渲染预览并可
  `Show source`/`Preview Markdown` 切换；代码源为只读
  `editor.View`（`LanguageFor` + `LineNumbersOn` + `SoftWrap`，
  长行自动换行而不被右缘裁切），二进制/截断/
  空目录提示完整，读取错误带 `Retry`。
- **Patch/Diff**：`patchView` 共用——`editor.ParsePatch` 逐文件
  出 hunks 时挂 `editor.DiffView`（unified，多文件各自挂标题），
  否则回退深色等宽文本。
- **Brief**：管理持久化简报列表、选择与新建/编辑；`Backend.SaveBrief`
  走 `POST /api/v1/briefs`，本地校验标题必填，保存成功更新列表、
  选中项并显示 `Saved brief …`，失败保留草稿并显示带 `Retry` 的
  错误；只读视图渲染 Markdown Plan 与 Acceptance 清单。**PTY** 为
  深色等宽快照 + 可横向滚动的 ≥30 DIP 软键条。

## 状态机与异步所有权（不变量）

- `SessionThread`（`state.go`）：`Items`/`Pending`/`Snapshot`，
  原子 `LastSeq`/`SetCursor`（流协程可读）；`ApplyEvent` 幂等。
  检查器数据（`Diff`/`Brief`/`PaneErr`/`SnapErr`）在 `ThreadView`，
  聊天事件/列表刷新绝不清理打开的窗格。
- `App`（`app.go`）：全部 UI 显示状态由 UI 线程拥有、无锁；
  后台回调经 `post`；`Connect` 递增 `connGen`+取消 `workCtx`；
  各窗格加载按种类序号守卫，会话切换使旧加载作废；草稿按会话
  存档恢复；PTY 快照按 `SnapshotSeq` 排序、空事件不清理。
- 编辑器契约：非空才可 Send；运行中 Send 文本 steer 当前轮，
  另有 Stop→Abort。终端模式切换走 `SetTerminalMode`（含终端
  创建/恢复副作用），绝不直接写 `ws.Mode`。Composer 为单层圆
  角容器（raised+inputBorder+FocusWithin 环），内层为无边框无背景的
  多行 `TextArea`（`Lines(1,8)`、`MinHeight(0)`）；用户气泡右对齐
  raised+发丝边；Thinking 用
  chevron SVG（不用 unicode ▸/▾）；工具卡 Show/Hide/Raw、审批
  Deny/Cancel、文件树行、面包屑、PTY 软键均为 ghost 原语。

## 终端工作区（`term.go`、`term_desktop/mobile.go`）

- 每会话 `TerminalWorkspace`（模式 0/1、标签、活动键）；切换
  不重建另一侧。agy 挂 `StreamSessionPTY`，pi 经 `CreateTerminal`
  并先查 `ListTerminals` 复用；创建/重启 Workspace Shell 显式传入
  会话 `Cwd`。
- **上下文工具栏**：活动标签下显示上下文条，区分 `agy session PTY`
  与 `Workspace Shell`、等宽 cwd、`Copy`/`Copied`、`Paste`、
  `Clear`、`Restart`（仅 Workspace Shell）；操作按钮触控目标
  ≥30 DIP 且工具栏可横向滚动；纯 Go 渲染器下
  Copy/Paste 通过 emulator 文本与剪贴板工作，桌面渲染器调用
  Terminal 插件 `Text()`/`Paste()`。
- 标签条复用 `pane_header_bar` 样式并增高到 36 DIP 以容纳手机触控：
  活跃标签 raised 芯片+绿点，`Shell`/`Shell #N` 命名，标签按钮和
  `×`（`Close <名>`）与 `+ Shell` 均为 ≥30 DIP 目标。
- 纯 Go 渲染器（termemu）用于 Android/iOS/无头；桌面仅在
  `SetLiveWindow(true)` 且插件可用时挂 libghostty-vt，否则回退。
  桥接 Conn 带 `Resize`；输入 FIFO 单协程、尺寸最新值通道、
  关闭后迟到块被所有权检查丢弃。终端错误按操作类型（input/resize/
  stream）隔离，其他输出或另一操作成功不会清除当前错误，只有同
  类型操作成功才清除；关闭终端时丢弃所有排队回调。标签 `×` 删除
  终端失败通过带 Retry 的持久 `actionErr` 显示，不静默吞错。
  软键条（`Esc`/`Tab`/`Ctrl-C`/方向键/`Enter`/`Ctrl-L`）保持
  ≥30 DIP 触控高度并支持横向滚动，回归测试
  `TestPhoneTerminalControlsHaveComfortableTargets` 与
  `TestCodeSurfacesWrapLongLines` 覆盖手机终端目标与代码换行。

## `internal/client` 契约

`client.New(url, token)` 规范化 `host:port`→`http://…`；
`StreamEvents` 重放 `seq>afterSeq` 后实时流，去重不回退；畸形
或 >16 MiB 数据帧中止流；`ctx` 取消以 `ctx.Err()` 结束。

## 平台构建验证

- **Android**：APK/AAB 在树内构建（`build/android/`），
  `internal/androidnet` 原生模块向合并后的 manifest/res 注入
  `usesCleartextTraffic=true` 与允许明文的 `networkSecurityConfig`
  （`mygo.json` 关闭仅限回环的 `android.cleartextLocalhost`）。真实
  `amate-0.2.12.apk` 已用 `apkanalyzer`/`unzip` 实证：manifest
  的 `<application>` 带 `android:usesCleartextTraffic="true"` 与
  `android:networkSecurityConfig="@xml/amate_network_security"`，
  且该资源含 `base-config cleartextTrafficPermitted="true"`，因此
  `http://192.168.x.x:7777`/`http://10.x.x.x:7777` 等局域网明文连接
  已被放行。该策略允许全部明文 HTTP 目标（含局域网），因此 Bearer
  令牌也以明文传输，只应在可信局域网使用；以上是构建产物 manifest/
  资源静态验证，不等同于真机运行验证。APK 携带 `arm64-v8a`、
  `armeabi-v7a`、`x86_64` 三个 ABI，没有 libghostty-vt；Android 终端
  使用纯 Go `internal/termemu`。
- **macOS**：原生 CI（`.github/workflows/macos-tests.yml`）执行
  `go build ./...`、完整 `go test -count=1 ./...`、daemon race 测试，
  并单独验证桌面最小 GUI PATH 的 zsh/mise 探测与 mise shim 启动。
  Unix PTY 传输在 Linux 使用运行时截止时间，macOS 因 PTY 不支持
  `SetReadDeadline` 自动回退到非阻塞 `unix.Poll` + 唤醒管道（独立
  终端与 agy 共用同一 `unixPTY`）；Linux 测试直接构造 poll 路径覆盖
  往返 I/O、resize、后代持有从端时取消读与满缓冲取消写。
- **Windows**：agy 与独立 shell 终端共用纯 Go ConPTY（交互输入、
  Ctrl+C、resize、快照、hook 与 bounded 关闭）；原生 Windows CI 覆盖
  ConPTY 控制台成员/尺寸/输入、hook 清理、终端生命周期（含并发
  Create/CloseAll 与阻塞写入下的 bounded 删除），以及 `pi`/`git`
  GUI 子进程的 `CREATE_NO_WINDOW`、无控制台子进程断言与盘符根目录/
  反斜杠/Unicode/空格路径。
- 验证包含宿主机无头 UI/daemon 测试与原生 macOS/Windows CI；真机视觉
  呈现由用户验收。
