# Amate

Amate 将无头宿主守护进程（`amated`）与单代码库 MyGo 客户端配对，
覆盖 macOS、Windows 和 Android（手机 + 平板）。客户端直接通过局域网
访问守护进程；没有二维码配对组件。

## 文档与注释语言

- 项目文档（`README.md`、`AGENTS.md` 项目段、`.trellis/spec/*.md`、
  `skills/amate/SKILL.md`）使用中文。
- 代码注释使用英文。
- 新增或改写的文档必须遵守该规则。

## 架构

- `amated`（`cmd/amated`）——宿主上的纯 Go 无头守护进程。
  M1：`/healthz` + 完整 `/api/v1` 会话 API（Pi 交互 PTY+JSONL、agy
  PTY+hooks、SSE 流、审批、需要你、等待、差异、简报）。
- `amate` CLI（`cmd/amate`）——`version`、`doctor`、`hook`（agy
  hook 转发器：stdin JSON → `POST /api/v1/hooks/agy` → stdout JSON；
  始终以 0 退出，PreToolUse 失败会打印显式拒绝，因为 agy 在非零退出时
  按放行处理），以及 M3 六原语接口：
  `session list|spawn|send|wait|read|stop`、`brief save|get|list`、
  `needs-you`、`approve`——全部通过 `internal/client`（共享
  `--url`/`--token`/`--json`；退出码 2 用法、1 后端、3 未决等待）。
  `amate mcp` 为 pi/agy 等代理提供宿主侧 `internal/mcp` stdio
  JSON-RPC 服务器（8 个协作工具）；`amate skill install|status`
  安装单独的捆绑 `skills/amate` 代理技能。完整契约见
  `.trellis/spec/cli.md`。
- MyGo 应用（`main.go` + `internal/ui` + `internal/client`）——面向
  `darwin/universal`、`windows/amd64` 和 Android `.apk` 的单一原生 UI
  代码库，通过局域网 HTTP+SSE（URL+令牌，无二维码）访问 amated。
  UI 面向 MyGo v1（`github.com/egoist/mygo@v1.0.0-beta.16`）：视图只
  运行一次，变化状态使用信号以及 `Show`/`For`/`Dynamic`。
  `internal/client` 是纯 Go 客户端；`internal/ui` 包含纯
  `SessionThread` 事件状态机（`state.go`）、`Backend` 接口和响应式
  视图：宽屏桌面/平板分栏（侧栏 + 聊天 + 检查器）与窄屏手机（顶栏 +
  `mobile.Drawer`/`mobile.Sheet`），按视口宽度切换
  （`internal/ui.Wide`，断点 720 DIP）。实时聊天/终端工作区挂接
  agy 或 Pi 会话自己的单一活体 PTY；Pi Chat 文本也写入该 PTY，消息由原生
  JSONL 尾随器同步，切换视图不重启进程。`+ Shell` 仍创建独立普通 shell；
  Windows 上 agy、Pi 与独立终端统一使用纯 Go ConPTY（`CGO_ENABLED=0`），带真实交互输入、Ctrl+C 与
  resize；GUI 拉起的 `pi`/`git` 子进程使用 `CREATE_NO_WINDOW`。桌面在
  真实窗口激活时使用 MyGo 的 libghostty-vt 插件，而 Android/iOS 和
  无头测试使用纯 Go `internal/termemu` 渲染器。Git 与工作区文件检查器
  在桌面、平板和手机抽屉间共享；客户端还提供 `Past conversations`
  只读历史、`Ctrl/Cmd+K` 命令面板、聊天 `/` 本地斜杠命令菜单与 `@`
  文件补全、后台会话系统通知（点击直达或只读重开）、Settings → Agents
  中安装宿主捆绑 `amate` 技能，以及
  Settings → About 的应用内更新检查/签名自更新（不可自安装平台回退
  发布页）。完整契约见 `.trellis/spec/ui.md`。

## 代理

- `agy` 会话在真实 PTY 下运行；适配器把 `"amate"` hook 合并进工作区
  `.agents/hooks.json`（关闭时移除），`amate hook` 转发器把每个事件
  转发到 `POST /api/v1/hooks/agy`。守护进程把
  `transcript_full.jsonl` 转发到客户端原生聊天 UI。
