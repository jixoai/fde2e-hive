# ci-cache Specification

## Purpose

规定自托管持续集成对 Go 构建与模块缓存的持久复用边界，使重复运行避免不可靠的远程缓存传输，同时保留原有测试、六平台构建和发布完整性约束。

## Requirements

### Requirement: 自托管 Go 缓存必须本地持久化

CLI 与 release workflow 的自托管 Go job MUST 禁用 `actions/setup-go` 的远程缓存恢复与保存，并通过 `GOCACHE` 和 `GOMODCACHE` 使用位于 checkout 目录之外、按仓库与 runner 工作区隔离的原生 Go 缓存。每次运行 MUST 创建所需目录，供后续 Go 步骤复用。

#### Scenario: 后续运行复用已有本地缓存

- **WHEN** 同一仓库在同一自托管 runner 上再次执行 CLI 或 release workflow
- **THEN** Go 步骤使用同一持久缓存目录，checkout 清理不删除该目录，setup-go 不发起远程缓存传输

#### Scenario: 新 runner 首次执行

- **WHEN** runner 上尚无该仓库的 Go 缓存目录
- **THEN** workflow 创建目录，Go 正常填充缓存，执行所需检查或构建

### Requirement: 缓存优化不得削减验证与发布约束

缓存变更 MUST 保留 gofmt、go vet、command table drift、CLI parity、go test 与 OpenAPI drift 检查，保留 linux / darwin / windows 的 amd64 / arm64 六个交叉编译目标，且 MUST NOT 改动发布条件、版本门、冒烟、npm 预检或 OIDC 权限。

#### Scenario: CLI 与 release 使用本地缓存完成工作

- **WHEN** workflow 执行缓存优化后的版本
- **THEN** 现有检查与六个平台构建仍全部执行，release 的发布限制保持原样
