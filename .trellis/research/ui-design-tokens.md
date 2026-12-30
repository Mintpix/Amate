# Amate UI 设计令牌研究

用途：Amate `internal/ui` 的配色、尺寸、间距与组件实现依据。本文只
记录 Amate 自身的设计决策与可复算的色值推导；落地契约见
`.trellis/spec/ui.md`。

## 1. 默认终端与状态色

默认暗色方案 `graphite` 采用中性终端配色：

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
| raised（卡片/按钮面） | 显式调低的卡片阶 | `#161b22` |
| popover（菜单/弹窗） | 显式调高的浮层阶 | `#1f242c` |
| segmented track | 与 chrome 同阶 | `#090c10` |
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
| segmented track | recessed below raised | `#ededed` |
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
| Surface（raised） | `#161b22` | `#f6f6f6` |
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

popover、segment track 与 chrome 不在 20 色槽位中：它们由
`internal/ui/theme.go` 的专用令牌驱动。Graphite 保持 chrome → background
→ raised → popover 的单调表面层级；Paper 的 track 使用 `#ededed`，让
白色激活 pill 在 raised 卡片中仍有清楚的内凹/抬起关系。所有 Dialog
面板使用统一 1 DIP `borderColor` 边线与浮层阴影。Inspector 卡统一
10×12 DIP 内边距和 12 DIP 半粗分区标题，1 DIP 分隔线不叠加额外卡框。
Round 8 当前主题集合为 graphite（默认暗色）、midnight（暗色）、paper
（亮色）与 latte（亮色，显示名 Catppuccin Latte）。Latte 的精确令牌为：
`Bg #eff1f5`、`Chrome #e6e9ef`、`Raised #f5f7fa`、`Popover #ffffff`、
`SegmentTrack #dce0e8`、`Text #4c4f69`、`Muted #55586e`、`Accent #1758c6`、
`AccentHover #1e66f5`、`AccentPressed #1348a3`、`AccentText #ffffff`、
`Danger #c20f39`、`Success #2a6f20`、`Warning #805000`、`TerminalBg #1e2030`、
`TerminalFg #cdd6f4`。所有 Latte 文字、链接/图标前景、状态色和按钮前景
在浅色表面均通过至少 4.5:1 的实测对比度门槛；选中与边界洗色分别使用
`#1758c64d`、`#4c4f690f`、`#4c4f6917`、`#4c4f691f`、`#4c4f6930`、
焦点 `#55586e` 与滚动条 `#4c4f6940`。旧键 dusk/catppuccin-mocha 映射到
midnight，amber/gruvbox-dark 映射到 graphite，catppuccin-latte 映射到
latte，dark/github-dark 映射到 graphite，tokyo-night 映射到 midnight，
light/github-light 映射到 paper。

## 3. 几何与间距

| 部位 | 值 |
| --- | --- |
| 默认窗口 | 1280×720 DIP |
| 标题栏 | 36 DIP |
| 左侧栏宽 | 初始 240，范围 150–360，可折叠隐藏 |
| 右侧检查器宽 | 初始 320，范围 200–480 |
| 左侧栏 header / footer | 与原生 titlebar 同高（至少 36）/ 40 DIP；右内边距 12 DIP，左内边距至少 12 DIP |
| 手机 Drawer header | 44 DIP，滚动内容内边距 10×12 DIP |
| 右侧检查器 header | 38 DIP，水平内边距 12 DIP |
| 右侧图标轨道 | 40 DIP |
| 侧栏行高 | 单行 32、双行 44（compact 为 28/36）；分区标题 36；工作区组间 gap 8、组头与子行 gap 3 |
| Files 树行 | 桌面 28 DIP；手机最小 36 DIP |
| Changes 列表行 | 28 DIP |
| 嵌入工作区 Pane 头 | 28 DIP，底部 1px border；右检查器外壳 header 为 38 DIP |
| 圆角 | 6 DIP |
| 字号 | 正文 13–14，副行/元信息 11–12，分区标题 11 semibold |
| 状态徽章圆点 | 6–8 DIP |
| 行内图标 | 14–16 DIP；手机检查器头图标 15 DIP；Files 手机动作图标 15 DIP、目标 32 DIP；Workspace 折叠 chevron 12×12 DIP |
| 手机顶栏 | 48 DIP；抽屉 / Inspector Sheet 响应式呈现 |

