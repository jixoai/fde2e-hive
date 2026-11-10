#!/usr/bin/env node
// FDE2E Hive web —— 语义色对比度实算（可复跑的色板审计）
//
// 单一事实源：`apps/web/src/glass.css`（亮色 `@theme static` + 暗色 `.dark` 翻面）。
// 计算链：OKLCH → OKLab → linear sRGB → 编码 sRGB（γ）→ 半透明色在**非线性 sRGB**
// 上做 alpha 合成（与浏览器合成一致）→ 相对亮度（WCAG 2.x）→ 对比度。
//
// 断言矩阵（5 tone × 2 主题 × 4 用途 = 40 项）：
//   - 正文/图标：`--color-<tone>`（neutral 无基色，用 `--color-neutral-soft-foreground`）
//     对卡面 ≥ 4.5:1；
//   - 软底文字：`--color-<tone>-soft-foreground` 对「`--color-<tone>-soft` 合成于卡面」
//     的软底 ≥ 4.5:1；
//   - 描边（卡面）：`--color-<tone>-line` 对卡面 ≥ 3:1；
//   - 描边（软底）：`--color-<tone>-line` 对软底 ≥ 3:1。
// `-50..-900` 阶位一并解析并进入 `--json` 清单（它们是图标/底色/渐变素材，无固定
// 文字角色，不做文字/描边门槛断言——避免把「浅底阶位」误判成文字色）。
//
// 用法：
//   node tools/audit/contrast-check.mjs          # 表格 + 退出码
//   node tools/audit/contrast-check.mjs --json   # 纯 JSON（报告引用）
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const GLASS_CSS = resolve(ROOT, "apps/web/src/glass.css");

/** 审计底（glass.css 头注声明的卡面等价色）。 */
const CARD = { light: "#eff1f5", dark: "#1d1d1d" };
const TONES = ["success", "warning", "danger", "info", "neutral"];
const TEXT_MIN = 4.5;
const BORDER_MIN = 3;

const TOKEN_RE =
  /(--color-(?:success|warning|danger|info|neutral)(?:-\d{2,3}|-soft-foreground|-soft|-line)?)\s*:\s*([^;]+);/g;

function clamp01(value) {
  return Math.min(1, Math.max(0, value));
}

/** `.dark { ... }` 块的字符区间（大括号配平；本文件不含嵌套选择器）。 */
function darkRanges(css) {
  const ranges = [];
  const re = /\.dark\s*\{/g;
  let match;
  while ((match = re.exec(css))) {
    const open = css.indexOf("{", match.index);
    let depth = 0;
    let index = open;
    for (; index < css.length; index += 1) {
      if (css[index] === "{") depth += 1;
      else if (css[index] === "}") {
        depth -= 1;
        if (depth === 0) {
          index += 1;
          break;
        }
      }
    }
    ranges.push([open, index]);
  }
  return ranges;
}

/** glass.css → { light: Map, dark: Map }（令牌名 → 原始值）。 */
export function parseGlass(css) {
  const ranges = darkRanges(css);
  const light = new Map();
  const dark = new Map();
  for (const match of css.matchAll(TOKEN_RE)) {
    const inDark = ranges.some(([start, end]) => match.index >= start && match.index < end);
    (inDark ? dark : light).set(match[1], match[2].trim());
  }
  return { light, dark };
}

/** `oklch(L C H [/ A])` → { L, C, H, alpha }（L/alpha 支持百分比）。 */
export function parseOklch(value) {
  const match = /^oklch\(\s*([^)]+)\)$/i.exec(value.trim());
  if (!match) return null;
  const [main, alphaPart] = match[1].split("/");
  const comps = main.trim().split(/\s+/);
  if (comps.length < 3) return null;
  const parseNumber = (raw) => (raw.endsWith("%") ? Number.parseFloat(raw) / 100 : Number.parseFloat(raw));
  const L = parseNumber(comps[0]);
  const C = Number.parseFloat(comps[1]);
  const H = Number.parseFloat(comps[2]);
  const alpha = alphaPart === undefined ? 1 : parseNumber(alphaPart.trim());
  if (![L, C, H, alpha].every(Number.isFinite)) return null;
  return { L, C, H, alpha };
}

