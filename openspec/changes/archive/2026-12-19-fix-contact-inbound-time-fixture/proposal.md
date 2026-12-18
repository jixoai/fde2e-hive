## Why

PR #12 的 server CI 在两次运行中都由同一个 contact 邮件转发测试失败。测试摘要包含固定的原始收件时间，但详情夹具遗漏该时间，生产代码因此使用 `time.Now()`，导致断言依赖运行日期。

## What Changes

- 为外部来信详情测试夹具设置与邮件摘要一致的固定 `ReceivedAt`。
- 增加规格场景，明确转发副本保留邮件原始收件时间。

## Capabilities

### Modified Capabilities

- `contact-hub`：明确入站邮件转发必须保留原始收件时间。

## Impact

仅影响 `server/internal/contact/inbound_test.go` 的测试数据和 `contact-hub` 规格，不更改产品运行逻辑。