720 DIP 布局：侧栏是从窗口 `y=0` 开始的外层 split 第一列，范围
150–360 DIP；右侧最小 280 DIP（工作区 240 + 图标轨 40）。工作区与
检查器的内层 split 分别以 240 / 200 DIP 为最小宽度。窗口小于 960 DIP
时打开检查器会自动折叠侧栏，为工作区、检查器与图标轨留出空间。

## 4. 组件实现映射

- **顶栏**：桌面 36 DIP、手机 48 DIP，均使用 chrome 底和 1 DIP 底边；桌面 titlebar
  只位于右侧工作区列，左侧栏展开时不保留空白占位，收起时才显示 48 DIP leading slot
  与 `Toggle sidebar` 展开按钮；右侧检查器收起时才显示 `Toggle inspector` 展开按钮。
  会话标题/分支与更新胶囊、`Chat|Terminal`、
  新建、查找和停止操作按现有顺序排列。手机保留 32 DIP 操作目标，分段控件缩小横向留白，
  390 DIP 下活动标题至少保留 76 DIP；手机连接状态为可点击状态点。顶栏通过 `c.TitleBar()`
  避让系统窗口控件，并用 `DragWindow()` 支持拖动。
- **左侧栏（chrome 底）**：从窗口 `y=0` 铺满高度，header 与右侧 titlebar 底边齐平，
  高度为 `max(native TitleBar.Height, 36 DIP)`。header 用 12 DIP 右内边距与
  `max(12 DIP, native TitleBar.Left)` 左内边距，显示 Amate 标记与面板内 `Toggle sidebar`，
  并保留 `DragWindow()`；主体使用 10×12 DIP 内边距，主要区块间隔 8 DIP；
  40 DIP footer 以 12 DIP 水平内边距承载状态、主题切换与 Settings。分区标题 12 DIP
  semibold、使用 muted 色并带 trailing 动作；`Needs you` 仅在非空且启用时渲染，数量只显示
  在标题，条目用 warning tint 图标块、活动会话选中态和代理短标签。Workspace 分组头部为
  12×12 leading chevron、文件夹图标、名称/摘要与常驻新建/移除动作，组头内层水平内边距 4 DIP；分组间隔 8 DIP，
  组头与会话行间隔 3 DIP；子行内容水平内边距 8 DIP。会话行用 8 DIP 状态点、13 DIP
  标题、11 DIP 元信息与紧凑 Agent 标签；外侧左右各留 10 DIP，嵌套会话额外左缩进 10 DIP，
  标题与副标题间隔 2 DIP。选中态使用柔和 Accent 表面、8 DIP 圆角和中等字重，不加重边框。
  桌面会话关闭按钮悬停时覆盖在行尾而不预占宽度，触屏保持可见；桌面工作区管理使用
  28 DIP 更多按钮打开 Pin/Unpin、Open in 与 Rename 菜单。窄屏折叠组隐藏次级操作，
  展开后显示 32 DIP 直达按钮。分组开启且无未分组会话时
  不渲染 `Sessions` 标题；平铺模式或存在未分组会话时才显示。
- **命令面板**：ScrollView 按 Actions、Settings、Sessions 显示轻量分组标题，标题不参与结果索引；单行结果最小 36 DIP、带副行结果 48 DIP，分区头高度计入列表适配。结果保留真实全局快捷键提示，去掉通用 Settings 重复副标题/类别；选中态使用柔和 accent 填充与左侧色条，底部键盘提示由 1 DIP 分隔线独立。
- **Git**：顺序 Conflicts → Tracked → Untracked；文件行含状态
  glyph（SquarePlus=success、SquareDot=warning、SquareMinus=danger、
  TriangleAlert=danger 冲突）、文件名、`+N −N`（零值省略、大数
  k/M 压缩）；只读冲突行；两段式删除确认。
- **Files**：目录 chevron + 文件夹/文件图标 + 文件名 + muted 大小；
  桌面树行 28 DIP，手机行最小 36 DIP 以容纳 32 DIP 行操作；保留面包屑、Up、Refresh 与只读代码查看器。
