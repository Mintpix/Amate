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
  区分画布、外框、卡片与浮层，配 1 DIP 细描边、仅浮层投影和
  低饱和语义 tint；行内卡片与按钮保持扁平，不给每个区域都铺
  同一种灰卡片或柔和阴影。
- 四套 Amate 自有配色方案（`graphite` 默认暗色、`midnight` 暗色、
  `paper` 亮色、`latte` 亮色并显示为 Catppuccin Latte）由
  `themeForScheme(sc, density)` 生成 `ui.Theme`；`ApplyTheme` 即时更新
  全局 token、`Context.SetTheme` 并 bump `themeKey` 重建视图。侧栏底栏
  日/月图标在 `graphite` 与 `paper` 间快捷切换，四套方案与字号/密度
  位于 Settings → Appearance。旧键静默归一化：`dusk` 与
  `catppuccin-mocha` → `midnight`，`amber` 与 `gruvbox-dark` →
  `graphite`，`catppuccin-latte` → `latte`，`dark`/`github-dark` →
  `graphite`，`tokyo-night` → `midnight`，`light`/`github-light` →
  `paper`；已有配置无需迁移。
- 表面阶梯：暗色方案保持 `chrome < background < raised < popover`；
  Graphite 画布 `#0d1117`、chrome `#090c10`、raised `#161b22`、
  popover `#1f242c`。Paper 画布/chrome/popover 为白色，raised
  `#f6f6f6`，分段轨道 `#ededed`。Latte 使用画布 `#eff1f5`、chrome
  `#e6e9ef`、raised `#f5f7fa`、popover `#ffffff`、分段轨道
  `#dce0e8`；正文 `#4c4f69`、弱文案 `#55586e`、前景 Accent
  `#1758c6`、危险 `#c20f39`、成功 `#2a6f20`、警告 `#805000`。
  Latte 的正文/弱文案/Accent/状态色与按钮文字在浅色表面上均通过
  `theme_test.go` 的 ≥4.5:1 对比度断言；其他主题使用各自的同阶表面。
  标题栏、侧栏、图标轨、检查器外壳用 chrome；工作区画布用背景色；
  用户气泡、卡片与激活设置面用 raised；弹窗/浮层/确认框用 popover、
  1 DIP `borderColor` 边线和 `shadowFloating`，行内卡片与控件不挂阴影。
  `accentSoftColor`、`successSoftColor`、`warningSoftColor`、
  `dangerSoftColor` 由当前方案语义色派生，用于徽章、运行条、错误
  卡、成功反馈和选中态，避免整块高饱和色块。共享圆角基数为 6 DIP，
  composer 为 raised 单层输入面、16 DIP 圆角与 1 DIP 细边；浮层
  卡片为 12 DIP。外壳几何：标题栏 36 DIP、手机顶栏 48 DIP、
  图标轨 40 DIP、桌面侧栏 header 与右侧 titlebar 同高（至少 36 DIP）、
  桌面检查器 header 38 DIP、phone drawer header 44 DIP；pane 内部共享标题条
  可为 28 DIP。Files/Git/Brief/RunConfigs/
  Transfers 共用 `inspectorCard`（10×12 DIP 内边距）和 12 DIP 半粗
  分区标题，分隔线统一为 1 DIP。
- 密度 `comfortable|compact` 除主题 `Spacing`（4/3）外，还真实改变
会话行高（有副标题 44→36 DIP、单行 32→28 DIP），切换后立即可见；
分组子会话左缩进 18 DIP，标题 13 DIP、元信息 11 DIP，状态圆点 8 DIP；
工作区组头固定 44 DIP，分区头固定 36 DIP；字号 12–18 通过
  `SetZoom(fs/14)` 生效并持久化。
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
  `SegmentTrack` 轨道 + popover 激活 pill + accent 细边，保留方向键/Home/End；
  Chat/Terminal 复用相同 pill 样式并保留 `SetTerminalMode` 副作用
  与无障碍标签；长度按内容收紧，填满模式只用于 Git 视图切换）。
  共享视觉原语还有 `surfaceCard`（raised 底 + 细边，无 elevated
  阴影）、`softBadge`/`neutralBadge`（语义 tint 胶囊标签）、
  `iconTile`（柔和色底图标块）与 `workspaceAvatar`（按名称种子
  选色的首字母方块）。Chat 用户气泡为右侧 raised 中性气泡（10 DIP
  圆角、1 DIP 细边、8×13 内边距）；Thinking 与折叠工具行为扁平内联步骤行，
  仅展开时出现 1 DIP 细框；审批卡用 popover/语义 tint 8 DIP 卡面；
  composer 为 16 DIP 圆角 raised 输入面与 32 DIP 圆形发送/停止按钮。
  Settings 七段导航、分组开关卡、主机/主题卡和弹窗统一走上述
  表面层级；Brief 阅读视图用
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
  Save + “Use local daemon”；错误摘要内联，
  技术细节默认折叠（`safeDetail` 仅给安全原因，暴露
  userinfo/query 的 URL 与令牌绝不上屏）。卡片位于全高可滚动
  容器内并垂直/水平居中，窄屏仍可滚动到全部操作。
- Offline 卡：`Offline · 主机`（`connHost` 脱敏）、错误摘要、
  折叠 Details、`Retry` / `Open Settings`，桌面端另有
  `Switch to Local`。离线/关于页只显示 `connHost` 的 host:port，
  不显示原始端点 URL。Offline 卡与首启卡共用居中可滚动容器。
- **Settings 中心**（整列替换工作区）：顶部搜索框按标题/关键词过滤，结果点击后清除搜索、
  打开所属页签并把对应控件滚动到视口内（锚点），无匹配显示说明；固定七分区左导航
  `Connections` / `Appearance` / `Agents` / `Chat & Composer` /
  `Sidebar` / `Shortcuts` / `About`（窄屏改为自动换行的分段
  导航，390 DIP 常规字号下两行、18 DIP 字号下三行，全部标签可见）；
  `← Back` 与右上角 `×` 均可关闭并清理编辑态。Connections 顶置只读 **`Local (This Machine)`**（带
  `Built-in` 标记，不可删，非激活时提供 `Switch to Local`），其下
  为已保存局域网主机（唯一 Active 标记 / 非激活时 Connect / Edit /
  Test / Delete）与新增/编辑表单（保存也走 intentSave）；新增
  主机表单下方是默认折叠的 `Advanced` 区，收纳外部编辑器/文件
  管理器、登录启动、退出后保持服务器运行与服务器管理；设置
  搜索或命令面板跳到 `server-admin`/`external-apps` 时自动展开
  该区。完整分区细节见下文“Settings 中心”一节。
- 侧栏 Host 区：顶行仅显示状态点（绿/琥珀/灰）+ 主机名 + 连接/
  刷新图标。**Local 已连接时合并为唯一可点击的当前主机行**
  （标签 `Local host: Local (This Machine)`，点击已激活 Local 为
  no-op）；连接远程/离线/未配置时保留当前主机行，并在其下
  置顶只读 **Local (This Machine)** 切换入口（点击拨 Local，
  不可删，不落盘；Local 随机令牌绝不出现在 UI/表单/配置文件
  中）。**红色错误文本不进侧栏**。侧栏顶部为扁平快捷入口
  （`Open command palette`、`Past conversations`），字级 13 DIP、
  默认弱化且悬停提升对比；会话行左右内边距各 10 DIP，组内行额外左缩进
  10 DIP；底栏为连接状态词（online 绿 / offline 琥珀 / 其余弱化）+ 主题切换 +
  设置入口。桌面侧栏从窗口顶部开始并铺满窗口高度；header 与右侧 titlebar
  同高（至少 36 DIP），使用 12 DIP 右内边距与 `max(12 DIP, native titlebar left inset)`
  左内边距，包含 Amate 标记和面板内 `Toggle sidebar`，同时支持拖动窗口；主体使用
  10×12 DIP 内边距、
  8 DIP 组间距，40 DIP footer 使用 12 DIP 水平内边距。会话行左右各
  10 DIP、组内会话另有 10 DIP 左缩进，标题与副标题间距 2 DIP；选中行
  使用柔和 Accent 表面、8 DIP 圆角和中等字重，不绘制重边框。
- **出站代理**：`ProxyMode` 持久化 `system`（默认）/`none`/`manual`，
  手动模式只接受无 userinfo 的 `http`/`https`/`socks5` URL
  （非空主机、无路径/查询/片段、≤2048 字节、无控制字符），错误
  不回显 URL 或凭据；`localhost`、`*.localhost`、`127.0.0.1`、
  `::1` 与其他回环地址始终直连。该设置同时驱动主机连接、健康
  检查与桌面/移动应用更新检查（`AppUpdater.SetProxy`），保存后
  立即生效。
- **SSH 主机元数据**：仅在用户点击 `Discover SSH hosts` 时读取
  宿主 OpenSSH 配置（256 KiB 常规文件上限）的 `Host`/`HostName`/`User`/`Port`，跳过通配符、
  否定模式、`Match` 与 `Include`，不读取密钥文件、不访问网络；
  发现的记录单独持久化（最多 64 条）并以扁平悬停行（不嵌套卡片）
  在列表中提供 `Fill connection form`，只预填主机名并保存 `pendingSSH` 元数据，
  **不会自动连接或保存主机**；真实保存连接后把
  `HostConfig.LastDiscovery` 作为只读展示信息关联到该主机。读取
  失败只显示通用提示，不回显路径。移动端该能力不可用。
