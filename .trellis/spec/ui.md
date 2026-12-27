# Amate 客户端 UI

MyGo 客户端是单代码库原生应用（`main.go` + `internal/ui`），通过
`internal/client` 以局域网 HTTP+SSE 与 amated 通信。目标平台
`darwin/universal`、`windows/amd64`、Android；**无二维码配对**——
端点为连接弹窗中的 URL + 可选令牌，或 `AMATE_DAEMON_URL` /
`AMATE_TOKEN`。桌面/平板（≥720 DIP）与手机（<720 DIP）共享同一
视图代码，窄屏只是响应式呈现差异。

客户端面向 MyGo v1（`github.com/egoist/mygo@v1.0.0-beta.16`）：
视图只运行一次，变化状态用 `ui.Signal`，变化子树用
`ui.Show`/`ui.For`/`ui.Dynamic`/`ui.DynamicOn`；后台工作经
`Context.Post` 回 UI 线程。外壳按 Condr（`crates/condr-gui`）视觉
体系复刻；令牌推导与上游实测见
`.trellis/research/condr-ui-tokens.md`。

## 分层

| 包 | 角色 | 约束 |
| --- | --- | --- |
| `internal/protocol` | 共享线上类型 | 仅标准库 |
| `internal/client` | HTTP+SSE 客户端 | 仅标准库 |
| `internal/termemu` | 纯 Go VT100 模拟器 | 仅标准库 |
| `internal/ui` | 状态机 + 视图 | protocol、client、mygo |
| `main.go` | 窗口 + 环境接线 | 仅 MyGo |

仅宿主代码（`internal/daemon`、`cmd/`）带 `!android && !ios`。

## 主题与图标（`theme.go`、`icons.go`）

- Condr 派生暗/亮 `ui.Theme`；`App.View` 经 `ui.Watch`（首帧即
  生效）按 `darkMode` 调 `Context.SetTheme` 实时切换；侧栏底栏
  日/月图标为切换入口。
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
  由容器 `FocusWithin` 画焦点环。

## 外壳布局（断点 `Wide(w)=w≥720`）

**宽屏**：38 DIP chrome 标题栏（侧栏折叠、标题+分支芯片、
`Chat|Terminal` ghost 分段、`+` 新建会话、检查器折叠、关闭会话）
＋三列 `ui.Split`：可拖拽/折叠左侧栏（180–360，默认 248）、
中央工作区、可拖拽/折叠右侧检查器（220–480，默认 320）＋最右
固定 40 DIP 图标轨道（Files/Git/Diff/Brief + agy PTY；点击已开
项折叠，轨道保留；激活项柔和底+左侧 2 DIP 强调竖条）。**连接
入口唯一归属左侧栏顶行**（状态点+主机名+Connect+Refresh 图标），
标题栏不重复；`+` 新建会话为顶栏唯一入口（宽屏 Sessions 分区头
不重复，仅手机抽屉保留）；空态卡片离线提示 Connect、在线仅 New
session（不提示 Connect）。侧栏底部 36 DIP footer（顶边分隔
线：主题切换+online/offline）。检查器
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

**窄屏**：48 DIP 单行顶栏（抽屉、标题、Needs-you 铃铛、
`Chat|Terminal`、连接状态点（32 DIP 触控目标，主机名在抽屉）、
Inspector、关闭会话）；侧栏在 `mobile.Drawer`（内含完整
host/Connect/新建入口）；Inspector 开 `mobile.Sheet`——顶行为横
向图标面板选择器 + 共享刷新 + 关闭，内容与宽屏检查器共享。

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
  Patch）；分区头为名称+计数胶囊+批量图标。**冲突行只读仅留
  Patch**（daemon 编码 `"conflicted"`）。分支显示在
  `viewer_header` 元信息。
- **Files**：Up 图标 + 可点击面包屑 + 目录/文件图标行；查看器
  为 `editor.View`（ReadOnly + `LanguageFor`），保留二进制/截断
  提示与 Back。
- **Patch/Diff**：`patchView` 共用——`editor.ParsePatch` 逐文件
  出 hunks 时挂 `editor.DiffView`（unified，多文件各自挂标题），
  否则回退深色等宽文本。
- **Brief** 为 Markdown + Acceptance 清单；**PTY** 为深色等宽
  快照 + 紧凑软键条。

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
  角容器（raised+inputBorder+FocusWithin 环），内层 TextInput
  无边框无背景；用户气泡右对齐 raised+发丝边；Thinking 用
  chevron SVG（不用 unicode ▸/▾）；工具卡 Show/Hide/Raw、审批
  Deny/Cancel、文件树行、面包屑、PTY 软键均为 ghost 原语。

## 终端工作区（`term.go`、`term_desktop/mobile.go`）

- 每会话 `TerminalWorkspace`（模式 0/1、标签、活动键）；切换
  不重建另一侧。agy 挂 `StreamSessionPTY`，pi 经 `CreateTerminal`
  并先查 `ListTerminals` 复用。
- 标签条复用 28 DIP `pane_header_bar`：活跃标签 raised 芯片+绿点，
  `Shell`/`Shell #N` 命名，`×` 带 `Close <名>` 标签。
- 纯 Go 渲染器（termemu）用于 Android/iOS/无头；桌面仅在
  `SetLiveWindow(true)` 且插件可用时挂 libghostty-vt，否则回退。
  桥接 Conn 带 `Resize`；输入 FIFO 单协程、尺寸最新值通道、
  关闭后迟到块被所有权检查丢弃。

## `internal/client` 契约

`client.New(url, token)` 规范化 `host:port`→`http://…`；
`StreamEvents` 重放 `seq>afterSeq` 后实时流，去重不回退；畸形
或 >16 MiB 数据帧中止流；`ctx` 取消以 `ctx.Err()` 结束。

## 未决项

- **Android 运行时未在设备验证**；明文 `http://` 仅允许
  localhost/127.0.0.1/::1，跨主机局域网 HTTP 仍未解决。
- 真实设备/原生渲染未测，全部验证为宿主机无头。
