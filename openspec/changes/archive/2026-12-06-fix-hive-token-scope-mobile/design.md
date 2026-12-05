# Design: fix-hive-token-scope-mobile

## 现状

`CreateTokenDialog` 在窄屏把表单列与 `PermissionPicker(dialog)` 纵向堆叠。表单列
`shrink-0` 且不限高，标题/名称/过期/警示占满 88vh 对话框；`PermissionPicker` 的
`ScrollArea` 只有 `flex-1 min-h-0`，被压缩到 0 高度。桌面两栏下 picker 获得整高，正常。

## 方案

1. 窄屏表单列 `max-h-[40vh] overflow-y-auto`，桌面 `md:max-h-none md:overflow-visible`；
   名称与过期天数在窄屏并排（`max-md:grid-cols-2`），减少纵向占用。
2. `PermissionPicker(dialog)` 的列表继续 `flex-1 min-h-0`，由剩余高度决定；表单限高后
   列表自然获得约 50–60vh。若实测仍不足，给 ScrollArea 加 `min-h-[200px]` 作为下限。
3. 不改 `variant=page` 的 `h-110` 固定高度路径，避免影响能力目录页。

## 取舍

- 不在窄屏给 picker 固定高度：固定值会在矮屏（如 667px）把对话框撑出视口。
- 不让整个对话框外层滚动：会出现“页面滚动 + 列表滚动”双层滚动，且底部按钮可能被推走。
- 表单列内滚是唯一局部滚动；名称/过期并排进一步降低触发内滚的概率。

## 验证

- 390×844：列表视口 > 0（目标 ≥160px），可滚动勾选 mail:*，无横向溢出。
- 1440×900：两栏不变，列表视口 ≥260px。