- **设备保护与隐私幕**：`Keep awake while Amate is active` 通过宿主
  注入的幂等租约获取器管理最多一个租约，仅在开启、在线/活动且
  存在运行中会话时持有，空闲、离线、关闭、`stopWork` 或 `App.Close`
  释放；获取失败时立即回滚开关与持久化设置并显示提示。
  `Hide content when the app is in the background` 与移动端
  `AppLockEnabled` 在进入后台/失去活动/挂起/锁屏时立即显示顶层
  不透明隐私幕并锁定，遮罩居中显示锁图标；`Unlock` 触控高度 ≥36 DIP。
  解除锁定需要离主线程的设备认证（失败/取消保留遮罩并显示错误）；锁定期间阻断快捷键，但**不调用
  `stopWork`、不改变连接代次、不中断网络刷新/重连**。移动端首次
  启动默认开启应用锁与后台隐私幕且只应用一次，之后尊重用户设置；
  `Auto-lock after` 持久化 0–240 分钟并由宿主空闲时间驱动。
  `Advanced → Server administration` 显示 daemon `HostInfo.Version`
  与版本不匹配提示，并说明本地 daemon 升级跟随签名应用更新、
  独立 `amated` 使用 `--version`/`--check-update`。

## 外壳布局（断点 `Wide(w)=w≥720`）

**宽屏**：左侧栏由外层 `ui.Split` 放在第一列，从窗口 `y=0` 铺满高度；
左侧 header 与右侧 36 DIP chrome titlebar 并排且底边齐平，显示 Amate 标记与
面板内 `Toggle sidebar`。标题栏仅位于右侧工作区列；左侧栏展开时不保留空白
占位，收起后才在 titlebar 左端显示展开入口。titlebar 保留会话标题/分支、
`Chat|Terminal` ghost 分段、`+` 新建会话、查找、停止会话，以及仅在对应面板
收起后出现的展开入口。展开的右侧检查器在自己的 38 DIP header 中显示 pane
信息、刷新与 `Toggle inspector`。左栏 scroll body 为 10×12 DIP 内边距、主要
区块间距 8 DIP，底部 40 DIP footer 为状态词、主题切换与设置入口。左侧栏
可拖拽/折叠（150–360，默认 240），中央为工作区，右侧检查器可拖拽/折叠
（200–480，默认 320），最右固定 40 DIP 图标轨道
（Files/Git/Diff/Brief + agy PTY；每个图标目标 32 DIP 并在轨道居中；
点击已开项折叠，轨道保留；激活项柔和底）。**Host 区归属左侧栏**
（状态点+主机名+Connect+Refresh 图标，桌面端 Local 已连接时合并为单行、
远程时置顶切换行），标题栏不重复；`+` 新建会话为顶栏唯一入口
（宽屏 Sessions 分区头不重复，仅手机抽屉保留）；空工作区（在线且未选中会话）
显示“No session selected.”，并在在线时直接列出最多 3 个 Recent conversations
（点击选中会话）与 Workspaces 快捷入口（点击以该工作区目录打开 New session）；
Offline/Setup 卡替换整个工作区容器。连接与新建会话表单为 `ui.Dialog` 弹窗。

**720 宽度不变量**：侧栏外层 `Split` 使用
`FirstMin:150/FirstMax:360/SecondMin:280`（工作区 240 + 图标轨 40）；
工作区与检查器内层 split 分别以 240 和 200 DIP 为最小宽度。小于
960 DIP 时打开检查器会折叠侧栏，为工作区、检查器与 40 DIP 图标轨留出空间。
**窄宽屏折让**：宽屏但 `<960` 时打开检查器自动折叠左侧栏
（`openPane` 读 `winSize`），保证阅读区与检查器空间；用户可
手动重开。

**窄屏**：48 DIP 单行顶栏（抽屉、标题、可点击的 Needs-you 铃铛
（打开抽屉）、`Chat|Terminal`、连接状态点（32 DIP 触控目标，主机名
在抽屉）、Inspector、停止会话）；侧栏在 `mobile.Drawer`，自带 44 DIP
header（Amate 标记与 `Close`）及 10×12 DIP 内边距的滚动内容区，包含完整
host/Connect/新建入口；共享 sidebar 内容不带桌面 header。Inspector 开
`mobile.Sheet`——顶行为横向图标面板选择器 + 共享刷新 + 关闭，内容与宽屏
检查器共享。

**持久工作区布局**：`config.PaneLayout` 原子保存 split mode、0.25–0.75
比例、两个稳定 pane slot 和 inspector side。命令面板可水平/垂直拆分、交换
pane、把检查器移入 split、把任一 split pane 移回检查器、切换检查器左右侧，
或恢复默认布局；拖动 divider 也持久化比例。宽屏布局仅在活动会话、在线且
空间足够时显示；竖向 split 至少需要 440 DIP 高，横向 split 会为侧栏、工作区
和未嵌入的检查器预留空间。小于 720 DIP 时继续使用现有单表面、Drawer 与
Sheet；缩到窄屏不会改写保存值，回到宽屏后恢复 split。切换会话时按保存的
slot 重新加载可见 pane。

## Chatbox 呈现与 Q&A 契约（`chat.go`、`chat_format.go`、`state.go`）

- **空消息态**：聊天内容区以居中的 40 DIP 弱化图标和 14 DIP 单行文案呈现，
  不套外框；只读历史使用 History 图标，普通空会话使用 Send 图标。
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
  支持 Cmd/Ctrl+Enter 提交。所有提问/权限操作按钮触控高度 ≥32 DIP
  且操作行可换行；长说明限高可滚动。多条待处理审批一起收纳在
  composer 上方的 `Pending approvals` 限高滚动区，每条独立提交、
  互不覆盖，短视口（390×600、18 DIP 字号 + Spacious）下滚动审批区
  时 composer 仍固定在窗口内；审批提示中的反引号行内代码以不拉伸的等宽 chip 呈现，
  次级操作按钮具备 ≥32 DIP 的边框触控目标；分类图标为 14 DIP、眉题为 11 DIP semibold。
  错误卡的 `Retry` / `Open Terminal` 也使用 ≥32 DIP 描边次级按钮。Abort、运行时错误、停止与守护进程关闭
  都清理待处理审批与 Needs You 状态，延迟回合结果在最后一个审批解决后恢复；
  Agy 新工作区的 workspace-trust 提示只显示非阻塞的 Terminal 引导，绝不替用户自动接受。
- **Tool Permission**：显式显示 `Tool` 名称与格式化后的等宽参数/
  命令预览（限高可滚动），再提供 `Allow`/`Deny`/`Cancel`；
  拒绝时可填写 `Rejection reason (optional)` 并随决定发送；
  工具权限另提供 `Allow for session`（`scope=session`）。
- **问题表单（form）**：多字段问卷渲染为一个限高 `ScrollView` 表单，
  字段标签带 `*` 标明必填；text/number 输入 `Enter` 等提交（
  `OnSubmit`），select/multi/confirm 使用带选中态的可点选项按钮与
  `Yes`/`No`，底部为 `Submit answers`/`Cancel`。客户端按与守护进程
  一致的必填/数字规则做本地校验并内联显示错误，不发起无效请求；
  单选项提交时归一化为 `value`，多选保留 `selected`；状态错误不阻塞
  重试。390×600 窄屏下所有控件不超出视口宽度，确认行位于表单
  `ScrollView` 折叠区时可滚动触达，提交/取消按钮保持可见。
- **计划评审（plan_review）**：标题为 `Plan under review`，显示计划
  Markdown，并提供 `Approve plan` 与 `Revision instructions` +
  `Request revision`（以 `allow=false` 和修订文本回传）。
- **有序队列 UI**：运行中发送保留 steer 语义；`Queue` 按钮（
  `Queue this message for after the current turn`）将当前输入与待发图片
  入队（走队列 API 而非 steer），队列区域显示等待数、暂停/恢复、每条消息的
  编辑/删除与 `queue.changed` 快照；暂停时显示 `Paused` 与原因；暂停、Edit 与 Remove 使用 ≥32 DIP 描边按钮，
  390 DIP 手机队列预览单行省略以留出操作区。入队失败恢复输入框文本并保留
  错误；编辑失败保留编辑器与已输入文本、原队列项不变；编辑/分叉
  失败均不关闭编辑器，成功后才清除。用户消息提供 `Edit & fork
  message` 打开编辑分叉对话框，失败保留文本与错误，成功选中新会话；
  随事件回放的迟到或重连队列快照以权威快照覆盖，避免重复条目。
- **回答留痕**：任何提问或审批解决后，卡片不得凭空消失；时间线
  追加一条简洁的 `Answered`（或 `Cancelled`）记录，包含问题摘要
  （`Agent question`/`Tool permission` + 标题）与用户选择/决定。
  本地成功解决立即记录，随后到达的 `approval.resolved` 按
  `RequestID` 幂等，绝不重复追加；选择/拒绝/取消都必须留下记录。
- **状态与工具卡**：工具卡仅由摘要区域切换展开/收起，展开后的参数与输出可交互且
  不会因点击正文而误折叠，展开区提供 Copy tool output 控件；
  `StatusRunning` 显示实时状态条
  （等待首 token、流式回复、思考中、工具执行），并实时展示 pi
  `setStatus`/`notify` 进度（剥离 ANSI，按 `statusKey` 清除；空
  `status` 的 `status.changed` 只更新 `Progress`，绝不改变生命周期
  状态或让空闲会话误发 `steer`；仅真实的 `StatusIdle` 会话可用
  `Idle` 状态条展示启动进度（待审批等非 idle 状态绝不误标为
  `Idle`，也不显示 `Running…`/`waiting for the first token`）。
  pi 的 `message_end` 错误
  （`stopReason=error`/`errorMessage`）立即结束 `StatusRunning` 并
  展示完整错误卡片，`agent_end` 也立即落定并展示完整回复，绝不
  无限停在 `waiting for the first token`。Thinking 卡片流式时显示
  `Thinking...`、结束后显示 `Thinking` 并可折叠；折叠摘要高度为桌面
  28 DIP、窄屏 32 DIP，展开正文在带 `Thinking details` 标签的 220 DIP
  限高滚动区内。折叠工具卡用人类可读摘要（命令/路径/pattern，不直接吐原始
  JSON），摘要是唯一展开入口，Show/Hide 无障碍名保留、视觉仅显示 chevron；
  展开态使用单一外层表面，参数/输出分别以 `Arguments`/`Output` 标题和
  `Tool arguments`/`Tool output` 标签呈现，滚动区分别限高 120/240 DIP，
  保留 `Raw` 与 Copy tool output。
