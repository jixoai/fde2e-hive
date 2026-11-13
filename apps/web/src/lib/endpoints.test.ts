// FDE2E Hive web —— 接入点纯逻辑单测（格式化/校验/向导状态机/配额）
import { describe, expect, it } from "vitest";

import type { Endpoint, EndpointsOptions } from "@/lib/api";
import { ApiError } from "@/lib/api";
import {
  bandwidthIssue,
  buildCreateInput,
  createBandwidthDefault,
  createBandwidthMax,
  ENDPOINT_STATUS_LABEL,
  endpointErrorInfo,
  endpointPublicAddress,
  endpointTargetText,
  expiresLabel,
  formatBandwidth,
  frpcFileName,
  headerNameIssue,
  headerValueIssue,
  headersFromRows,
  initialWizardDraft,
  kbpsToMbps,
  labelIssue,
  maxTurnKbps,
  mbpsToKbps,
  newHeaderRow,
  parseExpiryLocal,
  poolFromBandwidth,
  poolFromOptions,
  poolIdleKbps,
  previewFqdn,
  projectedElasticShare,
  protocolFromTarget,
  proxyTargetIssue,
  tunnelProtocols,
  weightIssue,
  bandwidthImpact,
  endpointBandwidthText,
  endpointClientText,
  endpointEffectiveKbps,
  tunnelTargetHostIssue,
  tunnelTargetPortIssue,
  WIZARD_STEP_COUNT,
  wizardStepIssues,
} from "@/lib/endpoints";

const OPTIONS: EndpointsOptions = {
  siteDomain: "site.fde2e.com",
  labelPattern: "^[a-z0-9][a-z0-9-]{1,30}$",
  maxLabelLength: 31,
  reservedLabels: ["www", "api"],
  modes: ["proxy", "tunnel"],
  protocols: ["http", "https", "tcp"],
  pathModes: ["prefix", "strip"],
  bandwidthModes: ["fixed", "elastic"],
  defaultBandwidthKbps: 4000,
  minBandwidthKbps: 1000,
  maxBandwidthKbps: 100000,
  defaultBandwidthWeight: 1,
  maxBandwidthWeight: 100,
  accountBandwidthKbps: 20000,
  turnBandwidthKbps: 4000,
  allocatedKbps: 6000,
  fixedAllocatedKbps: 6000,
  elasticPoolKbps: 10000,
  elasticWeightTotal: 4,
  availableKbps: 10000,
  maxHeaders: 2,
  maxHeaderValueBytes: 16,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  username: "alice",
  labelSuffix: "-alice",
  example: "my-app-alice.site.fde2e.com",
};

function endpoint(overrides: Partial<Endpoint> = {}): Endpoint {
  return {
    id: "e1",
    userId: "u1",
    username: "alice",
    label: "my-app",
    fqdn: "my-app.site.fde2e.com",
    url: "https://my-app.site.fde2e.com",
    mode: "proxy",
    protocol: "https",
    status: "active",
    targetUrl: "https://api.example.com/base/",
    upstreamPathMode: "prefix",
    targetHost: null,
    targetPort: null,
    headerNames: [],
    client: "",
    bandwidthMode: "fixed",
    bandwidthWeight: 1,
    bandwidthKbps: 4000,
    effectiveBandwidthKbps: 4000,
    expiresAt: null,
    createdAt: "2026-11-01T00:00:00.000Z",
    revokedAt: null,
    lastSeenAt: null,
    ...overrides,
  };
}