/** 编码 sRGB 色（0..1）与 alpha。 */
export function oklchToSrgb({ L, C, H, alpha }) {
  const h = (H * Math.PI) / 180;
  const a = C * Math.cos(h);
  const b = C * Math.sin(h);
  const l_ = L + 0.3963377774 * a + 0.2158037573 * b;
  const m_ = L - 0.1055613458 * a - 0.0638541728 * b;
  const s_ = L - 0.0894841775 * a - 1.291485548 * b;
  const l = l_ ** 3;
  const m = m_ ** 3;
  const s = s_ ** 3;
  const linear = {
    r: 4.0767416621 * l - 3.3077115913 * m + 0.2309699292 * s,
    g: -1.2684380046 * l + 2.6097574011 * m - 0.3413193965 * s,
    b: -0.0041960863 * l - 0.7034186147 * m + 1.707614701 * s,
  };
  // linear → 编码 sRGB（γ 2.4 分段），并夹到 [0,1]（浏览器渲染时的色域裁剪）。
  const encode = (value) => {
    const encoded = value <= 0.0031308 ? 12.92 * value : 1.055 * value ** (1 / 2.4) - 0.055;
    return clamp01(encoded);
  };
  return { r: encode(linear.r), g: encode(linear.g), b: encode(linear.b), alpha };
}

