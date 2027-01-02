#!/usr/bin/env node
// 校验 design/hive-cloud/sms.html 的统计 fixture：按天明细逐日合计必须等于卡片/详情汇总
// （含分段），迷你图/详情柱与按天表逐日同源。退出码非 0 表示 fixture 不一致。
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const html = readFileSync(path.join(root, "design/hive-cloud/sms.html"), "utf8");

let failures = 0;
const fail = (msg) => {
  failures++;
  console.error("FAIL", msg);
};

// 1) 按天明细表：每行 4 个数字（发送/已送达/失败/分段），逐表求和
const tables = [...html.matchAll(/<div class="day-table"[^>]*>(.*?)<\/div>/gs)].map((m) => m[1]);
if (tables.length !== 4) fail(`expected 4 day tables, got ${tables.length}`);
const expected = [
  { total: 46, delivered: 44, failed: 2, segments: 48 },
  { total: 12, delivered: 11, failed: 1, segments: 14 },
  { total: 46, delivered: 44, failed: 2, segments: 48 },
  { total: 12, delivered: 11, failed: 1, segments: 14 },
];
tables.forEach((table, index) => {
  const nums = [...table.matchAll(/<span class="num">(\d+)<\/span>/g)].map((m) => Number(m[1]));
  if (nums.length % 4 !== 0 || nums.length === 0) {
    fail(`table ${index}: bad numeric cell count ${nums.length}`);
    return;
  }
  const sum = { total: 0, delivered: 0, failed: 0, segments: 0 };
  for (let i = 0; i < nums.length; i += 4) {
    sum.total += nums[i];
    sum.delivered += nums[i + 1];
    sum.failed += nums[i + 2];
    sum.segments += nums[i + 3];
  }
  const want = expected[index];
  for (const key of ["total", "delivered", "failed", "segments"]) {
    if (sum[key] !== want[key]) fail(`table ${index} ${key} sum=${sum[key]} want=${want[key]}`);
  }
});

// 2) 卡片（<span class="trace-stat-sub">）与详情（<div class="trace-stat-sub">）汇总：
//    卡片含「已送达率 X%」与 已送达/失败/分段（不写「共 N 条」）；详情含「共 N 条」。
// 卡片 sub 块：<span class="trace-stat-sub">…</span> 紧接迷你图 <svg class="trace-mini">。
const cardBlocks = [...html.matchAll(/<span class="trace-stat-sub">(.*?)<\/span>\s*<svg class="trace-mini"/gs)].map(
  (m) => m[1],
);
const detailBlocks = [...html.matchAll(/<div class="trace-stat-sub">(.*?)<\/div>/gs)].map((m) => m[1]);
if (cardBlocks.length !== 2) fail(`expected 2 card summary blocks, got ${cardBlocks.length}`);
if (detailBlocks.length !== 2) fail(`expected 2 detail summary blocks, got ${detailBlocks.length}`);
const num = (inner, re) => {
  const m = inner.match(re);
  return m ? Number(m[1]) : Number.NaN;
};
const detailExpected = [
  { total: 46, delivered: 44, failed: 2, segments: 48 },
  { total: 12, delivered: 11, failed: 1, segments: 14 },
];
const cardExpected = [
  { rate: "95.7%", delivered: 44, failed: 2, segments: 48 },
  { rate: "91.7%", delivered: 11, failed: 1, segments: 14 },
];
cardBlocks.forEach((inner, index) => {
  const want = cardExpected[index];
  if (!want) return;
  const rate = inner.match(/已送达率 <b>(\d+(?:\.\d+)?%)<\/b>/)?.[1];
  if (rate !== want.rate) fail(`card ${index} rate=${rate} want=${want.rate}`);
  if (num(inner, /已送达 <b[^>]*>(\d+)<\/b>/) !== want.delivered) fail(`card ${index} delivered mismatch`);
  if (num(inner, /失败 <b[^>]*>(\d+)<\/b>/) !== want.failed) fail(`card ${index} failed mismatch`);
  if (num(inner, /分段 <b>(\d+)<\/b>/) !== want.segments) fail(`card ${index} segments mismatch`);
  // 卡片已送达率必须与明细表汇总自洽：delivered / total（四舍五入 1 位，保留尾随 0）
  const detail = detailExpected[index];
  const computed = `${((detail.delivered / detail.total) * 100).toFixed(1)}%`;
  if (rate !== computed) fail(`card ${index} rate=${rate} != delivered/total ${computed}`);
});
detailBlocks.forEach((inner, index) => {
  const want = detailExpected[index];
  if (!want) return;
  if (num(inner, /共 <b>(\d+)<\/b> 条/) !== want.total) fail(`detail ${index} total mismatch`);
  if (num(inner, /已送达 <b[^>]*>(\d+)<\/b>/) !== want.delivered) fail(`detail ${index} delivered mismatch`);
  if (num(inner, /失败 <b[^>]*>(\d+)<\/b>/) !== want.failed) fail(`detail ${index} failed mismatch`);
  if (num(inner, /分段 <b>(\d+)<\/b>/) !== want.segments) fail(`detail ${index} segments mismatch`);
});

