# Amate 客户端 UI（M4-B）

MyGo 客户端是单代码库原生应用（`main.go` + `internal/ui`），通过
`internal/client` 以局域网 HTTP+SSE 与 amated 通信。目标平台是
`darwin/universal`、`windows/amd64` 和 Android——三者都在树内构建
（Android `.apk` 通过 `nix develop .#android -c just build-android`），
但尚未在物理设备上运行过构建；见未决项。**没有二维码配对**——守护
进程端点是应用连接栏中输入的 URL + 可选令牌，或
`AMATE_DAEMON_URL` / `AMATE_TOKEN` 环境变量。

M4-B 增加实时终端工作区（桌面 libghostty-vt 加纯 Go 回退，
Android/iOS 为纯 Go）、完整 Git 检查器和工作区文件树/只读查看器。
相同功能可从桌面/平板分栏布局和手机抽屉访问；没有
`runtime.GOOS` 门控会在宽屏 Android 平板上隐藏能力。

客户端面向 MyGo v1（`github.com/egoist/mygo@v1.0.0-beta.16`）。视图
只运行**一次**；变化 UI 由 `ui.Signal`、`ui.Show`、`ui.For`、
`ui.Dynamic` 和 `ui.DynamicOn` 驱动。事件处理器（`OnClick`、
`OnSubmit`）写信号；后台工作用 `Context.Post`（或真实窗口上的
`Window.Update`）重新进入 UI 线程。

## 分层（严格，与守护进程同一规则）

| 包 | 角色 | 约束 |
| --- | --- | --- |
| `internal/protocol` | 共享线上类型 | 仅标准库，无构建标签 |
| `internal/client` | HTTP+SSE 客户端（`Client`） | 仅标准库，所有目标 |
| `internal/termemu` | 纯 Go VT100 模拟器 | 仅标准库，无构建标签 |
| `internal/ui` | 状态机 + 视图 | `protocol`、`client`、mygo ui |
| `main.go` | 窗口 + 环境接线 | 仅 MyGo |

仅宿主代码（`internal/daemon`、`cmd/amated`、`cmd/amate`）带
`//go:build !android && !ios`，并从客户端目标排除。

## 终端模拟器（`internal/termemu`，M4-B）

`internal/termemu` 是纯标准库 VT100/ANSI 模拟器，由所有目标共享
（无构建标签）。它是 Android/iOS 终端渲染器，也是桌面终端插件的
无头回退。

- `New(cols, rows)` 默认 80x24；尺寸限制在 1–500 列和 1–300 行。
  `Resize` 保留主屏可见底部，把溢出移入回滚；备用屏保留其顶部行。
- 解析器在 `Write` 调用之间保留 UTF-8 和转义状态。它处理 C0 控制、
  CSI 光标/擦除/插入/删除/SGR/滚动区域序列、`?1049h`/`?1049l`
  备用屏，并以有界缓冲跳过 OSC/DCS 字符串。畸形或超大序列被忽略，
  不会增长内存或 panic。
- 文本按单元存储，带宽字符续单元和组合标记；CJK/emoji 占两列。
  回滚限制为 1000 行。
- `Lines()` 返回回滚加可见屏，右侧修剪。`ScreenText()` 只返回可见
  屏。`Cursor()` 从零开始，`Size()` 报告当前网格。

M4-B 的节点 A 实现并测试了此包；节点 B/C 将其集成到共享终端控件、
聊天↔终端切换、Git/文件面板以及下文描述的平板/桌面同等性中。

## 终端工作区（M4-B）

`App` 为每个会话保留一个 `TerminalWorkspace`：聊天/终端模式
（`0`/`1`）、标签列表、活动标签键以及创建/错误槽。切换模式绝不
取消或重建另一侧，因此聊天滚动/状态和终端输出在切换后保留。

- `agy` 会话通过 `StreamSessionPTY` / `SessionPTYInput` /
  `SessionPTYResize` 挂接其现有实时 PTY；不启动独立 shell。
