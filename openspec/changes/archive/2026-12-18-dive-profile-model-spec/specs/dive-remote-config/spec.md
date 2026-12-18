## ADDED Requirements

### Requirement: 配置档模型字段接受完整模型规格

Hive Web `/apps/dive` 配置档表单 SHALL 允许 `provider`、`decider`、`live_provider`、`stt`、
`grounder` 使用 `vendor:model` 完整规格（例如 `deepseek:deepseek-v4.1-flash`）以及
`local` / `whisper-local` 等单段值；MUST NOT 对这些字段套用供应商标识正则。
`base_urls` 与 `api_keys` 的键仍 SHALL 保持供应商标识校验（小写字母数字 `._-`）。

#### Scenario: 保存 vendor:model 配置
- GIVEN 用户在新建配置档弹窗填写 `provider=deepseek:deepseek-v4.1-flash`、`decider=local`
- WHEN 提交表单
- THEN 前端校验通过并 POST/PUT 原样发送模型规格；不出现“供应商标识格式不合法”错误

#### Scenario: 仍拒绝非法字符
- GIVEN 用户在模型字段填写空白或控制字符
- WHEN 提交表单
- THEN 前端显示模型格式错误并阻止提交
