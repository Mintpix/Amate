# Amate 架构规范

## 文档与注释语言（确认规则）

- 项目文档（`README.md`、`AGENTS.md` 项目段、`.trellis/spec/*.md`、
  `skills/amate/SKILL.md`）使用中文。
- 代码注释使用英文。
- 新增或改写的文档必须遵守该规则。

## 核心决策（已确认）

1. **宿主与客户端拓扑**：
   - **宿主**：运行 `amated`（纯 Go 无头守护进程）的无头宿主，
     同时作为统一构建/测试机。
   - **客户端**：单一 MyGo 代码库（`main.go` + `internal/ui` +
     `internal/client`），交叉编译到 macOS（`darwin/universal`）、
     Windows（`windows/amd64`）和原生 Android（`.apk`，响应式：
     手机窄布局 < 720 DIP，平板宽分栏 >= 720 DIP）。
   - **网络**：局域网直连 HTTP + SSE/WebSocket，可选 Bearer 令牌。
     **没有二维码组件，没有 E2EE 中继。**
2. **代理集成（零 ACP，零封禁风险）**：
   - **`pi`**：每个会话单一交互式 PTY 进程（`pi --session-id <id>`）；
     Chat 文本写入同一 PTY，原生 JSONL transcript 尾随器按 message ID 去重并
     映射聊天事件。聊天/终端切换不停止或重启 Pi；独立 `+ Shell` 不参与该会话。
   - **`agy`**：真实 PTY（Unix `creack/pty` / Windows 纯 Go ConPTY，
     `//go:build !android && !ios`）运行未修改的
     官方 `agy` 二进制 + 自定义 `amate hook`（桌面 Local 显式使用
     当前可执行文件的内置 `hook` 参数；守护进程默认不猜测当前可执行文件）
     （`SessionStart`、`PreInvocation`、`PreToolUse` 始终输出显式
     `{"decision":"allow"}` 或桥接的 `"deny"`，`PostToolUse`、
     `Stop`）+ 实时 `transcript_full.jsonl` 跟踪器，把结构化消息
     （`USER_INPUT`、`thinking`、`tool_calls`、`content`、`error`）
     转发到原生聊天 UI + 原始 PTY 快照与快捷键回退
     （`Enter`/`Esc`/`y`/`n`/`1`/`2`）。
   - **明确排除**：没有 `agy acp`，没有额外代理后端，没有 Team/Swarm/Army
     多代理角色扮演，没有 OAuth 令牌提取。
3. **多代理协作原语**：
   - `amated` 通过 `amate` CLI 和内置 MCP 服务器暴露 6 个克制的原语，
     并配套简洁技能（`skills/amate/SKILL.md`）：
     1. `session_list`
     2. `session_spawn`（并行写入者自动 Git worktree 隔离）
     3. `session_send`
     4. `session_wait`（阻塞直到 `done` / `needs_you` / `error`）
     5. `session_read`（`summary` | `diff` | `full`）
     6. `brief_save` / `brief_get` / `brief_list`（由 `amated` 存储的
        结构化计划与验收标准）