- `pi` 会话只运行一个以 `--session-id <id>` 启动的交互式 PTY；Chat
  文本写入该进程，原生 JSONL 尾随器输出聊天事件，切换视图不重启进程。
- 客户端把每个会话的统一事件流呈现为原生聊天：流式 Markdown、可折叠
  思考/工具卡片、内联审批、需要你收件箱、差异/简报检查器，以及 agy
  PTY 回退。没有额外代理后端，没有 Team/Swarm/Army 编排，没有 ACP，
  没有二维码。
- **六个克制的协作原语**（M3）同时以 `amate` CLI 和 `amate mcp`
  MCP 工具暴露（`session_list`/`session_spawn`/`session_send`/
  `session_wait`/`session_read`/`brief_save`/`brief_get`/
  `brief_list`），由捆绑的 `skills/amate` 技能向代理说明——并行写入者
  始终带 `worktree_branch` 启动，计划通过 `brief_save` 交接
  （绝不用 `/tmp/*.md`），`needs_you` 审批转交给人类。没有递归子团队
  或自动循环的军团。

## 约定

- **品牌独立**：代码、注释、文档、界面文案与提交信息只描述 Amate 自身的设计与实现，不得提及外部竞品名称或源码路径。
- **模块布局**：共享客户端 UI 位于 `internal/ui`；仅宿主二进制位于
  `cmd/`。保持客户端应用不依赖宿主。
- **构建标签隔离**：仅宿主代码（进程、PTY、到本地守护进程的套接字）
  放在带 `//go:build !android && !ios` 的文件中（或位于 `cmd/` 下）。
  被 `main.go` 导入的代码必须能为每个 MyGo 目标编译，包括 Android
  和 iOS。
- **MyGo UI（v1）**：视图只运行**一次**；可变状态放在 `ui.Signal`，
  变化子树使用 `ui.Show`/`ui.For`/`ui.Dynamic`/`ui.DynamicOn`。事件
  处理器（`OnClick`、`OnSubmit`）写入信号；后台工作通过
  `Context.Post`（或真实窗口上的 `Window.Update`）重新进入 UI 线程，
  并且必须提前捕获所有调用参数。不要使用 1.0 之前的帧 API
  （`*ui.Context` 参数、`Clicked()`、`Invalidate`、保留的 `Element`
  句柄）。用 `ui.NewTester(view, w, h)` 做无头测试——
  `tt.Frame()` 排空已投递工作并重绘，`tt.Advance` 驱动动画。
  `SetAsync(true)` 让无头测试进入排队/SSE 路径而不加载 libghostty；
  `SetLiveWindow(true)` 隐含 async，并且是唯一允许加载桌面终端插件的
  路径。见 `github.com/egoist/mygo` 模块内的 `docs/`。
- **mygo.json**：应用 `Amate`，标识符 `dev.amate.app`，MyGo v1
  schema。`android.cleartextLocalhost` 关闭（它只允许 `localhost`、
  `127.0.0.1` 和 `::1`）；Android 局域网明文 HTTP 由
  `internal/androidnet` 原生模块贡献的 `AndroidManifest.xml` 与
  `res/xml/amate_network_security.xml` 提供：`usesCleartextTraffic=true`
  且 base-config 允许明文，因此构建出的 APK 可直接连接
  `http://192.168.x.x:7777` 等局域网 `amated`。已用
  `apkanalyzer`/`unzip` 在真实 `amate-0.2.13.apk` 内实证
  manifest 与资源合并结果；该模块只被 Android 入口引入。该明文策略
  允许全部目标（含局域网），Bearer 令牌会以明文传输，只应在可信局域网
  使用；APK 静态检查不等同于真机运行验证。构建出的 APK
  声明 `minSdk 26`、`targetSdk 36`、`compileSdk 36`，携带 INTERNET、
  ACCESS_NETWORK_STATE、POST_NOTIFICATIONS 和 FOREGROUND_SERVICE
  权限，只携带 `arm64-v8a` 一个 `libmygoapp.so`（`mygo.json` 的
  `android.abis` 固定为 `["arm64"]`，不构建 `armeabi-v7a` 与 `x86_64`），
  没有 libghostty-vt；`just build-android` 与 `.github/workflows/release.yml`
  都通过 `go tool mygo build -platform android` 继承该配置。`compileSdk` 由 MyGo 选择，
  不由本文件决定；`android.gradle` 只是镜像/超时覆盖。

## 工作流

