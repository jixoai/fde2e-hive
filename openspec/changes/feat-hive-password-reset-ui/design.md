# Design: 找回密码 UI

## 流程

1. `/forgot-password` 第一步：邮箱输入；`POST /api/auth/password/email/start`。
2. 服务端始终 202；页面显示“如果该邮箱已绑定账号，验证码已发送”，进入第二步。
3. 第二步：6 位验证码、新密码、确认密码；`POST /api/auth/password/email/verify`。
4. 成功后 toast + `navigate("/login")`；服务端已吊销该账号全部旧会话与 API 令牌。
5. “返回登录”与“重新发送”入口；重发受服务端限流。

## UI

- 复用登录页品牌壳（BrandMark + 左侧品牌语），窄屏折叠；官方 Card/Field/Input/Button/Alert。
- 五态：请求中 spinner、发送成功提示、校验错误内联、服务端错误 Alert、成功跳转。
- 密码可见性切换；`autoComplete=new-password`；验证码 `inputMode=numeric`。

## 安全

- 不在前端判断邮箱是否存在；统一成功文案。
- 不在 URL/localStorage 保存邮箱与验证码；仅组件内存。
- 错误只显示服务端人话，不拼接内部细节。
