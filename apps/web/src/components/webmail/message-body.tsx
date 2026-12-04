// FDE2E Hive web —— Webmail 读信正文（HTML 安全渲染 + 引用折叠 + 远程图片提示）
//
// 安全边界（design.md §5）：BFF 已 sanitize HTML；客户端仍用 sandbox iframe（无脚本）
// + CSP `default-src 'none'` 渲染。远程图片默认被 CSP 拦截；用户显式加载后由 BFF
// 代理同源图片（img-src 'self'），不在前端直接请求外域。纯文本正文不走 iframe。
import { useEffect, useMemo, useRef, useState } from "react";
import { ChevronDownIcon, ImageOffIcon } from "lucide-react";

import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import type { WebmailRemoteImages } from "@/lib/webmail-api";

import { splitQuotedContent } from "./webmail-utils";

type ThemeColors = {
  foreground: string;
  background: string;
  muted: string;
  border: string;
  link: string;
};

function cssValue(value: string, fallback: string): string {
  const trimmed = value.trim();
  if (!trimmed) return fallback;
  // 令牌值来自本仓 stylesheet；仍去掉可能提前闭合声明的字符。
  return trimmed.replace(/[;{}"'<>]/g, "");
}

function readThemeColors(): ThemeColors {
  if (typeof window === "undefined") {
    return { foreground: "CanvasText", background: "Canvas", muted: "GrayText", border: "GrayText", link: "LinkText" };
  }
  const styles = window.getComputedStyle(document.documentElement);
  return {
    foreground: cssValue(styles.getPropertyValue("--foreground"), "CanvasText"),
    background: cssValue(styles.getPropertyValue("--background"), "Canvas"),
    muted: cssValue(styles.getPropertyValue("--muted-foreground"), "GrayText"),
    border: cssValue(styles.getPropertyValue("--border"), "GrayText"),
    link: cssValue(styles.getPropertyValue("--color-info"), "LinkText"),
  };
}

/** 构造 iframe 文档：CSP 阻断脚本/表单/外域图片，只允许同源代理图片与内联样式。 */
export function buildSandboxDocument(html: string, colors: ThemeColors): string {
  const csp = [
    "default-src 'none'",
    "img-src 'self' data: blob: cid:",
    "style-src 'unsafe-inline'",
    "font-src data:",
    "media-src 'none'",
    "frame-src 'none'",
    "form-action 'none'",
    "base-uri 'none'",
  ].join("; ");
  return `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="${csp}">
<meta name="referrer" content="no-referrer">
<base target="_blank">
<style>
  :root { color-scheme: light dark; }
  html, body { margin: 0; padding: 0; background: ${colors.background}; color: ${colors.foreground};
    font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Hiragino Sans GB",
      "Microsoft YaHei UI", "Segoe UI", sans-serif; font-size: 14px; line-height: 1.7; }
  body { overflow-wrap: anywhere; }
  a { color: ${colors.link}; text-decoration: underline; text-underline-offset: 2px; }
  img { max-width: 100%; height: auto; }
  blockquote { margin: 0.85em 0; padding-left: 0.85em; border-left: 2px solid ${colors.border};
    color: ${colors.muted}; }
  pre { white-space: pre-wrap; overflow-wrap: anywhere; }
  table { max-width: 100%; border-collapse: collapse; }
  td, th { padding: 4px 6px; border: 1px solid ${colors.border}; }
  h1, h2, h3, h4 { line-height: 1.3; margin: 0.9em 0 0.45em; }
  p { margin: 0 0 0.85em; }
  ul, ol { padding-left: 1.4em; }
</style>
</head>
<body>${html}</body>
</html>`;
}

function SandboxedHtml({ html }: { html: string }) {
  const frameRef = useRef<HTMLIFrameElement>(null);
  const [height, setHeight] = useState(280);
  const srcDoc = useMemo(() => buildSandboxDocument(html, readThemeColors()), [html]);

  const measure = () => {
    try {
      const body = frameRef.current?.contentDocument?.body;
      if (!body) return;
      const next = Math.max(48, Math.min(6000, body.scrollHeight + 8));
      setHeight(next);
    } catch {
      /* 沙箱/跨域情况下无法测量：保留默认高度，正文仍可滚动查看 */
    }
  };

  useEffect(() => {
    const timer = window.setTimeout(measure, 300);
    return () => window.clearTimeout(timer);
  }, [srcDoc]);

  return (
    <iframe
      ref={frameRef}
      title="邮件正文"
      sandbox="allow-same-origin"
      referrerPolicy="no-referrer"
      srcDoc={srcDoc}
      onLoad={measure}
      className="w-full rounded-lg border-0 bg-transparent"
      style={{ height }}
    />
  );
}

export function MessageBody({
  htmlBody,
  textBody,
  remoteImages,
  onLoadRemoteImages,
  remoteImagesPending,
}: {
  htmlBody?: string | null;
  textBody?: string | null;
  remoteImages?: WebmailRemoteImages | null;
  onLoadRemoteImages?: () => void;
  remoteImagesPending?: boolean;
}) {
  const content = useMemo(
    () => splitQuotedContent({ htmlBody, textBody }),
    [htmlBody, textBody],
  );
  const blocked = remoteImages?.blockedCount ?? 0;
  const showImageNotice = blocked > 0 && !remoteImages?.allowed;

  return (
    <div className="flex flex-col gap-3">
      {showImageNotice ? (
        <Alert>
          <ImageOffIcon />
          <AlertTitle>远程图片已拦截</AlertTitle>
          <AlertDescription>
            这封邮件引用了 {blocked} 张外部图片。加载后发件人可能获知你的 IP 与打开时间；图片会经 Hive
            代理加载，不发回发件人服务器。
          </AlertDescription>
          {onLoadRemoteImages ? (
            <AlertAction>
              <Button
                variant="outline"
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={onLoadRemoteImages}
                disabled={remoteImagesPending}
              >
                {remoteImagesPending ? "加载中…" : "加载远程图片"}
              </Button>
            </AlertAction>
          ) : null}
        </Alert>
      ) : null}

      {content.mainHtml ? (
        <SandboxedHtml html={content.mainHtml} />
      ) : content.mainText ? (
        <div className="whitespace-pre-wrap break-words text-sm leading-relaxed text-foreground/90">
          {content.mainText}
        </div>
      ) : (
        <p className="text-sm text-muted-foreground">这封邮件没有可显示的正文。</p>
      )}

      {content.quoteText ? (
        <Collapsible>
          <CollapsibleTrigger
            render={
              <Button
                variant="ghost"
                size="sm"
                className="self-start text-muted-foreground max-md:h-11 pointer-coarse:h-11"
              />
            }
          >
            <ChevronDownIcon className="transition-transform data-[panel-open]:rotate-180" />
            显示引用内容
          </CollapsibleTrigger>
          <CollapsibleContent>
            <pre className="mt-2 max-h-80 overflow-auto rounded-lg border bg-muted/30 p-3 text-xs leading-relaxed whitespace-pre-wrap text-muted-foreground">
              {content.quoteText}
            </pre>
          </CollapsibleContent>
        </Collapsible>
      ) : null}
    </div>
  );
}
