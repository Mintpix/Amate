# Condr UI 设计令牌调研（Amate 像素级复刻依据）

> 来源：`github.com/condrdev/condr` 上游源码（本轮实际拉取的
> `crates/condr-gui` 与 `crates/condr-core`），本地 MyGo v1
> `github.com/egoist/mygo@v1.0.0-beta.16` 的 `docs/ui/` 与源码。
> 用途：Amate `internal/ui` 复刻 Condr 视觉体系时的权威色值、
> 尺寸、间距与组件映射依据。未决项与偏差见文末。

## 1. Condr 默认终端调色板（暗色）

来源 `crates/condr-core/src/terminal/view.rs`（`DEFAULT_*` 常量）。
默认即 GitHub Dark 配色：

| 角色 | 值 |
| --- | --- |
| `DEFAULT_BACKGROUND_COLOR` | `#0d1117` |
| `DEFAULT_FOREGROUND_COLOR` | `#c9d1d9` |
| `DEFAULT_CURSOR_COLOR` | `#f0f6fc` |
| 终端 selection（`TerminalPalette::default`） | `#264f78`（不透明） |

`DEFAULT_ANSI_COLORS`（16 色，`0xRRGGBB`）：

- normal：`#484f58` `#ff7b72` `#3fb950` `#d29922` `#58a6ff` `#bc8cff`
  `#39c5cf` `#b1bac4`
- bright：`#6e7681` `#ffa198` `#56d364` `#e3b341` `#79c0ff` `#d2a8ff`
  `#56d4dd` `#ffffff`

界面状态色取自 ANSI 后经 `state_color()` 校准（Oklab 亮度夹取：
亮色主题 L∈[0.55,0.66]，暗色主题 L≥0.65，保色相按比例缩放
chroma）。默认暗色配色全部已在区间内，因此状态色原样使用：
danger `#ff7b72`、success `#3fb950`、warning `#d29922`、
accent（蓝）`#58a6ff`。

亮色参考配色 `GitHub Light Default`（vendored iTerm2 方案）：
background `#ffffff`、foreground `#1f2328`、accent `#0969da`
（bright 蓝 `#218bff`）、red `#cf222e`、green `#116329`、
yellow `#4d2d00`（经 `state_color` 提亮为琥珀）、cyan `#1b7c83`、
magenta `#8250df`。

## 2. 界面配色推导（`interface_colors.rs`，ADR 0062）

界面色从终端配色推导；Condr 的行为：**终端背景即界面背景**，
暗色方案把栏位压得更暗、菜单抬得更亮，亮色方案栏位用背景本身、
用细线和淡水洗色区分。

`mix(a, b, t)`：按 sRGB 通道线性插值。对默认暗色
`bg = #0d1117`：

| 令牌 | 公式（暗） | 计算结果 |
| --- | --- | --- |
| chrome（侧栏/标题栏/底栏） | `mix(bg, #000000, 0.32)` | `#090c10` |
| popover（菜单/弹窗） | `mix(bg, #ffffff, 0.10)` | `#25292e` |
| raised（按钮/次要面） | `mix(bg, #ffffff, 0.13)` | `#2c3035` |
| hover（list.hover.background） | 常量 `#ffffff0e` | `#ffffff0e` |
| selected（list.active/sidebar.accent） | 常量 `#ffffff17` | `#ffffff17` |
| border | 常量 `#ffffff18` | `#ffffff18` |
| input.border | 常量 `#ffffff24` | `#ffffff24` |
| overlay（模态遮罩） | 常量 `#0000008c` | `#0000008c` |
| ring（焦点环） | `mix(bg, text, 0.70)`，text=`#eeeeef` | `#abacae` |
| selection.background | accent + `4d` alpha（30%） | `#58a6ff4d` |
| muted.foreground | `legible(mix(bg, text, 0.60))`；`mix` 初值 `#949699` 在 bg/chrome 上≈6.4:1、popover 上≈4.9:1，均 ≥4.5:1 不再提亮 | `#949699` |

暗色前景：`DARK_TEXT = #eeeeef`（经 `legible()` 保证在
background/chrome/popover 上 WCAG ≥ 4.5:1；默认配色下原样通过）。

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
| muted.foreground | `legible(mix(bg, text, 0.66))` | `mix(#ffffff,#1b1b1e,0.66)` = `#69696b`（≈5.4:1，达标不再校正） |

亮色前景：`LIGHT_TEXT = #1b1b1e`。

