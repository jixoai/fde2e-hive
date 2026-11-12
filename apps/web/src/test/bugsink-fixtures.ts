// FDE2E Hive web —— 错误监控测试夹具（对齐 apps_bugsink.go 的 DTO 形状）
//
// 只放测试用的**真实形状**样例：字段与 BFF 一一对应（不是随手造的对象），
// 这样 DTO 变更时夹具会先失型，单测会替我们报警。
import type {
  BugsinkEventSummary,
  BugsinkHistoryItem,
  BugsinkIssue,
  BugsinkPage,
  BugsinkProject,
} from "@/lib/bugsink-api";

export function makeProject(overrides: Partial<BugsinkProject> = {}): BugsinkProject {
  return {
    id: 7,
    slug: "omni-web",
    name: "Omni Web",
    visibility: "private",
    digestedEventCount: 1234,
    storedEventCount: 1200,
    ...overrides,
  };
}

export function makeIssue(overrides: Partial<BugsinkIssue> = {}): BugsinkIssue {
  return {
    id: "8f14e45f-ea2c-4f3a-9bb6-1c1a5e7d0001",
    friendlyId: "OMNI-WEB-8",
    projectId: 7,
    digestOrder: 8,
    type: "TypeError",
    value: "Cannot read properties of undefined (reading 'session')",
    transaction: "GET /api/agent/session",
    digestedEventCount: 42,
    storedEventCount: 40,
    firstSeen: "2026-11-10T02:00:00Z",
    lastSeen: "2026-11-12T03:00:00Z",
    isResolved: false,
    isResolvedUnconditionally: false,
    isResolvedByNextRelease: false,
    isMuted: false,
    unmuteAfter: null,
    fixedAt: [],
    eventsAt: ["v1.4.0", "v1.5.0"],
    ...overrides,
  };
}

export function makeEvent(overrides: Partial<BugsinkEventSummary> = {}): BugsinkEventSummary {
  return {
    id: "evt-1",
    eventId: "9f2c41a8d07b",
    issueId: "8f14e45f-ea2c-4f3a-9bb6-1c1a5e7d0001",
    projectId: 7,
    grouping: 1,
    timestamp: "2026-11-12T03:00:00Z",
    ingestedAt: "2026-11-12T03:00:01Z",
    digestedAt: "2026-11-12T03:00:02Z",
    digestOrder: 42,
    ...overrides,
  };
}

export function makeHistory(overrides: Partial<BugsinkHistoryItem> = {}): BugsinkHistoryItem {
  return {
    id: 1,
    kind: "created",
    timestamp: "2026-11-10T02:00:00Z",
    comment: "",
    userDisplayName: null,
    triggeringEvent: null,
    metadata: {},
    ...overrides,
  };
}

export function pageOf<T>(
  items: T[],
  { nextCursor = "", hasMore = false }: { nextCursor?: string; hasMore?: boolean } = {},
): BugsinkPage<T> {
  return { items, nextCursor, hasMore };
}

/** 能力集 → /api/auth/me 响应（复用 list-harness 的 makeMe 形状）。 */
export function capabilitiesOf(...capabilities: string[]): Array<{
  capability: string;
  source: string;
  expiresAt: null;
}> {
  return capabilities.map((capability) => ({ capability, source: "direct", expiresAt: null }));
}
