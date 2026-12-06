# fde2e-hive（hive CLI）

FDE2E Hive 的命令行客户端，经 npm 分发：

```bash
npm i -g fde2e-hive
hive version             # 首次运行自动下载本平台二进制（SHA256 校验后缓存）
hive auth login          # 浏览器授权（本机回环 + PKCE S256）
hive --help
```

- 本包**只含 JS 启动器 + 按需下载器**（`bin/hive.js` + `lib/launcher.js`），不含任何二进制。
- 六平台真实 Go 二进制（darwin/linux/win32 × x64/arm64）与 `SHA256SUMS` 发布在
  [GitHub Releases](https://github.com/jixoai/fde2e-hive/releases) `v<version>`；首次运行按顺序
  回退下载：`HIVE_CLI_BINARY_BASE` → GitHub 直链 → gh-proxy 镜像。校验通过才落盘，
  缓存到 `~/.hive/bin/v<version>/<platform>/hive[.exe]`（`HIVE_CLI_CACHE_DIR` 可覆盖）。
- 离线/内网：`HIVE_CLI_BINARY=/path/to/hive hive version` 直接跑本地二进制；
  `HIVE_CLI_NO_DOWNLOAD=1` 在无缓存时明确失败；`HIVE_CLI_MIRRORS` 可换成自建镜像（逗号分隔，
  模板含 `{url}` 时替换为 GitHub 资产直链）。
- 私有仓（当前状态）：`jixoai/fde2e-hive` 是 private，匿名拉取 Release 资产会 404；
  需要 `HIVE_CLI_GITHUB_TOKEN`/`GITHUB_TOKEN`/`GH_TOKEN`（只发给 GitHub 官方主机），
  或用内网 `HIVE_CLI_BINARY_BASE`。公网分发前仓库需转 public。
- 完整安装/镜像/离线说明与命令参考：<https://github.com/jixoai/fde2e-hive/blob/main/cli/README.md>
- 发布：仓库 tag `v<ver>` 触发 `.github/workflows/release.yml`（GitHub Release 资产 +
  npm OIDC trusted publishing，无长期 token）；版本号必须与 `cli/npm/package.json` 一致，
  已发布版本绝不重建。
