import {
  SERVICE_SLUGS,
  buildSiteFqdn,
  normalizeSiteHost,
  parseSiteHost,
  validateServiceSlug,
  validateTargetUrl,
} from "@fde2e-hive/shared";
import { describe, expect, it } from "vitest";

/** 共享域名规则（hive 与 site-worker 同源，防两套规则漂移） */
describe("共享站点规则（shared/site）", () => {
  it("合法 host 解析：service slug + username + 规范化 fqdn", () => {
    const parsed = parseSiteHost("APP-Zhangsan.Site.FDE2E.com:443");
    expect(parsed).toEqual({
      serviceSlug: "app",
      username: "zhangsan",
      fqdn: "app-zhangsan.site.fde2e.com",
    });
    expect(normalizeSiteHost("app-zhangsan.site.fde2e.com.")).toBe(
      "app-zhangsan.site.fde2e.com",
    );
  });

  it("非法 host：非站点域/未知服务/保留 username/非法字符/超长", () => {
    for (const host of [
      "",
      null,
      "example.com",
      "unknown-zhangsan.site.fde2e.com",
      "app-admin.site.fde2e.com",
      "app-zhang_san.site.fde2e.com",
      "site.fde2e.com",
      "app.site.fde2e.com",
      "app-zhangsan.site.fde2e.com.evil.com",
    ]) {
      expect(parseSiteHost(host)).toBeNull();
    }
  });

  it("service 白名单与 fqdn 构造", () => {
    expect(validateServiceSlug("app")).toBe("app");
    expect(validateServiceSlug("unknown")).toBeNull();
    expect(SERVICE_SLUGS).toContain("web");
    expect(buildSiteFqdn("app", "ZhangSan")).toBe("app-zhangsan.site.fde2e.com");
    // 构造出的 fqdn 必须能被解析回同一对 service/username（对表）
    const roundTrip = parseSiteHost(buildSiteFqdn("chat", "alice01"));
    expect(roundTrip?.serviceSlug).toBe("chat");
    expect(roundTrip?.username).toBe("alice01");
  });

  it("target 校验：http(s) 通过；file/userinfo/元数据地址拒绝", () => {
    expect(validateTargetUrl("http://127.0.0.1:8080")).toBe("http://127.0.0.1:8080");
    expect(validateTargetUrl("https://example.com/path?q=1")).toBe(
      "https://example.com/path?q=1",
    );
    for (const target of [
      "file:///etc/passwd",
      "ftp://example.com",
      "http://user:pass@example.com",
      "http://169.254.169.254/latest/meta-data",
      "http://metadata.google.internal",
      "not-a-url",
    ]) {
      expect(validateTargetUrl(target)).toBeNull();
    }
  });
});
