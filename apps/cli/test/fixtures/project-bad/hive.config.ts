/**
 * 非法 api 节用例：baseUrl 为数字——使用 api 的命令必须报错（含文件路径与字段）。
 */
export default {
  api: { baseUrl: 12345 },
};