describe("带宽格式化与配额", () => {
  it("kbps → Mbps（1000 进制；整数省小数，非整数一位）", () => {
    expect(formatBandwidth(4000)).toBe("4 Mbps");
    expect(formatBandwidth(4500)).toBe("4.5 Mbps");
    expect(formatBandwidth(500)).toBe("500 kbps");
    expect(formatBandwidth(null)).toBe("—");
    expect(kbpsToMbps(12500)).toBe(12.5);
    expect(mbpsToKbps(1.25)).toBe(1250);
  });

  it("池子：固定预留 + TURN 占额度，剩下进弹性池；超额可判", () => {
    const pool = poolFromOptions(OPTIONS);
    expect(pool.fixedKbps).toBe(6000);
    expect(pool.elasticPoolKbps).toBe(10000);
    expect(pool.committedKbps).toBe(10000);
    expect(pool.unplannedKbps).toBe(0);
    expect(pool.overCommitted).toBe(false);

    /* 20000 − TURN 4000 − 固定 14000 → 池被占满 */
    const bandwidth = poolFromBandwidth({
      limitKbps: 20000,
      allocatedKbps: 14000,
      fixedKbps: 14000,
      elasticPoolKbps: 2000,
      elasticWeightTotal: 2,
      turnKbps: 4000,
      availableKbps: 2000,
    });
    expect(bandwidth.elasticPoolKbps).toBe(2000);
    expect(bandwidth.committedKbps).toBe(18000);
    expect(bandwidth.overCommitted).toBe(false);

    const overdrawn = poolFromBandwidth({
      limitKbps: 10000,
      allocatedKbps: 9000,
      fixedKbps: 9000,
      elasticPoolKbps: 0,
      elasticWeightTotal: 0,
      turnKbps: 3000,
      availableKbps: 0,
    });
    expect(overdrawn.committedKbps).toBe(12000);
    expect(overdrawn.overCommitted).toBe(true);
    expect(overdrawn.elasticPoolKbps).toBe(0);
  });

  it("弹性份额：池 × 权重 ÷ 权重和（含替换自己）；空闲＝池 − 已认领", () => {
    const pool = poolFromOptions(OPTIONS);
    expect(projectedElasticShare(pool, 1)).toBe(2000); // 10000 × 1 ÷ (4+1)
    expect(projectedElasticShare(pool, 3)).toBe(Math.floor((10000 * 3) / 7));
    expect(projectedElasticShare(pool, 1, { replacingWeight: 1 })).toBe(2500); // 4−1+1=4

    expect(poolIdleKbps(pool, 0)).toBe(10000);
    expect(poolIdleKbps(pool, 6000)).toBe(4000);
    expect(poolIdleKbps(pool, 12000)).toBe(0);
    expect(poolIdleKbps(pool, null)).toBeNull();
  });

  it("权重校验：1–max，整数", () => {
    expect(weightIssue(1, OPTIONS)).toBeNull();
    expect(weightIssue(100, OPTIONS)).toBeNull();
    expect(weightIssue(0, OPTIONS)).toContain("1–100");
    expect(weightIssue(101, OPTIONS)).toContain("1–100");
    expect(weightIssue(1.5, OPTIONS)).toContain("整数");
  });

  it("TURN 预留上限 = 额度 − 固定预留；固定带宽取 min(单点上限, 池余量)", () => {
    expect(maxTurnKbps(poolFromOptions(OPTIONS))).toBe(14000);
    expect(maxTurnKbps(poolFromOptions({ ...OPTIONS, fixedAllocatedKbps: 25000 }))).toBe(0);
    expect(createBandwidthMax(OPTIONS)).toBe(10000);
    expect(createBandwidthMax({ ...OPTIONS, availableKbps: 500 })).toBe(0);
    expect(createBandwidthDefault(OPTIONS)).toBe(4000);
    expect(createBandwidthDefault({ ...OPTIONS, availableKbps: 2000 })).toBe(2000);
  });

  it("带宽校验：下限/上限/剩余三档人话", () => {
    expect(bandwidthIssue(4000, OPTIONS)).toBeNull();
    expect(bandwidthIssue(500, OPTIONS)).toContain("下限");
    expect(bandwidthIssue(200000, OPTIONS)).toContain("上限");
    expect(bandwidthIssue(12000, OPTIONS)).toContain("剩余");
  });
});