- **回复与错误**：Assistant 回复完成后提供 `Copy` 按钮与 `Copied`
  反馈，过滤空占位行；Markdown 正文以 1.55 行高、分明的标题/段落/列表
  间距呈现，行内代码用轻量主题底色，引用用强调色细竖线；代码块按活动主题
  着色并裁切在单一圆角边界内，36 DIP 头部左侧显示语言、右侧保留 MyGo
  内置且触控高度 ≥32 DIP 的 Copy，`WrapCode` 始终为 true，长行在窄屏内
  换行而不裁切。Brief 沿用主题化代码块并使用基础表面底色。错误卡片显示可读原因
  （运行时错误含解析路径、argv、退出码与 stderr），并在适用时提供 `Retry`
  与 agy 的 `Open Terminal`。
- **Composer 与发送失败**：Composer 为增长受限的多行 `TextArea`
  （`Lines(1,8)`、`MinHeight(0)`）：`Enter` 发送、`Shift+Enter`
  插入换行、Cmd/Ctrl+Enter 也提交；运行中发送保持 steer 语义并显示
  `Steer — interject while running…` 等随发送模式变化的短占位提示
  （避免平板窄栏换行裁切）。Pi PTY 把文本写入 TUI，由 Pi 按实时流式状态
  解释 Enter（新回合或 steering）；`Stop` 发送 Esc。Pi 状态只由 JSONL
  中真实 user message 驱动。发送
  失败必须在输入框上方持久显示错误（含实际原因、`Retry`、
  `Dismiss error`），恢复草稿而不是静默丢弃。
- **长对话导航**：线程 `ScrollView` 绑定 `ChatScroll`，长转录只按
  `chatWindowSize=80` 项滑动窗口布局（`VisibleRows` + `rowEls`，模型仍保留
  全部 `Rows`）；窗口顶部/底部提供固定的 `Load earlier messages` /
  `Load newer messages` 控件，窗口大小不随翻页增长。离底部超过阈值时
  才显示悬浮 `Scroll to bottom`；滚动上翻期间到达的实时输出不会拉动视口，
  而是累计 `NewBelow` 显示 `N new messages` 按钮，点击跳到首条未读并清零。
  每会话按 `hostKey + sessionID` 在 `config.json` 的 `read_seqs` 持久化当前
  可见的最高事件 seq：切换主机/会话、关闭应用时写入，重开/切回时按该 seq
  定位并恢复非底部阅读位置；跟随底部且未在平滑滚动时写入最新 seq；
  `ResetPreferences` 保留阅读位置。切换会话、主机或异步若干文件/Git/Brief/Diff
  回调时按会话代次丢弃陈旧写入；查找与历史回放产生的旧事件不会重复追加聊天项或
  制造未读计数。
- **按可见表面查找**：标题栏搜索按钮、手机顶栏搜索按钮、命令面板
  `Find in conversation` 与 `Cmd/Ctrl+F` 打开当前可见表面的查找条：聊天模式
  打开聊天查找，终端模式打开活动终端标签的查找；Settings 页面打开时 Find 按钮禁用且
  快捷键不产生隐藏查找，移动抽屉或检查器 Sheet 打开时 Esc 先交给顶层关闭。
  聊天查找在已加载的完整 `Rows` 文本/工具输出中不区分大小写匹配，显示 `1 of N` /
  `No matches`，`Previous`/`Next`（Enter 为下一个）循环跳转，目标不在当前
  窗口时移动有界窗口并 `ScrollIntoView` 定位；终端查找按行匹配并显示计数与
  `No matches`；关闭查找清空查询与匹配状态并恢复焦点。查找条与历史页脚控件在
  390 DIP 窄屏自动换行；Esc 优先级为模态框/抽屉/Sheet > Settings > 终端查找 >
  聊天查找；切换会话关闭旧会话的全部终端查找，聊天/终端模式切换互相关闭对侧查找。
- **适配器链路**：保留的内部 Pi RPC adapter 才支持
  `extension_ui_request` `select`/`confirm`/`input`/`editor` 与响应 JSON
  （`value`、`confirmed`、`cancelled`）往返；生产 Pi live PTY 的原生提示由
  Pi 在 Terminal 中处理，不生成 Amate `approval.requested`/Needs You，也不能由
  Amate 的审批控件回答。新建 Pi 会话不显示 `Manual approvals` 开关，并提示
  该设置仅适用于 agy；全局 Agents 设置中的默认开关仍可配置。`notify`/`setStatus`
  进度不影响生命周期状态；`message_end` 错误与 `agent_end` 落定立即展示完整错误/回复；agy `PreToolUse` 人工审批
  携带 `ToolName` 与 `ToolArgs` 并支持 allow/deny/cancel。
- **回归测试与截图**：`chat_qa_test.go`、`chat_more_test.go` 以
  真实 `ui.NewTester` 覆盖上述点击提交、自定义回答、取消留痕、
  工具权限、运行状态与实时进度、异步 SSE 重连/replay、流式气泡
  打开期间的纯进度更新、复制、多行发送与回到底部；适配器测试覆盖
  pi `prompt`+`streamingBehavior` 空闲/活跃语义、`user.message` 与
  响应同批到达时的顺序、`message_end`/`agent_end`/仅错误/迟到
  settled、多 assistant 内容与空 `text_end`、stderr/秒退诊断、
  Windows `.cmd` shim RPC 与 agy 人工审批参数；
  `TestRenderChatShotsV027`、`TestRenderFullShots` 与
  `TestRenderRound4VisualShots`（`AMATE_SCREENSHOT_DIR` 驱动）渲染桌面、
  平板与 390×600 手机关键状态；Round 4 覆盖 Graphite/Paper 的 Markdown、
  Thinking/工具卡折叠与展开、Git Diff。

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
默认按工作区文件夹分组，44 DIP 组头按“折叠指示、首字母色块、名称/摘要”排列，
摘要含分支与会话数/running/needs you；组间留 8 DIP，组头与子行间留 3 DIP，
组头内层水平内边距 4 DIP，子行内容水平内边距 8 DIP。右侧常驻新建/移除图标。桌面组头常显 28 DIP 更多按钮，以菜单提供 Pin/Unpin、Open in 与 Rename；窄屏仅展开组显示 32 DIP 直达操作行，折叠组隐藏次级操作；
点击组头折叠并落盘；
  组头 `+` 以该路径预填 cwd 新建会话（请求保留原始字节），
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
  （不能只用 `SessionID`）；待处理数只显示在区块标题中，条目使用 warning tint 图标块，
  当前会话有轻量选中态，并显示原因与代理短标签；点击条目选中会话并切回 `Chat` 模式。
  `refreshNeedsYou` 失败在侧栏显示 `Could not refresh Needs you: …`
  与 `Retry`，后续成功清除；审批解决/提示发送/中断成功及轮询后立即
  刷新列表。手机顶栏铃铛可点击打开抽屉。
- **目录选择器**：`ui.Dialog` 模态，调用 `Backend.FSDirs`
  （`GET /api/v1/fs/dirs`）浏览主机目录；含面包屑/当前路径、`Up`、
  `Home`/盘符快捷位置、过滤框、仅子目录列表（Git 仓库带图标/徽
  章）、`Select Folder` 主按钮、`Cancel` 与右上角 `×`。加载中、
  失败或已关闭时清空旧路径/列表并禁用 `Select Folder`；序号使迟到
  响应失效；导航（Up/面包屑/快捷位置/子目录）清空上一层过滤词；
  `×`/Cancel/Esc/遮罩关闭走同一清理（从 New session 的 `Browse…`
  进入时回到 New session 并保留原输入）。弹窗宽度随窗口收敛，
  390/720/1280 下输入框、面包屑、快捷位置与按钮均有非零尺寸且在窗口内。
  目录选择器内提供 `Folder path` 输入框与 `Open folder path`：
  打开弹窗时从 trim 后的草稿/自定义路径启动，不自动回退到父目录或
  Home；缺失或无效路径保留错误状态并清空当前列表，由用户直接输入
  另一路径回车/点击 Go，或点击 `Go to home folder` 清空输入并重新
  加载主机默认目录。`Select Folder` 仅在加载成功且输入框仍与该已加载
  目录一致时启用，直接编辑路径但未 Go 不能提交旧目录；加载期间用户
  的新输入不会被迟到响应覆盖（迟到响应只更新列表，不覆盖输入）。
  加载中、失败、空目录与过滤无匹配提示均为响应式切换；失败状态面包屑
  显示 `No folder loaded` 而不残留 `Loading…`，过滤框与列表隐藏；错误卡
  固定在滚动内容区下方、操作行上方，详情限制高度并可滚动；`Retry` 重试
  当前输入框中的路径，编辑失败路径后不会重载旧目标。取消/关闭始终保留
  原草稿且不会改写设置。弹窗面板宽度覆盖主题缩放后的默认 MinWidth 并
  保留 12-DIP 窗口边距，内容区可滚动、操作行固定在底部；`Cancel` /
  `Select Folder` 触控高度 ≥32 DIP，快捷位置多盘符可换行。
  390 DIP、18 DIP 界面字号 + Spacious 密度下 390×844 与 390×600
  的长错误/多 Windows 盘符场景均保持面板、路径输入框、Go、错误恢复、
  取消与选择按钮在窗口内（见
  `TestDirectoryBrowserPathControlsFitPhoneLargeFont`、
  `TestDirectoryBrowserLargeFontShortViewportWindowsRoots`、
  `TestDirectoryBrowserRetryUsesEditedPath`、
  `TestDirectoryBrowserLoadingEmptyStateReactive`、
  `TestDirectoryBrowserFilterNoMatchReactive`、
  `TestDirectoryBrowserSelectRequiresLoadedPath` 与
  `TestDirectoryBrowserLateLoadDoesNotOverwriteTyping`；57–64 号手机截图
  覆盖 worktree 新会话（57 为常规手机 fixture）、大字号目录选择器/错误/
  短视口错误与 Home 恢复、Settings 自定义目录以及短视口 backend 错误
  （58–64 为大字号 fixture））。
  `+ New Workspace` 打开 **New workspace** 对话框，提供三条路径：
  `Open folder…` 进入目录选择器并持久化当前主机工作区；
  `Clone repository` 校验仓库 URL 后调用 `POST /api/v1/git/clone` 并加入工作区；
  `Create folder` 调用 `POST /api/v1/fs/mkdir` 创建并在父目录下加入工作区。
  工作区行支持 Pin/Unpin（置顶排序并持久化）、Rename 对话框和
  Open in（主机检测到的编辑器/文件管理器，或自定义编辑器命令，
  命中后关闭对话框，失败留在对话框内可读）；New session 的
  `Browse…` 选择后回填 cwd 并返回新建会话弹窗；Settings → Agents 的
  `Custom working directory` 提供 `Browse custom working directory`，
  打开时从已输入的自定义路径起步，选择后回填 `customCwdIn`、落盘
  `CwdStrategy` custom 路径并保持 Settings 打开，取消则原样保留输入
  与已保存策略。
