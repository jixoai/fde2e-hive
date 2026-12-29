// FDE2E Hive web —— 浏览器外部跳转封装（独立模块便于测试替换）
//
// 跨域跳转（hive 未登录 → accounts 登录、accounts 登录后 sso_code 回跳 hive）只走这里；
// 单测 mock 本模块即可断言目标 URL，不依赖 jsdom 的 location 实现。
export function replaceExternal(url: string): void {
  window.location.replace(url);
}

export function assignExternal(url: string): void {
  window.location.assign(url);
}
