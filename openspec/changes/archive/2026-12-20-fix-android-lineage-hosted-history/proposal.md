## Why

Review 发现 Android lineage 轮换的安装代码仍要求历史密钥属当前 provider、未过期，并调用不允许过期证书的本地验证函数；因此已声明支持的同组加密托管历史 key 或已过期历史证书在真实 lineage 轮换时仍会失败。

## What Changes

- lineage 历史项匹配使用与其他密钥校验一致的可用性判断：当前 provider 本地持有，或同账号同组 `hive_encrypted` 托管。
- 历史项允许已过期证书，但仍要求唯一登记的 Android key、未撤销、指纹/分组/类型一致，并通过允许历史过期的本地证书与 Hive 元数据校验。
- 新的轮换目标 key 仍按未过期规则校验。
- 新增真实 `hive service key rotate --lineage` 回归测试，覆盖过期托管历史证书与托管的新目标 key。

## Capabilities

### Modified Capabilities

- `private-device-services`：lineage 轮换接受同组托管及已过期的历史 key，活动目标 key 仍须有效。

## Impact

仅影响 `cli/internal/cmd/private_service_keys.go` 及其测试；API 与存储不变。