describe("label 与目标校验", () => {
  it("label：格式/长度/保留字；预览拼接站点根域", () => {
    expect(labelIssue("my-app", OPTIONS)).toBeNull();
    expect(labelIssue("", OPTIONS)).toContain("请输入");
    expect(labelIssue("MyApp", OPTIONS)).toBeNull(); /* 前端按后端口径小写归一 */
    expect(labelIssue("my_app", OPTIONS)).toContain("小写");
    expect(labelIssue("-bad", OPTIONS)).toContain("小写");
    expect(labelIssue("www", OPTIONS)).toContain("保留");
    expect(labelIssue("a".repeat(40), OPTIONS)).toContain("最多");
    /* 地址带账号后缀：label=bing、账号=hiveowner → bing-hiveowner.site.fde2e.com */
    expect(previewFqdn("My-App", OPTIONS)).toBe("my-app-alice.site.fde2e.com");
    expect(previewFqdn("bing", { ...OPTIONS, labelSuffix: "-hiveowner" })).toBe(
      "bing-hiveowner.site.fde2e.com",
    );
    expect(previewFqdn("", OPTIONS)).toBe(OPTIONS.example);
  });

  it("代理目标：http(s)、禁 query/fragment、禁 .. 路径", () => {
    expect(proxyTargetIssue("https://api.example.com/app")).toBeNull();
    expect(proxyTargetIssue("api.example.com")).toContain("http");
    expect(proxyTargetIssue("https://api.example.com?a=1")).toContain("查询参数");
    expect(proxyTargetIssue("https://api.example.com#x")).toContain("片段");
    expect(proxyTargetIssue("https://api.example.com/a/../b")).toContain("..");
    expect(protocolFromTarget("http://x.test")).toBe("http");
    expect(protocolFromTarget("https://x.test")).toBe("https");
  });

  it("隧道目标：主机名/IP 与端口范围", () => {
    expect(tunnelTargetHostIssue("127.0.0.1")).toBeNull();
    expect(tunnelTargetHostIssue("omni.local")).toBeNull();
    expect(tunnelTargetHostIssue("http://127.0.0.1")).toContain("不要带");
    expect(tunnelTargetHostIssue("127.0.0.1:8788")).toContain("端口");
    expect(tunnelTargetPortIssue("8788")).toBeNull();
    expect(tunnelTargetPortIssue("0")).toContain("1–65535");
    expect(tunnelTargetPortIssue("65536")).toContain("1–65535");
    expect(tunnelTargetPortIssue("abc")).toContain("整数");
  });

  it("tunnelProtocols 数据驱动：字段缺失只给 HTTP；声明 TCP 才出现", () => {
    expect(tunnelProtocols(OPTIONS)).toEqual(["http"]);
    expect(tunnelProtocols({ tunnelProtocols: ["http", "tcp"] })).toEqual(["http", "tcp"]);
    expect(tunnelProtocols({ tunnelProtocols: null })).toEqual(["http"]);
  });
});

describe("自定义请求头", () => {
  it("名称：禁止名单与前缀族（与后端同口径）", () => {
    expect(headerNameIssue("x-api-key")).toBeNull();
    expect(headerNameIssue("Host")).toContain("禁止");
    expect(headerNameIssue("authorization")).toContain("禁止");
    expect(headerNameIssue("x-forwarded-for")).toContain("禁止");
    expect(headerNameIssue("x_bad")).toContain("小写字母");
  });

  it("值：非空 / 字节上限 / 控制字符", () => {
    expect(headerValueIssue("ok", 16)).toBeNull();
    expect(headerValueIssue("", 16)).toContain("不能为空");
    expect(headerValueIssue("x".repeat(17), 16)).toContain("过长");
    expect(headerValueIssue("a\nb", 16)).toContain("控制字符");
  });

  it("行 → 提交 map：数量/重名/空值", () => {
    const ok = headersFromRows(
      [newHeaderRow("X-Api-Key", "secret"), newHeaderRow("X-Trace", "1")],
      OPTIONS,
    );
    expect(ok).toEqual({ ok: true, headers: { "x-api-key": "secret", "x-trace": "1" } });

    const duplicate = headersFromRows(
      [newHeaderRow("X-A", "1"), newHeaderRow("x-a", "2")],
      OPTIONS,
    );
    expect(duplicate.ok).toBe(false);
    if (!duplicate.ok) expect(duplicate.message).toContain("重复");

    const tooMany = headersFromRows(
      [newHeaderRow("a", "1"), newHeaderRow("b", "2"), newHeaderRow("c", "3")],
      OPTIONS,
    );
    expect(tooMany.ok).toBe(false);
    if (!tooMany.ok) expect(tooMany.message).toContain("最多 2");
  });
});

