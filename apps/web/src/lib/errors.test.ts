// FDE2E Hive web —— 错误分型单测（业务码优先 / HTTP 分型 / 429 等待 / 网络兜底 / 兼容签名）
import { describe, expect, it } from "vitest";

import { ApiError } from "@/lib/api";
import { errorInfo, errorMessage, humanizeErrorMessage, type ErrorAction } from "@/lib/errors";

function apiError(
  status: number,
  code: string,
  message = "",
  retryAfterSec: number | null = null,
): ApiError {
  return new ApiError(status, code, message, retryAfterSec);
}

describe("errorInfo：业务码优先于 HTTP", () => {
  it("E_UNAVAILABLE 即使 HTTP 500 也走业务文案", () => {
    const info = errorInfo(apiError(500, "E_UNAVAILABLE", ""));
    expect(info.title).toBe("服务暂时不可用");
    expect(info.action).toBe("retry");
    expect(info.code).toBe("E_UNAVAILABLE");
  });

  it("E_FORBIDDEN 即使 HTTP 500 也不落 5xx 分型（语义更具体）", () => {
    const info = errorInfo(apiError(500, "E_FORBIDDEN", ""));
    expect(info.title).toBe("权限不足");
    expect(info.action).toBe("back");
  });

  it("E_NOT_FOUND 即使 HTTP 500 也走「内容不存在」", () => {
    const info = errorInfo(apiError(500, "E_NOT_FOUND", ""));
    expect(info.title).toBe("内容不存在或已被删除");
    expect(info.action).toBe("back");
  });
});

describe("errorInfo：业务码全集（title / action / code 透传）", () => {
  const CASES: Array<{ code: string; title: string; action: ErrorAction }> = [
    { code: "E_UNAVAILABLE", title: "服务暂时不可用", action: "retry" },
    { code: "E_RATE_LIMITED", title: "请求过于频繁", action: "wait" },
    { code: "E_TURN_DAILY_QUOTA", title: "今日 TURN 凭证配额已用尽", action: "wait" },
    { code: "E_TURN_CONCURRENT_QUOTA", title: "并发凭证数已达上限", action: "wait" },
    { code: "E_TURN_BANNED", title: "WebRTC 服务使用受限", action: "contact" },
    { code: "E_TUNNEL_QUOTA", title: "通道创建配额已用尽", action: "none" },
    { code: "E_DOMAIN_CONFLICT", title: "域名冲突", action: "retry" },
    { code: "E_VALIDATION", title: "提交内容有误", action: "fix-input" },
    { code: "E_INVALID_INPUT", title: "提交内容有误", action: "fix-input" },
    { code: "E_USERNAME_TAKEN", title: "用户名已被占用", action: "fix-input" },
    { code: "E_USERNAME_INVALID", title: "用户名格式不符", action: "fix-input" },
    { code: "E_INVITE_INVALID", title: "邀请码无效", action: "fix-input" },
    { code: "E_REGISTRATION_CLOSED", title: "注册已关闭", action: "contact" },
    { code: "E_PASSWORD_CHANGE_REQUIRED", title: "需要先修改初始密码", action: "login" },
    { code: "E_FORBIDDEN", title: "权限不足", action: "back" },
    { code: "E_UNAUTHENTICATED", title: "登录状态已失效", action: "login" },
    { code: "E_NOT_FOUND", title: "内容不存在或已被删除", action: "back" },
    { code: "E_CLOUD_PROVIDER", title: "云服务暂时不可用", action: "retry" },
  ];

  it.each(CASES)("$code → $title / $action", ({ code, title, action }) => {
    const info = errorInfo(apiError(400, code, ""));
    expect(info.title).toBe(title);
    expect(info.action).toBe(action);
    expect(info.code).toBe(code);
    expect(info.message).toBeTruthy();
    expect(info.hint).toBeTruthy();
  });
});

describe("errorInfo：HTTP 状态分型", () => {
  const CASES: Array<{ status: number; title: string; action: ErrorAction }> = [
    { status: 401, title: "登录状态已失效", action: "login" },
    { status: 403, title: "权限不足", action: "back" },
    { status: 404, title: "内容不存在或已被删除", action: "back" },
    { status: 409, title: "操作发生冲突", action: "retry" },
    { status: 429, title: "请求过于频繁", action: "wait" },
    { status: 500, title: "服务暂时不可用", action: "retry" },
    { status: 503, title: "服务暂时不可用", action: "retry" },
    { status: 400, title: "操作失败", action: "retry" },
  ];

  it.each(CASES)(
    "HTTP $status → $title / $action（未知业务码走状态分型）",
    ({ status, title, action }) => {
      const info = errorInfo(apiError(status, "E_SOMETHING_NEW", "服务端原句"));
      expect(info.title).toBe(title);
      expect(info.action).toBe(action);
      expect(info.code).toBe("E_SOMETHING_NEW");
      expect(info.message).toBe("服务端原句");
    },
  );
});

