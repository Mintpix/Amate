# Amate UI 设计令牌研究

用途：Amate `internal/ui` 的配色、尺寸、间距与组件实现依据。本文只
记录 Amate 自身的设计决策与可复算的色值推导；落地契约见
`.trellis/spec/ui.md`。

## 1. 默认终端与状态色

默认暗色方案采用 GitHub Dark 终端配色：

| 角色 | 值 |
| --- | --- |
| 终端背景 | `#0d1117` |
| 终端前景 | `#c9d1d9` |
| 光标 | `#f0f6fc` |
| 选择背景 | `#264f78` |

16 色 ANSI：

- normal：`#484f58` `#ff7b72` `#3fb950` `#d29922` `#58a6ff` `#bc8cff`
  `#39c5cf` `#b1bac4`
- bright：`#6e7681` `#ffa198` `#56d364` `#e3b341` `#79c0ff` `#d2a8ff`
  `#56d4dd` `#ffffff`

界面状态色取自 ANSI 语义色并做亮度校准（亮色主题 L∈[0.55,0.66]，
暗色主题 L≥0.65，保持色相）：danger `#ff7b72`、success `#3fb950`、
warning `#d29922`、accent `#58a6ff`。

亮色参考配色：background `#ffffff`、foreground `#1f2328`、
accent `#0969da`（bright 蓝 `#218bff`）、red `#cf222e`、
green `#116329`、yellow `#4d2d00`、cyan `#1b7c83`、magenta `#8250df`。

## 2. 界面配色推导

界面色从终端配色推导：**终端背景即界面背景**。暗色方案把栏位压得
更暗、菜单抬得更亮；亮色方案栏位用背景本身、用细线和淡水洗色区分。

`mix(a, b, t)`：按 sRGB 通道线性插值。默认暗色 `bg = #0d1117`：

| 令牌 | 公式（暗） | 计算结果 |
| --- | --- | --- |
| chrome（侧栏/标题栏/底栏） | `mix(bg, #000000, 0.32)` | `#090c10` |
| popover（菜单/弹窗） | `mix(bg, #ffffff, 0.10)` | `#25292e` |
| raised（按钮/次要面） | `mix(bg, #ffffff, 0.13)` | `#2c3035` |
| hover | 常量 `#ffffff0e` | `#ffffff0e` |
| selected | 常量 `#ffffff17` | `#ffffff17` |
| border | 常量 `#ffffff18` | `#ffffff18` |
| input.border | 常量 `#ffffff24` | `#ffffff24` |
| overlay（模态遮罩） | 常量 `#0000008c` | `#0000008c` |
| ring（焦点环） | `mix(bg, text, 0.70)`，text=`#eeeeef` | `#abacae` |
| selection.background | accent + `4d` alpha（30%） | `#58a6ff4d` |
| muted.foreground | `legible(mix(bg, text, 0.60))` | `#949699`（实现取 `#9a9c9f` 提升可读性） |

暗色前景 `#eeeeef` 在 background/chrome/popover/raised 上 WCAG
≥ 4.5:1。

亮色（`background = #ffffff` 时）：

| 令牌 | 公式（亮） | 计算结果 |
| --- | --- | --- |
| chrome | = background | `#ffffff` |
| popover | = background | `#ffffff` |
| raised | `mix(bg, #000000, 0.035)` | `#f6f6f6` |
| hover | `#0000000c` | 同 |
| selected | `#00000012` | 同 |
| border | `#00000017` | 同 |
| input.border | `#00000026` | 同 |
| overlay | `#0000004d` | 同 |
| muted.foreground | `legible(mix(bg, text, 0.66))` | `#69696b`（≈5.4:1） |

亮色前景 `#1b1b1e`。

`on_accent`：取 background 与 foreground 中对 accent 对比度更高者。
暗色 accent `#58a6ff` 配深色 `#0d1117`；亮色 accent `#0969da` 配白。

### MyGo `ui.Theme`（20 色）映射

| Theme 字段 | 暗色取值 | 亮色取值 |
| --- | --- | --- |
| Background | `#0d1117` | `#ffffff` |
| Surface（raised） | `#2c3035` | `#f6f6f6` |
| SurfaceHover | `#ffffff0e` | `#0000000c` |
| SurfacePressed | `#ffffff17` | `#00000012` |
| Border | `#ffffff18` | `#00000017` |
| BorderStrong | `#ffffff24` | `#00000026` |
| Text | `#eeeeef` | `#1b1b1e` |
| TextMuted | `#9a9c9f` | `#69696b` |
| Accent | `#58a6ff` | `#0969da` |
| AccentHover | `#72b2ff` | `#218bff` |
| AccentPressed | `#4f96e0` | `#0550ae` |
| AccentText | `#0d1117` | `#ffffff` |
| Danger | `#ff7b72` | `#cf222e` |
| Warning | `#d29922` | `#8a5c00` |
| Success | `#3fb950` | `#116329` |
| Selection | `#58a6ff4d` | `#0969da4d` |
| Focus | `#abacae` | `#5f5f62` |
| Scrollbar | `#ffffff40` | `#00000040` |
| Radius | 6 DIP | 同 |
| ScrollbarWidth | 5 DIP | 同 |

