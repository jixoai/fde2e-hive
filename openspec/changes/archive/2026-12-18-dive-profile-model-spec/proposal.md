# dive-profile-model-spec

## Why

Hive Web `/apps/dive` 配置档弹窗把 `provider`、`decider`、`live_provider`、`stt`、`grounder`
误当成供应商标识（仅允许小写字母数字 `._-`）校验，导致用户无法保存 Freefall 合法的
`vendor:model` 规格（例如 `deepseek:deepseek-v4.1-flash`、`openrouter:anthropic/claude-haiku-5.5`）。

## What Changes

- 区分配置档模型/服务规格与 `base_urls`/`api_keys` 的供应商标识校验规则。
- 模型字段接受 `vendor:model` 与 `local`/`whisper-local` 等规格（字母数字及 `._:/@+~-`，最长 200）。
- 同步弹窗 placeholder 与可读错误文案，并补前端单测覆盖完整模型规格与仍拒绝非法字符。
