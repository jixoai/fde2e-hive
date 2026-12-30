import { describe, expect, it } from "vitest";

import {
  buildUsageSeriesWindow,
  usagePointsFromSeries,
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
});
