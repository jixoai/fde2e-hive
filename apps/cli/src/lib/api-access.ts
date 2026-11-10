/**
 * 把 CommandContext 接到请求运行时（唯一请求路径出入口）：
 *   baseUrl = HIVE_API_URL → HIVE_API_BASE_URL → 项目配置 → 全局配置 → 默认
 *   token   = 显式注入（登录校验用）＞ HIVE_API_TOKEN ＞ 存储凭据
 * 未认证不在此报错（读命令可能不需要凭据；报错由服务端 401 → 错误块指路）。
 */
import { ApiClient, resolveApiBaseUrl } from "./api.ts";
import { readGlobalConfig } from "./config.ts";
import { resolveToken, type AuthSource, type StoredCredentials } from "./credentials.ts";
import { loadProjectConfig, projectApiBaseUrl } from "./project-config.ts";
import type { CommandContext } from "./runtime/types.ts";

export type ApiAccess = {
  client: ApiClient;
  baseUrl: string;
  token: string | undefined;
  authSource: AuthSource;
  credentials: StoredCredentials | null;
};

export async function resolveAuthContext(ctx: CommandContext): Promise<{
  baseUrl: string;
  token: string | undefined;
  authSource: AuthSource;
  credentials: StoredCredentials | null;
}> {
  const projectConfig = await loadProjectConfig(ctx.cwd);
  const globalConfig = readGlobalConfig(ctx.env);
  const baseUrl = resolveApiBaseUrl({
    env: ctx.env,
    projectConfigApiBaseUrl: projectApiBaseUrl(projectConfig),
    globalConfigApiBaseUrl: globalConfig.apiBaseUrl,
  });
  const resolution = resolveToken(ctx.env);
  return {
    baseUrl,
    token: resolution.token,
    authSource: resolution.source,
    credentials: resolution.credentials,
  };
}

/** 打开 API 客户端（含凭据解析与脱敏 debug 行） */
export async function openApi(ctx: CommandContext): Promise<ApiAccess> {
  const { baseUrl, token, authSource, credentials } = await resolveAuthContext(ctx);
  const client = new ApiClient({
    baseUrl,
    token,
    fetchImpl: ctx.fetchImpl,
    userAgent: `hive-cli/${ctx.version}`,
    debug: ctx.debug ? (line) => ctx.stderr.write(`${line}\n`) : undefined,
  });
  return { client, baseUrl, token, authSource, credentials };
}

/** 用显式令牌构造客户端（auth login 的 whoami 校验路径，不读存储凭据） */
export async function openApiWithToken(ctx: CommandContext, token: string): Promise<ApiAccess> {
  const projectConfig = await loadProjectConfig(ctx.cwd);
  const globalConfig = readGlobalConfig(ctx.env);
  const baseUrl = resolveApiBaseUrl({
    env: ctx.env,
    projectConfigApiBaseUrl: projectApiBaseUrl(projectConfig),
    globalConfigApiBaseUrl: globalConfig.apiBaseUrl,
  });
  const client = new ApiClient({
    baseUrl,
    token,
    fetchImpl: ctx.fetchImpl,
    userAgent: `hive-cli/${ctx.version}`,
    debug: ctx.debug ? (line) => ctx.stderr.write(`${line}\n`) : undefined,
  });
  return { client, baseUrl, token, authSource: "none", credentials: null };
}
