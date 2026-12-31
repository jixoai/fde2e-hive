import { describe, expect, it } from "vitest";

import {
  buildUsageSeriesWindow,
  usagePointsFromSeries,
  usageSeriesWindowFromEndpoints,
  utcDayKey,
  utcDayStartMs,
} from "@/components/blocks/stat-card-chart";

describe("buildUsageSeriesWindow", () => {
  it("series 缺失（后端无时序）→ undefined（不渲染统计卡）", () => {
    expect(buildUsageSeriesWindow(undefined, 7)).toBeUndefined();
  });

  it("把省略的空桶补成 0 高度的连续 UTC 7 日窗口，数据桶保留原值", () => {
    const now = new Date("2026-12-30T03:00:00Z");
    const points = buildUsageSeriesWindow(
      [
        { day: "2026-12-24", total: 10, sent: 0, delivered: 9, failed: 1, deliveryFailed: 0, segments: 11 },
        { day: "2026-12-30", total: 36, sent: 0, delivered: 35, failed: 0, deliveryFailed: 1, segments: 37 },
      ],
      7,
      now,
    );
    expect(points).toHaveLength(7);
    expect(points!.map((p) => p.day)).toEqual([
      "2026-12-24",
      "2026-12-25",
      "2026-12-26",
      "2026-12-27",
      "2026-12-28",
      "2026-12-29",
      "2026-12-30",
    ]);
    expect(points![0]).toMatchObject({ total: 10, delivered: 9, failed: 1, segments: 11, label: "12-24" });
    expect(points![1]).toMatchObject({ total: 0, delivered: 0, failed: 0, segments: 0 });
    // failed 桶包含 deliveryFailed
    expect(points![6]).toMatchObject({ total: 36, delivered: 35, failed: 1, segments: 37 });
  });

  it("窗口边界按 UTC 日对齐（不依赖本地时区）", () => {
    const now = new Date("2026-12-30T23:59:00Z");
    expect(utcDayKey(new Date(utcDayStartMs(now)))).toBe("2026-12-30");
    const points = buildUsageSeriesWindow([], 7, now)!;
    expect(points[0].day).toBe("2026-12-24");
    expect(points[6].day).toBe("2026-12-30");
    expect(points.every((p) => p.total === 0)).toBe(true);
  });

  it("usagePointsFromSeries 只渲染后端返回的桶（不补零伪造点），并把 failed+deliveryFailed 合并", () => {
    const points = usagePointsFromSeries([
      { day: "2026-12-20", total: 3, sent: 0, delivered: 2, failed: 0, deliveryFailed: 1, segments: 4 },
    ]);
    expect(points).toEqual([
      { day: "2026-12-20", label: "12-20", total: 3, delivered: 2, failed: 1, segments: 4 },
    ]);
  });

  it("usageSeriesWindowFromEndpoints 在最小~最大日期之间补零（坐标轴不跳过空日）", () => {
    const points = usageSeriesWindowFromEndpoints([
      { day: "2026-12-24", total: 2, sent: 0, delivered: 2, failed: 0, deliveryFailed: 0, segments: 2 },
      { day: "2026-12-27", total: 3, sent: 0, delivered: 2, failed: 0, deliveryFailed: 1, segments: 4 },
    ]);
    expect(points.map((p) => p.day)).toEqual([
      "2026-12-24",
      "2026-12-25",
      "2026-12-26",
      "2026-12-27",
    ]);
    expect(points[1]).toMatchObject({ total: 0, delivered: 0, failed: 0, segments: 0 });
    expect(points[3]).toMatchObject({ total: 3, delivered: 2, failed: 1, segments: 4 });
    expect(usageSeriesWindowFromEndpoints([])).toEqual([]);
  });

  it("窗口终点显式传入时跨日不漂移（同一 end 得到同一窗口）", () => {
    const end = new Date("2026-12-30T23:59:00Z");
    const a = buildUsageSeriesWindow([], 7, end)!;
    const b = buildUsageSeriesWindow([], 7, end)!;
    expect(a.map((p) => p.day)).toEqual(b.map((p) => p.day));
    expect(a[0].day).toBe("2026-12-24");
    expect(a[6].day).toBe("2026-12-30");
  });

  it("usageSeriesWindowFromEndpoints 超过 maxDays 时从末端锚定，保留最新日期", () => {
    const points = usageSeriesWindowFromEndpoints(
      [
        { day: "2024-01-01", total: 1, sent: 0, delivered: 1, failed: 0, deliveryFailed: 0, segments: 1 },
        { day: "2026-12-30", total: 9, sent: 0, delivered: 9, failed: 0, deliveryFailed: 0, segments: 9 },
      ],
      400,
    );
    expect(points).toHaveLength(400);
    expect(points[points.length - 1].day).toBe("2026-12-30");
    expect(points[points.length - 1].total).toBe(9);
    // 首日是末端往前 399 天，不是 2024-01-01
    expect(points[0].day).not.toBe("2024-01-01");
  });
});

