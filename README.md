# Amate

Amate 将无头守护进程（**`amated`**）与单代码库原生客户端配对，
让编码代理可以从桌面、手机以及其他代理访问。

- **`amated`**（`cmd/amated`）——纯 Go 无头守护进程，提供局域网 HTTP +
  SSE API（`/api/v1`）：会话、提示、审批、需要你、等待、差异、简报以及
  每会话事件流。
- **代理**——`pi` 通过 `pi --mode rpc` 原生驱动；`agy` 在真实 PTY 中
  原样运行，带 hook 回调和实时 `transcript_full.jsonl` 转发。没有 ACP，
  没有额外代理后端，没有二维码。
- **客户端应用**（`main.go` + `internal/ui` + `internal/client`）——同一
  MyGo 代码库，编译到 macOS（`darwin/universal`）、Windows
  （`windows/amd64`）和 Android（`apk`，手机 + 平板）。局域网直连
  URL + 可选令牌——没有二维码配对。流式 Markdown 聊天、可折叠的
  思考/工具卡片、内联审批、差异/简报/PTY 面板、实时聊天/终端工作区、
  完整 Git 与工作区文件检查器、响应式 720-DIP 断点，以及桌面、
  Android 平板和手机抽屉上的同等功能。
- **`amate` CLI + MCP**（`cmd/amate`、`internal/mcp`）——六个协作原语
  （`session_*`、`brief_*`）既是脚本化 CLI，也是内置 stdio MCP 服务器，
  另带内嵌的 `skills/amate` 代理技能。
- **没有编排角色扮演**——只有六个克制的原语；没有 Team/Swarm/Army
  角色扮演。

## 快速开始

```sh
direnv allow            # 或：nix develop

# 先构建——agy hook 转发会调用 `amate`，所以二进制必须在守护进程
# 启动 agy 会话之前存在：
just build-daemon       # bin/amated
just build-cli          # bin/amate
export PATH="$PWD/bin:$PATH"

# 终端 1——amated 在前台运行（仅回环；`just daemon` 转发参数：
# `just daemon --addr 0.0.0.0:7777 --token s3cret` 会在局域网上
# 暴露 API）：
just daemon             # amated 监听 http://127.0.0.1:7777
# 或直接：./bin/amated --addr 0.0.0.0:7777 --token s3cret

# 终端 2——需要自己的 PATH（或直接调用 ./bin/amate）：
export PATH="$PWD/bin:$PATH"
amate skill install     # ~/.agents/skills/amate/SKILL.md
amate session spawn --agent pi --prompt "fix the tests" --wait
amate session read <id>            # 最近一轮摘要 + 差异统计
amate needs-you                    # 审批请求 id 会出现在这里
amate session read <id> --mode diff   # 决定前先检查
amate approve <request_id> --allow    # 显式决定——没有默认值
just build-macos        # build/darwin-universal/Amate.app
just build-windows      # build/windows-amd64/Amate.exe
nix develop .#android -c just build-android
#   APK 构建（局域网明文策略随包生成——见状态）
```

`amate mcp` 是长期运行的 stdio JSON-RPC 服务器（8 个工具）——把它
注册到代理宿主的 MCP 配置中，而不是当前台命令运行。典型的宿主侧
片段如下（具体配置键因宿主而异——见宿主文档）：

```jsonc
// 说明性 MCP 服务器注册——请适配你的宿主：
{ "amate": { "command": "amate", "args": ["mcp"],
            "env": { "AMATE_DAEMON_URL": "http://127.0.0.1:7777" } } }
```

守护进程配置：`amated --addr` 默认回环 `127.0.0.1:7777`；
`--token <secret>` 启用 Bearer 认证。局域网访问：
`just daemon --addr 0.0.0.0:7777 --token <secret>`（或
`./bin/amated --addr 0.0.0.0:7777 --token <secret>`），在
`AMATE_DAEMON_URL` 中填局域网可达的主机，并在 `AMATE_TOKEN` 中填
同一令牌。环境变量——或每个 amate 守护进程命令（`session`、
`brief`、`needs-you`、`approve`、`mcp`）上的 `--url` / `--token`
——用于配置 CLI；应用则读取它们或使用自己的连接栏。

## 发布

