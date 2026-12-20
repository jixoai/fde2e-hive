## ADDED Requirements

### Requirement: contact@ 来信转发必须保留原始收件时间

转发到订阅邮箱的来信副本 MUST 显示原邮件详情中的收件时间。测试夹具中的邮件摘要与详情 MUST 使用一致的固定时间，避免测试结果依赖实际运行日期。

#### Scenario: 转发副本显示原始收件时间

- **GIVEN** contact@ 收到一封详情包含收件时间的外部邮件
- **WHEN** Hive 将邮件转发给活跃订阅者
- **THEN** 转发正文显示详情中的原始收件时间，而非转发执行时间
