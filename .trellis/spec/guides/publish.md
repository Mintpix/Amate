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
| `.trellis/spec/ui.md` | About 页面显示的应用版本号 |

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
nix develop .#android --command just build-android   # 仅构建 arm64-v8a（mygo.json android.abis=["arm64"]）
gofmt -l .                               # 输出必须为空
git diff --check
```

## 3. 打 tag 触发 CI

```bash
git tag vX.Y.Z
git push origin vX.Y.Z
```

`.github/workflows/release.yml` 按 `mygo.json` 的 version 查找 tag，构建三个平台，
先把产物上传到 **draft** release。Android 作业不覆盖 ABI 参数，使用
`go tool mygo build -platform android` 继承 `mygo.json` 的
`android.abis: ["arm64"]`，因此本机构建与 CI 产出的 APK/AAB 都只包含
`arm64-v8a`，不包含 `armeabi-v7a` 或 `x86_64`。桌面作业在提供 `MYGO_UPDATER_PRIVATE_KEY`
时运行 `go tool mygo build -platform <target> -upload`，MyGo 会上传安装包、
`install.sh`/`install.ps1`、`SHA256SUMS`、签名 archive/delta 与
`update-<target>.json`（Windows 为 `windows-amd64`，macOS 为
`darwin-universal`），其中 manifest 最后上传；作业随后再上传各安装包的
`.sha256`。构建矩阵设置 `max-parallel: 1`，让各平台作业串行执行/上传，
避免两个作业同时读取并合并 release 的 `SHA256SUMS` 时互相覆盖。
等待整次 workflow 成功（`gh run watch`），任何 job 失败都必须先修复再
重新触发。

## 4. 等全部平台 6/6 安装包资产齐全

draft 必须包含以下 6 个安装包资产（三平台产物 + 各自 `.sha256`）：

- `amate-X.Y.Z.dmg`、`amate-X.Y.Z.dmg.sha256`
- `amate-setup-X.Y.Z-amd64.exe`、`amate-setup-X.Y.Z-amd64.exe.sha256`
- `amate-X.Y.Z.apk`、`amate-X.Y.Z.apk.sha256`

核对命令：

```bash
gh release view vX.Y.Z --repo Mintpix/Amate --json isDraft,isPrerelease,assets \
  --jq '{isDraft, isPrerelease, assets: [.assets[].name]}'
```

以上 6 个安装包缺一或命名不符时禁止继续。当 CI 配置了
`MYGO_UPDATER_PRIVATE_KEY` 时，桌面构建使用 `mygo build -upload`，
draft 还允许并必须包含 MyGo 发布的更新资产：

- `update-darwin-universal.json`、`amate-X.Y.Z-darwin-universal.tar.gz`
- `update-windows-amd64.json`、`amate-X.Y.Z-windows-amd64.tar.gz`
- 可用旧版本产生的 `.delta`、`install.sh`、`install.ps1`、`SHA256SUMS`

这些更新资产不是多余文件，禁止按“仅 6 个资产”旧规则删除或拒绝；
核验方式是六个安装包全部存在，且两个 `update-*.json` 与对应 archive
存在。`release.yml` 的构建 matrix 设 `max-parallel: 1`，避免两个桌面
作业同时读取/合并/上传 `SHA256SUMS` 时互相覆盖。没有签名密钥的本地
构建只生成安装包，不会生成 manifest/archive；生产自安装必须在带密钥的
CI 发布后实测验证，未实测前不得宣称已交付生产自更新。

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
- 6/6 安装包资产齐全，且 exe/dmg/apk 三个公开链接 `curl -fsIL` 全部 200；
  有签名密钥的发布还需核对 `update-darwin-universal.json`、
  `update-windows-amd64.json` 与对应 archive
- `scoop/amate.json` 的 `hash` 等于线上 `.sha256` 且 `jq` 校验通过并已推送
- 工作区干净、`git rev-parse HEAD` 与 `origin/main` 一致、tag 未被移动

以上任一缺失，只能报告"发布进行中/未完成"并列出缺失项，禁止宣称发布完成。
