# Android 局域网明文网络模块

`internal/androidnet` 是 Amate 的 Android 专属 MyGo 原生模块，仅由
`main_android.go` 引入。它不执行运行时逻辑，只通过 Android 库工程的
`src/main/AndroidManifest.xml` 与 `src/main/res/xml/amate_network_security.xml`
向最终 APK 注入：

- `<application android:usesCleartextTraffic="true">`
- `android:networkSecurityConfig="@xml/amate_network_security"`
- 允许所有目标明文 HTTP 的 base-config

`mygo.json` 必须保持 `android.cleartextLocalhost: false`，否则 MyGo 会
生成仅限 `localhost`/`127.0.0.1`/`::1` 的网络安全配置并与本模块冲突。

该策略放行包括局域网在内的所有明文 HTTP 目标，Bearer 令牌会以明文
传输，只应在可信局域网使用。修改后必须重新构建 APK，并用
`aapt2`/`apkanalyzer`/`unzip` 检查合并后的 manifest 与资源，而不能只
依赖源码编译通过。接口生成文件与 Kotlin 绑定由 `mygo native` 管理。
