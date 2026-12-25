# Mini-Trellis 记忆层

> SessionStart 从日志、规范索引和研究进行定位。它不创建或驱动任务。

## 分层

| 层 | 路径 | 角色 |
| --- | --- | --- |
| 日志 | `.trellis/workspace/<dev>/journal-*.md` | 每开发者会话笔记 |
| 研究 | `.trellis/research/<topic>.md` | 主题收件箱。`README.md` 不是主题 |
| 规范 | `.trellis/spec/**/index.md`，然后链接文件 | 持久契约。短 Markdown |
| 回忆 | `mini-trellis mem recall "<query>"` | 默认项目文档；`--source history` 查原始轮次 |

## SessionStart 契约

- 交付活动日志路径和选定的 `.trellis/index.md` 条目，或目录不存在时
  的现有规范索引路径。目录使用
  `- repo/relative/path.md — when to read it`。在设计、行为变更或
  项目特定回答之前，若当前上下文不足，打开相关文档。
- 用 `mini-trellis mem recall "<query>"` 填补相关规则和研究的剩余
  缺口。仅当摘录缺少必要上下文或条件时，才用
  `mini-trellis mem read "<ref>"`。
- 归档研究仍可搜索并标记为归档。目录条目只包含导航。
- 笔记可用 front matter 或短前言标记声明后继谱系
  （`status: superseded` 和/或 `superseded_by: <repo-relative.md>`）。
  在同一文档源内跟随短链到最后一个当前笔记；recall 可包含该笔记的
  一段短摘录，`mem read` 显示同一路径但不显示正文。缺失、逃逸、自
  引用、循环或过长的目标会被报告，且不被视为当前规则。嵌套元数据、
  一个被编辑的章节、更新的 mtime 或附近的源编辑不会把整个笔记标记
  为历史。
- 压缩后，恢复短条目并记住任何尚未保存的已确认结论。

## 记忆

当用户确认或纠正项目规则时，即使没有显式“记住”请求，也使用记忆，
除非他们要求不要保存。把未来策略记录为已同意，而非已实现。在一轮
内完成授权更新：更新已拥有该规则的文档，比较保存的章节一次，并在
回复中链接更新文件。内容未变时复用返回内容。现有
README/docs/research/spec 主题是有效归属；仅确认不需要在 spec 中
再复制一份。

把普通进度和测试留在现有计划或报告中。仅在显式请求或值得按日期
查找的里程碑/交接时写日志。同一事件和结果复用原始条目。

保持条件与规则在一起：“当 X 时，不要 Y”绝不能变成“绝不 Y”。未
确认的范围、例外和实现选择保持开放，或标记为推断，不加入契约。

```bash
python3 ./.trellis/scripts/add_session.py \
  --title "Short title" \
  --commit - \
  --summary "What happened, what was decided, what to reuse" \
  --topic .trellis/research/example.md
```

使用实际主题路径；没有主题的交接省略 `--topic`。脚本写日志/索引和
相对主题链接；它不编辑主题。报告完成前验证文件。跳过普通变更和
未确认想法。新笔记遵循讨论语言；更新保持原文档语言。

对于已验证的仅记忆更新，用一句短话加指向实际更新文件的 Markdown
链接；在较大开发请求的结果中简要包含它们。冲突或部分完成时展开。
保存的记录不证明开发或测试成功。索引更新失败时保留日志：修复报告
的结构并重试同一命令。同一检出内的记录串行化；独立 worktree 和
直接主题编辑仍需冲突审查。

当实现变更使现有 README/docs/spec/research 描述过时时，在同一开发
轮次更新受影响章节和实现状态。此维护不需要单独的记忆请求或新日志
条目。问题、审查、普通编辑和未确认提案不需要记忆报告。

将边界提升到 `.trellis/spec/` 时，从匹配的 `index.md` 链接它，并用
短来源/状态链接替换旧的当前规则正文。保持研究和历史分离。冷研究
可移入 `.trellis/research/archive/`。整个笔记被替换时，在旧笔记上
留下指向新路径的 superseded 标记，而不是删除历史：

```markdown
---
status: superseded
superseded_by: .trellis/research/new-topic.md
---
```
