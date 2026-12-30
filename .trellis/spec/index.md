# 规范

| 规范 | 用途 | 何时使用 |
| ---- | ---- | -------- |
| [架构](./architecture.md) | 已确认的 Amate 拓扑、代理协议（Pi 单一交互 PTY+JSONL、`agy` PTY+hook+transcript）、6 个协作原语以及宿主/MyGo 边界 | 设计或修改守护进程、适配器、UI、CLI 或构建文件之前 |
| [协议](./protocol.md) | M1 amated HTTP/SSE API、统一事件模型、Pi 会话 PTY/JSONL 与 `agy` PTY/hook/transcript 映射、平台隔离规则 | 修改 `internal/protocol`、`internal/daemon`、`cmd/amated` 或客户端 API 代码之前 |
| [客户端 UI](./ui.md) | M4-B MyGo 客户端：纯 Go `internal/termemu`、聊天/终端工作区、桌面 libghostty-vt 桥、Git/文件检查器、`internal/client` SSE 契约、`internal/ui` 状态机、响应式布局、`Backend` + `ui.NewTester` 策略 | 修改 `internal/client`、`internal/ui`、`internal/termemu` 或 `main.go` 之前 |
| [CLI 与 MCP](./cli.md) | M3 `amate` 六原语 CLI、`internal/mcp` stdio JSON-RPC 服务器（8 个工具）、`skills/amate` 内嵌安装器 | 修改 `cmd/amate`、`internal/mcp` 或 `skills/amate` 之前 |
| [指南](./guides/index.md) | 记忆层、SDD 工作流与发布规范指南 | 会话开始、规划实施验收、记忆或规范更新、发版时 |
| [发布规范](./guides/publish.md) | 版本号同步、门禁、tag 触发 CI、6/6 资产、公开 release 与 scoop hash 回填 SOP | 发布 vX.Y.Z 或核验发布是否完成时 |