4. **M4 宿主运行时接口（已实现）**
   权威端点与安全契约是 `.trellis/spec/protocol.md`；客户端 UI 契约是
   `.trellis/spec/ui.md`。本节概括当前实现边界。
   - `internal/protocol`、`internal/client` 和 `internal/termemu`
     保持纯标准库且与宿主无关。
   - 宿主 Git、工作区文件和 PTY 执行位于 `internal/daemon`
     （`git.go`、`files.go`、`terminal.go`、`server_m4.go`），带
     `//go:build !android && !ios`。
   - Git 路径是工作区相对路径，并使用 `--literal-pathspecs` 传递；
     丢弃通过 `git checkout --` 从索引恢复已跟踪路径，只通过
     `os.Root.Remove` 删除精确的未跟踪、非忽略常规文件/符号链接。
   - 工作区文件访问由 `os.Root` 限制；`.git` 和 `.amate-worktrees`
     在词法层和符号链接别名层都被拒绝（Windows 还包括大小写不敏感、
     尾随点/空格规范化别名与盘符根目录/前导反斜杠逃逸）；非常规文件
     被拒绝且不会阻塞。
   - Windows GUI 拉起的 `pi`/agent 与 Git 子进程设置
     `CREATE_NO_WINDOW`；独立 shell 终端与 agy 共用纯 Go ConPTY
     传输（交互输入、Ctrl+C、resize、bounded 关闭）。原生 Windows CI
     还用真实 `pi.cmd`/Node RPC shim 验证启动链路。
   - 会话与终端空 cwd 默认到经验证的用户主目录（`os.UserHomeDir()`），
     不使用进程 cwd；`pi` 适配器捕获有限 stderr 尾部，在秒退/启动失败
     时把解析路径、argv、退出码与真实 stderr 透传到事件与 Chatbox。
   - 持久化会话目录由永久 OS 文件锁 `daemon.lock` 独占（元数据记录在
     `daemon.lease`）；生产入口拒绝在未获得独占权时启动，持有者启动时
     reconcile 崩溃遗留会话，关闭时先等待在途写入再释放 lease，避免
     多守护进程互相覆盖元数据；详情见 `.trellis/spec/protocol.md`。
   - `agy` 与 Pi 都通过会话 PTY 路由暴露各自的唯一实时代理进程；Pi Chat 输入
     也进入同一 PTY，JSONL 尾随器将原生消息映射到统一事件流。独立 `+ Shell`
     仍由 TerminalHub 创建普通 shell。客户端按会话呈现聊天/终端，在桌面/平板和
     手机抽屉上提供完整 Git 与工作区文件检查器。
   - 客户端层面向 MyGo v1：`internal/ui` 使用信号、
     `Show`/`For`/`DynamicOn` 和 `Context.Post`，而非 1.0 之前的
     逐帧 `*ui.Context` API。`main.go` 通过
     `mygo.App.WhenReady`/`NewWindow` 创建窗口，并在桌面终端桥可加载
     libghostty-vt 之前标记其为实时窗口。
   - Android 构建通过 `internal/androidnet` 原生模块在合并
     manifest/res 中放行局域网明文 HTTP（`usesCleartextTraffic=true`
     与允许明文的 `networkSecurityConfig`），`mygo.json` 关闭
     仅限回环的 `android.cleartextLocalhost`；该模块只由 Android
     入口引入，不进入桌面/iOS 构建。
   - 桌面终端仅在真实窗口中使用 MyGo `plugins/terminal`
     （libghostty-vt）桥；无头测试、库不可用、Android 和 iOS 使用纯 Go
     `internal/termemu` 渲染器。交叉构建保持无 CGO。
   - 桌面桥只在 `terminal.New` 接受 Conn 后启动其单一 SSE 消费者，
     New 失败则回退且不消费输出。无头测试可用 `SetAsync(true)` 进入
     排队/SSE 路径而不加载桌面插件；`SetLiveWindow(true)` 隐含 async。
     终端块在过期、重复或关闭后会在修改前被拒绝；最终 `Closed` 取消
     流。
5. **构建与开发环境**：
   - `flake.nix`：`default`（`mkShellNoCC` + `gitMinimal` + `go` +
     `gopls` + `golangci-lint` + `just`）和独立 `android`
     （`mkShellNoCC` + 位于 `${androidsdk}/libexec/android-sdk` 的
     Android SDK/NDK + `jdk17`）。
   - `.envrc`：先加载 `.envrc.local`，再
     `use flake "${AMATE_FLAKE_SHELL:-.}"`。
   - 被 `main.go` 导入的客户端包（`internal/ui`、`internal/client`、
     `internal/protocol`）必须完全不含宿主依赖，以便在 `darwin`、
     `windows`、`linux`、`android` 和 `ios` 上编译。