- **统一关闭入口**：Connect / New session / Directory Browser 弹窗
  均有右上角 `×` + `Cancel`（保留 Esc/遮罩关闭）；Settings 视图
  除 `← Back` 外有右上角 `×`；侧栏每个会话行末尾有 `GroupHover`
  （无悬停/触屏常显）的 `×` 停止会话按钮（`Stop session: …`）；
  每个工作区组头有 `+`/`×`；桌面左侧栏顶对齐 header 与右侧检查器各自的
  header 内含收起按钮；侧栏 header 与 titlebar 并排并从窗口顶边起始，检查器
  header 为 38 DIP。面板收起后对应展开按钮才出现在主顶栏。手机
  Drawer 有自己的 44 DIP header 与 `Close`，不复用桌面收起按钮。
  手机抽屉或检查器 Sheet 打开时触发 New workspace / Rename workspace /
  Open in / Connect / Stop agent 确认等模态入口，必须先关闭两者再打开模态框，
  关闭模态框后保持抽屉/Sheet 关闭，不得叠加模态层或恢复旧返回位置。

## Settings 中心（`settings.go`、`settings_preferences.go`、
`shortcuts_custom.go`、`host_node5_ui.go`、`updater.go`、
`settings_admin.go`、`preferences.go`、`agents.go`、`theme.go`）

- **七分区导航**：`Connections` / `Appearance` / `Agents` /
  `Chat & Composer` / `Sidebar` / `Shortcuts` / `About`；桌面/平板
  为左侧导航 + 可滚内容两栏，导航按内容高度起始对齐，不拉伸填满视口；窄屏为自动换行的分段导航（390 DIP
  常规字号下两行、18 DIP 字号下三行，七个标签全部可见且不截断；分区按钮最小高度 32 DIP、横向内边距 8 DIP、分段间距 4 DIP）；
  `← Back` 与右上角 `×` 均可关闭并清理编辑态/确认态；所有新增偏好字段持久化到
  `internal/config`（`config.json`），重启后完整恢复。
- **Connections**：Settings 在桌面宽屏使用最大 860 DIP 的居中外壳，
  搜索横跨外壳可用宽度，分区内容最大 640 DIP 并与左侧导航右缘对齐；
  各区块保持 14 DIP 纵向节奏，
  窄屏保持可用宽度与滚动空间。置顶只读 `Local (This Machine)`，已保存 LAN
  主机支持添加/编辑/删除/连接（`Active` 仅由 `connectedURL` 判
  定）与 `Test` 健康检查；Connect/Test、复制/编辑/删除图标按钮均
  为 ≥32 DIP，动作组空间不足时整体换行而不挤压主机名；测试中状态以弱化 raised
  条呈现，结果以无边框 success/danger 语义条和对应图标呈现；独立 `hostTestErr`
  信号表达错误，不按翻译文案推断状态。结果按主机名回显 `Connected · N ms`（附真实延迟）、
  `timed out after 4s` 或 `cannot reach`，不暴露令牌或原始错误；删除主机会清理该端点的
  上次工作目录记忆。其下依次是出站代理、SSH 主机元数据与设备
  保护卡片（见“连接状态机与 Local 模式”）；代理/发现/保护/关于等
  次级操作统一使用带边界的 ≥32 DIP 按钮；`Advanced` 折叠区
  默认收起，包含外部编辑器/
  文件管理器命令、`Open at login`、`Keep server running after quit`
  与 `Server administration`（主机信息含 daemon 版本、重启/测试本地
  daemon）。
- **Appearance**：四套持久化主题 `graphite`（默认暗色）、`midnight`
  （暗色）、`paper`（亮色）与 `latte`（亮色，显示名 Catppuccin Latte），
  每张主题卡带色块预览与简洁名称；点击即时调用 `Context.SetTheme`、
  更新全局颜色/终端底色并重建 UI，同时原子写盘。旧键静默归一化：
  `dusk`/`catppuccin-mocha` → `midnight`，`amber`/`gruvbox-dark` →
  `graphite`，`catppuccin-latte` → `latte`，`dark`/`github-dark` →
  `graphite`，`tokyo-night` → `midnight`，`light`/`github-light` → `paper`。
  界面字号 12–18（默认 14）、密度 `compact`/`comfortable`/`spacious`
  （默认 comfortable，行高/控件内边距/卡片间距按密度切换）均用
  `ui.SegmentedBase` 单选组渲染为可换行分段（保留方向键/Home/End 与
  无障碍 radio 语义，每项触控目标 ≥32 DIP，390 DIP 大字号下不裁切）、
  终端/代码字号 10–22（默认 13，实际驱动 Markdown 代码块、文件编辑器
  `editor.Font`、纯 Go 终端渲染与已打开桌面终端的 `SetFont`）；界面字号与
  代码字号均显示响应式文字预览，代码字号步进按钮为带边界的 32 DIP 控件；
  Terminal shell、字体族、Option as Meta 与 copy-on-select 收在同一设置卡中；
  `Reduce motion` 持久化并调用 `Context.SetMotion(MotionReduced|MotionSystem)`，
  缩短/移除过渡、呼吸动画与平滑滚动。四套方案的正文/弱文案在
  background/chrome/raised/popover/SegmentTrack 上 ≥4.5:1，状态色在
  background/raised/popover 上 ≥3:1；Latte 前景 Accent、状态色和按钮文字
  在各浅色表面上 ≥4.5:1；暗色表面按 `chrome < background < raised < popover`
  排列（由 `theme_test.go` 门禁），终端 ≥4.5:1；危险按钮用 `Danger`
  填充与主题 `AccentText` 前景，对比度 ≥4.5:1。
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
  `Home` / `Last directory` / `Custom`（自定义目录输入持久化，带共享目录
  选择器的 `Browse…` 按钮），
  新建会话弹窗按策略预填 `cwdIn`，成功创建后把实际 cwd 记入当前
  主机的 `LastCwds`；`Refresh detection` 重新拉取主机信息并显示
  加载态。`Agent skill` 卡片在连接后读取
  `GET /api/v1/skill/status`，显示 `Installed` / `Outdated` /
  `Not installed`、主机路径与 `Install skill` / `Update skill` /
  `Reinstall skill` 一键安装（`POST /api/v1/skill/install`）；
  失败持续显示可读错误且保留重试，离线时提示连接后再管理；
  安装进行中状态刷新直接返回，不会覆盖或作废正在进行的安装。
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
  （包括空分支校验或 agy 启动失败）时弹窗保持打开，保留 cwd/agent/
  审批草稿，错误卡固定显示在滚动区下方、操作行上方并立即可见，错误
  详情限制高度并可滚动，允许重试；请求进行中禁用重复提交和
  `Browse…`，关闭/取消/重开/切换主机递增请求序号并取消在途上下文，
  迟到的回调不得改写 UI 或会话列表。弹窗提供可选会话名、
  `Create in new git worktree` 开关及展开后的 branch/base ref 字段；
  启用 worktree 时分支为空会持久报错且不发请求。创建成功后把仓库根
  目录（从 worktree 路径按主机路径语法解析，支持跨平台 Windows/Unix
  路径）而不是一次性 worktree 路径写入当前主机的 `LastCwds`。Working directory
  使用共享 `directoryField`：标签行右侧为不收缩的 `Browse…` 按钮，输入框
  单独占满整行，悬停显示完整路径；非空路径在下方以最多两行自动换行，
  超出两行以省略号截断，完整路径仍可通过悬停/聚焦输入框横向查看或复制；
  390 DIP 手机在 18 DIP 界面字号 + Spacious 密度下对无空格 Unix、
  Windows 盘符与中文长路径均保持在窗口内且中文换行正常
  （见 `TestNewSessionDirectoryInputFitsPhoneDialog`、
  `TestNewSessionDirectoryFieldPathVariantsFitPhone` 与 57 号手机截图）。
  弹窗面板覆盖缩放后的默认 MinWidth 并保留 12-DIP 窗口边距，最大高度
  扣除遮罩内边距；内容区可滚动、错误行与操作行固定在滚动区下方，
  `Cancel` / `Create session` 高度 ≥32 DIP。390×600 短视口展开 worktree
  字段时按钮仍可点，空分支校验错误立即出现在滚动区下方
  （`TestNewSessionDirectoryFieldShortViewportActions`、
  `TestNewSessionShortViewportBlankBranchErrorVisible`）。短视口真实后端
  创建失败（测试经 `mockBackend.CreateSession` 注入长错误）不推走固定
  操作行，错误详情可滚动，字段区可滚回 worktree 字段；清除错误后可重试
  成功（`TestNewSessionShortViewportBackendErrorAndRetry`）。