`on_accent`（accent 上的文字色）：取 background 与 foreground 中
对 accent 对比度更高者。暗色默认下 background `#0d1117` 对
`#58a6ff` 对比更高 → accentText 为深色；亮色系 accent `#0969da`
较深 → accentText 为白色。

### MyGo `ui.Theme`（20 色）映射建议

| Theme 字段 | 暗色取值 | 亮色取值 |
| --- | --- | --- |
| Background | `#0d1117` | `#ffffff` |
| Surface（控件面/raised） | `#2c3035` | `#f6f6f6` |
| SurfaceHover | `#ffffff0e`→ 等效 `#232830`（叠 bg 后）或直接用透明色 | `#0000000c` |
| SurfacePressed | `#ffffff17`→`#262c36` | `#00000012` |
| Border | `#ffffff18` | `#00000017` |
| BorderStrong | `#ffffff24` | `#00000026` |
| Text | `#eeeeef` | `#1b1b1e` |
| TextMuted | `#949699` | `#69696b` |
| Accent | `#58a6ff` | `#0969da` |
| AccentHover | `#58a6ff` 向白混 12% ≈ `#72b2ff` | `#218bff`（bright 蓝） |
| AccentPressed | `#58a6ff` 向黑混 12% ≈ `#4f96e0` | `#0550ae`（GitHub 深一档） |
| AccentText | `#0d1117` | `#ffffff` |
| Danger | `#ff7b72` | `#cf222e` |
| Warning | `#d29922` | `#8a5c00`（GitHub Primer attention 深色，取定值；白底 ≥4.5:1） |
| Success | `#3fb950` | `#116329` |
| Selection | `#58a6ff4d` | `#0969da4d` |
| Focus | ring `#abacae` | `mix(#ffffff,#1b1b1e,0.7)` ≈ `#5f5f62` |
| Scrollbar | `#ffffff` 低 alpha（细滚动条） | `#000000` 低 alpha |
| Radius | 6（Condr 用 Kit 默认 `theme.radius`，等于 6 DIP 圆角） | 同 |
| ScrollbarWidth | 细：建议 6 DIP 内更窄（4–5），见未决项 | 同 |

popover（`#25292e`/`#ffffff`）与 chrome（`#090c10`/`#ffffff`）在
MyGo 20 色中没有独立槽位：chrome 用 `Surface` 之外的**专用令牌**
（`internal/ui/theme.go` 导出的 `chrome` 颜色常量，元素直接用
`s.Background(chrome)`），不塞进 `Surface`——`Surface` 承担
raised 语义供按钮/输入框用。popover 仅用于 Dialog 面板底色，可经
`panel.Style(s.Background(popover))` 设置。

## 3. 几何与间距（实测常量）

| 部位 | 值 | 出处 |
| --- | --- | --- |
| 默认窗口 | 1280×720 | `app.rs` `DEFAULT_WINDOW_SIZE` |
| 标题栏（workspace title bar） | 36 px | `app.rs` `WORKSPACE_TITLE_BAR_HEIGHT` |
| 左侧栏宽 | 初始 240，min 150，max 360，折叠态 48 | `app.rs` `INITIAL/MIN/MAX/COLLAPSED_SIDEBAR_WIDTH` |
| 右侧检查器宽 | 初始 320，min 200，max 480 | `right_sidebar.rs` |
| 右侧图标轨道（icon rail / strip） | 40 px | `right_sidebar.rs` `RIGHT_SIDEBAR_STRIP_WIDTH` |
| 侧栏行高 | 实测：不带副行 32、带副行 44；区块标题 36；行间 gap 4；两行文字盒 20/16 | `left_sidebar/item.rs`（Condr 的 rem=16，h_8=32px/h_11=44px/h_9=36px） |
| 树/列表行（Files、Changes） | `h_7` = 1.75rem ≈ 24.5–28 DIP | `widgets/list_row.rs` `tree_row` |
| 检查器/Pane 头（viewer header） | 28 px，`px_2` `gap_2`，底部 1px border，`bg=background` | `widgets/viewer_header.rs` `pane_header_bar` |
| 圆角 | `theme.radius`（Kit 默认 6 DIP）；行用 `rounded(radius)` | `list_row.rs` |
| 行缩进 | `tree_indent(depth, past_chevron) = 0.5 + 0.875·depth + (past_chevron?1.125)` rem | `list_row.rs` |
| 行内边距 | `pl=缩进`，`pr_2`（0.5rem）；侧栏行 `px_1`（0.25rem）+ 外容器 `px` 槽 | `list_row.rs`、`item.rs` |
| 侧栏区间距 | 行间 `ROW_GAP=0.25rem`，区块底部 `pb_3`；子级树左竖线 `ml_3p5`+`pl_2p5` | `item.rs` |
| 字号 | 正文 `text_sm`（≈13–14），副行/元信息 `text_xs`（≈11–12），区块标题 `text_xs` + `font_semibold` + 70% 透明度 | 同上 |
| 状态徽章圆点 | 6 px 圆点（SVG fade 动画 2000ms/30fps，working 态 alpha 1→0.3 往返） | `left_sidebar/icon.rs` `status_badge` |
| 图标尺寸 | 行内图标 `size_4`（1rem）；状态徽章 `size_2`/6px；chevron `size_3p5` | 同上 |
| macOS 标题栏左内边距 | 80（其他平台 12），`SIDEBAR_CONTENT_GUTTER=12` | `workspace.rs` |

