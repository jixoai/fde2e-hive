## ADDED Requirements

### Requirement: lineage 轮换历史项接受托管与过期 key

Android lineage 轮换安装历史 key ID 时，历史项 MUST 接受当前 provider 持有或同账号同组有效 `hive_encrypted` 托管的 Android key，且 MUST 允许已过期历史证书；仍 MUST 校验唯一登记、未撤销、指纹、分组、类型与本地证书链。新的轮换目标 key MUST 保持未过期校验。

#### Scenario: 过期托管历史根参与 lineage 轮换

- **GIVEN** Android 服务当前绑定有效密钥，lineage 文件包含同组托管且已过期的历史根证书，新目标 key 为同组有效托管密钥
- **WHEN** 提供端执行 `hive service key rotate <service> <key> --lineage <file>`
- **THEN** CLI 通过本地证书与 Hive 元数据校验并提交包含完整历史 key ID 的轮换请求