- **Sidebar**：分组/平铺（`SidebarGrouped`）、显示分支与状态
  徽章（`ShowBranchStatus`，隐藏时侧栏元信息只保留会话计数）、
  显示 Needs You 区块/手机顶栏提醒（`ShowNeedsYou`）与
  `Reset split widths`（恢复 240/320 并重置 `PaneLayout` 为单工作区、右检查器，按钮使用带边界的次级样式）
  均即时生效、落盘并更新几何；宽度记忆仍走原有 `PaneWidths`。
- **历史会话、命令面板与通知**：侧栏顶部 `Past conversations` 或
  `Ctrl/Cmd+Shift+O` 打开全部持久会话列表（含 `archived`，由
  `SearchSessions` 请求 `include_archived=1`），支持按标题/代理/目录/ID/
  状态/branch 实时过滤、刷新与失败重试；
	打开停止会话时以只读历史呈现（保留在 `retainedHistory`，不被定时
  刷新驱逐）：重放结束时强制 `status = stopped`、清空进度与待处理
  审批、落定所有流式项，历史重放中的 `approval.requested` 不会弹出
  可操作审批；输入区替换为 `Read-only history` 提示与
  `New session here`，拒绝发送/重试/审批/PTY 软键，并隐藏
  Chat/Terminal 模式切换、PTY 入口以及错误卡片上的 Retry/Open
  Terminal。关闭只读历史只在本地取消流并移除线程，不发送
  `DELETE /api/v1/sessions/{id}`；此时会话关闭控件/命令面板使用
  `Close history` 文案，live 运行时使用 `Stop agent`（先确认），运行中回合的
  `Stop` 只中断当前回合（`Abort`），不停止会话运行时。
  生命周期边界保持明确：`Stop agent`/`DELETE` 终止运行时但保留转录
  与元数据并转为只读历史；`Abort` 只打断当前回合；`Close history`
  只关闭本地视图与 SSE，不删除后端记录；`Archive conversation`/
  `ArchiveSession` 是可逆地从默认侧栏隐藏，仍可在 `Past conversations`
  搜索、打开并 `Restore to sidebar`；当前 API/UI 没有永久删除对话转录
  的操作，停止、关闭视图和归档都不得删除 `sessions/<id>` 数据。
  只读历史页脚以独立卡片呈现说明与操作行（按钮均 ≥32 DIP，次级操作为描边样式）：打开
  新建会话对话框并预填从已保存 User/Assistant 转录生成的可编辑摘要
  （最多最近 8 段，随当前界面语言生成），可修改摘要、名称、目录与
  agent；创建新会话时摘要只进入新会话的未发送 composer 草稿，绝不
  自动调用 prompt，原会话继续保留为只读历史。若原会话存在未发送
  草稿，摘要会附上 `Unsent draft from the original conversation:`
  段以保留草稿内容。Pi 与 Agy 都可原地恢复时优先
  `Continue conversation`，摘要交接保留为无法恢复时的回退路径，
  两者不会混淆。pi 空会话可原地恢复；有历史但 native context 缺失的
  409（`client.IsNativeContextMissing` 分类）不再显示原始 HTTP/POST
  错误或重复 Retry 死循环，而是记录会话级上下文缺失状态、保留转录
  与草稿、隐藏 `Continue conversation` 并显示本地化恢复说明，将
  `New conversation with summary` 提升为主操作。历史对话框正在加载或加载失败时
  不显示“没有历史”空态，只呈现错误与 Retry。`Ctrl/Cmd+K` 与
  `Ctrl/Cmd+Shift+P` 打开命令面板，过滤并执行动作、设置分区/setting
  跳转（打开对应设置页签）和会话跳转；结果按 Actions、Settings、Sessions 分组，
  分组标题不占用结果索引；设置分区移除重复的通用副标题与类别徽标，真实全局快捷键
  显示当前绑定。从 Settings 执行非设置命令时先关闭 Settings 再展示结果，
  `Ctrl/Cmd+,` 在 Settings 内不会重置当前页签，`Ctrl/Cmd+B`/`Ctrl/Cmd+I` 在
  Settings 内不改变背后工作区布局。面板内 ↑/↓ 选择、Enter 执行、Esc 关闭；底部
  快捷键提示与结果区以细分隔线分开，键盘移动选中项时用 `ScrollIntoView`
  保证列表超出视口后最后一项不被裁剪（`TestCommandPaletteKeyboardSelectionScrollsLastMatch`）。
  侧栏顶部 `Open command palette` 与 `Past conversations` 桌面入口显示当前快捷键，
  手机抽屉隐藏快捷键文字。手机顶栏保留 32 DIP 操作热区，`Chat|Terminal` 压缩留白，
  390 DIP 下活动会话标题至少保留 76 DIP 宽度。
  Sidebar 设置中的 `Desktop notifications for background sessions`
  （默认开启，持久化 `hide_notifications`，重置恢复）在后台会话进入
  needs_you / done / error 时调用宿主通知回调（桌面端异步等待系统
  授权，窗口重新激活时清除已展示通知），点击通知打开对应会话：冷
  启动时先记为待打开目标并在首次会话列表到达后消费，已停止会话以
  只读历史重开，已不存在时显示可读错误与 Retry；通知 ID 携带来源
  主机身份与会话 ID（旧的无主机 ID 按当前主机兼容），点击其他主机
  会话只显示明确提示且不打开；主机切换、选择会话/打开设置/历史/
  命令面板/新建会话，或结果到达时存在模态弹窗都会丢弃待打开目标与
  在途查找。模态守卫与通知关闭逻辑共享同一完整清单：Connect、New session、
  Directory Browser、Past conversations、命令面板、New workspace、Rename workspace、
  Open in、图片预览、退出确认与 Stop agent 确认；点击通知先统一关闭 Settings、
  全部模态框、手机抽屉与检查器 Sheet 再跳转，任一模态框打开时迟到通知结果不得切换底层会话。
  初始加载和当前活动会话不通知。停止会话的 Git 窗格显示
  `Managed worktree` 卡片与 `Remove worktree` 预览（`GET /api/v1/sessions/{id}/worktree`）：
  预览显示未提交文件列表、分支名与未合并提交数；脏工作树把确认按钮改为
  `Remove anyway (discard changes)` 并以 Danger + AccentText 主按钮、描边 Cancel 确认，
  在确认后以 `force=1` 移除；分支删除开关
  仅在无未合并提交时默认开启，未合并时禁用并说明分支保留；移除请求为
  `DELETE /api/v1/sessions/{id}/worktree?force=…&delete_branch=…`，成功后更新
  会话 cwd/路径并重载窗格，失败可读并可重试；重载 Git 窗格会清除旧的 scoped
  patch 失败状态，后续 Git 写入失败后的 `Retry` 只重载 Git 状态，
  不会重发过期 Patch。
- **退出保护**：桌面 `OnBeforeQuit` 在存在运行中/待审批会话或未发送草稿时阻止普通退出并
  显示确认对话框（`Quit Amate?` / `Cancel` / `Quit anyway`）；确认后放行并调用 `App.Quit`。
  OS 会话结束（`SessionEnding`）不可阻止也不弹框；取消退出不触发回调。
- **界面语言**：首次运行未保存语言偏好时通过 `mygo.App.PreferredLanguages()`
  推导（任何 `zh*` → `zh-CN`，其余 → `en`），仅在用户于 Appearance
  显式选择后持久化 `en`/`zh-CN` 并刷新界面；已有偏好始终优先。
  当前支持英语和简体中文，不宣称覆盖参考实现的四种语言。
  `T`/`Tf` 与共享控件 helper（按钮、图标可访问名、`fieldLabel`、
  `directoryField`、对话框标题等）调用点由 `i18n_test.go` 的 AST 扫描纳入
  中文目录校验：所有被翻译的字符串字面量必须存在非空 `zh-CN` 条目；
  路径示例、URL、品牌名、OS/版本指标、命令名与 agent 输出等非界面文案保持原样。
- **窗口标题栏与更新**：桌面窗口设置 `TitleBarHiddenInset`，
  视图标题栏与手机顶栏调用 `c.TitleBar()` 避开系统窗口控件
  （macOS 交通灯与全屏变化自适应）并绑定 `DragWindow()`；
  更新可用或待重启时，标题栏显示紧凑更新胶囊（`Update vX` /
  `Restart to apply`），点击打开 About。打包桌面安装使用 MyGo
	签名自更新器（下载/安装/重启）；签名检查不可用、公开 Release
  缺少签名清单或检查失败时回退到公共 Release API 检查并打开下载
  页（此模式不提供自安装）。发布 workflow 仅在 CI 提供
  `MYGO_UPDATER_PRIVATE_KEY` 时以 `mygo build -upload` 发布签名
  manifest/archive/delta，构建矩阵 `max-parallel: 1` 串行合并
  `SHA256SUMS`；早期已发布二进制早于本次更新器实现，不含更新 UI/
  自动检查/回退逻辑，且其发布物没有这些签名清单；尚无生产中签名
  自安装实测，不宣称已有生产自安装。
  每次新检查先清空旧 pending，回退结果永不保留可安装的过时签名更新；
  更新就绪（`ready`）后检查入口禁用且再次调用不改变 pending，直到用户
  重启；长发布说明按 UTF-8 rune 边界截断且不拆分多字节字符；
  native `Check` 在清单缺失时返回错误（触发回退），清单存在但版本
  不高于当前版本时返回 nil, nil（不再回退）；检查到的更新版本、说明与已回滚
  版本在 About 展示。About → Updates 在同时存在更新操作时把 `Check for updates`
  降为次级按钮，仅将下载/打开发布页/重启作为主操作；状态文字分别使用
  accent/success/muted，回滚提示用 warning tint，检查错误用无边框 danger tint。
  `Check for updates automatically on launch` 默认开启，关闭后写入
  `disable_auto_update_check` 并在下次启动跳过自动检查；自动检查失败保持静默，
  手动检查失败显示错误并允许重试。
