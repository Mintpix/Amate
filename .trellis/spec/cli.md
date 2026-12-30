# Amate CLI、MCP 与技能规范

> 状态：M3 契约。实现位于 `cmd/amate`（CLI + MCP 接线，
> `//go:build !android && !ios`）、`internal/mcp`（stdio JSON-RPC
> 服务器，仅标准库 + `internal/client`）和 `skills/amate`
> （内嵌技能）。

`amate` 二进制在 `amated` 之上承载三个界面：六原语 CLI、stdio MCP
服务器和内嵌技能安装器。每个守护进程请求都通过 `internal/client`。

## 共享标志与环境

适用于守护进程命令（`session`、`brief`、`needs-you`、`approve`、
`mcp`）——`skill`、`version`、`doctor`、`hook` 不消费
`--url`/`--token`，且 `skill` 没有 `--json`（其输出是纯文本）：

- `--url` / `AMATE_DAEMON_URL`——守护进程基础 URL（默认
  `http://127.0.0.1:7777`）；显式提供的标志——即使为空——覆盖环境。
- `--token` / `AMATE_TOKEN`——Bearer 令牌（`--token=` 显式抑制
  遗留环境令牌）。
- `--json`——JSON 输出：每个成功的守护进程 CLI 调用恰好一个 JSON
  文档（`mcp` 是单独的 JSON-RPC 流，`skill` 打印纯文本）。
- `--dir`（仅 skill）——安装目标（默认
  `~/.agents/skills/amate`）。

当 `--parent` 未设置时，`AMATE_SESSION_ID` 会作为
`parent_session_id` 被 `session spawn` 继承——显式
`--parent=`（即使为空）优先，因此 `--parent=` 会让子会话脱离父链。
共享标志（`--url`/`--token`/`--json`）可在任意位置使用：
`amate --url X --json session list` ≡ `amate session list --url X --json`。
列表命令（`session list`、`brief list`、`needs-you`、`mcp`、
`skill *`）拒绝多余的位置参数。

**退出码**：`0` 成功 · `2` 用法错误——每个标志/值校验（未知标志、
缺少必需值、错误枚举、互斥决策标志、`--plan`+`--plan-file`）都在
任何守护进程请求之前运行 · `1` 请求/后端失败 · `3` `--wait`/`wait`
在会话未落定（超时）时结束。用法输出到 stderr；`help` 打印到
stdout。`-` 对 `--prompt`、`send <prompt>` 和 `--plan-file` 表示
stdin。

## `amate session`

- `list [--json]`——`GET /sessions`：id、agent、status、branch、name。
- `spawn --agent pi|agy [opts]`——`POST /sessions`
  （`--name --cwd --worktree --from --brief --approval auto|manual
  --parent --prompt|--prompt -`）；人类模式先打印 id，这样后续
  `--prompt`/`--wait` 失败仍可追踪。JSON 模式输出一个文档：不带
  `--wait` 时仅 `SessionInfo`，带时 `{session, wait}`；`--prompt`/
  `--wait` 失败时创建的 id 也会写到 stderr。显式空的 `--prompt` 或
  `--approval=` 在创建前就是用法错误；省略 `--approval` 默认为
  `auto`。MCP 的 `approval_mode` 与此一致：省略 = `auto`，显式
  `""` 是 `-32602` 坏枚举错误。
- `send ID PROMPT-or-- [--steer] [--wait]`——
  `POST /sessions/{id}/prompt`。API 的 `SendPromptRequest.Images` 可引用已上传的图片
  附件 ID；当前生产 Pi live PTY 与 agy runtime 不支持发送图片块，带图片的 prompt
  返回 unsupported。附件通过 `POST /api/v1/sessions/{id}/images` 上传
  （PNG/JPEG/GIF/WebP，8 MiB 上限），客户端可用
  `GET /api/v1/sessions/{id}/images/{imageID}` 取回历史缩略图/预览。
  `--wait` 随后 POST `/wait`。
- `wait ID [--timeout MS]`——`POST /sessions/{id}/wait`；当
  `settled=false` 时 rc 3。
