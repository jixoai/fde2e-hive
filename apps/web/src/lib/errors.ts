// FDE2E Hive web —— 通用错误呈现（错误信封 → 人话分型）
//
// 单一分型入口 `errorInfo(error)`：401/403/404/409/429/5xx/网络 → {title, hint, action}
// （design §8「错误分型」）。页面只消费分型结果，不再各自判断错误码。
// `errorMessage()` 保留原签名与语义（现有页面调用不能破）。
import { ApiError } from "@/lib/api";

/** 建议动作（页面据此决定主按钮；Wave 2 逐页接入）。 */
export type ErrorAction = "login" | "back" | "retry" | "wait" | "contact" | "fix-input" | "none";

export type ErrorInfo = {
  /** 人话标题（一级视图）。 */
  title: string;
  /** 一句原因 + 建议动作。 */
  hint: string;
  action: ErrorAction;
  /** 429/配额类错误的等待秒数（来自 Retry-After）。 */
  retryAfterSec?: number;
  /** 机器可读错误码；只应进「技术详情」折叠区。 */
  code: string | null;
  /** 服务端人话原句；没有则用 title。 */
  message: string;
};

const NETWORK: ErrorInfo = {
  title: "网络异常",
  hint: "无法连接到服务器，请检查网络后重试。",
  action: "retry",
  code: null,
  message: "网络异常，请稍后重试",
};

/** 已知业务错误码优先于 HTTP 状态（语义更具体）。 */
function byCode(code: string, retryAfterSec: number | null): ErrorInfo | null {
  switch (code) {
    case "E_UNAVAILABLE":
      return {
        title: "服务暂时不可用",
        hint: "服务端暂时无法响应，请稍后重试；持续出现请联系管理员。",
        action: "retry",
        retryAfterSec: retryAfterSec ?? undefined,
        code,
        message: "服务暂时不可用，请稍后重试",
      };
    case "E_RATE_LIMITED":
      return rateLimited(retryAfterSec, code);
    case "E_TURN_DAILY_QUOTA":
      return {
        title: "今日 TURN 凭证配额已用尽",
        hint: "配额按 24 小时滚动窗口重置，请稍后再试。",
        action: "wait",
        retryAfterSec: retryAfterSec ?? undefined,
        code,
        message: "24 小时 TURN 凭证签发额度已用尽",
      };
    case "E_TURN_CONCURRENT_QUOTA":
      return {
        title: "并发凭证数已达上限",
        hint: "旧的临时凭证到期释放后即可再次领取。",
        action: "wait",
        retryAfterSec: retryAfterSec ?? undefined,
        code,
        message: "并发 TURN 凭证数已达上限",
      };
    case "E_TURN_BANNED":
      return {
        title: "WebRTC 服务使用受限",
        hint: "当前账号被暂停领取 TURN 凭证，请联系管理员。",
        action: "contact",
        code,
        message: "当前账号已被暂停领取 TURN 凭证",
      };
    case "E_TUNNEL_QUOTA":
      return {
        title: "通道创建配额已用尽",
        hint: "今日创建次数已达上限，请明天再试或联系管理员。",
        action: "none",
        code,
        message: "24 小时内创建通道数量已达上限",
      };
    case "E_DOMAIN_CONFLICT":
      return {
        title: "域名冲突",
        hint: "该域名已被占用，请换一个服务名或稍后重试。",
        action: "retry",
        code,
        message: "该域名已被占用",
      };
    case "E_VALIDATION":
    case "E_INVALID_INPUT":
      return {
        title: "提交内容有误",
        hint: "请检查表单中的必填项与格式后重试。",
        action: "fix-input",
        code,
        message: "提交内容未通过校验",
      };
    case "E_USERNAME_TAKEN":
      return {
        title: "用户名已被占用",
        hint: "换一个用户名再试；用户名创建后不可修改。",
        action: "fix-input",
        code,
        message: "该用户名已被占用",
      };
    case "E_USERNAME_INVALID":
      return {
        title: "用户名格式不符",
        hint: "按页面提示的格式（小写字母、数字、长度限制）修改后重试。",
        action: "fix-input",
        code,
        message: "用户名格式不符合要求",
      };
    case "E_INVITE_INVALID":
      return {
        title: "邀请码无效",
        hint: "邀请码可能已被使用、过期或吊销；请向邀请注册发起人索取新的邀请码。",
        action: "fix-input",
        code,
        message: "邀请码无效或已失效",
      };
    case "E_REGISTRATION_CLOSED":
      return {
        title: "注册已关闭",
        hint: "当前站点不开放自助注册；请联系管理员代为开通账号。",
        action: "contact",
        code,
        message: "当前未开放注册",
      };
    case "E_PASSWORD_CHANGE_REQUIRED":
      return {
        title: "需要先修改初始密码",
        hint: "完成首次改密后即可继续使用；这是账号安全策略。",
        action: "login",
        code,
        message: "需要先修改初始密码",
      };
    case "E_FORBIDDEN":
      return {
        title: "权限不足",
        hint: "当前账号没有执行此操作的权限；请联系管理员确认能力分配。",
        action: "back",
        code,
        message: "当前账号没有执行此操作的权限",
      };
    case "E_UNAUTHENTICATED":
      return {
        title: "登录状态已失效",
        hint: "请重新登录后再试。",
        action: "login",
        code,
        message: "登录状态已失效，请重新登录",
      };
    case "E_NOT_FOUND":
      return {
        title: "内容不存在或已被删除",
        hint: "返回列表确认对象是否仍然存在。",
        action: "back",
        code,
        message: "内容不存在或已被删除",
      };
    /* 应用集成（Bugsink/Skills BFF）：上游错误原文不上一级视图，只给影响面与下一步。 */
    case "E_APP_NOT_CONFIGURED":
      return {
        title: "应用尚未接入",
        hint: "该应用还没有完成 Hive 侧配置；请联系管理员开通后再回来。",
        action: "contact",
        code,
        message: "该应用尚未接入 Hive",
      };
    case "E_APP_UNAVAILABLE":
      return {
        title: "应用暂时不可用",
        hint: "应用服务暂时无法响应；Hive 其它功能不受影响，请稍后重试。",
        action: "retry",
        code,
        message: "应用暂时不可用，请稍后重试",
      };
    case "E_APP_UPSTREAM_DENIED":
      return {
        title: "应用拒绝了本次访问",
        hint: "Hive 的应用凭据缺少该操作所需能力；请联系管理员补充应用侧授权。",
        action: "contact",
        code,
        message: "应用拒绝了本次访问",
      };
    /* 云资源（feat-cloud-resource-ucloud）：502/503 固定文案，不透出上游 Message。 */
    case "E_CLOUD_PROVIDER":
      return {
        title: "云服务暂时不可用",
        hint: "云资源上游暂时无法响应；请稍后重试，持续出现请联系管理员核对 UCloud 凭据与权限。",
        action: "retry",
        code,
        message: "云服务暂时不可用，请稍后重试。",
      };
    default:
      return null;
  }
}