- **About**：显示 `Amate 0.2.22`（与 CLI/MCP 共享
  `internal/version.Number` 常量）、主机 OS/arch、经 `connHost` 脱敏的
  `Daemon: host:port — healthy` 状态、精简的连接模式（`Connection:
  Local`/`Connection: LAN`）与当前偏好摘要；不展示 home 目录、daemon
  workspace root、外部品牌链接、任何令牌或完整 URL。
  `Restore defaults` 为二次确认（先出现单层 warning tint 确认面，`Confirm reset` 使用
  Danger 主按钮、`Cancel` 使用描边次级按钮），确认后调用 `Store.ResetPreferences`
  重置主题、密度、字体、聊天/侧栏/代理偏好与路径覆写并显示 `Defaults restored`，
  保留已保存主机、工作区、当前激活主机、`LastSessions`（上次选中会话）
  与 `LastCwds`；未发送草稿与 `ReadSeqs` 阅读位置也在重置时保留。
- **真实交互截图**：`AMATE_SCREENSHOT_DIR` 驱动
  `TestRenderScreenshots`、`TestRenderChatShotsV027`、
	`TestRenderFullShots`、`TestRenderNode1To5Shots`、`TestRenderSettingsV0210Shots`、
	`TestRenderFeatureGapShots`、`TestRenderThemeMatrixShots` 与
  `TestRenderRound7SettingsShots`，全部经真实
  `NewApp`/`View→Start`/`SetBackend` 生命周期与真实点击生成
  （桌面 Local、目录浏览器、Settings 七分区桌面/平板/390 手机
  全量、主题 swatches、连接延迟、二次确认、运行状态/复制反馈、
  Midnight 工作台、Chatbox 与运行时诊断、斜杠命令菜单（桌面/390 手机）、
  Pi 默认终端与 Terminal actions 菜单、Files/Markdown、
	Git/Patch、Brief 读写、Needs you 多项、只读历史、worktree 清理、
  new-session worktree 表单（桌面/平板/390 手机，含长路径与展开的
  worktree 选项）、命令面板与 Past conversations、平板
  工作台/命令面板/worktree 表单与 390 手机抽屉/Chat/终端/
  Inspector/设置导航，移动端不注册 Local；目录选择器大字号/错误/短视口
  错误与恢复、Settings 自定义目录与短视口 backend 错误见 58–64 号截图；Round 7
  覆盖桌面与 390×600 的 Appearance 预览/Terminal 选项、多主机健康成功与失败、
  Proxy/SSH/设备保护/Advanced、快捷键待录制、更新与重置、应用锁隐私幕；
  Round 8 的 `TestRenderThemeMatrixShots` 对 graphite、midnight、paper、latte
  各生成 12 张真实字体截图：1280×800 桌面展开/收起面板、Files、Terminal、
  命令面板与 Appearance，以及 390×600 手机主视图、Drawer、Inspector Sheet
  和 Files。面板几何由 `TestDesktopPanelCollapseControlsBelongToPanelHeaders`、
  `TestSidebarContentAndFooterHaveComfortableInsets` 与
  `TestPhoneDrawerHasItsOwnCloseHeader` 覆盖。48、55 号命令面板列表底部只显示
  当前视口可见的部分可滚动结果。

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
  Patch 加载失败后的 `Retry` 重新拉取该文件 scoped patch；任何后续
  成功的窗格重载或 Git 写入失败都会清除 patch 失败状态，不会重放
  旧 Patch。
- **Diff**：`Workspace diff` 明确标注
  `Combined staged + worktree changes`；逐文件卡片共用状态图标、强调的等宽文件名、
  增删计数与 Show/Hide 补丁预览，路径保留伸缩空间、状态和计数不收缩。
- **Files**：Up 图标 + 横向可滚动可点击面包屑（根目录时只保留
  查看器头部的 `/`，不重复渲染内容区根路径）+ 文件过滤框（无匹配显示
  Clear filter）+ 目录/文件图标行；桌面树行保持 28 DIP，手机行最小高度 36 DIP，
  行操作保留 tooltip 与唯一无障碍名，桌面图标目标 28 DIP、手机目标 32 DIP；文件名优先保留宽度；查看器头部提供
  `Copy path`/`Copied path` 反馈，Markdown 默认渲染预览并可
  `Show source`/`Preview Markdown` 切换；文本源可在 `Edit file` 模式编辑
  （`Save file` / `Cancel edit`，未保存状态实时显示 `Unsaved changes`），
  保存走 `PUT /api/v1/sessions/{id}/files/write` 并携带打开时的
  `base_version`；服务端发现文件已被其他进程改写返回 409（`file changed on disk`），
  UI 保持编辑内容并显示 `Overwrite anyway`（`force=true`）与 `Reload from disk`。
  代码视图使用 `editor.View`（`LanguageFor` + `LineNumbersOn` + `SoftWrap`，
  长行自动换行而不被右缘裁切），二进制/截断/
  空目录提示完整，读取错误带 `Retry`。Files 面板同一轮 `loadPane` 还会
  刷新传输列表；桌面可选本地上传文件与下载目标，列表显示方向、路径、状态和
  字节进度，可取消或从服务端偏移续传。上传遇到目标版本冲突时保留任务并显示
  `Replace`/`Cancel transfer`，只有用户点击 Replace 才覆盖。移动端没有宿主文件
  选择器时不显示失效的上传/下载入口。刷新、断开连接、切换连接代次和 App.Close
  会取消本地传输与回环转发控制；仍活跃的上传由拥有它的 Backend 发出取消请求。
  传输行显示进度条与本地化状态徽标（不再输出原始 active/conflict），操作按钮 ≥32 DIP。
  `Port forwards` 是文件树下方的折叠区（默认收起，标题旁带活动数量徽标），
  展开后显示 Loopback port forwards 面板：配置主机侧目标端口与本地回环端口，
  以卡片显示 probing/active/retrying/stopped 的本地化徽标、地址与非敏感错误，
  并以 ≥32 DIP 按钮停止或移除转发。上传入口位于文件树工具栏，无活动传输时不占位。
- **Patch/Diff**：`patchView` 共用——`editor.ParsePatch` 有 hunks 时挂
  `editor.DiffView`（unified、classic 行标记、活动主题色、独立代码字号、1.42
  行高并在视口内换行），多文件各自挂共享文件头；Diff inspector、Git Changes
  与提交详情共用单文件卡片。DiffView 与可选中文本回退都裁切在圆角边界内；
  二进制、无 hunks 或解析失败时用主题化红/绿/强调色等宽文本并换行，避免窄检查器
  右缘截断。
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
  创建/恢复副作用），绝不直接写 `ws.Mode`。Composer 为单层 raised 输入面，
  16 DIP 圆角、1 DIP 细边、6×10/12 DIP 内边距与 FocusWithin 焦点边，内层为
  无边框无背景的多行 `TextArea`（`Lines(1,8)`、`MinHeight(0)`）；
  用户气泡右对齐、10 DIP 圆角 raised 中性面；Thinking 用
  chevron SVG（不用 unicode ▸/▾）；工具/步骤卡折叠时扁平、展开时
  才显示细框，Show/Hide/Raw、审批 Deny/Cancel、文件树行、面包屑、
  PTY 软键均为 ghost 原语。

## 终端工作区（`term.go`、`term_desktop/mobile.go`）

- 每会话 `TerminalWorkspace`（模式 0/1、标签、活动键）；切换
  不重建另一侧。agy 与 Pi 都挂接 `StreamSessionPTY`。Pi 会话只运行一个
  `pi --session-id <id>` 交互进程：Chat 文本写入该 PTY，JSONL 尾随器把原生
  user/assistant/toolResult 消息映射为 Amate 事件；切换 Chat/Terminal 仅切换
  视图，绝不停止或重启进程。Pi session tab 标记为 `Pi session PTY`，不提供
  Restart 或关闭会话 PTY；`+ Shell` 仍显式创建独立 `Kind=shell` 终端。
- **上下文工具栏**：活动标签下显示独立 36 DIP chrome 行：模式徽标
  （`agy session PTY`、`Pi session PTY`、`Workspace Shell`）、单行省略的等宽 cwd
  与 ≥32 DIP 的 `More`/`Terminal actions`；cwd 可收缩，入口固定贴右且不
  被横向滚动裁切。动作按 Copy/Paste/Find、Hand off to chat/Split、
  Clear/Restart 分组；桌面用低对比细分隔线，窄屏隐藏分隔线并按组换行。
  当前 Find 与 Split 用柔和 accent 状态填充。纯 Go 渲染器下 Copy/Paste
  通过 emulator 文本与剪贴板工作，桌面渲染器调用 Terminal 插件
  `Text()`/`Paste()`。
- 标签条复用 `pane_header_bar` 样式并增高到 36 DIP 以容纳手机触控：
  活跃标签使用 raised 芯片、绿点与中等字重，非活动标签降低字重；
  `Pi PTY`、`agy PTY`、`Shell`/`Shell #N` 命名，标签按钮和 `×`
  （`Close <名>`，如 `Close Shell`）与 `+ Shell` 均为 ≥32 DIP 目标。