popover 与 chrome 不在 20 色槽位中：chrome 由 `internal/ui/theme.go`
的 `chromeColor` 令牌驱动，popover 用于 Dialog 面板底色。

## 3. 几何与间距

| 部位 | 值 |
| --- | --- |
| 默认窗口 | 1280×720 DIP |
| 标题栏 | 38 DIP |
| 左侧栏宽 | 初始 248，范围 180–360，可折叠隐藏 |
| 右侧检查器宽 | 初始 320，范围 220–480 |
| 右侧图标轨道 | 40 DIP |
| 侧栏行高 | 单行 32、双行 44；分区标题 36；行间 gap 4 |
| 树/列表行（Files、Changes） | 28 DIP |
| 检查器/Pane 头 | 28 DIP，底部 1px border，bg=background |
| 圆角 | 6 DIP |
| 字号 | 正文 13–14，副行/元信息 11–12，分区标题 11 semibold |
| 状态徽章圆点 | 6–8 DIP |
| 行内图标 | 14–16 DIP；Workspace 折叠 chevron 12×12 DIP |
| 手机顶栏 | 48 DIP；抽屉 / Inspector Sheet 响应式呈现 |

720 DIP 布局：右侧轨道固定 40 DIP；外层 `Split.Second()` 使用
`FirstMin:421`（侧栏 180 + 分隔线 1 + 工作区 240 保底）。左栏
180–360、右栏 220–480；两栏同时展开时实测
180 + 1 + 240 + 1 + 258 + 40 = 720。

## 4. 组件实现映射

- **顶栏（38 DIP）**：chrome 底 + 底边 1px border；左段与侧栏同宽
  （折叠图标、会话标题/分支与更新胶囊）；中段 `Chat|Terminal` 分段
  切换；右段 `+`、检查器折叠与关闭会话；连接状态只显示在侧栏。
  顶栏通过 `c.TitleBar()` 避让系统窗口控件，并用 `DragWindow()` 支持拖动。
- **左侧栏（chrome 底）**：分区标题 xs semibold、muted 色并带
  trailing 动作；`Needs you` 仅在非空且启用时渲染；Workspace 分组
  头部使用 12×12 居中 chevron + 文件夹图标 + 名称/摘要 + hover
  操作按钮；会话行包含状态点/头像、标题、副行、Agent 徽章和
  hover/触屏可见的关闭按钮。分组开启且无未分组会话时不渲染
  `Sessions` 标题；平铺模式或存在未分组会话时才显示。
- **Git**：顺序 Conflicts → Tracked → Untracked；文件行含状态
  glyph（SquarePlus=success、SquareDot=warning、SquareMinus=danger、
  TriangleAlert=danger 冲突）、文件名、`+N −N`（零值省略、大数
  k/M 压缩）；只读冲突行；两段式删除确认。
- **Files**：目录 chevron + 文件夹/文件图标 + 文件名 + muted 大小；
  保留面包屑、Up、Refresh 与只读代码查看器。
- **viewer header**：所有检查器统一 28 DIP 头部，左侧路径/标题，
  右侧刷新与模式切换。
- **终端标签条**：28 DIP，`agy` PTY / `Shell #N` + 活跃绿点 +
  关闭 + `+ Shell`。
- **图标**：16×16、`stroke-width=1.5` 的 Lucide 风格 SVG，经由
  `ui.MustParseSVG` + `ui.Icon` 继承文字颜色；Git 状态图标注入状态
  色。Workspace chevron 使用独立 12×12 viewBox 与居中路径。

## 5. MyGo v1 API 兼容性结论

- `Context.SetTheme(t)` 设置单主题；`SetTheme(nil)` 跟随系统。主题
  切换由 `themeKey` 信号驱动重建视图，`Context.Post` 回到 UI 线程。
- `ui.Theme` 字段：20 色 + `Radius` + `FontSize` + `Spacing` +
  `ScrollbarStyle`/`ScrollbarWidth` + `Focus`/`FocusRingWidth` 等。
- `ui.Icon`：`ui.MustParseSVG([]byte)`，继承 text 颜色；`s.Rotate`
  支持 chevron 旋转。
- `s.Hover`/`s.GroupHover`/`s.GroupFocusWithin`/`s.FocusWithin`：
  Group 用 `Element.Group()` 标记外层，内层用 `s.GroupHover(...)`。
- `ui.Split(sig, first, second)`：`.Second()`、`.Collapsed(v)`、
  `.Reset(v)`、`.Gap(v)`、`.LimitsFunc(...)`；每侧保底 40 DIP。