describe("过期与展示", () => {
  it("null＝永不过期；非空走本地时间格式", () => {
    expect(expiresLabel(null)).toBe("永不过期");
    expect(expiresLabel("2026-12-01T00:00:00.000Z")).toMatch(/2026-12-01/);
  });

  it("parseExpiryLocal 拒绝过去时间", () => {
    expect(parseExpiryLocal("", new Date("2026-11-01T00:00:00Z")).issue).toContain("请选择");
    expect(parseExpiryLocal("2026-10-01T10:00", new Date("2026-11-01T00:00:00Z")).issue).toContain(
      "晚于",
    );
    const future = parseExpiryLocal("2027-01-01T10:00", new Date("2026-11-01T00:00:00Z"));
    expect(future.issue).toBeNull();
    expect(future.iso).toBe(new Date("2027-01-01T10:00").toISOString());
  });

  it("目标列与公网地址（含 TCP 契约字段）", () => {
    expect(endpointTargetText(endpoint())).toBe("api.example.com/base/");
    expect(
      endpointTargetText(
        endpoint({ mode: "tunnel", protocol: "http", targetHost: "127.0.0.1", targetPort: 8788 }),
      ),
    ).toBe("127.0.0.1:8788");
    expect(endpointPublicAddress(endpoint())).toBe("https://my-app.site.fde2e.com");

    const tcp = endpoint({
      mode: "tunnel",
      protocol: "tcp",
      fqdn: "tcp-app.site.fde2e.com",
      publicUrl: "tcp://tunnel.fde2e.com:24001",
      remotePort: 24001,
    });
    expect(endpointPublicAddress(tcp)).toBe("tcp://tunnel.fde2e.com:24001");
    expect(
      endpointPublicAddress({ ...tcp, publicUrl: null }, { serverAddr: "tunnel.fde2e.com" }),
    ).toBe("tcp://tunnel.fde2e.com:24001");
    /* 契约字段缺失时不拼假地址 */
    expect(
      endpointPublicAddress({ ...tcp, publicUrl: null, remotePort: null }, { serverAddr: "x" }),
    ).toBeNull();
  });

  it("frpc 文件名安全化", () => {
    expect(frpcFileName("My-App!")).toBe("frpc-my-app.toml");
    expect(frpcFileName("")).toBe("frpc-endpoint.toml");
  });

  it("状态标签覆盖三态", () => {
    expect(ENDPOINT_STATUS_LABEL.active).toBe("生效中");
    expect(ENDPOINT_STATUS_LABEL.revoked).toBe("已停用");
    expect(ENDPOINT_STATUS_LABEL.expired).toBe("已过期");
  });
});

describe("创建向导状态机", () => {
  it("三步：模式合法 → 目标完整 → 命名/带宽/过期", () => {
    const draft = initialWizardDraft(OPTIONS);
    expect(WIZARD_STEP_COUNT).toBe(3);
    expect(wizardStepIssues(0, draft, OPTIONS).ok).toBe(true);

    /* 第 2 步：代理目标为空 → 不通过；填好后通过 */
    expect(wizardStepIssues(1, draft, OPTIONS).ok).toBe(false);
    const proxyReady = { ...draft, targetUrl: "https://api.example.com/app" };
    expect(wizardStepIssues(1, proxyReady, OPTIONS).ok).toBe(true);

    /* 第 3 步：label/带宽/过期 */
    const named = {
      ...proxyReady,
      label: "my-app",
      bandwidthKbps: 4000,
      expiryMode: "never" as const,
    };
    expect(wizardStepIssues(2, named, OPTIONS).ok).toBe(true);
    expect(
      wizardStepIssues(2, { ...named, label: "www" }, OPTIONS).issues.join(),
    ).toContain("保留");
    expect(
      wizardStepIssues(2, { ...named, bandwidthKbps: 12000 }, OPTIONS).issues.join(),
    ).toContain("剩余");
    expect(
      wizardStepIssues(
        2,
        { ...named, expiryMode: "at", expiresAtLocal: "2020-01-01T00:00" },
        OPTIONS,
      ).issues.join(),
    ).toContain("晚于");
  });

  it("隧道分支：host/port 与协议数据驱动", () => {
    const draft = { ...initialWizardDraft(OPTIONS), mode: "tunnel" as const };
    expect(wizardStepIssues(1, draft, OPTIONS).ok).toBe(true);
    expect(
      wizardStepIssues(1, { ...draft, targetPort: "0" }, OPTIONS).issues.join(),
    ).toContain("1–65535");
    const tcpDraft = { ...draft, protocol: "tcp" as const };
    expect(wizardStepIssues(1, tcpDraft, OPTIONS).issues.join()).toContain("不支持");
    expect(
      wizardStepIssues(1, tcpDraft, { ...OPTIONS, tunnelProtocols: ["http", "tcp"] }).ok,
    ).toBe(true);
  });

  it("提交体只带当前模式字段；永不过期为 null", () => {
    const proxyInput = buildCreateInput(
      {
        ...initialWizardDraft(OPTIONS),
        targetUrl: "https://api.example.com/app",
        label: "My-App",
        headerRows: [newHeaderRow("X-Api-Key", "secret")],
      },
      OPTIONS,
    );
    expect(proxyInput).toMatchObject({
      mode: "proxy",
      label: "my-app",
      protocol: "https",
      upstreamPathMode: "prefix",
      headers: { "x-api-key": "secret" },
      expiresAt: null,
    });
    expect(proxyInput.targetHost).toBeUndefined();

    const tunnelInput = buildCreateInput(
      {
        ...initialWizardDraft(OPTIONS),
        mode: "tunnel",
        label: "tunnel-app",
        targetPort: "8788",
      },
      OPTIONS,
    );
    expect(tunnelInput.mode).toBe("tunnel");
    expect(tunnelInput.protocol).toBe("http");
    expect(tunnelInput.targetHost).toBe("127.0.0.1");
    expect(tunnelInput.targetPort).toBe(8788);
    expect(tunnelInput.targetUrl).toBeUndefined();
    expect(tunnelInput.headers).toBeUndefined();
  });

  it("无请求头时不提交 headers 字段（避免空 map 噪声）", () => {
    const input = buildCreateInput(
      { ...initialWizardDraft(OPTIONS), targetUrl: "https://x.test", label: "x-app" },
      OPTIONS,
    );
    expect(input.headers).toBeUndefined();
  });
});