- 纯 Go 渲染器（termemu）用于 Android/iOS/无头；桌面仅在
  `SetLiveWindow(true)` 且插件可用时挂 libghostty-vt，否则回退。
  桥接 Conn 带 `Resize`；输入 FIFO 单协程、尺寸最新值通道、
  关闭后迟到块被所有权检查丢弃。终端错误按操作类型（input/resize/
  stream）隔离，其他输出或另一操作成功不会清除当前错误，只有同
  类型操作成功才清除；关闭终端时丢弃所有排队回调。标签 `×` 删除
  终端失败通过带 Retry 的持久 `actionErr` 显示，不静默吞错。
  软键条（`Esc`/`Tab`/`Ctrl`/方向键/`Home`/`End`/`PgUp`/`PgDn`/`Ctrl-C`/
  `Ctrl-D`/`Ctrl-L`/`Ctrl-U`/`Ctrl-W`/`Ctrl-Z`/`Enter`/`Backspace`）使用
  chrome 底与单条顶边，保持 ≥32 DIP 触控高度并支持横向滚动；`Ctrl` 粘滞
  时使用 accent 填充，输入单个字母后发送对应控制字符并自动复位。纯 Go
  终端支持有界 Kitty/OSC 1337 图形（最多 8 张、单张 ≤512 KiB），缩略图
  以圆角细边裁切并提供 Clear images；
  支持 DEC 鼠标模式/上报编码与指针拖选单元格复制（`SelectionText`）；
  程序启用鼠标追踪时指针按下/抬起改为向 PTY 转发 `MouseReport`
  （SGR/legacy），关闭后恢复选择复制；查找/复制/焦点行为不回归。
- **终端 IME 预编辑**：纯 Go 终端 composer 通过 `ObserveInput` 跟踪
  `InputCompose`/`InputText`，组合文本只显示在 Composition 栏的 borderless
  accent 芯片中；外层仅保留一条顶边，`Cancel composition` 为 ≥32 DIP
  触控目标。Esc 可取消，预编辑阶段绝不向 PTY 写入；提交后由聚焦
  `TextInput` 接收文本并在 Enter/Send 时发送，聊天 composer 的应用级
  IME 组合/提交行为保持不变。
- **终端↔聊天交接**：聊天 composer 与终端上下文条提供交接入口，
  客户端先保存快照（模式、活动标签/会话、composer 草稿、待发图片）
  进入 negotiating；聊天与终端模式均显示 negotiating 的 Cancel handoff
  条以及失败后的 Handoff failed + Dismiss 条；取消或准备失败则原样
  回滚且不覆盖草稿/图片。
  Pi 与 agy 的 Chat↔Terminal 切换只改变 UI 模式并保持其 live session PTY
  运行；Pi Chat 文本继续写入同一进程。Pi 切回 Chat 不把屏幕尾部追加到草稿，
  并保留未发送文本；其他会话仍可捕获终端尾 40 行与 cwd 追加到未发送
  草稿（不自动发送且不关闭终端），chat→terminal 则创建/复用 workspace shell。
  `+ Shell` 对所有会话都创建独立普通 shell。Pi PTY 不支持聊天图片附件；
  Pi composer 显示限制提示且不显示附图入口。运行中的 Pi prompt 若等待原生审批，
  用户需切到 Terminal 在 Pi TUI 内处理。
  两种状态均显示语义色背景、leading 图标和单条细边；聊天侧的
  `Hand off to terminal` 使用带终端图标的无边框 ghost 控件。回归测试
  `TestPhoneTerminalControlsHaveComfortableTargets`、
  `TestTerminalContextMoreAndActionTargetsAtWideAndNarrowWidths`、
  `TestPhoneTerminalStickyCtrlAndComposerTargets` 与
  `TestPhoneTerminalSoftKeyRowScrollsToTrailingKeys` 覆盖边界、状态和滚动；
  `TestRenderRound6TerminalShots` 覆盖真实尺寸截图。

### 文件、Git、终端与工作区扩展

- **Files 树操作**：New file / New folder / Rename / Delete / Copy path 走
  带认证的 `/files/write|mkdir|rename|delete`；写入带 BASE SHA-256 版本，
  冲突时提供 Overwrite anyway 与 Reload from disk；删除确认使用 Danger + AccentText 主按钮与描边 Cancel，
  无重复内框；未保存编辑计入退出保护。
- **Git 分支与提交详情**：检查器加载本地/远端分支并支持切换/创建，
  History 行可点击查看逐文件 patch 与增删计数；分支名与 hash 在 daemon
  侧校验并拒绝选项式参数。History 还显示纯 Go 计算的提交图（最多
  500 行、12 条 lane 的合并/分支连接符），支持按 subject/hash/ref、
  author 或 `YYYY-MM-DD` 日期过滤，以及从 30 条起按 30→500 增量加载并
  去重合并，选择提交仍打开详情与逐文件 patch。History 过滤框占位文案精简，
  列表上方以弱化的 `Showing N commits` 与紧凑描边 `Load more commits` 行提供分页
  （不再使用整宽主按钮），提交图列按最大 lane 数收紧到 16–40 DIP，
  提交行有独立纵向间距、单行主题省略号与弱化作者/日期元数据。
- **运行配置**：Git 面板顶部以单一扁平卡片列出仓库声明与 Git 本地覆盖的运行配置
  （标题旁动态数量徽标），行内显示 Repo/Local 与 Unapproved/Trusted 徽标、
  实际命令/cwd/超时以及带细边的 `Run <name>` 按钮，命令与元数据分行、
  配置之间用 1 DIP 分隔线，不把每条配置再套成嵌套卡片；
  点击运行先显示确认面板（精确命令、cwd、来源与可选信任开关），绝不
  自动执行。执行结果面板显示退出码、超时/取消/截断标记与有界输出并
  可关闭；运行中可取消，`stopWork`/连接代次重置/`App.Close` 会取消活动
  命令并清空状态。缺少 run-config 后端的旧测试/客户端不显示该面板。
- **仓库 worktree 设置**：`.git/amate-worktree.json` 保存 include、setup、
  teardown；新 worktree 复制匹配文件并运行 setup，移除前运行 teardown，
  失败时保留 checkout 并提供 Remove without teardown。移除预览显示未提
  交文件、未合并提交数与 teardown 状态。
- **聊天补全与历史分页**：输入 `/` 打开有界纵向斜杠命令菜单
  （`/new` `/worktree` `/history` `/clear` `/terminal` `/files` `/git`
  `/diff` `/brief` `/settings` `/stop` `/help`，行高 ≥32 DIP，最大高度
  200 DIP 可滚动，390×600 仍可用）；命令在本地执行并清空 composer，
  绝不把命令文本发给代理。菜单支持 `↑`/`↓` 选择、`Enter`/`Tab`
  执行、`Esc` 关闭以及鼠标/触控点击；`@` 仍基于会话根目录文件树
  补全（保持连接代次与活动会话守卫、最多 12 项）并按光标位置插入。
  Past conversations 搜索提交给 daemon
  `/sessions?include_stopped=1&q=&limit=&offset=` 并支持 Load more 分页。
- **终端查找/分屏与偏好**：终端模式下的工具栏 Find、桌面/手机顶栏 Find 与
  `Cmd/Ctrl+F` 均打开活动终端标签的查找条（亦可从 `Terminal actions` 菜单进入
  `Find`），按行匹配 Previous/Next 并显示计数与 No matches，Esc 关闭并清空查找状态；
  切换到聊天或其它会话时清除隐藏的终端查找。
  Split 并排显示前两个终端标签，两 pane 之间保留 1 DIP `borderColor`
  分隔线；查找行在窄屏自动换行且操作目标 ≥32 DIP。Appearance 新增终端
  shell、字体族、Option as Meta 与 copy-on-select，持久化到
  `internal/config` 并传给新终端/已打开桌面终端。
- **可重绑定快捷键**：Shortcuts 页用 MyGo `ShortcutRecorder` 录制 8 个全局
  动作（含 `Cmd/Ctrl+F` 对话内查找），覆盖写入 `config.json` 的 `keybindings`
  （空字符串表示禁用）；启动时读取并注册，改动通过 `shortcutRev` 重建快捷键注册立即生效。
  重绑定行收在单张 surface card 内并以 1 DIP 细线分隔；录制器宽 170 DIP、高 36 DIP，
  Reset 为至少 32 DIP 的次级按钮。
- **聊天图片**：Pi live PTY 不实现 `ImagePromptRuntime`，交互 TUI 中输入 `@path`
  会作为普通文字提交，不会产生 image block。Pi composer 显示图片附件不可用提示，
  不提供附图入口；直接 API 带图片发送会返回 unsupported，且不会生成用户消息。
  历史消息已有的图片仍按会话 + 附件 ID 拉取缩略图，每连接最多 4 个并发请求，
  重连/关闭取消未完成请求且不泄漏 goroutine；解码位图进入有界 LRU
  （48 条/估算 64 MiB，按像素成本淘汰），失败显示可重试占位并可点击预览。
  agy 会话不显示附加按钮。
- **界面语言**：首次运行默认语言来自系统首选语言，只有用户显式选择才写入
  `Language`；所有界面字面量通过 `T`/`Tf` 或共享控件 helper 翻译；AST 测试
  同时扫描 `T`/`Tf` 与 helper 调用点的字符串字面量并校验非空 `zh-CN` 条目，
  技术性路径/品牌/命令/OS 指标除外。
- **外部编辑器与服务器**：Connections → Advanced 可添加/删除自定义编辑器
  （写入 `config.json` 的 `editors`，重名校验并出现在 Open in）、持久化自定义
  文件管理器命令、`Open at login`（main.go 调用 `mygo.App.SetOpenAtLogin`）与
  keep-server 偏好；同区显示本地/远程服务器状态、host 信息并可重启本地 daemon
  后自动重连（main.go 重建 in-process daemon 并 `UpdateLocalEndpoint`）。keep-server 通过隐藏子进程 `--local-daemon` 启动独立
  后台 daemon 并写入 endpoint 状态文件，重启本地服务器即可在进程内/后台
  模式间切换。

## `internal/client` 契约