- `pi` 会话通过 `CreateTerminal` 获得独立 shell 标签，并由
  `session_id` 关联；先检查 `ListTerminals`，以便重新打开应用时复用
  现有实时 shell。
- `+ Shell` 总是创建另一个 shell 标签。`×` 取消该标签的流并删除
  独立 shell；`agy` 标签只从实时会话 PTY 分离。
- 纯 Go 渲染器在等宽滚动区显示 `Emu.ScreenText()`，提供水平滚动的
  软键栏（`Esc`、`Tab`、`Ctrl-C`、方向键、`Enter`、`Clear`）以及
  在 Send 时追加 `\r` 的行输入。软键通过同一后端输入路径发送原始
  字节；`Clear` 发送 `Ctrl-L`。
- 桌面（`!android && !ios`）仅在 `main.go` 调用
  `App.SetLiveWindow(true)` 且插件加载时使用
  `github.com/egoist/mygo/plugins/terminal`（libghostty-vt）。桥把
  `terminal.Options.Conn` 实现为带 `Resize` 的
  `io.ReadWriteCloser`；它不启动本地 shell。库缺失、`terminal.New`
  失败、无头 `ui.NewTester`、Android 和 iOS 都回退到共享纯 Go
  渲染器。
- 两种渲染器每标签消费一个 SSE 源。纯路径从原子 `afterSeq` 恢复，
  以有上限的退避重连，`Closed` 后停止，并从流回调写入模拟器。当
  代际/订阅不再匹配、标签已关闭或序列不更新时，块在修改前被拒绝；
  最终 `Closed` 取消流并标记标签死亡。标签关闭会标记标签已关闭，
  使流代际/订阅和待处理输入/尺寸回调失效，并在守护进程删除请求前
  取消每标签工作协程；迟到块随后无法通过所有权检查。每个标签有一个
  FIFO 输入工作协程（有序字节，有界队列）和一个最新值尺寸通道
  （慢守护进程绝不会看到过时尺寸队列）。输入/尺寸调用串行化，且
  没有回调会修改已关闭标签。桌面桥有自己的 Conn 队列和游标，只在
  `terminal.New` 接受 Conn 后启动其单一流（因此 New 失败不会在回退
  挂接前消费输出），在入队前丢弃重复序列，在报告 EOF 前排空最后
  排队的块，并在最终块上调用 `Close`。最终 `Closed` 后不再重连。

## Git 与文件检查器（M4-B）

宽屏检查器（`paneGit` / `paneFiles`）和手机抽屉共享同一视图代码。
`ThreadView.Git`（`*GitView`）保存状态/日志、选中路径与暂存标志、
作用域补丁、提交草稿、丢弃确认、标签以及忙碌/错误字段。
`ThreadView.Files`（`*FilesView`）保存当前目录树、打开文件、路径、
忙碌和错误字段。两者都是信号，因此变更或导航会唤醒恰好变化的子树。

- Git 显示分支/ahead/behind、Refresh、`Changes`/`History`、提交消息
  与 Commit、`Staged`/`Changes`/`Untracked` 桶、每行 Stage/Unstage、
  `Stage All`/`Unstage All`，以及两步 Discard（第一次点击为该路径
  预备，第二次确认）。选择一行会用 `DiffScoped` 加载其暂存/未暂存
  补丁。
- Files 显示面包屑、Up、Refresh、目录项（目录优先）和带行号的只读
  查看器。二进制文件显示提示，截断文件显示提示，Back 返回树。
- Git 和 Files 使用自己的请求序号（`gitSeq`、`filesSeq`、
  `gitDiffSeq`），全部在会话切换时递增；较慢的早期状态、树、文件
  或补丁回复绝不能覆盖更新的。另一个写入进行中时忽略 Git 变更
  （`Writing`，与读取 `Busy` 状态分离），防止重复点击产生重复写入
  而不隐藏已完成的读取。Discard 控件只对未暂存/未跟踪行显示，其
  确认按精确的暂存/工作树状态加路径键控，刷新、变更、选择或会话
  切换都会使其失效。成功 Commit 仅在文本仍是提交消息时清除草稿。

## `internal/client` 契约

