# fde2e-hive（hive CLI）

FDE2E Hive 的命令行客户端，经 npm 分发：

```bash
npm i -g fde2e-hive
hive version
hive auth login          # 浏览器授权（本机回环 + PKCE S256）
hive --help
```

- 包内 `binaries/<os>-<arch>/hive[.exe]` 是六平台真实 Go 二进制（darwin/linux/win32 × x64/arm64），
  `bin/hive.js` 是零依赖启动器（stdio 与退出码直通）。
- 完整命令参考与配置说明：<https://github.com/jixoai/fde2e-hive/blob/main/cli/README.md>
- 发布：仓库 tag `v<ver>` 触发 `.github/workflows/release.yml`（npm OIDC trusted publishing，
  无长期 token）；版本号必须与 `cli/npm/package.json` 一致，已发布版本绝不重建。