describe("错误人话映射", () => {
  it("额度 409 / 校验 400 / 权限 403 / 503 各有下一步", () => {
    const exhausted = endpointErrorInfo(
      new ApiError(409, "E_BANDWIDTH_EXHAUSTED", "额度不足"),
    );
    expect(exhausted.title).toContain("带宽");
    expect(exhausted.action).toContain("TURN");

    expect(endpointErrorInfo(new ApiError(400, "E_VALIDATION", "bad")).title).toContain("校验");
    expect(endpointErrorInfo(new ApiError(403, "E_FORBIDDEN", "no")).title).toContain("权限");
    const unavailable = endpointErrorInfo(new ApiError(503, "E_UNAVAILABLE", "down"));
    expect(unavailable.title).toContain("不可用");
    expect(unavailable.code).toBe("E_UNAVAILABLE");
  });
});

describe("带宽读数与影响预览（固定 / 弹性）", () => {
  it("列表读数：固定 4 Mbps / 弹性 ×2 · 当前约 5.3 Mbps", () => {
    expect(endpointBandwidthText(endpoint())).toBe("固定 4 Mbps");
    const elastic = endpoint({
      bandwidthMode: "elastic",
      bandwidthWeight: 2,
      bandwidthKbps: 0,
      effectiveBandwidthKbps: 5300,
    });
    expect(endpointEffectiveKbps(elastic)).toBe(5300);
    expect(endpointBandwidthText(elastic)).toBe("弹性 ×2 · 当前约 5.3 Mbps");
    expect(
      endpointBandwidthText({ ...elastic, effectiveBandwidthKbps: 0 }),
    ).toBe("弹性 ×2 · 当前无份额");
  });

  it("客户端形态：隧道＝FRPC（不是 HTTP），代理＝HTTP/HTTPS", () => {
    expect(endpointClientText(endpoint({ mode: "tunnel", protocol: "http", client: "frpc" }))).toBe(
      "FRPC",
    );
    expect(endpointClientText(endpoint({ protocol: "https", client: "" }))).toBe("HTTPS");
    expect(endpointClientText(endpoint({ protocol: "http", client: "" }))).toBe("HTTP");
  });

  it("固定新建：划走额度，池变小；弹性新建：不占额度，按权重分池", () => {
    const pool = poolFromOptions(OPTIONS);

    const fixed = bandwidthImpact(pool, { mode: "fixed", fixedKbps: 4000, weight: 1 });
    expect(fixed.fixedDeltaKbps).toBe(4000);
    expect(fixed.poolAfterKbps).toBe(6000);
    expect(fixed.effectiveKbps).toBe(4000);
    expect(fixed.effectiveBeforeKbps).toBeNull();

    const elastic = bandwidthImpact(pool, { mode: "elastic", fixedKbps: 0, weight: 1 });
    expect(elastic.fixedDeltaKbps).toBe(0);
    expect(elastic.poolAfterKbps).toBe(10000);
    expect(elastic.weightTotalAfter).toBe(4);
    expect(elastic.effectiveKbps).toBe(2000);
  });

  it("编辑：固定转弹性释放预留；弹性改权重先把自己撤出权重和", () => {
    const pool = poolFromOptions(OPTIONS);
    const release = bandwidthImpact(
      pool,
      { mode: "elastic", fixedKbps: 0, weight: 2 },
      { mode: "fixed", fixedKbps: 4000, weight: 1 },
    );
    expect(release.fixedDeltaKbps).toBe(-4000);
    expect(release.poolAfterKbps).toBe(14000);
    expect(release.effectiveKbps).toBe(Math.floor((14000 * 2) / 6));

    const retune = bandwidthImpact(
      pool,
      { mode: "elastic", fixedKbps: 0, weight: 3 },
      { mode: "elastic", fixedKbps: 0, weight: 1 },
    );
    expect(retune.weightTotalAfter).toBe(3);
    expect(retune.effectiveKbps).toBe(Math.floor((10000 * 3) / 6));
    expect(retune.effectiveBeforeKbps).toBe(Math.floor((10000 * 1) / 4));
  });
});