function rateLimited(retryAfterSec: number | null, code: string | null): ErrorInfo {
  const seconds = retryAfterSec ?? 60;
  const wait = seconds < 60 ? `${seconds} 秒` : `${Math.ceil(seconds / 60)} 分钟`;
  return {
    title: "请求过于频繁",
    hint: `请${wait}后再试。`,
    action: "wait",
    retryAfterSec: seconds,
    code,
    message: `请求过于频繁，请${wait}后再试`,
  };
}

function byStatus(status: number, code: string | null): ErrorInfo {
  if (status === 401) {
    return {
      title: "登录状态已失效",
      hint: "请重新登录后再试。",
      action: "login",
      code,
      message: "登录状态已失效，请重新登录",
    };
  }
  if (status === 403) {
    return {
      title: "权限不足",
      hint: "当前账号没有执行此操作的权限；请联系管理员确认能力分配。",
      action: "back",
      code,
      message: "当前账号没有执行此操作的权限",
    };
  }
  if (status === 404) {
    return {
      title: "内容不存在或已被删除",
      hint: "返回列表确认对象是否仍然存在。",
      action: "back",
      code,
      message: "内容不存在或已被删除",
    };
  }
  if (status === 409) {
    return {
      title: "操作发生冲突",
      hint: "数据已被他人修改，请刷新后重试。",
      action: "retry",
      code,
      message: "数据已被他人修改，请刷新后重试",
    };
  }
  if (status === 429) {
    return rateLimited(null, code);
  }
  if (status >= 500) {
    return {
      title: "服务暂时不可用",
      hint: "服务端暂时无法响应，请稍后重试；持续出现请联系管理员。",
      action: "retry",
      code,
      message: "服务暂时不可用，请稍后重试",
    };
  }
  return {
    title: "操作失败",
    hint: "请稍后重试；持续出现请联系管理员。",
    action: "retry",
    code,
    message: "请求失败，请稍后重试",
  };
}

/**
 * 错误 → 分型（标题 / 原因与建议 / 动作 / 等待秒数 / 错误码）。
 * 业务码优先（E_UNAVAILABLE 等），其次 HTTP 状态，最后网络兜底。
 */
export function errorInfo(error: unknown): ErrorInfo {
  if (error instanceof ApiError) {
    const coded = byCode(error.code, error.retryAfterSec);
    if (coded) {
      /* 限流的「请 N 后再试」由本地按 Retry-After 计算，保留计算值（历史行为）；
       * 其余业务码以服务端人话原句为准。 */
      const keepComputed = error.code === "E_RATE_LIMITED";
      return {
        ...coded,
        message: keepComputed ? coded.message : error.message || coded.message,
        retryAfterSec: error.retryAfterSec ?? coded.retryAfterSec,
      };
    }
    const status = byStatus(error.status, error.code);
    return { ...status, message: error.message || status.message };
  }
  return NETWORK;
}

/**
 * 兼容签名：错误 → 一句人话（历史页面直接渲染它）。
 * 429 保持原有「请求过于频繁，请 N 后再试」文案。
 */
export function errorMessage(error: unknown): string {
  return errorInfo(error).message;
}

function hasCJK(value: string): boolean {
  return /[\u3400-\u9fff]/.test(value);
}

/**
 * 一级视图用人话：优先保留服务端中文业务原句，其次用错误码/状态分型，
 * 最后退回调用方给的兜底文案。英文原文、内部 slug 与 `E_*` 码不再当主文案；
 * 需要排查时仍可由调用方把 code/details 放进「技术详情」。
 */
export function humanizeErrorMessage(error: unknown, fallback: string): string {
  /* apiFetch/webmailFetch 对非 JSON 错误没有业务原句，兜底串不应绕过状态分型。 */
  if (
    error instanceof ApiError &&
    /^(?:邮件)?请求失败（\d{3}）$/.test(error.message)
  ) {
    return byStatus(error.status, error.code).message;
  }
  if (error instanceof Error && hasCJK(error.message)) return error.message;
  const info = errorInfo(error);
  if (info.message && hasCJK(info.message)) return info.message;
  if (error instanceof ApiError) {
    const coded = byCode(error.code, error.retryAfterSec);
    if (coded && hasCJK(coded.message)) return coded.message;
  }
  return fallback;
}