`client.New(url, token)` 规范化 `host:port`→`http://…`；
`StreamEvents` 重放 `seq>afterSeq` 后实时流，去重不回退；畸形
或 >16 MiB 数据帧中止流；`ctx` 取消以 `ctx.Err()` 结束。
`StreamEventsOpen` 在连接建立后立即调 `onOpen`（即使没有新事件），
供 UI 清除重连提示。非 2xx 错误返回 `*HTTPError`（保留方法、路径、
状态码、响应体），`IsUnauthorized()` 识别 401/403 以便把错误令牌
与主机不可达分开提示。`ListConversations` 以 200 为页持续翻页
（`include_stopped=1`、不含 `archived`）拉取完整一致快照（无
20000 条截断；期间变化则重试，仍不稳定则报错），避免服务端默认
50 条分页截断侧栏；失败/不完整刷新不会驱逐现有会话行。
`SearchSessions`（历史搜索）额外带 `include_archived=1`；另有
`ResumeSession("id")` 与 `ArchiveSession(id, archived)`。
`IsNativeContextMissing(err)` 仅匹配 409 且响应体含缺失上下文标识的
`*HTTPError`，供 UI 将恢复失败转为摘要续接路径。
- **对话生命周期与恢复**：侧栏默认列表来自
`ListConversations`，重启后的已停止会话仍显示并可直接点击打开为
只读历史（不依赖 Past conversations）；`interrupted` 的 pi 会话与
已捕获 `native_conversation_id` 的 agy 会话在只读页脚展示重启/停止
说明并提供 `Continue conversation` 调用 `ResumeSession` 原地恢复；
pi 空会话可直接恢复，有历史但原生上下文缺失或 agy 没有 conversation ID
时恢复请求得到 409；UI 对 `IsNativeContextMissing` 分类的 409 显示本地化
恢复说明（不输出原始 HTTP/POST 或重复 Retry 死循环），保留转录与草稿、
隐藏 Continue 并将 `New conversation with summary` 提升为主操作。所有只读历史（包括 pi 恢复失败回退）在
历史事件回放完成后提供 `New conversation with summary`：从末尾向前
只取最近 8 段有效 User/Assistant 转录（单段最多 1200 个 UTF-8 rune，
不复制整段超长消息）生成当前界面语言的可编辑摘要，仅预填新会话草稿
而不自动发送、不修改原会话。摘要弹窗由独立 handoff 模式控制（清空
摘要文本不会隐藏编辑框），历史回放成功前不会显示摘要按钮，直接调用
也会提示仍在加载；创建请求期间继续编辑的摘要文本在请求完成时捕获为
新会话草稿（若原会话有未发送草稿，摘要附上 `Unsent draft from the original
conversation:` 段）。窄屏下历史页脚按钮自动换行，`Continue conversation` 与
摘要交接都保持在视口内可点击；
已归档会话只在 `Past conversations` 可见，打开后可
`Restore to sidebar`。已停止行关闭按钮为 `Archive conversation`
（隐藏而不 DELETE，失败可 Retry），live 行为 `Stop agent` 并先弹
`Stop agent?` 确认框（Cancel 不发送请求）；运行中回合的 `Stop`
仍只 `Abort` 当前回合。Stop 成功后不删除侧栏行也不清空查看：活动会话
原地转为只读历史（保留转录、待查看内容与草稿信号），后台会话更新为
stopped 行；草稿继续持久化，Continue 恢复会话时回填同一草稿；关闭
只读历史视图前也先持久化当前草稿。上次选中的会话按主机持久化并在每次
连接刷新后恢复，未发送草稿按主机/会话持久化（切会话、发送失败回填、
5 秒草稿刷新与 `Close` 时写盘）并在重开客户端后自动回填。
- **Agy 首次工作区信任提示（已知行为/后续改进）**：全新工作区首次以交互式
  PTY 启动 agy 时，agy 会先询问是否信任该工作区，hook 在默认同意后才会触发；
  用户在终端面板可自行按 Enter/选择接受，不阻断使用，但首次聊天可能看不到
  自动进度。后续可考虑首次 agy 启动时自动定位终端或提示用户确认。
- **连接失败分类与重连宽限（v0.2.14）**：`connFailure` 将 HTTP 401/403
显示为 `Token rejected by <host>`，其他 HTTP 错误显示状态码，网络
错误才显示 `Cannot reach <host>`；详情不泄露令牌或完整 URL。活动
会话流在 `reconnectGrace`（默认 5 次尝试）内只显示温和的
`Reconnecting…` 横幅而不出现红色错误卡；SSE 连接重新建立即清除
横幅（不依赖新事件到达），超过宽限才显示可 Retry 的
`Session stream disconnected`。
- **统一连接状态与自适应刷新**：UI 用三个独立状态推导唯一状态灯：
  `hostHealth`（健康/不可达）、`authState`（令牌被拒绝）、
  `streamState`（当前会话流 live/reconnecting/failed）。状态文案与
  颜色覆盖 online/reconnecting/offline/token rejected/setup；断网或
  401/403 即使仍在旧连接线上也不会继续显示绿色 online。每次连接执行
  一个自适应循环：10 秒 `/healthz` 探针（恢复后自动刷新列表并清除
  错误）、窗口重新激活（`WindowActivated`）立即刷新；当
  `HostInfo.capabilities` 含 `session-events` 时订阅
  `/api/v1/events` 的 `sessions.changed` 并按帧合并刷新，连续 3 次
  流失败才降级到自适应轮询；无能力时按活动会话 5 秒、空闲 30 秒
  轮询，不再固定 5 秒全量拉取。流错误在 `err == nil` 时用明确的
  "stream ended" 文案，且过期的失败计数在流成功建立或收到事件后清零。
- **连接配置导入/导出与候选地址**：坚持无二维码、不扫描网络，不注册自定义
  URL scheme（令牌不会进入浏览器历史或 URL）。Settings → Connections
  的每个已保存主机提供显式 `Copy connection details` 按钮，写入一条
  `amate connect {"name":...,"url":...,"token":...}` 纯文本行；首启卡、
  Connect 对话框与 Add host 表单的 `Paste connection details` 按钮仅在
  用户点击时读取一次剪贴板，严格校验前缀/JSON/URL（拒绝 userinfo、query、
  fragment）/令牌控制字符后填入表单字段，不自动拨号、不在错误中回显
  剪贴板或令牌。桌面 Local 卡片（仅当前连接为内置 Local 时）展示
  `HostInfo.addresses` 推导的候选 `http://<addr>:7777`，并提供
  `Copy amated command` 默认不显示在连接页：桌面 Local 卡片只保留
  中性名称与连接操作，不自动渲染本机 LAN 地址、候选 URL 或监听
  命令教程；`Advanced → Server administration` 中保留按需的
  `Copy amated command`，显式点击才生成一次性随机令牌并只复制
  `amated --addr 0.0.0.0:7777 --token <随机值>` 到剪贴板（不持久化、
  不写日志、不显示在界面）。首启卡只提供中性 `Use local daemon`
  操作，不展示示例局域网地址。切换主机时 `beginWith` 重置
  `eventsLive`/`eventsDisabled`/`eventsForGen`/`loopGen`、取消旧流
  context、清空旧会话与草稿视图，旧代回调因 `live(gen)` 失败被丢弃，
  新主机的上次会话和草稿按端点身份恢复；测试覆盖流隔离、草稿/会话
  恢复、旧回调丢弃与 3 次失败标记在新主机重置后重试。
- **Git 检查器与工作区操作：**Git 分支切换只出现在检查器头部（桌面侧栏与手机
  Inspector Sheet 共用同一分支选择控件，窄屏触控高度 ≥32 DIP），Changes 内不再
  重复 Branch 行；文件路径保持可读宽度并保留 Open patch 可访问按钮；Commit 在无
  提交信息、无暂存文件或忙碌/写入中以明确的中性弱化表面显示禁用态。侧栏工作区
  桌面以 28 DIP 更多按钮打开 Pin/Unpin、Open in 与 Rename 菜单，窄屏保留 32 DIP 直达操作目标；Pin 使用工作区专属 tooltip。
  Needs You 图标在侧栏、会话行和窄屏顶栏统一使用 warning 颜色，手机抽屉只保留
  一个 `New session` 入口。
- **手机输入与首启：**窄视口输入栏提供 `New line` 按钮（≥32 DIP
触控目标），在当前光标位置插入换行且不发送（无 Shift+Enter 也可多行），
同时保留 Enter 发送 / Shift+Enter 换行 / 显式 Send 行为；运行状态条在
聊天阅读区内展示实时进度，不遮挡 composer。Needs you 行提供
`Needs you: <session>` 可访问名，从顶栏铃铛或抽屉点击后关闭抽屉、
直达对应会话与审批卡。首启卡文案直接给出宿主机
`amated --addr 0.0.0.0:7777 --token <secret>` 启动提示
与地址/令牌填入位置（保持无二维码约束）。

## 平台构建验证

- **Android**：APK/AAB 在树内构建（`build/android/`），
  `internal/androidnet` 原生模块向合并后的 manifest/res 注入
  `usesCleartextTraffic=true` 与允许明文的 `networkSecurityConfig`
  （`mygo.json` 关闭仅限回环的 `android.cleartextLocalhost`）。真实
  `amate-0.2.13.apk` 已用 `apkanalyzer`/`unzip` 实证：manifest
  的 `<application>` 带 `android:usesCleartextTraffic="true"` 与
  `android:networkSecurityConfig="@xml/amate_network_security"`，
  且该资源含 `base-config cleartextTrafficPermitted="true"`，因此
  `http://192.168.x.x:7777`/`http://10.x.x.x:7777` 等局域网明文连接
  已被放行。该策略允许全部明文 HTTP 目标（含局域网），因此 Bearer
  令牌也以明文传输，只应在可信局域网使用；以上是构建产物 manifest/
  资源静态验证，不等同于真机运行验证。APK 只携带 `arm64-v8a` 一个 ABI
  的 `libmygoapp.so`（`mygo.json` 的 `android.abis` 为 `["arm64"]`，不含
  `armeabi-v7a` 与 `x86_64`），没有 libghostty-vt；Android 终端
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
  呈现由用户验收。真实 Android 设备交互验收仍未完成：2026-12-29
  `nix develop .#android --command adb devices -l` 无连接设备；APK 构建、
  模拟器响应式截图与无头布局测试均不能替代真机验收，此项继续明确保留为
  未验收。
