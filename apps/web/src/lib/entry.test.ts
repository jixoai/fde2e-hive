// FDE2E Hive web —— 双入口/回跳纯函数单测（hive-account-domains §1/§3）
import { describe, expect, it } from "vitest";

import {
  ACCOUNTS_DEFAULT_ORIGIN,
  HIVE_DEFAULT_ORIGIN,
  absoluteHiveRedirect,
  accountsLoginUrl,
  accountsTargetForLegacyPath,
  appendSsoCode,
  currentAbsoluteUrl,
  hiveLoginUrlFor,
  normalizeHost,
  readSsoCode,
  resolveEntry,
  resolveRedirectTo,
  safeRedirectTo,
  stripQueryParams,
} from "@/lib/entry";

describe("Host → 入口分流", () => {
  it("account.fde2e.com 走 accounts 入口；hive.fde2e.com 与 localhost 走 hive 入口", () => {
    expect(resolveEntry("account.fde2e.com")).toBe("accounts");
    expect(resolveEntry("alpha-account.fde2e.com")).toBe("accounts");
    expect(resolveEntry("local-account.fde2e.com")).toBe("accounts");
    expect(resolveEntry("hive.fde2e.com")).toBe("hive");
    expect(resolveEntry("localhost")).toBe("hive");
    expect(resolveEntry("127.0.0.1")).toBe("hive");
  });

  // 兜底：旧域请求若未经边缘 302 落到 SPA，仍按 accounts 入口渲染。
  it("旧域 accounts.fde2e.com / alpha-accounts.fde2e.com 兜底仍走 accounts 入口", () => {
    expect(resolveEntry("accounts.fde2e.com")).toBe("accounts");
    expect(resolveEntry("alpha-accounts.fde2e.com")).toBe("accounts");
  });

  it("env 覆盖优先且大小写不敏感；未知值回退 hostname", () => {
    expect(resolveEntry("hive.fde2e.com", "accounts")).toBe("accounts");
    expect(resolveEntry("account.fde2e.com", "hive")).toBe("hive");
    expect(resolveEntry("account.fde2e.com", "other")).toBe("accounts");
  });

  it("normalizeHost 去空白/小写/尾点", () => {
    expect(normalizeHost(" Account.FDE2E.com. ")).toBe("account.fde2e.com");
  });
});