- **viewer header**：桌面右侧检查器用 38 DIP 独立头部，左右内边距 12 DIP；放置 pane
  图标、名称、分支/路径元信息、刷新和 `Toggle inspector`。嵌入工作区 split 的 pane
  继续使用 28 DIP 紧凑头部。
- **终端条带**：tab strip 与上下文 strip 分别为 36 DIP chrome 行；活动
  tab 用 raised 芯片、绿点和中等字重，非活动 tab 降低字重。模式、cwd 与
  More 在同一上下文行，cwd 单行省略并可收缩，More 保持 ≥32 DIP 且贴右。
- **Terminal actions**：按 Copy/Paste/Find、handoff/Split、Clear/Restart
  三组排列，桌面组间使用低对比 hairline，窄屏省略分隔并自然换行；当前
  Find/Split 用柔和 accent 填充表达状态。每个动作保持 ≥32 DIP 触控高度，
  Find controls 在窄屏可换行。
- **软键与输入状态**：软键用 chrome 底、单条顶边、4×6 DIP 行内留白与
  ≥32 DIP 控件，横向滚动覆盖完整键集；粘滞 Ctrl 用 accent 填充。IME
  Composition 外层只画顶边，预编辑文本用无边框 accent 芯片和高对比文字，
  取消按钮 ≥32 DIP。
- **分屏与交接**：Split 两 pane 之间用 1 DIP borderColor 细线；聊天侧
  handoff 使用带终端图标的无边框 ghost 控件，negotiating/failed 条采用
  语义色背景、leading 图标和一条细边，窄屏可换行。
- **内嵌图形**：终端缩略图以圆角、单像素主题边框裁切，保持横向滚动与
  Clear images 操作。
- **图标**：16×16、`stroke-width=1.5` 的 Lucide 风格 SVG，经由
  `ui.MustParseSVG` + `ui.Icon` 继承文字颜色；Git 状态图标注入状态
  色。Workspace chevron 使用独立 12×12 viewBox 与居中路径。
- **Settings**：手机分区导航按钮最小高 32 DIP，横向内边距 8 DIP、行列间距 4 DIP；界面字号和代码字号各有响应式预览，Terminal 偏好共用一张卡。快捷键重绑定用单张卡片容纳 36 DIP 录制器，行间以 1 DIP hairline 分隔，Reset 保持至少 32 DIP。主机检测中状态使用 muted raised 条，完成态使用无边框 success/danger tint 条；更新操作只突出当前唯一主操作，回滚与错误分别使用 warning/danger tint，默认值确认采用次级 Restore、Danger Confirm 和描边 Cancel。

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
- Markdown 正文使用活动主题的文字、弱文字、链接与语义色；正文行高 1.55，
  标题和块间距保持长读节奏，行内代码使用约 94% 字号和轻量底色，引用使用
  2.5 DIP 强调色竖线。聊天代码块为主题 raised 表面、8 DIP 圆角和细边，
  36 DIP 头部放语言名及 MyGo 内置 Copy；Brief 使用基础表面底色。`WrapCode`
  保持 true，代码体与表格在手机视口内换行。

## 7. 像素明细

- 会话行：h=32（单行）/ h=44（双行），compact 为 28/36；外侧左右 padding=10，
  分组子行左侧额外缩进 10，row gap=8，标题/副行 gap=2，radius=8；选中态为柔和
  Accent 面与 Medium 字重；状态点 8 DIP，Needs You 铃铛 13 DIP，标题 13 DIP，副行
  11 DIP，Agent 用 neutralBadge。
- 标题栏：h 36，chrome 底，border-b 1；按钮 24–32 触控区。
- 右侧检查器外壳头：h 38，chrome 底，border-b 1，px=12，gap=8；嵌入工作区 Pane 头保持 h 28。
- 图标轨道：w 40，居中对齐，gap=4，首个按钮顶部 padding 2；轨道按钮
  32×32 DIP 并居中。
- 用户气泡：raised 底 + 1 DIP border + radius 10；最大宽 820 阅读列居中。
- Composer：raised 底 + input border 1px + radius 16 + 6×10/12 DIP
  内边距 + `s.FocusWithin` 焦点环；内联图标按钮。