- `read ID [--mode summary|diff|full] [--after-seq N]`——`summary`
  （默认）：`internal/client.SummarizeSession`，会话信息 + 事件折叠为
  最近一轮摘要（最后的文本/思考、工具调用、待审批、错误）+ 差异统计；
  `diff`：工作区差异；`full`：持久化事件（`--json` 关闭时为 JSONL）。
- `stop ID`——`DELETE /sessions/{id}`（保留历史，
  `status: stopped`）。

## `amate brief`

`save --title T [--id --goal --plan|--plan-file PATH|-] [--criteria C ...]`、
`get <id>`、`list`。`--title` 必需；`--plan` 与 `--plan-file` 互斥。

## `amate needs-you` / `amate approve`

`needs-you` 列出 `GET /needs-you` 项——人类输出会打印每个待审批的
请求 ID，供 `amate approve` 使用。
`approve REQUEST_ID --allow|--deny|--cancel [--value V] [--reason R]`
提交决定；三个决策标志互斥，且 `--deny`/`--cancel` 与任何显式
`--value`（包括 `--value=`）冲突。决定（或非空 `--value`）是必需的
——裸 `approve ID` 是用法错误，因此不会意外批准任何东西。

## `amate mcp`——内置 MCP 服务器（`internal/mcp`）

基于 stdio 的 JSON-RPC 2.0，**LF 分隔**（pi 和 agy MCP stdio 服务器
使用的帧格式），用 `bufio.Reader` 读取——没有 64KB 上限。协议帧只
写到 stdout。`id` 原样回显（`json.RawMessage`——保留类型）；通知
（无 `id`）永不回复。

- `initialize` → `protocolVersion "2024-11-05"`、`capabilities.tools`、
  `serverInfo {name: amate, version: 0.2.22}`
- `notifications/initialized`、`ping`、`tools/list`、`tools/call`
- 错误：`-32700` 解析（仅当该行不是合法 JSON；null id）、`-32600`
  合法 JSON 但不是正确请求对象（标量/数组、缺少 `jsonrpc`、非字符串
  method、无法回显的 id，或 `tools/call` 的 `params` 缺失或不是
  对象）、`-32601` 未知方法、`-32602` 坏参数/未知工具/参数校验失败
  ——包括显式 JSON `null` 参数、空白必需字符串、坏枚举以及负的
  `timeout_ms`/`after_seq`（全部在后端调用之前校验）。工具执行
  （后端）失败返回 `content` + `isError: true`（不是协议错误）。
  通知（无 `id`）永不回复，也永不执行副作用；无 id 的 `tools/call`
  被静默丢弃。写/刷新失败会以非 nil 中止 `Serve`。

`tools/list` 暴露 **8 个工具**——六个原语：

`session_list`、`session_spawn`（`agent` 必需 + `name`、`cwd`、
`worktree_branch`、`base_ref`、`brief_id`、`approval_mode`、
`parent_session_id`、`prompt`、`wait`、`timeout_ms`）、`session_send`
（`session_id`、`message`、`steer`、`wait`、`timeout_ms`）、
`session_wait`、`session_read`（`mode` = `summary|diff|full`、
`after_seq`）、`brief_save`/`brief_get`/`brief_list`。
仅 CLI 的操作（`stop`、`needs-you`、`approve`）故意不作为工具。
工具 `prompt` 是字面量——`"-"` 永不消费协议 stdin。

## `amate skill`

`install [--dir]` 把内嵌 `SKILL.md`（`//go:embed` 于
`skills/amate/embed.go`）原子写到 `--dir` 或 `~/.agents/skills/amate/`；
`status [--dir]` 通过字节比较报告 `installed` / `outdated` /
`missing`。CLI 与守护进程 `GET /api/v1/skill/status`、
`POST /api/v1/skill/install` 共用 `internal/skillinstall`：拒绝
符号链接或非普通目标，不跟随/截断已有文件。测试使用 `--dir` +
`t.TempDir()`——绝不触碰真实 `$HOME`。

## 范围

原语只编排扁平会话：并行写入者的 worktree 隔离（`--worktree`）、
作为交接通道的简报、通过 `needs-you`/`approve` 的人类审批转交。
没有递归子团队，没有自动循环军团，没有 ACP。