`client.New(url, token)` 把裸 `host:port` 规范化为 `http://…`。
所有 JSON 调用都通过一个 `doJSON` 助手，在设置令牌时带 Bearer 认证；
`StreamEvents` 使用无超时的客户端副本。

`StreamEvents(ctx, id, afterSeq, onEvent)` 契约：

- 重放 `seq > afterSeq`，然后实时流；返回最后交付的 seq（恢复
  游标）。
- 已重放/已应用的 seq 被丢弃——绝不重复交付，游标绝不回退。
- 畸形 `data:` 记录会**以错误中止流**（替代方案会隐藏调用者看不到
  的缺口），超过 16 MiB 的数据帧也一样（镜像守护进程上限）。
- `ctx` 取消以 `ctx.Err()` 结束循环。

## `internal/ui` 架构

两个纯文件 + 一个接口 + 一个视图文件：

- **`backend.go`**——`Backend`，UI 所需的守护进程表面（健康、会话
  CRUD、事件/流、提示/中止/按键、快照、差异、审批、需要你、简报，
  以及 M4 Git/文件/终端方法）。`*client.Client` 实现它；测试注入
  mock。
- **`state.go`**——`SessionThread`：`Items`（聊天卡片）、`Pending`
  审批、`Snapshot`、`DiffOpen`，以及原子已应用游标。
  `Diff`/`Brief`/`PaneErr`/`SnapErr` **不是** reducer 字段：检查器
  在 `ThreadView` 中拥有它们，因此聊天事件或会话列表刷新绝不清理
  打开的窗格。已应用游标是**原子** `LastSeq()`/`SetCursor()`——流
  协程在 UI 线程之外读取它；故意独立于 `Info.LastSeq`（服务器
  元数据）。`ApplyEvent` 对 `seq` 幂等（`ev.Seq <= LastSeq()` 被
  丢弃），因此重放和实时重叠是安全的。
  事件映射：`user.message` → 用户气泡；`text.*`/`thinking.*` →
  流式/最终卡片——每种跟踪自己的打开气泡
  （`openText`/`openThinking`），因此交错的增量绝不重复；`*.done`
  是权威。`tool.*` 按 `tool_call_id` 关联到 `tools` 映射（同一次
  调用的重复 `tool.start` 合并为一个项——并行工具模式）；
  `tool.update` 携带*累积* `partialResult`（替换，而非追加）；
  `Done` 是 `tool.end` 设置的显式字段，绝不从空结果推断；当事件
  不携带 `Raw` 时，`Raw` 回退到 args+result 视图。
  `approval.requested` 添加 `Pending` 并设置 `needs_you`；
  `approval.resolved` 移除它，并且仅当 `needs_you` 会话的最后一个
  待审批清除时恢复 `running`（镜像管理器——已落定的 done/error
  绝不回退）。`pty.snapshot` 存储原始屏幕；`status.changed` /
  `turn.done` / `turn.error` 更新 `Info.Status` 并关闭两个打开的
  流式气泡（`turn.error` 还追加错误卡片）。