// —— 通用化（feat-hive-stats-rollout）：StatSeriesSpec / buildStatWindow / StatSeriesTable ——

import { render, screen } from "@testing-library/react";
import {
  USAGE_SPEC,
  buildStatWindow,
  type StatSeriesSpec,
  StatSeriesTable,
} from "@/components/blocks/stat-card-chart";

const SINGLE_SERIES_SPEC: StatSeriesSpec = {
  series: [{ key: "created", label: "新增", color: "var(--color-brand-600)" }],
  columns: [
    { key: "created", label: "新增" },
    { key: "extra", label: "可选" },
  ],
};

describe("buildStatWindow（通用窗口）", () => {
  it("series 缺失 → undefined（不渲染统计卡）", () => {
    expect(
      buildStatWindow<{ day: string; created: number }>(
        undefined, 7, new Date(), { total: 0, created: 0 }, (b) => ({ total: b.created, created: b.created }),
      ),
    ).toBeUndefined();
  });

  it("空 series → 7 个 0 高度点（坐标轴完整、不伪造数据）", () => {
    const points = buildStatWindow(
      [],
      7,
      new Date("2026-12-30T03:00:00Z"),
      { total: 0, created: 0 },
      (b: { day: string; created: number }) => ({ total: b.created, created: b.created }),
    )!;
    expect(points).toHaveLength(7);
    expect(points[0].day).toBe("2026-12-24");
    expect(points[6].day).toBe("2026-12-30");
    expect(points.every((p) => p.total === 0 && p.created === 0)).toBe(true);
  });

  it("窗口外的桶被丢弃、窗口内的保留原值（mapBucket 字段原样挂到点对象）", () => {
    const points = buildStatWindow(
      [
        { day: "2026-12-01", created: 99 }, // 窗口外
        { day: "2026-12-29", created: 4 },
      ],
      7,
      new Date("2026-12-30T03:00:00Z"),
      { total: 0, created: 0 },
      (b) => ({ total: b.created, created: b.created }),
    )!;
    expect(points).toHaveLength(7);
    expect(points.filter((p) => p.total === 99)).toHaveLength(0);
    const hit = points.find((p) => p.day === "2026-12-29")!;
    expect(hit).toMatchObject({ total: 4, created: 4, label: "12-29" });
  });

  it("单序列 spec：按天表只有日期列 + 该序列列，缺字段回 0", () => {
    const points = buildStatWindow(
      [{ day: "2026-12-30", created: 2 }],
      1,
      new Date("2026-12-30T03:00:00Z"),
      { total: 0, created: 0 },
      (b) => ({ total: b.created, created: b.created }),
    )!;
    render(<StatSeriesTable points={points} spec={SINGLE_SERIES_SPEC} />);
    const table = screen.getByRole("table", { name: "按天明细" });
    const headers = Array.from(table.querySelectorAll("th")).map((th) => th.textContent);
    expect(headers).toEqual(["日期", "新增", "可选"]);
    const cells = Array.from(table.querySelectorAll("tbody td")).map((td) => td.textContent);
    // extra 字段不在点对象上 → 0（pointValue 缺字段回 0）
    expect(cells).toEqual(["2026-12-30", "2", "0"]);
  });

  it("USAGE_SPEC 保持 SMS 样板默认定义（送达/失败堆叠 + 发送/已送达/失败/分段）", () => {
    expect(USAGE_SPEC.series.map((s) => [s.key, s.color])).toEqual([
      ["delivered", "var(--color-success)"],
      ["failed", "var(--color-danger)"],
    ]);
    expect(USAGE_SPEC.columns.map((c) => c.key)).toEqual([
      "total",
      "delivered",
      "failed",
      "segments",
    ]);
  });
});
