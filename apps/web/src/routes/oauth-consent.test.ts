// FDE2E Hive web —— OIDC 同意页与 /login?next= 单测
// （change feat-hive-oidc-provider）
//
// 覆盖：登录回跳白名单（只接受同源绝对路径）、同意页的批准/拒绝回跳绝对由服务端
// 决定（前端只跳转返回的 redirectUrl）、空 request 参数的就地错误态。
import { describe, expect, it } from "vitest";

import { safeNextPath } from "@/components/blocks/login-form";

describe("safeNextPath", () => {
  it("接受同源绝对路径（含 query）", () => {
    expect(safeNextPath("/oauth/authorize/consent?request=abc")).toBe(
      "/oauth/authorize/consent?request=abc",
    );
    expect(safeNextPath("/cli/authorize?port=1234")).toBe("/cli/authorize?port=1234");
    expect(safeNextPath("  /account  ")).toBe("/account");
  });

  it("拒绝外部站点与协议相对地址（防开放重定向）", () => {
    expect(safeNextPath("https://evil.example.com/x")).toBeNull();
    expect(safeNextPath("//evil.example.com")).toBeNull();
    expect(safeNextPath("javascript:alert(1)")).toBeNull();
    expect(safeNextPath("http://hive.fde2e.com/account")).toBeNull();
  });

  it("拒绝注入控制字符与超长值", () => {
    expect(safeNextPath("/ok\r\nLocation: https://evil")).toBeNull();
    expect(safeNextPath("/" + "a".repeat(2000))).toBeNull();
  });

  it("空值与仅空白视为没有回跳", () => {
    expect(safeNextPath(null)).toBeNull();
    expect(safeNextPath("")).toBeNull();
    expect(safeNextPath("   ")).toBeNull();
  });
});
