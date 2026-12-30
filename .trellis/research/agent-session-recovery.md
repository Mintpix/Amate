# 代理原生会话恢复能力调查

2026-12-29，节点 2（原生上下文恢复与降级摘要交接）的证据与决策依据。

## 问题

daemon 重启后，如何让已持久化的对话继续保有代理自己的上下文，并在无法可靠原地恢复时保留原记录、安全地交接给新对话。

## Pi 证据

以下 RPC 探针用于验证 Pi 稳定 session ID 与原生 JSONL 文件的恢复语义；当前 Amate
生产 runtime 使用单一交互式 PTY，后文明确记录现行实现。此处历史实验仍保留作格式与恢复依据。

- 版本：pi 1.12.0（`/nix/store/fdk8cn86iwdwy9xs1lfdv7pj2pfswx7z-pi-1.12.0/libexec/pi`）。
- 在隔离的 session 目录构造有效的 Pi v3 JSONL 会话文件，包含受控 user/assistant 消息与标记。
- 两次全新的 `pi --mode rpc --session-id <id>` 进程都能从该文件加载会话，`get_messages` 均返回相同的 2 条消息与标记；说明稳定 session ID 的文件恢复与 RPC 上下文读取跨进程可行。
- 随后用隔离的 `PI_CODING_AGENT_DIR` 配置本地 OpenAI-compatible 测试模型（`models.json` 指向本地 HTTP 测试端点，提供 `local-test/test-model`），真实运行 `pi --mode rpc --session-id <id> --provider local-test --model test-model`：发送 prompt 后模型返回 `MODEL-CONFIRMED-12345`，Pi 将真实模型生成回合写入 `sessions/--<cwd>--/<timestamp>_<id>.jsonl`；关闭后第二次全新进程启动同一 session id，`get_messages` 恢复出 system/user/assistant 3 条消息且包含该标记。该探测验证了真实模型生成回合的跨进程持久化与恢复（本地受控模型，不代表外部供应商认证）。
- 隔离模型环境的限制仍然明确：不配置模型时 Pi 会报 `No models available`，不能把仅加载手写 JSONL 的探测当作完整模型回合验收。
- Amate 当前实现：每个 Pi 会话启动一个 `pi --session-id <id>` 交互式 PTY 进程；Chat 文本写入该进程，JSONL 尾随器每 100ms 检查原生会话文件，只消费完整 `message` 行并按 message ID 去重，映射 user/assistant/toolResult 为统一事件。恢复时复用相同 ID，有保存历史则先验证目标 cwd 的精确 `--<cwd>--` 目录、header 的 type/version/id/cwd、全部行可解析及有效 user/assistant 消息；尾随器从文件末尾开始并登记已有 ID，避免重放历史。`ResumeSession` 在 runtime 启动及原生上下文验证成功前保持私有 `starting`，失败清理临时 runtime 且不改写持久历史；成功后先写 `idle`，回放启动期缓冲事件再发布 live。Chat/Terminal 切换不停止或重启 Pi；`+ Shell` 仍创建独立 shell。

## Agy 证据与决策

- `agy --help` 暴露 `--conversation`（别名 `-r`、`--resume`）按 ID 恢复以及 `-c`/`--continue` 继续最近会话。
- 真实 agy hook 探针（隔离工作区 `.agents/hooks.json` 注册日志转发脚本）确认 SessionStart、PreInvocation、PostInvocation、Stop 的 payload 都包含稳定的 `conversationId`、`rootConversationId` 与 `transcriptPath`。
- 真实运行 `agy --conversation c47a361d-5e24-419c-8584-308f9ef79dfd --print ...` 成功，hook payload 持续返回相同 `conversationId` 与 `transcriptPath`；说明按 ID 原地恢复具备直接证据。
- 2026-12-29 节点 8 跨进程验收进一步用构建出的真实 `amated` + `bin/amate` + 真实 `agy 1.5.28` 完成端到端验证：新建 agy 会话（在新建工作区通过 PTY Enter 接受 agy 的工作区信任提示）后，真实模型回合的 `text.done` 包含预期标记，daemon 从 hook 持久化 `native_conversation_id`；`DELETE` 停止会话后再 `POST /resume` 返回 200/idle，子进程命令行包含 `agy --conversation <native_conversation_id>`；优雅关闭释放 `daemon.lease` 并终止 agy 子进程。独立 `--print`/`--conversation` 探针同时复核 hook 中的 `conversationId` 与之前一致。
- `agy conversations list --help` 只有 `--limit`/`--sort`，输出为人类列表；`--continue` 是“最近会话”，无法保证在多个 Amate 会话/项目之间选对原对话，因此绝不使用 `--continue`。
- Amate 实现：`AgyConfig.OnConversation` 从 hook payload 捕获 conversationId/rootConversationId，`Manager.recordNativeConversation` 以便受保护的元数据写入持久化到 `SessionInfo.NativeConversationID`（JSON `native_conversation_id`）；子对话（conversationId != rootConversationId）被忽略，已绑定身份的漂移被拒绝（PreToolUse 显式 deny）。恢复时启动 `agy --conversation <id>`，从当前转录文件尾开始绑定，跳过旧行而不重复追加；恢复期间捕获的 ID 在 Start 成功并验证后随 idle 过渡落盘。没有记录 ID 的历史不冒险原地恢复，客户端保留原会话为只读历史，并在历史回放完成后提供可预览、可编辑、仅预填未发送草稿的摘要新会话（最近 8 段有效消息，单段按 rune 有界；请求创建期间继续编辑的摘要也会保留；用户按 Send 才会发送）。

## 未验收项

- 真实 Android 设备上的交互验收仍未完成：当前环境 `adb devices -l` 没有连接设备；APK 构建、无头测试与模拟器截图均不能冒充真机验收。
- Agy 新建工作区的首次交互式 PTY 启动可能先显示工作区信任提示；真实跨进程烟火脚本通过 PTY Enter 接受默认选择后，hook 才在后续 prompt/start 流程中捕获 `conversationId`。

## 何时更新

若 Pi 或 Agy 改变 session 文件格式、hook payload 或 `--conversation` 行为，需要重新探测并更新本文与对应 spec。
