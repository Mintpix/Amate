# Amate

Amate 是一个面向编码代理的本地优先跨平台工作台：把 `pi`、`agy` 的原生会话带到
macOS、Windows、Android 手机和平板上，既能开箱即用地在本机使用，也能直接通过局域网
连接另一台机器上的无头守护进程。

## 核心特性

- **桌面零配置本地模式**：桌面应用启动时自动拉起内置的本机守护进程，无需手动配置
  地址或令牌，即可立刻创建会话。
- **局域网多机连接**：手机、平板或另一台电脑直接填写主机地址与令牌，即可查看和控制
  主机上的编码代理。
- **原生聊天与终端切换**：`pi` 与 `agy` 都在真实 PTY（Windows 上为 ConPTY）中运行；
  Pi 聊天和终端连接同一个实时进程，Pi 原生 JSONL transcript 同步为聊天事件；同一
  会话支持流式 Markdown、可折叠的思考/工具卡片、内联审批以及实时终端工作区。
- **Workspace 目录管理**：按目录组织会话、折叠/移除分组、浏览主机目录并直接指定
  新会话的工作目录。
- **检查器与会话历史**：内置 Git 变更、差异（Diff）、工作区文件（Files）和简报
  （Brief）视图；停止的对话重启后仍留在侧栏，可直接只读查看；`pi` 对话与已记录
  原生 conversation ID 的 `agy` 对话通过 `Continue conversation` 原地恢复同一上下文；
  原生上下文缺失时保留只读历史，并可生成可编辑且不自动发送的摘要新建会话；
  停止运行时会保留侧栏行、只读转录与未发送草稿（Continue 后回填同一草稿）；
  已结束对话可归档（不再出现在默认列表，仍能在 `Past conversations` 搜索并恢复
  到侧栏）；上次选中的对话与未发送草稿在重开客户端后自动恢复；受管 git worktree
  会话展示分支并在停止后可安全清理。
- **长对话导航与阅读位置**：超长会话只渲染有界消息窗口，可分段加载更早/更新
  消息；`Ctrl/Cmd+F`、桌面/手机顶栏 Find 与命令面板按当前可见表面打开聊天或
  终端查找并跳转到匹配项，Esc 只关闭顶层可见查找；上翻阅读时新流式
  输出显示未读数而不抢滚动位置，每会话的阅读位置会持久化并在切换/重开后恢复。
- **命令面板与桌面通知**：`Ctrl/Cmd+K` 快速跳转会话、检查器与设置；后台会话需要
  输入、完成或失败时发系统通知，点击直达对应会话（停止会话以只读历史打开）；
  模态框与异步通知结果互斥，手机抽屉/检查器 Sheet 在打开模态框前统一关闭。
- **应用内技能与更新**：Settings → Agents 可查看并一键安装/更新宿主的捆绑
  `amate` 代理技能；Settings → About 支持检查更新、自动检查偏好与签名自更新
  （不可自安装的平台回退到发布页）。
- **多套主题与响应式布局**：内置五套中性命名明暗主题，使用扁平中性表面层级与
  仅浮层投影；桌面拥有 36 DIP 标题栏、默认 240 DIP 侧栏与 28 DIP 文件行；桌面、
  平板和手机共享功能，窄屏自动切换为抽屉与底部弹层。
- **聊天命令与终端**：输入 `/` 打开支持键盘与触控的本地斜杠命令菜单，`@`
  按会话文件树补全；Pi 聊天和 Pi PTY 共用同一进程，切换只改变界面视图；`+ Shell`
  可另开独立 shell，终端操作收纳在单个按需溢出入口，界面默认不展示本机局域网地址。
- **跨平台**：macOS、Windows、Android（手机和平板）使用同一套原生 UI 代码库；
  Android/iOS 为纯局域网客户端，不内置守护进程。

## 安装

### Windows（Scoop）

```powershell
scoop install https://raw.githubusercontent.com/Mintpix/Amate/main/scoop/amate.json
```

也可以把仓库中的 `scoop/` 目录添加为本地 bucket 后执行 `scoop install amate`。
Windows 安装器未做 Authenticode 签名，首次运行可能触发 SmartScreen 提示。

### GitHub Releases