- **`app.go`**——`App` 状态 + 所有后台工作。**所有 App 状态由 UI
  线程拥有；没有互斥锁保护显示状态。** MyGo v1 中阻塞工作的
  回调通过 `App.post` 交付：`Context.Post` 排队到 UI 线程，无头
  无 `ctx` 时直接运行；因此后台工作在派发时捕获不可变参数
  （会话 id、游标、简报 id、ctx），UI 线程本身在派发之前安装流
  上下文（`startStream`），因为排队回调的写入在它运行前对派发
  者不可见。连接切换双重防护：`Connect` 递增 `connGen` 并取消
  `workCtx`（所有在途重放/轮询/SSE 死亡），然后清理会话/线程/
  输入/窗格。回调守卫按种类不同：会话作用域流工作（重放、交付）
  检查 `live(gen) && activeID == sid && stream.seq == sseq` 加
  `sctx.Err()`；窗格加载检查 `live(gen) && activeID == sid` 加其
  种类的序号——检查器（Diff/Brief）有 `inspSeq`，PTY 栏有
  `ptySeq`，Git 有 `gitSeq`/`gitDiffSeq`，Files 有 `filesSeq`，
  因为宽屏布局同时显示多个窗格，一个窗格的加载绝不能使另一个
  失效或错误覆盖（`selectSession` 递增所有序号，因此 A→B→A 切换
  会使旧选择的在途加载失效）；会话列表有 `sessionsSeq`，需要你
  列表有 `needsSeq`，因此慢响应不能覆盖更新列表；删除会话只清理
  被删会话本身，并仅当它是活动会话时才取消流和递增窗格序号；
  整连接操作（提示/中止/按键/审批错误）只检查 `live(gen)`，因为
  它们不绑定到单个线程。来自已切换端点、已切换会话或已被取代
  的订阅/窗格请求的迟到结果会被丢弃。
  `SetEndpoint` 把环境配置镜像到连接表单；`Connect` 使用表单中的
  确切 URL 和令牌，因此清空令牌绝不会复活前一个守护进程的凭据。
  编辑器草稿按会话：`selectSession` 把离开的草稿存入
  `drafts[oldID]` 并恢复 `drafts[newID]`，因此为一个会话输入的文本
  绝不会发送到另一个。`ThreadView` 在窗格加载交付 PTY `Snapshot`
  后拥有它；`pty.snapshot` 事件按 `SnapshotSeq`（事件 seq）排序：
  非空且序列更新的事件更新窗格，空事件绝不清理可见快照，已应用
  的旧事件绝不回滚窗格刷新。没有 `BriefID` 时打开的简报窗格设置
  `PaneErr`，而不是留下永久加载状态。`Refresh` 重新运行会话/需要你列表并重新订阅
  活动会话；会话和需要你回复携带独立序号，因此慢轮询不能覆盖
  更新的列表。`refreshSessions` 合并元数据而不是整体替换线程：当
  线程的已应用 seq 比列表快照更新时，它保留 SSE 状态/原因；列表中
  缺失的会话会连同其视图、草稿和终端标签一起修剪（如果它是活动
  会话则清理 `activeID`）。`SetAsync` 为无头测试启用排队/SSE 生产
  路径而不声明原生窗口；`SetLiveWindow` 隐含 async，并额外允许
  桌面终端插件。
- **`components.go`**——仅视图：它们读取 `App`/`SessionThread` 并
  调用 `App` 动作；没有阻塞工作。MyGo v1 API 用 `Signal.Get/Peek/Set`
  读取/更新状态，列表用 `ui.For`（每项回调直接构建行元素），条件子
  树用 `ui.Show`，可变子树用 `ui.Dynamic`/`ui.DynamicOn`，尺寸或派
  生值用 `ui.Watch`。MyGo v1 仍提供 `ui.List`/`OutlineTable` 等
  列表控件；本项目改用 `ui.For` + `ui.ScrollView`（行回调直接构建
  元素，无需 `ListState`/按键集），并抛弃了 v0.11 的事件轮询
  `Clicked()` 和逐帧 `Context` 查询。
  `term.go` 拥有共享聊天/终端工作区状态和纯 Go 渲染器；
  `term_desktop.go` 和 `term_mobile.go` 选择平台终端桥；`git.go`
  和 `files.go` 拥有各自的检查器视图/动作。

后台同步（都是该代际 `workCtx` 的子 ctx）：

- **一个实时 SSE 订阅**用于 `activeID`（`streamLoop`），带重连 +
  指数退避（200 ms 翻倍，上限 3 s），从线程的原子 `LastSeq` 恢复；
  在会话切换、`Connect`、`Close` 时取消——并被 `streamSeq` 取代，
  因此同会话 A→B→A 或 Refresh 绝不能让旧循环交付。游标只在
  `ApplyEvent` 内推进（已应用的 seq）——绝不推进到仍排队等待 UI
  线程的仅*已交付* seq，否则重连会跳过它。
