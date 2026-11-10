# vendored Solid Glass 出处（FDE2E Hive web）

| 文件 | 说明 | sha256 |
| --- | --- | --- |
| `solid-glass.css` | 上游主题唯一源文件的**字节级快照**（55827B） | `c3c9e4e739f2b3f991d2412c07970f53df4a54f9d416ec3e8e1c0d5261e84bc3` |
| `LICENSE.solid-glass` | 上游 MIT LICENSE 原文 | `eb9d03950a82b3fa15b16bd05163f6691843be957e69ce8eb6f062913848be87` |

- 上游：https://github.com/deeplethe/solid-glass
- 上游快照 commit：`6e8903e494a15491ceda38afafea5056c95a74d44`（main，2026-10-22 拉取）
- **取数路径**：从兄弟仓洁净上游副本逐字节拷贝（非改写）——
  `fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css`
  （BU @ `877ae81`，2026-11-09 取）。选 BU 而不是 omni 的 `src/solid-glass.css`：
  omni 版 = vendor + 13 行本仓扩展（tooltip warning 变体），不是洁净上游原件。
- 约束（上游头注释口径）：import 于 Tailwind 与 shadcn/tailwind.css **之后**，**取代**
  `shadcn init` 写入的 `:root/.dark` 色彩变量；暗色为设计原态（`dark` class）。
- 本仓改动纪律：`solid-glass.css` **不得手改**（字节级快照，漂移即重新 vendor）；
  一切本仓适配（CJK 字体栈、品牌 teal 阶、语义族、层叠阶、性能收窄）写在
  `apps/web/src/glass.css`（独立适配层），vendor 目录零手改。

## 未收编 `solid-glass-radix-bridge.css` 的理由

BU 旁挂的 `solid-glass-radix-bridge.css` 是 **radix** 专用桥（把 radix 的
`data-state=checked|unchecked|active` 词汇映射到 Solid Glass 自己的
`[data-checked]` / `[data-active]`）。FDE2E Hive 的 UI 底座是 **Base UI**
（`@base-ui/react`），其控件**原生输出** Solid Glass 的词汇（`checkbox`/`switch`
输出 `data-checked`/`data-unchecked`，`tabs` 输出 `data-active`——见
`apps/web/src/components/ui/{checkbox,switch,tabs}.tsx`），无需词汇桥。收编它只会
引入死规则。上游升级时若 BU 桥有实质变更，此处再评估。

复核命令：

```sh
shasum -a 256 apps/web/vendor/solid-glass.css
# 期望 c3c9e4e739f2b3f991d2412c07970f53df4a54f9d416ec3e8e1c0d5261e84bc3（与上游快照同）
diff apps/web/vendor/solid-glass.css \
     ../fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css
# 期望空
```
