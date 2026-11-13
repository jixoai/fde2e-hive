// FDE2E Hive web —— 文本文件下载（frpc 配置等）
//
// 单一实现：创建成功与详情「连接配置」共用，避免各写一份 Blob/anchor 逻辑。
// 只在浏览器环境调用；对象 URL 用完立即回收，不留悬空句柄。
export function downloadTextFile(fileName: string, text: string): void {
  const blob = new Blob([text], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const anchor = document.createElement("a");
  anchor.href = url;
  anchor.download = fileName;
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  URL.revokeObjectURL(url);
}
