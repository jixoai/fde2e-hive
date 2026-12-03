# Tasks: feat-hive-password-reset-ui

## 1. 页面与接线

- [x] 1.1 hooks：passwordEmailStart / passwordEmailVerify
- [x] 1.2 `/forgot-password` 两步表单（邮箱 → 验证码+新密码）
- [x] 1.3 登录页“忘记密码”链接 + 路由注册
- [x] 1.4 反枚举文案、密码校验、错误/加载/成功态

## 2. 测试与验收

- [x] 2.1 页面测试：start/verify 载荷、校验、成功跳转、错误
- [x] 2.2 typecheck/lint/web tests/构建全绿
- [x] 2.3 生产部署与 390/亮暗截图
