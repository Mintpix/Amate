# 跨进程验收脚本

`scripts/acceptance/` 下的 Bun 脚本用于真实守护进程与代理子进程的跨进程烟测；
它们补充 Go 回归测试，但不替代真实 Android 设备交互验收或发布门禁。

## 前置条件

- 在 `nix develop` 中工作（提供 Go、`just`、`pi`、`agy` 与 `bun`）。
- 先构建宿主二进制：`just build-daemon && just build-cli`。
- 脚本只在系统临时目录创建数据目录、工作区与隔离的代理配置，不修改项目数据目录。
- Android 真机验收不由这些脚本覆盖；`nix develop .#android --command adb devices -l`
  没有连接设备时，必须继续把 Android 真机交互列为未验收项，不能用 APK 构建、
  无头测试或模拟器截图替代。

## Pi 重启烟测

```sh
bun scripts/acceptance/pi-restart-smoke.ts
```

Pi 脚本使用隔离的 `PI_CODING_AGENT_DIR` 与本地 OpenAI-compatible 假模型，无需外部
认证。它覆盖：第二个 daemon 因数据目录所有权被拒绝；本地模型产生带标记的回合并写入
Pi 原生 JSONL 与 daemon 事件；SIGKILL 后重启将会话规范化为 `stopped` +
`interrupted:true`；`resume` 返回 `idle` 并以 `--mode rpc --session-id <id>` 拉起
Pi；持久化事件保留；优雅关闭移除 `daemon.lease` 并终止 Pi 子进程；永久 `daemon.lock`
文件保留，但新 daemon 能重新取得 OS 锁。成功时输出 `RESULT: NODE8_SMOKE_OK`，
失败以退出码 1 结束。

## Agy 恢复烟测

```sh
bun scripts/acceptance/agy-resume-smoke.ts
```

Agy 脚本需要 PATH 上已登录且模型可用的真实 `agy`。它先做独立的
`agy --print` / `agy --conversation <id>` hook 探针，再用真实 `amated` +
`bin/amate` + `agy` 创建会话：hook 捕获并持久化 `native_conversation_id`，真实模型
回复落入 daemon 事件；停止会话后 `resume` 以 `agy --conversation <id>` 拉起子进程；
优雅关闭移除 `daemon.lease` 并终止 agy 子进程。全新工作区首次以交互式 PTY 启动 agy
会先显示工作区信任提示，脚本通过 PTY `Enter` 接受默认的信任选项，随后 hook 才触发。
成功时输出 `RESULT: NODE8_AGY_SMOKE_OK`，失败以退出码 1 结束。