**与 Condr 实测的偏差（按实施计划为准）**：Condr 实测左栏
`MIN_SIDEBAR_WIDTH=150`、右栏 min 200；实施计划明确取左栏
180–360、右栏 220–480（更保守的下限），本实现按计划值，
与上游 150/200 的差异记录在案。

## 4. 组件映射（Condr → Amate）

### 顶栏（36 DIP）
Condr `workspace_title_bar`：chrome 底 + 底边 1px border；左段宽=左侧栏
宽（chrome 色延伸，含折叠图标 `PanelLeftClose/PanelLeftOpen`、logo+
标题）；中段 Tab 条；右段为右栏 header（在 title bar 内渲染）+
40px 图标轨道。Amate 对应：左折叠图标 + 会话标题/分支标签 +
`Chat|Terminal` 分段切换 + 连接胶囊 + `+` + 右栏折叠 + 关闭会话。

### 左侧栏（chrome 底）
- `Sidebar` + `CondrSidebarSection`（`text_xs` semibold 70% 透明标题，
  hover 出现折叠 chevron）；`Needs you` 区块只在非空时渲染。
- `CondrSidebarTreeItem` 行：icon（20px avatar / 16px agent mark +
  角标状态点）+ 标题（truncate）+ 可选副行 muted xs；选中态
  `sidebar.accent` 底 + `font_medium`；hover `accent.opacity(0.8)`；
  hover 时 `GroupHover` 换出图标→chevron、suffix→菜单按钮。
- 底栏 footer：左下 keep-awake 类小图标 + 右下 ServerPlus/Settings
  ghost 小图标。
- 折叠态 48px 轨道：只画头像列（Amate 会话可折叠到窄轨道或直接
  `Split.Collapsed` 隐藏——计划选后者，图标轨道仅右侧保留）。

### 选中/悬停规则（`row_highlight`）
选中行：`bg = accent`（即 `#ffffff17`），hover 仍保持 accent；
未选中行 hover `accent.opacity(0.8)` ≈ `#ffffff13`。菜单打开行加
ring border。**摒弃纯蓝实心选中块。**

### Git（`right_sidebar/changes.rs` + `change_tree.rs` + `git_marks.rs`）
- 区块顺序：Conflicts → Tracked（Staged+Modified+Deleted+Renamed
  合并，Zed 风格）→ Untracked；区块头 `h_7` `px_1`，chevron +
  `text_xs` 标题带计数。
- 文件行：`tree_row` + `status_glyph`（SquarePlus=success 绿 /
  SquareDot=warning 琥珀 / SquareMinus=danger 红 /
  TriangleAlert=danger 冲突，size_4）+ 文件名（deleted 划线+muted）
  + `+N −N`（绿/红 xs，compact_count：999/1.2k/3.4M 向下取整）。
- 头部分支用 `Tag::secondary().xsmall()` 徽章；`↑N` 绿 `↓N` 琥珀
  ahead/behind。
- 提交区：Amate 保留 Commit message + Commit（Condr Changes 头部为
  compare 选择器；Amate 后端不同，保留现有提交交互）。

### Files（`right_sidebar/files.rs`）
`tree_row` + 目录 chevron（open 旋转 90°）+ 文件夹/文件图标 +
truncate 名 + muted 文件大小。Amate 保留面包屑 + Up + Refresh。

