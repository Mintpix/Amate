---
name: amate
description: 通过 `amate` CLI 或 `amate mcp` MCP 服务器，驱动 Amate 的六个协作原语访问 amated——session_list、session_spawn（并行写入者始终 worktree 隔离）、session_send、session_wait、session_read、brief_save/get/list。用于编排代理会话、在代理之间交接计划，或转交 needs-you 审批。
---

# Amate 协作原语

Amate 在局域网守护进程 `amated` 上暴露 **六个** 处理代理会话的原语。
两种传输，语义相同：

- **MCP**——`amate mcp`（stdio JSON-RPC，LF 分隔）：`session_list`、
  `session_spawn`、`session_send`、`session_wait`、`session_read`、
  `brief_save`、`brief_get`、`brief_list`（8 个工具；`brief_*`
  三件套算一个原语）。
- **CLI**——`amate session list|spawn|send|wait|read|stop`、
  `amate brief save|get|list`、`amate needs-you`、`amate approve`。
  CLI 还覆盖 MCP 排除的操作：停止会话、列出 needs-you 项、解决审批。

连接：`AMATE_DAEMON_URL` + `AMATE_TOKEN` 环境变量，或 CLI 上的
`--url` / `--token`（MCP：服务器环境）。在会话内部，
`AMATE_SESSION_ID` 是调用者自己的会话——`session_spawn` 默认把
`parent_session_id` 设为其值，以便追踪子会话。

## 原语

- `session_list`——所有会话：id、agent、status、branch、name。
- `session_spawn`——创建 pi 或 agy 会话（`agent` 必需）。
  `worktree_branch` 在 `<cwd>/.amate-worktrees/` 下创建隔离的 git
  worktree。可选 `brief_id`、`approval_mode`、`parent_session_id`、
  `prompt`、`wait`、`timeout_ms`。
- `session_send`——发送用户消息（`steer` 会在 pi 运行中排队）。
- `session_wait`——阻塞直到 `done`/`needs_you`/`error`/`stopped`
  或 `timeout_ms`。
- `session_read`——`summary`（最近一轮文本、工具调用、待审批、差异
  统计——默认）、`diff`（工作区差异）或 `full`（持久化事件，
  `after_seq` 游标）。
- `brief_*`——`brief_save` 存储结构化计划 + 验收标准；
  `brief_get`/`brief_list` 读回。

## 并行写入者——始终隔离

当多个会话可能并发写代码时，每个都用 `worktree_branch` 启动
（MCP 参数；CLI：`amate session spawn --worktree <branch>`，
`--from` 用于非 HEAD 基线）：一个可变目录绝不在写入者之间共享。
会话的 `branch` 和 `worktree_path` 会随 `session_list` 输出中的
`SessionInfo` 返回；`session_read` 的 `mode:"diff"`（MCP）/
`amate session read <id> --mode diff`（CLI）显示工作区 `cwd`、
`branch` 和文件差异。

## 简报是交接通道

通过 `brief_save` / `amate brief save`（title、goal、
`plan_markdown`、`acceptance_criteria`）在代理之间传递计划，然后在
spawn 时用 `brief_id` 挂接，或让后续会话通过 `brief_get` 读取。
不要通过 `/tmp/*.md` 文件交接——它们不会持久，也无法检查。

## 审批转交给人类

处于 `needs_you` 状态的会话正在等待一个代理不能替另一个代理回答的
决定。把该项呈现出来（`session_read` 摘要显示 `pending_approvals`；
CLI 有 `amate needs-you`），让人类决定
（`amate approve <request_id> --allow|--deny|--cancel`），或仅当
人类已预先授权无人值守工具使用时，才用 `approval_mode: "auto"`
启动子会话。

## 范围护栏

原语只编排扁平会话：没有递归子团队，没有自动循环的代理军团，没有
ACP 桥。子会话是用户拥有的独立工作者，通过 wait/read 和简报协调
——始终有界，绝不自我扩张。