- **轮询**每 5 s 刷新 `ListSessions` + `NeedsYou`。
- **重放**（`Events?after_seq=LastSeq()`）在订阅前填补缺口，因此
  重连不丢任何东西；它在订阅的 `sctx` 下运行，因此会话切换会取消
  REST 调用。
- **同步（非 async）模式**在调用者线程上内联执行 `run` 的阻塞
  工作；`post` 在有 `ctx`（View 或 Tester 已运行）时仍经
  `Context.Post` 排队到 UI 线程，仅在完全无 `ctx` 时直接运行。
  REST + 重放仍在活动流 `sctx` 下运行；`SetAsync(true)` 把同一代码
  切到 goroutine + `Context.Post` 路径，供测试排队/SSE 行为而不加载
  libghostty；`SetLiveWindow(true)` 也设置 async。派发可以嵌套
  （`post` → `run` → `post`——例如 `Connect` 在自己的回调内触发
  `refreshSessions`），并在那一个线程上自然串行；不需要锁，也不得
  加锁——非重入锁会在嵌套派发时死锁。
- **编辑器契约**：仅非空消息才可 `Send`（空白时按钮禁用）；运行中
  额外显示 `Stop`（→ `Abort`），而运行中 `Send` 的文本会 steer
  当前一轮。
- **窗格加载**把失败暴露为错误——检查器（Diff/Brief）的 `PaneErr`、
  PTY 栏的 `SnapErr`，以及 Git/文件状态自己的 `Err`——绝不永久
  “Loading…”。它们携带按种类的序号（`inspSeq` / `ptySeq` /
  `gitSeq` / `gitDiffSeq` / `filesSeq`，全部在会话切换时递增），
  因此较慢的早期加载绝不能覆盖较新窗格的数据或错误，共同可见的
  窗格也不能互相失效。打开或刷新 Git 会清理选中补丁和丢弃确认；
  Git 变更会在捕获的 `ThreadView` 上清理 `Writing`，即使会话已
  切换，并且仅当该视图仍活动时才重新加载窗格。提交草稿在提交前
  捕获，仅当字段仍持有该确切草稿时才清除；提交在途时所做的编辑会
  保留。

## 响应式布局

断点 `Wide(w) = w >= 720` DIP——桌面/平板 vs. 手机。

**宽屏**（`Row`）：260-DIP 侧栏（局域网连接栏、带计数的
`Needs you` 收件箱、带 `[pi]`/`[agy]` + 状态徽章的会话列表、带
cwd + 手动审批开关的新会话栏）、增长的聊天窗格、可选检查器
（960 以下 `300` DIP，平板/桌面宽度 `360` DIP），用于 Diff / Git /
Files / Brief / PTY。聊天头携带会话标题/代理/分支/状态，第二行带
`Chat`/`Terminal` 模式按钮和 `Diff`/`Git`/`Files`/`Brief`/`PTY`/`✕`
动作，因此检查器打开时控件仍可达。

**窄屏**：紧凑顶栏（☰ 抽屉、标题、`Chat`/`Terminal`、`!N`
需要你计数，然后第二行 `Diff`/`Git`/`Files`/`Brief`/`PTY`/`✕` →
`mobile.Sheet`）、全宽聊天或终端、持有整个侧栏的 `mobile.Drawer`。
Diff 文件行按文件展开；终端软键行和标签条水平滚动，因此每个控件
在 390 DIP 下可达。抽屉在外部点击、拖动或其 `Close` 动作时关闭。

聊天窗格（两种布局）：`ui.For` 渲染消息卡（每项直接构建气泡
元素），置于 `ui.ScrollView().FollowEnd()` 中——末尾保持
可见（跟随底部）；用户气泡右对齐；助手文本通过
`markdown.Stream`/`markdown.View`；可折叠思考卡；可折叠工具卡
（参数、累积结果、`Raw` 开关）；内联审批栏
（`confirm`/`tool_permission` → Allow/Deny，`select` → 选项按钮 +
Cancel，`input`/`editor` → 字段 + Submit/Cancel）；agy 会话获得可
切换的 PTY 快照 + 快捷键栏（Enter/Esc/y/n/1/2/Ctrl-C）；编辑器带
`Send`（仅非空消息可发送，空白禁用；运行中 `Send` 的文本 steer
当前一轮），运行中额外显示 `Stop` → `Abort`。在
终端模式，同个头切换为标签条 + 纯 Go 或 libghostty-vt 渲染器；
聊天模式保持消息列表和编辑器完整。

