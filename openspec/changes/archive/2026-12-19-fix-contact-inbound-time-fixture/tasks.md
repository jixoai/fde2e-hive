## 1. 规格与测试

- [x] 1.1 更新 `contact-hub` 规格，声明转发邮件保留原始收件时间。
- [x] 1.2 为 `TestInboundForwardsExternalMail` 的详情邮件夹具设置固定 `ReceivedAt`，运行 contact 包测试。
- [x] 1.3 在全新 PostgreSQL 测试库运行 server 全量测试及 OpenSpec strict validation，确认 Issue #11 实现相关测试保持通过。