/** HEX（#rgb / #rrggbb）→ 编码 sRGB 色。 */
export function hexToSrgb(hex) {
  const raw = hex.trim().replace(/^#/, "");
  const full = raw.length === 3 ? raw.split("").map((c) => c + c).join("") : raw;
  if (!/^[0-9a-f]{6}$/i.test(full)) throw new Error(`无法解析颜色：${hex}`);
  return {
    r: Number.parseInt(full.slice(0, 2), 16) / 255,
    g: Number.parseInt(full.slice(2, 4), 16) / 255,
    b: Number.parseInt(full.slice(4, 6), 16) / 255,
    alpha: 1,
  };
}

/** 在非线性编码 sRGB 上合成（与浏览器绘制顺序一致）。 */
export function composite(fg, bg) {
  return {
    r: fg.alpha * fg.r + (1 - fg.alpha) * bg.r,
    g: fg.alpha * fg.g + (1 - fg.alpha) * bg.g,
    b: fg.alpha * fg.b + (1 - fg.alpha) * bg.b,
    alpha: 1,
  };
}

function srgbToLinear(channel) {
  return channel <= 0.04045 ? channel / 12.92 : ((channel + 0.055) / 1.055) ** 2.4;
}

/** WCAG 相对亮度。 */
export function relativeLuminance({ r, g, b }) {
  return 0.2126 * srgbToLinear(r) + 0.7152 * srgbToLinear(g) + 0.0722 * srgbToLinear(b);
}

/** WCAG 对比度（1..21）。 */
export function contrastRatio(fg, bg) {
  const a = relativeLuminance(fg);
  const b = relativeLuminance(bg);
  const [hi, lo] = a >= b ? [a, b] : [b, a];
  return (hi + 0.05) / (lo + 0.05);
}

export function hexOf({ r, g, b }) {
  const toHex = (channel) => Math.round(clamp01(channel) * 255).toString(16).padStart(2, "0");
  return `#${toHex(r)}${toHex(g)}${toHex(b)}`;
}

/** 令牌值 → 编码 sRGB（非 oklch 值直接报错，避免静默跳过）。 */
function resolveColor(name, value) {
  const oklch = parseOklch(value);
  if (!oklch) throw new Error(`令牌 ${name} 的值不是可解析的 oklch()：${value}`);
  return oklchToSrgb(oklch);
}

function requirement(name, tokens) {
  const value = tokens.get(name);
  if (!value) throw new Error(`缺失令牌 ${name}（glass.css 解析不到）`);
  return value;
}

/** 断言矩阵：40 项（5 tone × 2 主题 × 4 用途）。 */
export function buildAssertions(parsed) {
  const rows = [];
  for (const theme of ["light", "dark"]) {
    const tokens = parsed[theme];
    const cardHex = CARD[theme];
    const card = hexToSrgb(cardHex);
    for (const tone of TONES) {
      // 正文/图标：neutral 没有 `--color-neutral`，以唯一中性文字令牌承担该角色。
      const textName = tone === "neutral" ? "neutral-soft-foreground" : tone;
      const textValue = requirement(`--color-${textName}`, tokens);
      const textColor = resolveColor(`--color-${textName}`, textValue);
      rows.push(
        row({
          theme,
          tone,
          usage: "正文/图标 @ 卡面",
          token: `--color-${textName}`,
          value: textValue,
          base: `${cardHex}（${theme} 卡面）`,
          ratio: contrastRatio(textColor, card),
          threshold: TEXT_MIN,
        }),
      );

      // 软底＝`<tone>-soft` 合成在卡面上；软底文字用 `<tone>-soft-foreground`。
      const softValue = requirement(`--color-${tone}-soft`, tokens);
      const softBg = composite(resolveColor(`--color-${tone}-soft`, softValue), card);
      const softFgValue = requirement(`--color-${tone}-soft-foreground`, tokens);
      const softFg = resolveColor(`--color-${tone}-soft-foreground`, softFgValue);
      rows.push(
        row({
          theme,
          tone,
          usage: "软底文字 @ 软底",
          token: `--color-${tone}-soft-foreground`,
          value: softFgValue,
          base: `${hexOf(softBg)}（${theme} 软底）`,
          ratio: contrastRatio(softFg, softBg),
          threshold: TEXT_MIN,
        }),
      );

      // 描边：对卡面与软底均需 ≥3:1（非文本门槛）。
      const lineValue = requirement(`--color-${tone}-line`, tokens);
      const line = resolveColor(`--color-${tone}-line`, lineValue);
      rows.push(
        row({
          theme,
          tone,
          usage: "描边 @ 卡面",
          token: `--color-${tone}-line`,
          value: lineValue,
          base: `${cardHex}（${theme} 卡面）`,
          ratio: contrastRatio(line, card),
          threshold: BORDER_MIN,
        }),
      );
      rows.push(
        row({
          theme,
          tone,
          usage: "描边 @ 软底",
          token: `--color-${tone}-line`,
          value: lineValue,
          base: `${hexOf(softBg)}（${theme} 软底）`,
          ratio: contrastRatio(line, softBg),
          threshold: BORDER_MIN,
        }),
      );
    }
  }
  return rows;
}

function row({ theme, tone, usage, token, value, base, ratio, threshold }) {
  return {
    theme,
    tone,
    usage,
    token,
    value,
    base,
    ratio: Math.round(ratio * 100) / 100,
    threshold,
    pass: ratio >= threshold,
  };
}

/** 终端显示宽度（CJK 全角按 2 列计）。 */
function displayWidth(text) {
  let width = 0;
  for (const char of String(text)) {
    width += /[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe4f\uff00-\uff60\uffe0-\uffe6]/.test(char)
      ? 2
      : 1;
  }
  return width;
}

function pad(text, width) {
  return String(text) + " ".repeat(Math.max(0, width - displayWidth(text)));
}

function printTable(rows) {
  const headers = ["tone", "用途", "取值", "底", "实算", "门槛", "结果"];
  const cells = rows.map((item) => [
    `${item.theme}/${item.tone}`,
    item.usage,
    `--color-… ${item.value}`,
    item.base,
    item.ratio.toFixed(2),
    item.threshold.toFixed(1),
    item.pass ? "PASS" : "FAIL",
  ]);
  const widths = headers.map((header, index) =>
    Math.max(displayWidth(header), ...cells.map((line) => displayWidth(line[index]))),
  );
  const format = (line) => line.map((cell, index) => pad(cell, widths[index])).join("  ");
  console.log(format(headers));
  console.log(format(widths.map((width) => "─".repeat(width))));
  for (const line of cells) console.log(format(line));
}

function main() {
  const jsonMode = process.argv.includes("--json");
  const css = readFileSync(GLASS_CSS, "utf8");
  const parsed = parseGlass(css);
  const rows = buildAssertions(parsed);
  const failures = rows.filter((item) => !item.pass);
  const passed = rows.length - failures.length;

  if (jsonMode) {
    const output = {
      source: "apps/web/src/glass.css",
      standards: { text: TEXT_MIN, border: BORDER_MIN },
      bases: { lightCard: CARD.light, darkCard: CARD.dark, soft: "tone-soft 合成于对应卡面" },
      counts: { total: rows.length, passed, failed: failures.length },
      rows,
      tokens: {
        light: Object.fromEntries(parsed.light),
        dark: Object.fromEntries(parsed.dark),
      },
    };
    console.log(JSON.stringify(output, null, 2));
    process.exitCode = failures.length === 0 ? 0 : 1;
    return;
  }

  console.log("FDE2E Hive 语义色对比度实算（源：apps/web/src/glass.css）");
  console.log(
    `底：亮色卡面 ${CARD.light} / 暗色卡面 ${CARD.dark} / 软底＝tone-soft 合成于对应卡面；` +
      `门槛：文字 ≥${TEXT_MIN}:1，描边 ≥${BORDER_MIN}:1\n`,
  );
  printTable(rows);
  console.log("");
  if (failures.length === 0) {
    console.log(`${rows.length} 项断言全部 PASS`);
    return;
  }
  console.log(`${failures.length} 项未达标（待修，不改色板）：`);
  for (const item of failures) {
    console.log(
      `  - ${item.theme}/${item.tone} ${item.usage}：${item.token}=${item.value} 对 ${item.base} 实算 ${item.ratio.toFixed(2)}:1（门槛 ${item.threshold}:1）`,
    );
  }
  console.log(`\n${passed}/${rows.length} PASS，${failures.length} FAIL`);
  process.exitCode = 1;
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  main();
}