describe("登录 URL 构造", () => {
  it("accounts 登录页默认 origin 为 https://account.fde2e.com；带 redirectTo 时 URL 编码", () => {
    const url = accountsLoginUrl(`${HIVE_DEFAULT_ORIGIN}/users?search=a b`);
    expect(url.startsWith(`${ACCOUNTS_DEFAULT_ORIGIN}/login?redirectTo=`)).toBe(true);
    const redirect = new URL(url).searchParams.get("redirectTo");
    expect(redirect).toBe("https://hive.fde2e.com/users?search=a b");
  });

  it("无 redirectTo 时返回纯 /login；可覆盖 accounts origin", () => {
    expect(accountsLoginUrl(null)).toBe("https://account.fde2e.com/login");
    expect(accountsLoginUrl("https://hive.fde2e.com/", "http://localhost:15434/")).toBe(
      "http://localhost:15434/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("hive 未登录跳转 URL 携带当前 hive 地址", () => {
    const url = hiveLoginUrlFor("https://hive.fde2e.com/users");
    expect(new URL(url).searchParams.get("redirectTo")).toBe("https://hive.fde2e.com/users");
  });
});

describe("redirectTo 白名单校验", () => {
  const hive = "https://hive.fde2e.com";

  it("接受 hive origin 下的绝对地址与同源相对路径", () => {
    expect(safeRedirectTo("https://hive.fde2e.com/users?x=1", hive)).toBe(
      "https://hive.fde2e.com/users?x=1",
    );
    expect(safeRedirectTo("/users?x=1", hive)).toBe("/users?x=1");
  });

  it("拒绝外部 host、协议相对 //、javascript:、控制字符与超长值", () => {
    expect(safeRedirectTo("https://evil.example/x", hive)).toBeNull();
    expect(safeRedirectTo("//evil.example/x", hive)).toBeNull();
    expect(safeRedirectTo("javascript:alert(1)", hive)).toBeNull();
    expect(safeRedirectTo("https://hive.fde2e.com.evil.example/", hive)).toBeNull();
    expect(safeRedirectTo("/ok\r\nLocation: https://evil", hive)).toBeNull();
    expect(safeRedirectTo("/" + "a".repeat(3000), hive)).toBeNull();
    expect(safeRedirectTo(null, hive)).toBeNull();
    expect(safeRedirectTo("   ", hive)).toBeNull();
  });

  it("拒绝归一化后以 // 开头或含反斜杠的路径（/..//evil.com、/%2e%2e//evil.com、反斜杠变体）", () => {
    expect(safeRedirectTo("/..//evil.com", hive)).toBeNull();
    expect(safeRedirectTo("/%2e%2e//evil.com", hive)).toBeNull();
    expect(safeRedirectTo("/%2E%2E//evil.com", hive)).toBeNull();
    expect(safeRedirectTo("https://hive.fde2e.com/..//evil.com", hive)).toBeNull();
    expect(safeRedirectTo("https://hive.fde2e.com/%2e%2e//evil.com", hive)).toBeNull();
    expect(safeRedirectTo("/%5c%5cevil.com", hive)).toBeNull();
    expect(safeRedirectTo("/ok/%5cevil.com", hive)).toBeNull();
    // 反斜杠被浏览器当作 / 解析成外部 origin → 直接拒绝
    expect(safeRedirectTo("/\\evil.com", hive)).toBeNull();
    expect(safeRedirectTo("https://hive.fde2e.com/\\evil.com", hive)).toBeNull();
  });

  it("resolveRedirectTo 从 query 读取并校验", () => {
    const search = `?redirectTo=${encodeURIComponent("https://hive.fde2e.com/customers?tab=leads")}`;
    expect(resolveRedirectTo(search, hive)).toBe("https://hive.fde2e.com/customers?tab=leads");
    expect(resolveRedirectTo("?redirectTo=https%3A%2F%2Fevil.example%2F", hive)).toBeNull();
    expect(resolveRedirectTo("", hive)).toBeNull();
  });
});

describe("sso_code 读取/追加/清除", () => {
  it("appendSsoCode 保留原 query 与 hash，且不重复", () => {
    expect(appendSsoCode("https://hive.fde2e.com/users?a=1#top", "code123")).toBe(
      "https://hive.fde2e.com/users?a=1&sso_code=code123#top",
    );
    expect(appendSsoCode("/users", "c1")).toBe("/users?sso_code=c1");
  });

  it("readSsoCode 读取并去空白；缺省 null", () => {
    expect(readSsoCode("?a=1&sso_code=abc")).toBe("abc");
    expect(readSsoCode("?sso_code=   ")).toBeNull();
    expect(readSsoCode("")).toBeNull();
  });

  it("stripQueryParams 只删除指定参数并保留其它参数与 hash", () => {
    expect(stripQueryParams("/users?a=1&sso_code=x#h", ["sso_code"])).toBe("/users?a=1#h");
    expect(stripQueryParams("/users?sso_code=x", ["sso_code"])).toBe("/users");
  });

  it("currentAbsoluteUrl 拼接当前路径", () => {
    expect(
      currentAbsoluteUrl({ pathname: "/users", search: "?a=1", hash: "#x" }, "https://hive.fde2e.com/"),
    ).toBe("https://hive.fde2e.com/users?a=1#x");
  });
});

describe("hive 域旧认证路径折叠到 accounts", () => {
  const base = "https://account.fde2e.com";
  it("register / forgot / oauth consent / cli authorize 折叠", () => {
    expect(accountsTargetForLegacyPath("/register", "?invite=x", base)).toBe(
      `${base}/register?invite=x`,
    );
    expect(accountsTargetForLegacyPath("/forgot-password", "", base)).toBe(`${base}/forgot-password`);
    expect(accountsTargetForLegacyPath("/oauth/authorize/consent", "?request=r1", base)).toBe(
      `${base}/oauth/authorize/consent?request=r1`,
    );
    expect(accountsTargetForLegacyPath("/cli/authorize", "?port=1", base)).toBe(
      `${base}/cli/authorize?port=1`,
    );
  });

  it("hive /login 是本地独立登录页，不再折叠到 accounts", () => {
    expect(accountsTargetForLegacyPath("/login", "", base)).toBeNull();
    expect(accountsTargetForLegacyPath("/login", "?redirectTo=/users", base)).toBeNull();
  });

  it("非折叠路径返回 null（留在本地路由）", () => {
    expect(accountsTargetForLegacyPath("/users", "", base)).toBeNull();
    expect(accountsTargetForLegacyPath("/", "", base)).toBeNull();
  });
});

describe("absoluteHiveRedirect", () => {
  it("相对 hive 路径补齐 hive origin；绝对地址原样保留", () => {
    expect(absoluteHiveRedirect("/users?x=1", "https://hive.fde2e.com/")).toBe(
      "https://hive.fde2e.com/users?x=1",
    );
    expect(absoluteHiveRedirect("https://hive.fde2e.com/users", "https://hive.fde2e.com/")).toBe(
      "https://hive.fde2e.com/users",
    );
  });
});

// —— 令牌快速登录入口纯函数（change feat-agent-attachment-token-login W1）——
import { quickLoginLinks, quickLoginUrl, readTokenLoginToken, stripTokenParam } from "@/lib/entry";

describe("令牌快速登录入口纯函数", () => {
  it("readTokenLoginToken 读取 ?token= 与 #token=，空值返回 null", () => {
    expect(readTokenLoginToken("?token=abc", "")).toBe("abc");
    expect(readTokenLoginToken("?foo=1&token=abc&bar=2", "")).toBe("abc");
    expect(readTokenLoginToken("", "#token=xyz")).toBe("xyz");
    expect(readTokenLoginToken("", "#foo=1&token=xyz")).toBe("xyz");
    expect(readTokenLoginToken("?token=abc", "#token=xyz")).toBe("abc");
    expect(readTokenLoginToken("", "")).toBeNull();
    expect(readTokenLoginToken("?token=", "#")).toBeNull();
    expect(readTokenLoginToken("?foo=1", "#bar=2")).toBeNull();
    expect(readTokenLoginToken("?token=%20%20", "")).toBeNull();
  });

  it("stripTokenParam 剥离 query 与 hash 中的 token，保留 path/其余 query/hash", () => {
    expect(stripTokenParam("/mail?token=abc")).toBe("/mail");
    expect(stripTokenParam("/?token=abc&x=1#frag")).toBe("/?x=1#frag");
    expect(stripTokenParam("/mail#token=xyz")).toBe("/mail");
    expect(stripTokenParam("/mail?a=1#token=xyz&b=2")).toBe("/mail?a=1#b=2");
    expect(stripTokenParam("/?token=abc#token=xyz")).toBe("/");
    expect(stripTokenParam("/settings?tab=3")).toBe("/settings?tab=3");
  });

  it("quickLoginUrl 默认 ?token=；hash 选项改 #token=；路径保留", () => {
    expect(quickLoginUrl("https://hive.fde2e.com", "/", "tok")).toBe(
      "https://hive.fde2e.com/?token=tok",
    );
    expect(quickLoginUrl("https://hive.fde2e.com/", "/mail", "tok")).toBe(
      "https://hive.fde2e.com/mail?token=tok",
    );
    expect(quickLoginUrl("https://account.fde2e.com", "/", "tok", { hash: true })).toBe(
      "https://account.fde2e.com/#token=tok",
    );
    expect(quickLoginUrl("https://hive.fde2e.com", "/mail", "a b", { hash: true })).toBe(
      "https://hive.fde2e.com/mail#token=a%20b",
    );
  });

  it("quickLoginLinks 生成 accounts/hive/mail 三条链接", () => {
    const links = quickLoginLinks("tok");
    expect(links.map((l) => l.key)).toEqual(["accounts", "hive", "mail"]);
    expect(links[0].url).toBe("https://account.fde2e.com/?token=tok");
    expect(links[1].url).toBe("https://hive.fde2e.com/?token=tok");
    expect(links[2].url).toBe("https://hive.fde2e.com/mail?token=tok");
  });
});