## 测试策略

无头覆盖分三种形态：

- `state_test.go`——纯状态机测试（无 UI）：每个 `ApplyEvent` 转换、
  幂等重放、交错文本/思考、累积工具更新、重复 `tool.start` 合并、
  空结果完成、审批 needs_you/恢复/不回退、合成 raw 重建、多轮重启。
- `app_test.go`——`ui.NewTester` 下的 mock `Backend`。默认无头
  `App.run` 内联执行，`Context.Post` 由 `tt.Frame` 排空，因此同步
  结果确定。异步用例调用 `SetAsync(true)` 以走生产排队/SSE 路径
  （不加载 libghostty），并用 `tt.Frame` 泵送直到条件成立。过期
  重放/窗格加载的“被拒绝”断言不靠睡眠：`streamCtl.replayDone`
  与 `loadPane`/`openPane`/`openSheet` 返回的 done channel 在
  worker 把完成回调入队后关闭——测试先等它再 `Frame()`，因此
  过期回调已被守卫拒绝而非尚未排空。覆盖
  宽屏几何（侧栏在聊天左侧、检查器在右侧）、窄屏抽屉（动画行选择）
  和抽屉（Git/文件/关闭）、跨 720 调整大小并保留活动线程、
  confirm/select/input 审批、每会话编辑器草稿、Diff/Brief/PTY
  检查器、聊天↔终端切换并保留两侧、agy 实时 PTY 字节 + 软键、pi
  shell/`+ Shell` 标签、Git 暂存/取消暂存/全部暂存/全部取消暂存/
  丢弃确认/提交/历史/补丁、文件导航/只读查看器/二进制/截断提示、
  桌面 Conn 读/写/尺寸/关闭/最终排空/重复丢弃、带刷新的异步
  A→B→A 重放、过期终端块拒绝、会话切换后的过期差异加载、异步
  每标签输入排序、关闭后输入/尺寸被丢弃、关闭路径迟到输出、检查器
  在聊天事件后存活、清空令牌 Connect、编辑器审批以及 719/720 DIP
  边界；外加桌面 1280×800、Android 平板 960×640 和手机 390×844
  同等性；外加通过 `client.New` 的真实 `httptest` 守护进程。
- `internal/client`——`httptest` 服务器：认证、REST 往返、SSE
  重放/去重、畸形/超大/截断记录、大（200 KiB）记录、取消、错误
  响应。

## 未决项（M4-B 未验证）

- **Android 运行时未在设备上验证**：APK/AAB 在树内构建
  （`build/android/`），Android 终端路径是纯 Go
  `internal/termemu` 渲染器，不依赖 libghostty-vt，但本轮没有在
  手机或平板上安装或运行过 APK。打包清单报告 `dev.amate.app`、
  `minSdkVersion 26`、`targetSdkVersion 36`、`compileSdkVersion 36`、
  `INTERNET`、`ACCESS_NETWORK_STATE` 以及生成的网络安全配置；APK
  包含 `arm64-v8a`、`armeabi-v7a` 和 `x86_64` `libmygoapp.so` ABI，
  没有 `libghostty-vt` 库。
- **Android 明文 HTTP**：MyGo v1 有
  `android.cleartextLocalhost`（在 `mygo.json` 中启用），但它只允许
  `localhost`、`127.0.0.1` 和 `::1`。通过明文 `http://` 访问另一台
  局域网主机上的 amated 仍未解决，直到在设备上测试 APK（TLS、反向
  代理或未来的 MyGo 明文主机选项）。`INTERNET`/
  `ACCESS_NETWORK_STATE` 权限由 MyGo 的清单生成器注入。
- 真实设备/局域网行为和原生文本渲染未测试；所有验证都是宿主机上的
  无头验证。