- `ui.Dialog(open *ui.Signal[bool], fn func(panel Element))`：Esc 与
  点击外部置 false；面板宽默认 280–560，可 `s.Width(...)` 调整。
- `ui.Segmented(sig, labels...)` / `ui.Tabs`：存在且可 `Label()`。
- `editor.DiffView(*DiffState)` 与 `editor.View(*State)` 为纯 Go，
  可用于 Git Patch 与 Files 只读查看器；无头 `ui.NewTester` 下
  `tt.Texts()` 不暴露编辑器文本，测试断言加载数据与编辑器状态。
- `mobile.Drawer` / `mobile.Sheet` 用于窄屏，主题随 `s.Palette`
  自动切换。

## 6. 排版与字体

- UI 使用系统 sans；等宽使用 `s.Font("monospace")` 系统回退栈，不
  引入字体下载，保证无头与 Android 可测。
- 正文约 Theme.FontSize 14；`text_sm` 约 13–14，`text_xs` 约 11–12。
  侧栏副行/徽章/计数均 xs。`+N −N` 使用 `−`（U+2212）。

## 7. 像素明细

- 会话行：h=32（单行）/ h=44（双行），px=4，gap=4，radius 6；
  图标 16；状态点 6。
- 标题栏：h 36，chrome 底，border-b 1；按钮 24–32 触控区。
- 检查器头：h 28，bg=background，border-b，px=8，gap=8。
- 图标轨道：w 40，居中对齐，gap=4，首个按钮顶部 padding 2。
- 用户气泡：raised 底 + border + radius 10；最大宽 820 阅读列居中。
- Composer：raised 底 + input border 1px + radius 10 +
  `s.FocusWithin` 焦点环；内联图标按钮。
- 审批条：卡片底 + 左侧 1px warning 竖条。
- 窄屏（<720）：顶栏 h 48，`mobile.Drawer`/`mobile.Sheet` 保持
  响应式布局并随主题换色。

## 8. 边界与未决项

- 切换会话时右侧检查器面板保留；若新会话非 `agy` 且当前面板为
  PTY，则降级为 Git（降级目标为既定实现），随后 `loadPane` 重新
  加载新会话数据；旧会话在途响应按序列号作废。`selectSession` 先
  关闭手机 Sheet；Sheet 内面板选择遵循同一降级规则。
- 左栏折叠使用 `Split.Collapsed` 完全隐藏（右栏保留 40 DIP 轨道）。
- 窗口分栏使用 MyGo `ui.Split` 自带拖拽与 `LimitsFunc`（夹取
  min/max、双击 `Reset` 复位）。
- 五套方案：GitHub Dark（默认）、Tokyo Night、Catppuccin Mocha、
  Gruvbox Dark、GitHub Light；所有文字/弱化文字在四个主表面上对比度
  ≥4.5:1，由 `theme_test.go` 断言。
- `editor.DiffView` 在无 hunks、二进制或解析失败时回退红/绿/蓝分色
  等宽文本；已接入 Git Patch 与 Diff 检查器。
- Shell 标签命名 `Shell` / `Shell #N`（首个不带编号）。
- 工作区 240 DIP 下限为取定值，与 `FirstMin:421` 配套，720 DIP
  双栏下实测可用。
- `ui.Watch` 首次计算即触发 apply；暗色主题首帧即生效，无需手动
  预置 `SetTheme`。

## 9. 2026-12 设计语言升级调研与落地

调研对象与可借鉴机制（只借设计原则，不照搬外观）：

- **现代设计系统文档**：base/small/medium/large 与 floating 的
  表面层级、半透明多层阴影、灰度细边、label/mono 排版角色。
- **深色桌面工具与 GPUI 生态拆解**：柔和中性炭灰面板而非纯黑、
  由强调色派生选中态、单一高对比主操作、紧凑行高与克制描边；
  主题系统统一映射窗口、面板、编辑器、终端与语义 token。
- **其他原生 MyGo 工具截图**与 MyGo beta.16 示例：柔灰画布配
  白卡片、tint 图标块、圆角胶囊分段、独立浮起输入条、安静
  hover 操作；同时确认 `s.Shadow` 多阴影、`Color.Alpha`、
  `LineHeight`/`LetterSpacing`、`SegmentedBase` 与 Reduce Motion
  已在原生 API 内可用。

落地结果：不引入 glass 插件或 shader，全部保持原生 Go 视图；在
`theme.go` 增加暗/亮表面阶梯、语义 soft tint 与三级阴影；在
`primitives.go` 增加 `surfaceCard`、`softBadge`、`neutralBadge`、
`iconTile`、`segmentControl`；在 `chrome.go`/`sidebar.go`/
`chat.go`/`settings*.go`/`agents.go`/`dialogs.go`/`brief.go`/
`files.go` 应用统一层级与排版，并修复 Files 元信息按钮在窄检查器
被挤出可点击区域的问题。全部仍为 MyGo v1 原生 Go 视图，无新增
运行时依赖。
