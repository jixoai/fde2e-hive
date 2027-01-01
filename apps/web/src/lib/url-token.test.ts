// FDE2E Hive web —— URL 令牌内存态单测（change feat-token-in-url-auth）
//
// 覆盖：X-Hive-Token 头注入（保留调用方已有头）、withUrlTokenQuery 追加且保留 path/query/hash、
// 已带 token 不重复追加、清除与复位、切换令牌改变头（同一浏览器多标签页互不冲突的纯函数语义）、
// 无令牌时头与 query 均不注入。
import { afterEach, describe, expect, it } from "vitest";

import {
  clearActiveUrlToken,
  getActiveUrlToken,
  resetUrlTokenForTests,
  setActiveUrlToken,
  urlTokenHeaders,
  urlWithTokenPreserved,
  withUrlTokenQuery,
} from "@/lib/url-token";

afterEach(() => {
  resetUrlTokenForTests();
});

describe("URL 令牌内存态", () => {
  it("set/get/clear：仅模块内存保存令牌；空白值视为清除", () => {
    expect(getActiveUrlToken()).toBeNull();
    setActiveUrlToken("tok-a");
    expect(getActiveUrlToken()).toBe("tok-a");
    setActiveUrlToken("   ");
    expect(getActiveUrlToken()).toBeNull();
    setActiveUrlToken("tok-b");
    clearActiveUrlToken();
    expect(getActiveUrlToken()).toBeNull();
  });

  it("urlTokenHeaders 注入 X-Hive-Token，不覆盖调用方已设置的头，不修改入参", () => {
    setActiveUrlToken("tok-a");
    const base = new Headers({ Accept: "application/json" });
    const out = urlTokenHeaders(base);
    expect(out.get("X-Hive-Token")).toBe("tok-a");
    expect(out.get("Accept")).toBe("application/json");
    expect(base.has("X-Hive-Token")).toBe(false);

    const explicit = urlTokenHeaders({ "X-Hive-Token": "caller", "X-Other": "1" });
    expect(explicit.get("X-Hive-Token")).toBe("caller");
    expect(explicit.get("X-Other")).toBe("1");
  });

  it("无活动令牌时不注入头", () => {
    const out = urlTokenHeaders({ Accept: "application/json" });
    expect(out.has("X-Hive-Token")).toBe(false);
  });

  it("withUrlTokenQuery 追加 token 并保留 path/其它 query/hash；已带 token 不重复", () => {
    setActiveUrlToken("a b/c");
    expect(withUrlTokenQuery("/api/avatars/u1/64")).toBe("/api/avatars/u1/64?token=a%20b%2Fc");
    expect(withUrlTokenQuery("/api/avatars/u1/64?v=2")).toBe("/api/avatars/u1/64?v=2&token=a%20b%2Fc");
    expect(withUrlTokenQuery("/api/mail/webmail/events?mailboxId=m1")).toBe(
      "/api/mail/webmail/events?mailboxId=m1&token=a%20b%2Fc",
    );
    expect(withUrlTokenQuery("/mail?x=1#frag")).toBe("/mail?x=1&token=a%20b%2Fc#frag");
    expect(withUrlTokenQuery("/mail#frag")).toBe("/mail?token=a%20b%2Fc#frag");
    expect(withUrlTokenQuery("/api/mail/webmail/events?token=already")).toBe(
      "/api/mail/webmail/events?token=already",
    );
  });

  it("无活动令牌时 withUrlTokenQuery 原样返回", () => {
    expect(withUrlTokenQuery("/api/avatars/u1/64?v=2")).toBe("/api/avatars/u1/64?v=2");
    expect(withUrlTokenQuery("/api/avatars/u1/64?v=2")).not.toContain("token");
  });

  it("urlWithTokenPreserved 与 withUrlTokenQuery 同语义（供地址栏保留令牌）", () => {
    setActiveUrlToken("tok-a");
    expect(urlWithTokenPreserved("/users")).toBe("/users?token=tok-a");
    expect(urlWithTokenPreserved("/users?page=2")).toBe("/users?page=2&token=tok-a");
    expect(urlWithTokenPreserved("/users?token=tok-a")).toBe("/users?token=tok-a");
    clearActiveUrlToken();
    expect(urlWithTokenPreserved("/users")).toBe("/users");
  });

  it("切换令牌改变头（多标签页各自持有令牌的纯函数语义）", () => {
    setActiveUrlToken("tok-tab-a");
    expect(urlTokenHeaders().get("X-Hive-Token")).toBe("tok-tab-a");
    expect(withUrlTokenQuery("/api/avatars/u1/64")).toContain("token=tok-tab-a");
    setActiveUrlToken("tok-tab-b");
    expect(urlTokenHeaders().get("X-Hive-Token")).toBe("tok-tab-b");
    expect(withUrlTokenQuery("/api/avatars/u1/64")).toContain("token=tok-tab-b");
    clearActiveUrlToken();
    expect(urlTokenHeaders().has("X-Hive-Token")).toBe(false);
  });
});