- 审批条：卡片底 + 左侧 1px warning 竖条；分类图标 14 DIP、眉题 11 DIP semibold。
- 空消息态：聊天区垂直/水平居中，使用 40 DIP muted icon tile 与 14 DIP 文案，不加外框。
- Thinking/工具卡：桌面折叠摘要 28 DIP、窄屏 32 DIP，摘要是唯一切换入口；工具 Show/Hide 保留无障碍名，视觉只显示 chevron。展开工具卡只保留一层 raised 边界；Arguments/Output 使用独立标题与限高滚动区（参数 120 DIP、输出 240 DIP），Thinking details 滚动区上限 220 DIP；工具输出仍提供 Raw 和 Copy。
- Git Diff：文件头以 11 DIP semibold 等宽路径占据弹性宽度，状态图标与增删数字不收缩；DiffView 使用活动主题背景、文本、行号、边线及语义增删色，经典行标记、代码字号、1.42 行高和换行。DiffView 与主题化 raw fallback 均在 6 DIP 圆角边界内裁切；Fallback 可选中，按红/绿/强调色区分行并在窄屏换行。
- 危险确认：共享 `dangerButton` 使用主题 `Danger` 填充与 `AccentText` 前景；四套主题均保持 ≥4.5:1，Cancel 使用描边胶囊。
- Settings：重绑定列表仅有一层 surface card 与 1 DIP 行分隔；ShortcutRecorder 为 170×36 DIP，Reset 最小 32 DIP。Phone section segment 最小 32 DIP。主机测试状态以语义色条呈现，进度与结果分开。存在可执行更新时，仅 contextual update CTA 为主按钮；Restore defaults 为次级，确认态用单层 warning tint。
- 窄屏（<720）：顶栏 h 48；`mobile.Drawer` 自带 h 44、px=12 的 Amate/Close header，
  drawer body 为 10×12 DIP 内边距并与桌面侧栏共享行内容；`mobile.Sheet` 保持响应式
  布局并随主题换色。

## 8. 边界与未决项

- 切换会话时右侧检查器面板保留；若新会话非 `agy` 且当前面板为
  PTY，则降级为 Git（降级目标为既定实现），随后 `loadPane` 重新
  加载新会话数据；旧会话在途响应按序列号作废。`selectSession` 先
  关闭手机 Sheet；Sheet 内面板选择遵循同一降级规则。
- 左栏折叠使用 `Split.Collapsed` 完全隐藏（右栏保留 40 DIP 轨道）。
- 窗口分栏使用 MyGo `ui.Split` 自带拖拽与 `LimitsFunc`（夹取
  min/max、双击 `Reset` 复位）。
- 四套方案：`graphite`（默认暗色）、`midnight`（暗色）、`paper`（亮色）和
  `latte`（Catppuccin Latte 亮色）；文字/弱化文字在主题表面上对比度 ≥4.5:1，
  状态色至少 3:1，Latte 的前景与按钮文字在浅色表面上至少 4.5:1，均由
  `theme_test.go` 断言。
- `editor.DiffView` 在无 hunks、二进制或解析失败时回退活动主题适配的
  红/绿/强调色等宽文本；正常 Patch 使用主题化 DiffView 与窄屏换行，已接入
  Git Changes、提交详情和 Diff 检查器。
- Shell 标签命名 `Shell` / `Shell #N`（首个不带编号）。
- 工作区 240 DIP 下限为取定值；侧栏外层 split 的右侧保底为 280 DIP，含工作区
  240 DIP 与固定 40 DIP 图标轨。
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
`iconTile`、`segmentControl` 与按主题保证文字对比度的 `dangerButton`；在 `chrome.go`/`sidebar.go`/
`chat.go`/`settings*.go`/`agents.go`/`dialogs.go`/`brief.go`/
`files.go` 应用统一层级与排版，并修复 Files 元信息按钮在窄检查器
被挤出可点击区域的问题。后续 polish 将 Settings 外壳限制为 860 DIP、
搜索横跨外壳并让分区内容以最大 640 DIP 对齐导航后的主列，区块间距提升到 14 DIP；Composer
改为 16 DIP raised 表面，Files 桌面行动作保留无障碍名并收为 28 DIP 图标，
手机行提升到 36 DIP 且动作目标为 32 DIP；History/空消息态居中，隐私幕使用锁图标，
危险确认使用统一语义色。Git 提交图 gutter 随 lane 数收紧至 16–40 DIP。
全部仍为 MyGo v1 原生 Go 视图，无新增运行时依赖。
