# Tasks: fix-webmail-email-rendering

- [x] 1.1 读信 iframe：删除 `td, th` 强制边框/内边距规则（`message-body.tsx`）
- [x] 1.2 sanitizer：`style` 属性经白名单清洗后保留；`<style>` 块仍丢弃（`sanitize_style.go`）
- [x] 1.3 sanitizer：安全内联 SVG 子集（`sanitize_svg.go`）
- [x] 1.4 sanitizer：丢弃隐藏/1×1 远程跟踪像素，不计数（`sanitize.go`）
- [x] 1.5 Go 单测：样式白名单/恶意值、SVG 白名单/危险节点、跟踪像素计数、HTML 渲染回归
- [x] 1.6 Web 单测：iframe srcdoc 不含 `td, th` 边框规则、内联样式保留
- [x] 1.7 生产复验：elder2000 邮箱验证邮件正确渲染 logo/样式、无异常边框、无跟踪像素横幅
