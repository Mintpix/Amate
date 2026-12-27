# 发布规范（SOP）

每次发布 `vX.Y.Z` 必须按本清单顺序执行，**缺任一实证禁止宣称发布完成**。
"实证"指命令直接输出/退出码，不接受"应该成功了"或管道掩盖的退出码。

## 1. 版本号同步清单

同一版本号必须同时更新以下位置（`git grep` 核对无遗漏）：

| 位置 | 内容 |
| --- | --- |
| `mygo.json` | `"version": "X.Y.Z"`（CI 用它定位 tag 与命名产物） |
| `internal/version/version.go` | `const Number = "X.Y.Z"`（`cmd/amate` 的 `version` 与 `internal/mcp` 的 `ServerVersion` 均引用它，UI About 同源） |
| `scoop/amate.json` | `"version": "X.Y.Z"` 与 64bit `url` 中的 `vX.Y.Z`；`hash` 按第 5 步回填 |
| `.trellis/spec/cli.md` | 示例中的 `serverInfo` 版本号 |

## 2. 门禁（全部退出码为 0 才可打 tag）

在 `nix develop` 中逐条直接执行并记录退出码（不要用管道包住被测命令）：

```bash
nix develop --command just lint          # golangci-lint run ./...
nix develop --command just test          # go test ./...
nix develop --command go vet ./...
nix develop --command env CGO_ENABLED=1 CC=gcc go test -race ./...
nix develop --command just build-daemon
nix develop --command just build-cli
nix develop --command just build-macos
nix develop --command just build-windows
nix develop .#android --command just build-android
gofmt -l .                               # 输出必须为空
git diff --check
```

## 3. 打 tag 触发 CI

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

`.github/workflows/release.yml` 按 `mygo.json` 的 version 查找 tag，并行构建三个平台，
先把产物上传到 **draft** release。等待整次 workflow 成功（`gh run watch`），
任何 job 失败都必须先修复再重新触发。

## 4. 等全部平台 6/6 资产齐全

draft 必须包含且仅包含以下 6 个资产（三平台产物 + 各自 `.sha256`）：

- `amate-X.Y.Z.dmg`、`amate-X.Y.Z.dmg.sha256`
- `amate-setup-X.Y.Z-amd64.exe`、`amate-setup-X.Y.Z-amd64.exe.sha256`
- `amate-X.Y.Z.apk`、`amate-X.Y.Z.apk.sha256`

核对命令：

```bash
gh release view vX.Y.Z --repo Mintpix/Amate --json isDraft,isPrerelease,assets \
  --jq '{isDraft, isPrerelease, assets: [.assets[].name]}'
```

数量不足 6 或命名不符时禁止继续。

## 5. 公开 release 并实测下载

**draft 状态下的 release 资产对公开下载返回 404**，必须显式公开并设为 latest：

```bash
gh release edit vX.Y.Z --draft=false --latest --repo Mintpix/Amate
gh release view vX.Y.Z --repo Mintpix/Amate --json isDraft,isPrerelease \
  --jq '{isDraft, isPrerelease}'                       # 必须 false/false
gh api repos/Mintpix/Amate/releases/latest --jq '.tag_name'   # 必须输出 vX.Y.Z
```

再用 `curl -fsIL` 实测公开下载链接全部返回 HTTP 200（任一非 200 即发布未完成）：

```bash
for u in \
  "https://github.com/Mintpix/Amate/releases/download/vX.Y.Z/amate-setup-X.Y.Z-amd64.exe" \
  "https://github.com/Mintpix/Amate/releases/download/vX.Y.Z/amate-X.Y.Z.dmg" \
  "https://github.com/Mintpix/Amate/releases/download/vX.Y.Z/amate-X.Y.Z.apk"; do
  curl -fsIL -o /dev/null -w '%{http_code} %{url_effective}\n' "$u"
done
```

## 6. 回填 scoop/amate.json 并推送

拉取**线上** `.sha256`（不是本地构建产物），与资产 digest 核对后写入
`architecture.64bit.hash`：

```bash
curl -fsSL https://github.com/Mintpix/Amate/releases/download/vX.Y.Z/amate-setup-X.Y.Z-amd64.exe.sha256
gh api repos/Mintpix/Amate/releases/tags/vX.Y.Z \
  --jq '.assets[] | select(.name=="amate-setup-X.Y.Z-amd64.exe") | .digest'
# 两处 hash 必须一致，然后更新 scoop/amate.json 的 architecture.64bit.hash
jq -e '.architecture."64bit".hash == "<sha256>"' scoop/amate.json
```

提交并推送：

```bash
git add scoop/amate.json
git commit -m "chore(release): sync vX.Y.Z scoop sha256"
git push origin main
```

## 7. 完成判定（缺一不可）

- `isDraft=false`、`isPrerelease=false` 且 `releases/latest` 指向 `vX.Y.Z`
- 6/6 资产齐全，且 exe/dmg/apk 三个公开链接 `curl -fsIL` 全部 200
- `scoop/amate.json` 的 `hash` 等于线上 `.sha256` 且 `jq` 校验通过并已推送
- 工作区干净、`git rev-parse HEAD` 与 `origin/main` 一致、tag 未被移动

以上任一缺失，只能报告"发布进行中/未完成"并列出缺失项，禁止宣称发布完成。