从 [GitHub Releases](https://github.com/Mintpix/Amate/releases/latest) 下载对应平台
的安装包：

- macOS：`amate-<version>.dmg`
- Windows：`amate-setup-<version>-amd64.exe`
- Android：`amate-<version>.apk`

macOS 构建为 ad hoc 签名、未公证，首次打开可能需要在系统设置中允许运行。

## 快速上手

### 桌面：开箱即用的本地模式

打开桌面应用即可使用。应用会在本机自动启动内置 `amated`（回环随机端口与随机临时
令牌），并把本地数据持久化到用户数据目录。设置中心里的每一项都会写入本机配置并
立即生效：

- **连接**：管理本地模式与局域网主机（添加/编辑/删除、测试连通与延迟、一键切换）；
  支持出站代理（系统/直连/手动 http·https·socks5，回环地址始终直连）、显式点击读取的 SSH 主机元数据预填（不读取密钥、不自动连接或保存）、保持唤醒与移动端应用锁/后台隐私幕（锁定只遮住界面，不中断连接与重连）；
- **外观**：五套配色主题、界面字号、舒适/紧凑/宽松密度、终端与代码字号、减弱动效；
- **代理**：实时探测 `pi` / `agy` 路径、覆盖与恢复默认、默认代理与审批策略、新会话工作目录策略、宿主 `amate` 技能状态与一键安装/更新；
- **对话与输入**：Enter 或 Ctrl+Enter 发送、自动滚动到底部、默认展开思考/工具卡片（摘要点击展开/收起，展开区可复制输出）；对话内查找可跨有界消息窗口跳转；手机输入栏提供 `New line` 按钮，无 Shift+Enter 也能发送多行消息；多条待审批以可滚动审批区排列在输入栏上方，短视口与大字号下不会把输入栏挤出屏幕；Abort、错误、停止与关闭会清理待审批提醒，Agy 新工作区信任提示只提供 Terminal 引导而不自动接受；Needs you 可从手机顶栏或抽屉直达对应会话与审批。
- **侧栏与提醒**：按工作区分组、分支与状态徽章、Needs You 提醒（图标颜色统一）、后台会话桌面通知；工作区操作用紧凑图标并在窄屏提供 32 DIP 触控目标；Git 检查器分支切换位于头部（桌面与手机 Sheet 均可用），Commit 禁用态对比清晰；
- **快捷键与关于**：可读快捷键表、版本与主机信息、更新检查/安装与回滚提示、二次确认恢复默认设置。

首次启动时界面语言跟随系统首选语言（中文环境自动使用简体中文），在
Appearance 手动选择后持久化；连接页的 `Advanced` 折叠区收纳外部编辑器、
文件管理器、登录启动、后台服务器与服务器管理。桌面空工作区直接提供工作区
快捷入口与最近对话，方便回到当前任务。

### 手机、平板或另一台电脑连接局域网主机

在需要运行代理的主机上启动无头守护进程：

```sh
./bin/amated --addr 0.0.0.0:7777 --token 'choose-a-long-secret'
./bin/amated --version             # 打印守护进程版本
./bin/amated --check-update        # 检查发布源；有新版本 URL 时退出码 1
```

独立部署的 `amated` 不会自我替换未签名二进制：桌面应用的本地守护进程随
签名应用更新升级，手工或包管理器部署的守护进程由部署器替换匹配的签名发行版。

`agy` 会话的 hook 转发需要 `amate` 可执行文件位于 `amated` 同目录或 `PATH` 中。
`amated` 启动时会打印本机候选局域网地址，Windows/macOS/Linux 桌面应用的
Settings → Connections 也会显示本机局域网地址并可复制带一次性随机令牌的
`amated --addr 0.0.0.0:7777 --token <secret>` 命令（只复制，不落盘/不写日志）。
连接时可以直接填写 `http://<主机局域网 IP>:7777` 和相同的令牌；也可以在桌面端
已保存主机上点击复制连接信息，在手机或平板的连接页/首启卡点击
`Paste connection details` 从剪贴板导入一条 `amate connect {...}` 配置并核对字段后
再连接（仅在点击时读取剪贴板，不自动拨号、不把令牌放进 URL）。

运行时边界：Abort、运行时错误、停止和关闭会清理待处理审批与 Needs You 状态；
异步 Files/Git/Brief/Diff 回调和实时流按会话/主机代次隔离陈旧写入；Agy 在新工作区
首次出现 workspace-trust 提示时只提示打开 Terminal 接受，不会替用户自动确认。

> 安全提示：局域网连接使用明文 HTTP，Bearer 令牌会暴露在链路上，请只在可信网络中
> 使用，并为守护进程设置令牌。令牌错误、主机不可达和短暂的流重连会分别提示，
> 不会混淆成同一个“连不上”；断网或认证失败时状态灯不会继续显示在线，主机恢复
> 后自动刷新，列表优先通过心跳事件流更新而不是固定高频轮询。
> 使用。Android 构建允许明文 HTTP 以便访问局域网 `amated`。

### 可选：CLI、MCP 与代理技能

`amate` CLI 与内置 MCP 服务器提供会话、等待、读取、简报与审批等协作原语：

```sh
export AMATE_DAEMON_URL=http://127.0.0.1:7777
export AMATE_TOKEN='choose-a-long-secret'

./bin/amate skill install          # 安装捆绑的代理技能
./bin/amate session spawn --agent pi --prompt "修复失败的测试" --wait
./bin/amate session list
./bin/amate needs-you
./bin/amate approve <request_id> --allow
```

`amate mcp` 是长期运行的 stdio JSON-RPC 服务器；需要时把它注册到代理宿主的 MCP
配置中：

```jsonc
{
  "amate": {
    "command": "amate",
    "args": ["mcp"],
    "env": { "AMATE_DAEMON_URL": "http://127.0.0.1:7777" }
  }
}
```

## 本地开发与构建

项目使用 Nix + `just` 管理工具链：

```sh
direnv allow                        # 或：nix develop

just doctor
just test
just lint

just build-daemon                   # bin/amated
just build-cli                      # bin/amate
just build-macos                    # build/darwin-universal/Amate.app
just build-windows                  # build/windows-amd64/Amate.exe
nix develop .#android -c just build-android   # 仅 arm64-v8a APK/AAB

bun scripts/acceptance/pi-restart-smoke.ts   # Pi 重启/恢复跨进程烟测（本地假模型）
bun scripts/acceptance/agy-resume-smoke.ts   # Agy 会话恢复跨进程烟测（真实 agy）
```

跨进程验收脚本的前置条件与覆盖范围见 `.trellis/spec/guides/acceptance.md`；完整架构、协议、UI 与 CLI 契约见 `.trellis/spec/`。

## 许可证

MIT