describe("errorInfo：429 / Retry-After", () => {
  it("E_RATE_LIMITED 透传 retryAfterSec，并按秒数生成人话（<60 秒）", () => {
    const info = errorInfo(apiError(429, "E_RATE_LIMITED", "服务端限流", 42));
    expect(info.title).toBe("请求过于频繁");
    expect(info.action).toBe("wait");
    expect(info.retryAfterSec).toBe(42);
    expect(info.hint).toBe("请42 秒后再试。");
    expect(info.message).toBe("请求过于频繁，请42 秒后再试");
  });

  it("E_RATE_LIMITED 的 message 保留本地计算值（不采用服务端原句，历史兼容）", () => {
    const info = errorInfo(apiError(429, "E_RATE_LIMITED", "服务端说稍后再试", 90));
    expect(info.message).toBe("请求过于频繁，请2 分钟后再试");
  });

  it("HTTP 429 无 Retry-After 时默认 60 秒（1 分钟）", () => {
    const info = errorInfo(apiError(429, "E_UNKNOWN", ""));
    expect(info.retryAfterSec).toBe(60);
    expect(info.hint).toBe("请1 分钟后再试。");
  });

  it("E_UNAVAILABLE / 其它业务码的 retryAfterSec 亦透传", () => {
    expect(errorInfo(apiError(503, "E_UNAVAILABLE", "", 42)).retryAfterSec).toBe(42);
    expect(errorInfo(apiError(503, "E_UNAVAILABLE", "")).retryAfterSec).toBeUndefined();
  });
});

describe("errorInfo：网络兜底", () => {
  it("非 ApiError → 网络异常 / retry / code null", () => {
    const info = errorInfo(new Error("boom"));
    expect(info.title).toBe("网络异常");
    expect(info.action).toBe("retry");
    expect(info.code).toBeNull();
    expect(info.message).toBe("网络异常，请稍后重试");
  });

  it("非 Error 值同样兜底（不抛）", () => {
    expect(errorInfo("weird").title).toBe("网络异常");
  });
});

describe("errorInfo：服务端人话原句", () => {
  it("非限流业务码优先采用服务端 message", () => {
    const info = errorInfo(apiError(500, "E_DOMAIN_CONFLICT", "服务端：域名冲突详情"));
    expect(info.message).toBe("服务端：域名冲突详情");
  });

  it("服务端 message 为空时回退分型文案", () => {
    const info = errorInfo(apiError(500, "E_DOMAIN_CONFLICT", ""));
    expect(info.message).toBe("该域名已被占用");
  });
});

describe("errorMessage（既有调用签名兼容）", () => {
  it("429 保持「请求过于频繁，请 N 后再试」文案", () => {
    expect(errorMessage(apiError(429, "E_RATE_LIMITED", "", 30))).toBe(
      "请求过于频繁，请30 秒后再试",
    );
  });

  it("业务码返回其中文消息", () => {
    expect(errorMessage(apiError(403, "E_TURN_BANNED", ""))).toBe(
      "当前账号已被暂停领取 TURN 凭证",
    );
  });

  it("401 返回重新登录提示", () => {
    expect(errorMessage(apiError(401, "E_UNKNOWN", ""))).toBe("登录状态已失效，请重新登录");
  });

  it("网络错误返回网络文案", () => {
    expect(errorMessage(new Error("offline"))).toBe("网络异常，请稍后重试");
  });
});

describe("humanizeErrorMessage（一级视图不泄露英文原文/错误码）", () => {
  it("服务端中文原句优先保留", () => {
    expect(
      humanizeErrorMessage(
        apiError(502, "E_WEBMAIL_UPSTREAM", "邮件服务暂时不可用，请稍后重试"),
        "兜底",
      ),
    ).toBe("邮件服务暂时不可用，请稍后重试");
  });

  it("英文原文不上一级视图：已知业务码回退中文分型", () => {
    expect(
      humanizeErrorMessage(
        apiError(502, "E_UNAVAILABLE", "upstream connect error or disconnect/reset"),
        "兜底",
      ),
    ).toBe("服务暂时不可用，请稍后重试");
  });

  it("未知业务码 + 英文原文回退调用方兜底，错误码仍可由调用方放进技术详情", () => {
    expect(
      humanizeErrorMessage(
        apiError(502, "E_SOMETHING_NEW", "upstream unavailable"),
        "请稍后重试。",
      ),
    ).toBe("请稍后重试。");
  });

  it("非 JSON 5xx 的「请求失败（502）」走统一 5xx 人话", () => {
    expect(
      humanizeErrorMessage(
        apiError(502, "E_INTERNAL", "请求失败（502）"),
        "兜底",
      ),
    ).toBe("服务暂时不可用，请稍后重试");
    expect(
      humanizeErrorMessage(
        apiError(502, "E_INTERNAL", "邮件请求失败（502）"),
        "兜底",
      ),
    ).toBe("服务暂时不可用，请稍后重试");
  });

  it("普通 Error 的中文校验文案保留（不被网络兜底覆盖）", () => {
    expect(humanizeErrorMessage(new Error("请至少填写一个收件人。"), "兜底")).toBe(
      "请至少填写一个收件人。",
    );
  });
});