环境：`direnv allow`（或 `nix develop`）。`.envrc` 先加载
`.envrc.local`，再加载单个 flake shell（`AMATE_FLAKE_SHELL`，默认
`.`）；Android 工作在其中设置 `AMATE_FLAKE_SHELL=".#android"`，或
直接用 `nix develop .#android` 进入。

- `just doctor`——验证工具环境。
- `just test`——任何改动后**必须**运行；执行 `go test ./...`，包括
  无头 `ui.NewTester` 布局测试。
- `just build-daemon` / `just build-cli`——把宿主二进制构建到 `bin/`。
- `amate skill install`——把捆绑代理技能（`skills/amate`，教授六个
  原语）安装到 `~/.agents/skills/amate/`；`amate mcp` 另外把原语本身
  作为 MCP 工具提供。`mini-trellis doctor` 验证记忆接线。
- `just build-macos` / `just build-windows`——交叉编译应用（纯 Go，
  可在无头宿主上工作）。
- `just build-android`——在 Android shell 内构建 APK。
- `go vet ./...`——必须保持干净；完整 lint 用 `golangci-lint run`。

<!-- TRELLIS:START -->
# mini-trellis

This project uses mini-trellis as a memory layer. Working knowledge lives under `.trellis/`:

- `.trellis/spec/` — durable contracts (short markdown; read `index.md` first)
- `.trellis/research/` — cross-task research by recurring question (`<topic>.md`; `README.md` is not a topic)
- `.trellis/workspace/` — per-developer journals

Save project knowledge with `/mini-trellis:remember` (Claude/OpenCode), `/mini-trellis-remember` (Pi/OMP/Kiro/Antigravity/Droid/Trae), `$mini-trellis-remember` (Codex/ZCode), or the `mini-trellis-remember` skill (Cursor and DeepSeek Harness). Before proposing a design, changing existing behavior, or answering how this project does something, use the relevant project knowledge. If the current context is insufficient, check `.trellis/index.md` and open the entries that apply. Use `mini-trellis mem recall` when project documents may fill the remaining gap, or `--source history` for original dialogue. If evidence is still insufficient, try one query rewrite grounded in a project term. Stop when the evidence suffices, and skip lookup for unrelated work. Promote lasting boundaries into spec with `mini-trellis-update-spec`.

When the user confirms or corrects a project rule, save it through remember even without an explicit “remember” request, unless they ask not to save. An agreed future policy is recorded as agreed, not implemented. Save findings with evidence that another task can use for a specific decision. Questions, reviews, ordinary edits and unconfirmed proposals need no new record. New installs write notes without an automatic git commit; use `mini-trellis doctor` to check host wiring and `mini-trellis refresh --dry-run` before refreshing assets.

Keep one current rule in the document that already owns it. Preserve conditions with their rules: “when X, do not Y” must not become “never Y.” Unconfirmed scope, exceptions, and implementation choices stay open or are labeled as inference, not added to the contract.

For a confirmed update, use remember to edit the existing topic, verify the saved section once and finish. A journal entry is optional, including in older installations whose stock mini-memory guide required one. For the same event and outcome, link to the original entry as written. For a separate entry requested by the user or a new milestone worth dating, record it and check the entry/index row. Keep status, tests and next steps in the existing plan or report. Complete these authorized steps in the same turn without asking again between writes. Reuse returned file contents while unchanged instead of repeating reads. Journal-only success is not topic success; report partial writes accurately. New notes follow the requested or discussion language; updates preserve the document language.

For a memory-only update, reply with one short sentence linking the actual files updated; expand for conflicts or partial writes. In a development task, include the links briefly with the requested result. Update affected README/docs/spec/research descriptions, including stale implementation status, in the same turn as the code. This maintenance needs no separate remember request or new journal entry.

When recall excerpts already answer the question with source and qualifiers, cite them and stop. Expand only missing context; do not repeat a lookup or fall back to dialogue-only `search` merely to reconfirm sufficient evidence.

Use project knowledge or supply Markdown/text exports when working with earlier ZCode, Kiro, or OMP conversations. To organize selected past sessions or supplied exports into project knowledge, use `mini-trellis-session-insight`, update existing documents, and preserve sources.

mini-trellis does not create or drive tasks.

Managed by mini-trellis. Edits outside this block are preserved.
<!-- TRELLIS:END -->
