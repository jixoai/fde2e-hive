# cli-pr-preview Specification

## Purpose

让测试者在不同设备上直接运行指定 PR 提交的 CLI，无需自行编译或等待正式发布。预览包随附目标提交的二进制并独立验收，不改变正式版本的按需下载和发布流程。

## Requirements

### Requirement: 只按授权请求构建指定 PR

工作流 MUST 仅接受有权限的成员在 PR 下单独评论 `/pkg-pr-new` 或从默认分支手动指定 PR 号，并锁定本仓库打开的 PR 当前 head 提交。运行 PR 代码的任务 MUST NOT 获取写权限、正式发布凭据或写入默认分支构建缓存。

#### Scenario: 目标不合法

- **WHEN** 请求来自普通 issue、无权限评论者或目标 PR 已关闭
- **THEN** 不发布预览

### Requirement: 安装结果对应 PR 提交

预览 MUST 支持 macOS、Linux 和 Windows 各 x64 与 arm64，直接运行对应提交的二进制，不使用正式下载缓存。工作流 MUST 在测试、打包和安装验证通过后才向 pkg.pr.new 发布，不修改正式发布流程。

#### Scenario: 试用未发布的功能

- **WHEN** 测试者运行预览包的 `hive version`
- **THEN** 回显目标提交，且不下载任何正式版本

### Requirement: 回报结果不误导测试者

报告任务 MUST 使用可信代码，验证成功地址，提供运行日志并复用自己的评论。

#### Scenario: 构建期间推送新提交

- **WHEN** 报告前 PR 已关闭或提交已变化
- **THEN** 不回写过时结果

#### Scenario: 构建失败

- **WHEN** 当前提交测试、打包或发布失败
- **THEN** 回报失败与日志，不提供安装命令