// 3) 迷你图：ops 7 根柱（12-24..12-30），每根柱 delivered+failed 高度与表值比例一致（同一 max=12）
const minis = [...html.matchAll(/<svg class="trace-mini"[^>]*>(.*?)<\/svg>/gs)].map((m) => m[1]);
if (minis.length !== 2) fail(`expected 2 mini svgs, got ${minis.length}`);
function miniColumns(svg) {
  const rects = [...svg.matchAll(/<rect class="(delivered|failed)" x="([\d.]+)" y="([\d.]+)" width="([\d.]+)" height="([\d.]+)"\/>/g)];
  const cols = new Map();
  for (const [, kind, x, _y, _w, h] of rects) {
    const key = Number(x);
    const c = cols.get(key) ?? { delivered: 0, failed: 0 };
    c[kind] += Number(h);
    cols.set(key, c);
  }
  return [...cols.entries()].sort((a, b) => a[0] - b[0]);
}
const opsCols = miniColumns(minis[0]);
const opsDays = [4, 6, 3, 3, 6, 12, 12];
if (opsCols.length !== 7) fail(`ops mini columns=${opsCols.length}, want 7`);
else {
  opsCols.forEach(([x, c], i) => {
    if (Number(x) !== 4 + 20 * i) fail(`ops mini col ${i} x=${x} want=${4 + 20 * i}`);
    const want = (opsDays[i] / 12) * 36;
    const got = c.delivered + c.failed;
    if (Math.abs(got - want) > 0.2) fail(`ops mini col ${i} height=${got.toFixed(1)} want=${want.toFixed(1)}`);
  });
}
// 营销迷你图：只有非零日产生矩形（空日不画柱），x 槽位映射 12-24+i*20 起点 4。
const mktCols = miniColumns(minis[1]);
const mktDays = [0, 2, 0, 1, 2, 4, 3];
const mktNonZero = mktDays
  .map((value, index) => ({ index, value }))
  .filter((item) => item.value > 0);
if (mktCols.length !== mktNonZero.length) {
  fail(`mkt mini columns=${mktCols.length}, want ${mktNonZero.length} (non-zero days only)`);
} else {
  mktCols.forEach(([x, c], k) => {
    const { index, value } = mktNonZero[k];
    const wantX = 4 + 20 * index;
    if (Number(x) !== wantX) fail(`mkt mini column ${k} x=${x} want=${wantX}`);
    const want = (value / 4) * 36;
    const got = c.delivered + c.failed;
    if (Math.abs(got - want) > 0.2) {
      fail(`mkt mini day ${index} height=${got.toFixed(1)} want=${want.toFixed(1)}`);
    }
  });
}

// 4) 详情柱：4 张 trace-chart（usage ops、usage mkt、detail ops、detail mkt），
// 每张 7 个 x 槽位，柱高（delivered+failed）按表值/maxv 比例一致。
{
  const charts = [...html.matchAll(/<svg class="trace-chart"[^>]*>(.*?)<\/svg>/gs)].map((m) => m[1]);
  if (charts.length !== 4) fail(`expected 4 trace charts, got ${charts.length}`);
  const chartDays = [
    [opsDays, 12],
    [mktDays, 4],
    [opsDays, 12],
    [mktDays, 4],
  ];
  charts.forEach((chart, ci) => {
    const rects = [...chart.matchAll(/<rect class="(delivered|failed)" x="([\d.]+)" y="([\d.]+)" width="([\d.]+)" height="([\d.]+)"\/>/g)];
    const cols = new Map();
    for (const [, kind, x, , , h] of rects) {
      const key = Number(x);
      const c = cols.get(key) ?? { delivered: 0, failed: 0 };
      c[kind] += Number(h);
      cols.set(key, c);
    }
    const order = [...cols.entries()].sort((a, b) => a[0] - b[0]);
    const [days, maxv] = chartDays[ci];
    // 详情图对 7 天全部输出 x 槽位（零值日输出 0 高矩形，占位不跳过日期）。
    if (order.length !== days.length) {
      fail(`chart ${ci} columns=${order.length} want ${days.length}`);
      return;
    }
    // plot height 170 (H=200 - pad_t 8 - pad_b 22)
    order.forEach(([, c], i) => {
      const want = (days[i] / maxv) * 170;
      const got = c.delivered + c.failed;
      if (Math.abs(got - want) > 0.3) {
        fail(`chart ${ci} day ${i} height=${got.toFixed(1)} want=${want.toFixed(1)}`);
      }
    });
  });
}

if (failures) {
  console.error(`\n${failures} fixture assertion(s) failed`);
  process.exit(1);
}
console.log("sms design fixtures OK (tables 4, summaries 4, minis 2 x 7 days)");