`.github/workflows/release.yml` 采用 MyGo 官方发布模式：推 `v*` tag
或在 Actions 手动 Run workflow（可选
`platform` 子集）都会先按 `mygo.json` 的 `version` 建 draft release
（dispatch 时缺 tag 会自动在触发提交上补打），然后各平台并行构建：

- **产物就三个 + 校验**：`amate-<ver>.dmg`（macOS）、
  `amate-setup-<ver>-amd64.exe`（Windows NSIS 安装器）、
  `amate-<ver>.apk`（upload 签名的 Android），各配 `.sha256`。
- **Windows / macOS / Android**：各自行 `mygo build` 后用
  `gh release upload` 把单个产物与 `.sha256` 传进 draft——不用
  `-upload`（它会顺带传更新清单、安装脚本、tar 包）。
- **发布**：按 `.trellis/spec/guides/publish.md` 核对 draft 六资产，
  公开并设为 latest，然后回填 Scoop 校验和。

所需 secrets：`MYGO_UPDATER_PRIVATE_KEY`（`mygo keygen` 私钥，签名
更新文件）；Android 三个 `ANDROID_KEYSTORE_B64` /
`ANDROID_KEYSTORE_PASSWORD` / `ANDROID_KEY_ALIAS`（可选
`ANDROID_KEY_PASSWORD`）。keystore 只在 `RUNNER_TEMP` 短暂解码
（`umask 077`），注入 `mygo.json` 构建后由 EXIT trap 还原并清除。

未签名边界：macOS 为 ad hoc 签名、未公证（配 Developer ID 后可换
真签名与公证）；Windows 安装器无 Authenticode 签名——首次运行会有
Gatekeeper / SmartScreen 提示。

目录布局：

- `internal/protocol`——共享线上类型
- `internal/termemu`——纯 Go VT100/ANSI 模拟器，供桌面回退和
  Android/iOS 共用
- `internal/daemon`、`internal/mcp`、`cmd/amated`、`cmd/amate`——
  仅宿主侧服务端包（命令带 `!android && !ios`）
- `internal/client`、`internal/ui`、`main.go`——MyGo 客户端应用，
  可移植到所有目标
- `skills/amate`——内嵌代理技能（由 `amate skill install` 安装）

规范契约位于 `.trellis/spec/`（`architecture.md`、`protocol.md`、
`ui.md`、`cli.md`）。

## 状态

- M0–M3（基础、守护进程、客户端 UI、CLI/MCP/技能）和 M4-A/B
  （PTY 终端、Git/文件 API 与 UI、纯 Go VT100 模拟器、聊天/终端
  工作区、Git/文件检查器）已实现，并通过 `go test`、race 测试、
  vet 以及 macOS/Windows 交叉构建验证。客户端使用 MyGo v1
  （`github.com/egoist/mygo@v1.0.0-beta.16`），采用信号、`Show`、
  `For` 和 `Dynamic`。
- **Android 构建**：APK/AAB 在树内构建（`build/android/`）。
  打包 APK 声明 `minSdk 26`、`targetSdk 36`、`compileSdk 36`、
  `INTERNET`/`ACCESS_NETWORK_STATE` 权限，并携带 `arm64-v8a`、
  `armeabi-v7a` 和 `x86_64` 应用 ABI（没有 libghostty-vt）。
  `internal/androidnet` 原生模块向合并后的 manifest/res 注入
  `usesCleartextTraffic=true` 与允许明文的 `networkSecurityConfig`，
  `mygo.json` 关闭仅限回环的 `android.cleartextLocalhost`；已用
  `aapt2`/`apkanalyzer`/`unzip` 对真实 APK 实证，局域网明文 HTTP
  （如 `http://192.168.x.x:7777`）已放行；明文策略同时暴露 Bearer
  令牌，仅限可信局域网，且静态 APK 验证不等同于真机运行验证。
  Android 终端使用纯 Go `internal/termemu` 渲染器，而非 libghostty-vt。
- **Windows 终端与子进程**：agy 会话和独立 shell 终端使用同一纯 Go
  ConPTY 传输（交互输入、Ctrl+C、resize、`CGO_ENABLED=0`），原生
  Windows CI 覆盖回归；GUI 拉起的 `pi`/`git` 子进程带
  `CREATE_NO_WINDOW`，并覆盖盘符根目录、反斜杠、Unicode 与空格路径。
