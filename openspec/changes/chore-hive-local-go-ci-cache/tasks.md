# chore-hive-local-go-ci-cache — Tasks

## 0. 规格与基线

- [x] 0.1 建立 proposal / tasks / specs 增量，明确本地缓存与现有检查保留要求。
- [x] 0.2 受影响文件仅两份 workflow；基线 actionlint 无告警。耗时基线见 proposal 的 GitHub run。

## 1. 本地缓存

- [x] 1.1 CLI 三个 job 与 release job 设置 checkout 外、按仓库隔离的 Go 原生缓存，并关闭 setup-go 远程缓存。
- [x] 1.2 验证 actionlint、shell 执行与缓存路径语义；确认原有检查和六平台矩阵不变。
- [ ] 1.3 在 GitHub 验证 CLI 各 job，并比较 setup-go 与总耗时；release 仅构建验证由整合阶段执行。

## 审查门禁（整合阶段执行）

- [ ] **A 安全红队**（独立子代理）：检查路径隔离、shell 引用与发布权限无扩大。
  - 证据：待整合阶段附审查记录。
- [ ] **B 功能与链路红队**（独立子代理）：检查全部原有门禁与六个平台保留，结合 GitHub run 验证缓存配置生效。
  - 证据：待整合阶段附审查记录与 GitHub run。
- [ ] **C 视觉与设备红队**（独立子代理）：确认仅 CI 配置变更，无 UI 或设备呈现影响。
  - 证据：待整合阶段附差异范围审查记录；界面截图不适用。
- [ ] **P0/P1 清零**；P2 已注明去向，缺陷分级表已回填。

## 验收

- [x] 本地校验命令、退出码与关键结果记录齐全。
- [ ] GitHub 实跑证据齐全，规格已按最终实现回写并归档。

## 本地验证（2026-12-03）

- `actionlint -color .github/workflows/cli.yml .github/workflows/release.yml`：修改前后均退出 0，无告警。
- `git diff --check`：退出 0。
- `openspec validate chore-hive-local-go-ci-cache --strict`：退出 0，change valid。
- 用 Ruby YAML 解码前后 workflow，排除本次缓存字段与初始化步骤后做结构相等断言：退出 0，所有非缓存行为一致；六个平台集合一致。
- 从 YAML 提取全部四处初始化脚本，经 `bash -n` 与 `bash --noprofile --norc -e -o pipefail -c` 执行：退出 0。临时 runner 路径包含空格；`go env GOCACHE GOMODCACHE` 与导出值一致；目录在 checkout 外；重复执行保留缓存标记；切换仓库或 runner 后路径互不相同。验证后已回收临时目录。
- 本次仅改 CI 配置，未运行全量产品测试；真实缓存命中与耗时尚待 GitHub 实跑，未作通过声明。