### viewer header（全部检查器统一）
`pane_header_bar`：28px、`px_2`、`gap_2`、底边、`bg=background`；
文件图标 + truncate 路径（`text_sm` `font_medium`）+ 状态 glyph +
trailing（Refresh、mode toggle）。

### 终端标签条
`pane_header_bar` 同高 28px：agy PTY / Shell #N + 活跃绿点 + 关闭
× + `+ Shell`。

### 图标集
Condr 用 Lucide（Kit `IconName`）+ 自绘方形 Git 状态图标
（`square-plus`/`square-dot`/`square-minus`）。Amate 用 16×16
`stroke-width=1.5` Lucide 风格 SVG：`ui.MustParseSVG` + `ui.Icon`
（继承 text 颜色，默认随字号高），Git 状态三色用 `s.TextColor`
注入。

## 5. MyGo v1 API 兼容性结论（已核实）

- `c.SetThemes(light, dark)` / `c.SetTheme(t)`：`docs/ui/styling.md`
  确认；`SetTheme(nil)` 恢复跟随系统；主题切换由 `darkMode` 信号在
  `App.View()` 内 `ui.Dynamic`/`ui.Show` 驱动 `c.SetTheme` 调用
  （在 View 运行期通过 effect/watcher 切换）。
- `ui.Theme` 字段：20 色 + `Radius` + `FontSize` + `Spacing` +
  `ScrollbarStyle`/`ScrollbarWidth` + `Focus`/`FocusRingWidth` 等，
  源码 `ui/theme.go` 已核对。
- `ui.Icon`：`ui.MustParseSVG([]byte)`，继承 text 颜色；`s.Rotate`
  支持 chevron 旋转动画。
- `s.Hover`/`s.GroupHover`/`s.GroupFocusWithin`/`s.FocusWithin`：
  `style/attr.go` 源码存在；Group 用 `Element.Group()` 标记外层，
  内层用 `s.GroupHover(s.Opacity(1))`，代价为无绑定重样式。
- `ui.Split(sig, first, second)`：`.Second()` 测第二面板、
  `.Collapsed(v)` 隐藏面板、`.Reset(v)` 双击复位、`.Gap(v)`、
  `.LimitsFunc(room→SplitLimits{FirstMin,FirstMax,SecondMin,SecondMax})`
  可实现 min/max 夹取；每侧另保 40 DIP 最小，函数返回小于
  该值的 min 不会改变行为。
- `ui.Dialog(open *ui.Signal[bool], fn func(panel Element))`：
  存在（`ui/overlay.go`）；Esc/点击外部置信号 false；面板宽默认
  280–560，可 `panel.Style(s.Width(...))`；适合 Connect / New
  Session 弹窗。
- `ui.Segmented(sig, labels...)` / `ui.Tabs`：存在（`ui/tabs.go`），
  `Label()` 可命名。
- `editor.DiffView(*DiffState)`：纯 Go（`ui/editor` 无 build tag），
  `SetPatch(FilePatch)` 接受 `editor.ParsePatch` 的输出、无需完整
  文件；`ReadOnly` 默认只读路径下 hunk 无编辑。无头 `ui.NewTester`
  下有 `diffview_test.go` 覆盖 → 可用于 Git Patch 视图与 Diff
  检查器。
- `editor.View(*State)`：`State{Buffer, ReadOnly:true}` +
  `buf.SetLanguage(editor.LanguageFor(path))`；纯 Go → 可用于
  Files 只读查看器（保留二进制/截断提示在外层）。
- `ui.NewTester` 兼容：上述组件均为纯 Go widget/element，无
  `go:build` 门控与 cgo 依赖（grep 确认 `ui/editor` 无 build tag），
  Android 编译路径与桌面一致。
- `mobile.Drawer`/`mobile.Sheet`：现有代码已用，主题色随
  `s.Palette` 自动跟随 `SetTheme`。

## 6. 排版与字体

- Condr UI 字体：系统 sans（Kit 默认）；等宽：`DEFAULT_FAMILY =
  "JetBrains Mono NL"`（`fonts.rs`）。Amate 复刻时等宽使用
  `s.Font("monospace")` 系统回退栈，不引入字体下载（保持无头/
  Android 可测）。
- 正文 `text_sm` ≈ Theme.FontSize 14；`text_xs` ≈ 12。侧栏副行/
  徽章/计数均 xs。`+N −N` 用 `−`（U+2212）。

## 7. 逐像素明细（实现时直接引用）

- 会话行：`h=32`（单行）/`h=44`（带副行，Condr 实测 44），
  `px=4`，行距 `gap=4`，radius 6；图标 16；状态点 6。
- 标题栏：h 36，chrome 底，`border-b 1`；按钮 24–32 触控区。
- 检查器头：h 28，bg=background，`border-b`，`px=8` `gap=8`。
- 图标轨道：w 40，`items_center`，`gap=4`，首个按钮
  `padding-top=(36-32)/2=2` 对齐标题栏按钮中心。
- 用户气泡：raised `#2c3035` 底 + `border #ffffff18` + radius 10；
  最大宽 820 阅读列居中（`s.MaxWidth(820)` + 居中容器）。
- Composer：raised 底 + `input.border` 1px + radius 10 +
  `s.FocusWithin` 描边/焦点环；内联图标按钮。
- 审批条：raised/卡底 + 左侧 1px warning 竖条（现有样式升级为
  `border-left 3` + warning）。
- 窄屏（<720）：顶栏 h 44，`mobile.Drawer`/`mobile.Sheet` 保持
  现有契约，仅随主题换色。

## 8. 未决项与边界

- **已确认行为（用户裁决）**：切会话时右侧检查器面板保留；若
  新会话非 `agy` 且当前面板为 PTY 则降级为 Git（降级目标为
  实现推定，计划未写明）；随后立即 `loadPane` 为新会话重载
  （序列号递增使旧会话在途响应作废）。`selectSession` 仍先关闭
  手机 Sheet（保持旧行为）；Sheet 内面板选择按同一规则降级，
  但切会话不为已关闭的 Sheet 发起加载。720 DIP 布局数学：轨道
  固定 40，外层 `Split.Second()` `FirstMin:421`
  （=侧栏180+分隔线1+工作区240 取定保底），
  内层 `FirstMin:180/FirstMax:360/SecondMin:240`；720 时两栏
  展开实测 180+1+240+1+258+40。

- Condr 左栏可折叠为 48px 图标列；Amate 计划用
  `Split.Collapsed` 完全隐藏（右栏保留 40px 轨道）。此为有意的
  简化复刻，记录在案。
- Condr 窗口用绝对宽度 + 拖拽手柄而非 resizable group；MyGo
  `ui.Split` 自带拖拽与 `LimitsFunc`，行为等价（拖拽夹取
  min/max、双击 `Reset` 复位）。
- muted `#949699`/`#69696b`、ring `#abacae`/`#5f5f62`、popover
  `#25292e`、raised `#2c3035`/`#f6f6f6` 为逐通道四舍五入的推导值
  （`mix`+`legible` 算法复算），非源码字面量；已实现测试只断言
  对比度区间而非精确 hex。
- 亮色 warning 精确 hex 依赖 `state_color` 运行时输出，未在
  源码中字面给出；现取 GitHub Primer attention 深色 `#8a5c00`
  （选择依据：其在白色上的对比度 ≥4.5:1，见
  `theme_test.go`；"Oklab 校准"的说法未经实测，已撤回）。
- `ScrollbarStyle` 字段细节以 `ui/theme.go` 为准；细滚动条宽度
  建议 4–6 DIP。
- `editor.DiffView`/`editor.View` 在无头与 Android 下预期可用，
  但首次集成仍需 `go test`（无头）+ `just build-android`
  双重确认；若出现平台问题按回退方案（等宽行号查看器/红绿
  Diff 文本）落地，不阻断大节点。
- **集成结论**：`editor.DiffView`（`ParsePatch`→`SetPatch`→
  unified）已接入 Git Patch 区与 Diff 检查器（无 hunks、二进制
  或解析失败回退红/绿/蓝分色等宽文本）；`editor.View`
  （ReadOnly+`LanguageFor`）已接入 Files 查看器。注意无头
  `NewTester` 下 `tt.Texts()` 不暴露编辑器绘制的文本，测试
  改为断言加载的文件数据与 `fileEditorState`。
- Shell 标签命名 `Shell`/`Shell #N`（第一个不带编号），为本
  实现取定的命名。工作区 240 DIP 下限是**取定值**（与
  FirstMin:421 配套），在 720 DIP 双栏下实测可用，并非
  composer 的最小实测宽度。
- `ui.Watch` 首次计算即触发 apply——暗色主题首帧生效，无需
  手动预置 `SetTheme`；`Context.SetTheme`（单主题）与
  `SetThemes(light,dark)`（跟随系统）并存，本应用用前者实时
  切换。
