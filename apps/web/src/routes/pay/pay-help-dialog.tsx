// FDE2E Hive web —— 交易模块帮助 Modal（feat-pay-help-dialog）
//
// 入口：PayNav 右侧「使用帮助」按钮（所有能进入 /pay 的账号可打开）。
// 两个教程页签，均以「提示词优先、文档其次」组织：
//   1) 绑定渠道：给 AI 操控浏览器的可复制提示词（支付宝个人收款码渠道创建 + 应用绑定渠道），
//      其次是人工步骤清单与字段释义；
//   2) 创建应用后如何使用：给 AI 编码助手的对接提示词（原生 API v1 + perpay:webhook:v1 回调），
//      其次是协议文档（签名、下单、状态、回调验签与 ACK、易支付备选）。
//
// 契约：只读展示 + CopyButton 复制；不改后端。文案中的接口路径/字段名以
// server/internal/paygateway/API.md 与 server/internal/pay/webhooks.go 为准。
import { useState } from "react";
import { BookOpenIcon, CircleHelpIcon, CopyCheckIcon } from "lucide-react";
import type { ReactNode } from "react";

import { CopyButton } from "@/components/blocks/copy-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogFooter,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Separator } from "@/components/ui/separator";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { PAY_TOUCH_BUTTON } from "@/routes/pay/pay-shared";

/** 绑定渠道 AI 提示词（浏览器操控 Agent 可直接复制执行）。 */
export const BIND_CHANNEL_PROMPT = `你在帮我配置 FDE2E Hive 的 PAY 交易渠道与交易应用绑定，请按以下步骤在浏览器中操作，每一步截图确认后再继续：

1. 打开 Hive 管理端交易模块的「渠道」页：https://hive.fde2e.com/pay/channels（若未登录，先在 account.fde2e.com 登录再回跳 hive）。
2. 点击「新建渠道」，渠道类型选「支付宝个人收款码」，按顺序填写：
   - 渠道名称（1–80 字，如：我的支付宝收款码）
   - 支付宝应用 ID（支付宝开放平台网页应用/app 的 AppID，如 2021…）
   - 应用私钥（RSA ≥2048 位 PEM，-----BEGIN PRIVATE KEY----- 开头；来自支付宝开放平台「接口加签方式」的应用私钥）
   - 支付宝公钥（-----BEGIN PUBLIC KEY----- 开头；支付宝开放平台「接口加签方式」里的支付宝公钥，不是应用公钥）
   - 收款码内容（payload）：支付宝收款码二维码的链接文本（https://qr.alipay.com/… 或 alipays://…），不是图片文件
   - 按金额收款码（可选）：每行「金额元=二维码链接」，如 9.99=https://qr.alipay.com/…；给需要唯一应付金额的订单用（每笔订单下单金额=原价，实付=原价-0.01..-0.10 元「幸运红包」或 +0.01..+0.10 元「手续费」；商品二维码池由渠道按金额收款码按价格±0.10 动态过滤）
   - 其余：查账间隔（秒，1–3600，默认 60）、冷却（毫秒，默认 300000）、支付时间窗（秒，默认 600）保持默认即可
3. 点击「创建渠道」；成功后在渠道列表找到该渠道，进入详情页，点「测试连通性」（「测试连通性」需渠道归属账号或有操作能力）确认支付宝账务 API 查账正常。
4. 如需修改渠道配置（例如只补录按金额收款码）：进入渠道详情页 →「渠道配置」→ 点「编辑配置」，只填要修改的字段并保存；留空的字段保持已存值不变（「按金额收款码」要清空时勾选「清空现有按金额收款码」再保存）。
5. 进入「应用」页（https://hive.fde2e.com/pay/apps），打开需要接单的应用（或点「新建应用」创建）：
   - 应用详情 →「基本信息」确认「通知回调域」与「回跳域」均已配置（https，与调用方域名一致，如 https://你的应用域名）
   - 应用详情 →「渠道绑定」→ 点「添加渠道」→ 在下拉里选择上面创建的渠道 →「分配模式」选「固定」（或随机/加权）→ 保持「启用」→ 点「保存绑定」
6. 完成后回报：渠道名称、渠道 id、应用名称、appid、已绑定的渠道与分配模式，以及「测试连通性」的结果（成功/失败原因）。不要在任何输出里回显应用私钥、支付宝公钥全文或任何密钥明文，只说明是否已填写成功。`;

/** 创建应用后如何使用：AI 编码助手对接提示词。 */
export const INTEGRATE_APP_PROMPT = `请在项目中接入 FDE2E PAY 支付（原生 API v1 + webhook 回调）。你需要先把下面这些占位信息替换成真实值（来自 Hive 交易应用详情页）：
- appid（如 app_xxxx）
- API 密钥（pp_api_…，应用详情页「密钥」区点「查看」按需复制；只在服务端保存，绝不进前端/日志/仓库）
- 通知签名密钥（pp_wh_…，同上；验签用）
- 通知回调域 / 回跳域已配置且与下列域名同主机

接口与流程（网关 https://pay.fde2e.com，控制面在 https://hive.fde2e.com）：
1. 服务端创建订单：POST https://pay.fde2e.com/api/v1/orders
   - 认证头：X-PerPay-Client-Id: <appid>；X-PerPay-Timestamp: <Unix 秒>；X-PerPay-Nonce: <32 字节随机数的 base64url（43 字符，无 padding）>；X-PerPay-Signature-Version: v1；X-PerPay-Signature: <64 位小写 hex HMAC-SHA256>
   - 签名原文 8 行（LF 连接、末尾无换行）：PERPAY-HMAC-SHA256 / v1 / 大写 HTTP 方法 / 规范化 target（path + 排序后的 query，如 /api/v1/orders）/ Unix 秒时间戳 / base64url nonce / appid / 原始请求体字节的小写 sha256（空 body 为 e3b0c442…b855）
   - HMAC 的 key 是 API 密钥去掉 pp_api_ 前缀后的 base64url 解码出的 32 字节原始密钥（不是把 pp_api_… 字符串直接当 key）。
   - 请求体（仅接受这些字段，其余 422）：{ merchant_order_no（1–128 字，唯一）, idempotency_key（可选，同 app+key 同载荷重放返回原订单 200，不同载荷 409）, amount_cents（原价，单位分；别名 requested_cents）, currency:"CNY", product_name, note, notify_url（必须与应用的 notification_origin 同 host 且 https）, return_url（必须与 return_origin 同 host 且 https）, metadata（JSON 对象，禁止塞买家 PII） }
   - 响应 data 含 order_id、merchant_order_no、requested_amount_cents、payable_amount_cents（实际应付：原价 −0.01..−0.10 元「幸运红包」或 +0.01..+0.10 元「手续费」）、received_amount_cents、currency、checkout.checkout_url、checkout.status、payment.status、expires_at。
   - 用户扫码支付：把 checkout_url（https://pay.fde2e.com/checkout/<token>）交给买家，页面轮询支付状态并展示收款码；到期后订单自动过期，需要重新下单。
2. 查询/关单：GET /api/v1/orders/{order_id}（或 /api/v1/orders/by-merchant-no/{merchant_order_no}）、POST /api/v1/orders/{order_id}/actions/close（同样需要上述五个签名头）。
3. 接收支付回调（PAYMENT_CONFIRMED）：
   - PAY 会向 notify_url 发 POST，头：X-PerPay-Webhook-Version: 1、X-PerPay-Webhook-Key-Id、X-PerPay-Webhook-Timestamp（Unix 毫秒）、X-PerPay-Webhook-Delivery-Id、X-PerPay-Webhook-Event-Id、X-PerPay-Webhook-Attempt、X-PerPay-Webhook-Signature: v1=<hex>
   - 验签原文 7 行（LF 连接）：perpay:webhook:v1 / key-id / timestamp / delivery-id / event-id / attempt / 原始 body 的小写 sha256；HMAC key 是通知签名密钥去掉 pp_wh_ 前缀后的 base64url 解码 32 字节。时间戳需在 ±5 分钟内。
   - 必须读取原始 body 字节验签（不要先 JSON.parse 再序列化）；body 是 perpay:outbox-event:v2 JSON：event_type（PAYMENT_CONFIRMED / PAYMENT_DISPUTED / REFUND_UPDATED）、event_id、order_id、merchant_order_no、requested_amount_cents、payable_amount_cents、received_amount_cents、currency:"CNY"、payment_status:"CONFIRMED"、payment_basis、order_version、occurred_at 等。
   - 按 order_id/merchant_order_no 幂等入账（同一订单只处理一次），校验 received_amount_cents >= requested_amount_cents 且金额与本地订单一致。
   - 成功必须返回 HTTP 200 + Content-Type: application/json，响应体严格为 4 字段 ACK JSON：{"schema":"perpay:webhook-ack:v1","ack":true,"event_id":"<事件 id>","delivery_id":"<投递 id>"}。非 200/5xx/429/3xx 会退避重试（最多 8 次）；其它 4xx 视为永久失败终止投递。
4. 实现要求：签名/HMAC 用标准库常量时间比较；API 密钥与通知签名密钥放服务端环境变量；nonce 每次请求重新生成并入本地防重放（PAY 侧也会拒重复 nonce，返回 409）；日志与错误里不打印密钥、签名或 body。
5. 如需沿用易支付协议（旧项目迁移）：V1 用 MD5 签名（submit.php / mapi.php / api.php），V2 用 RSA-SHA256（/api/pay/submit|create|query|close），需先在应用详情页「易支付凭据」区写入配置与 epay 商户号（pid）。新项目优先用原生 API v1。

请先给出：① 需要你实现的文件清单与改动点；② 签名函数与验签函数；③ 下单、查询、回调处理与 ACK 路由；④ 本地如何联调（可以先用 Hive 交易应用详情页里的测试能力或 sandbox 参数确认签名原文格式）。`;

/** 行内代码样式（官方背景令牌；不写任意值）。 */
function Code({ children }: { children: ReactNode }) {
  return <code className="rounded bg-muted px-1 py-0.5 font-mono text-foreground">{children}</code>;
}

/** 对接文档要点（与 API.md / webhooks.go 同步；手动阅读用）。 */
const DOC_SECTIONS: Array<{ title: string; body: ReactNode }> = [
  {
    title: "1. 拿凭据（应用详情页）",
    body: (
      <>
        在 <Code>/pay/apps</Code> 打开应用详情页：<Code>基本信息</Code> 区可复制 <Code>appid</Code>，查看
        <Code>通知回调域</Code> / <Code>回跳域</Code>；<Code>密钥</Code> 区点 <Code>查看</Code> 按需展示
        <Code>API 密钥</Code>（pp_api_…）与 <Code>通知签名密钥</Code>（pp_wh_…）明文（需要「查看交易密钥」能力，
        60 秒后自动清除）。<Code>渠道绑定</Code> 区至少绑定一个启用渠道后应用才能下单。
      </>
    ),
  },
  {
    title: "2. 原生 API v1 下单（服务端）",
    body: (
      <>
        <Code>POST https://pay.fde2e.com/api/v1/orders</Code>。五个签名头：
        <Code>X-PerPay-Client-Id</Code>、<Code>X-PerPay-Timestamp</Code>（Unix 秒，±5 分钟）、
        <Code>X-PerPay-Nonce</Code>（32 字节 base64url，43 字符）、<Code>X-PerPay-Signature-Version: v1</Code>、
        <Code>X-PerPay-Signature</Code>（64 位小写 hex）。签名原文 8 行（LF 连接、末尾无换行）：
        <pre className="mt-2 overflow-x-auto rounded-lg bg-muted p-3 text-xs leading-relaxed">
          {"PERPAY-HMAC-SHA256\nv1\n<大写 HTTP 方法>\n<path + 排序后的 query>\n<Unix 秒>\n<base64url nonce>\n<appid>\n<sha256(原始 body)>"}
        </pre>
        HMAC key 为 <Code>pp_api_</Code> 前缀后的 base64url 解码 32 字节原始密钥。请求体白名单字段：
        <Code>merchant_order_no</Code>、<Code>idempotency_key</Code>、<Code>amount_cents</Code>（别名{" "}
        <Code>requested_cents</Code>）、<Code>currency</Code>（仅 CNY）、<Code>product_name</Code>、
        <Code>note</Code>、<Code>notify_url</Code>、<Code>return_url</Code>、<Code>metadata</Code>；其它字段 422，
        请求体 ≤16 KiB。返回 <Code>data.checkout.checkout_url</Code>（买家收款台链接）、
        <Code>payable_amount_cents</Code>（实际应付：原价 −0.01..−0.10 元「幸运红包」或 +0.01..+0.10 元「手续费」）、
        <Code>expires_at</Code>。
      </>
    ),
  },
  {
    title: "3. 查询与关单",
    body: (
      <>
        <Code>GET /api/v1/orders/&#123;order_id&#125;</Code>、
        <Code>GET /api/v1/orders/by-merchant-no/&#123;merchant_order_no&#125;</Code>、
        <Code>POST /api/v1/orders/&#123;order_id&#125;/actions/close</Code>（已确认/争议单不可关，409）。
        全部使用同一套五个签名头；跨应用读取按 404 处理。
      </>
    ),
  },
  {
    title: "4. 支付回调与 ACK",
    body: (
      <>
        PAY 对 <Code>notify_url</Code>（必须与应用的 <Code>通知回调域</Code> 同 host 且 https）发{" "}
        <Code>perpay:webhook:v1</Code> 签名 POST。验签原文 7 行：<Code>perpay:webhook:v1</Code> /{" "}
        <Code>key-id</Code> / <Code>timestamp</Code>（毫秒）/ <Code>delivery-id</Code> /{" "}
        <Code>event-id</Code> / <Code>attempt</Code> / 原始 body 的小写 sha256；HMAC key 为{" "}
        <Code>pp_wh_</Code> 后的 base64url 解码 32 字节。事件体为 <Code>perpay:outbox-event:v2</Code>：{" "}
        <Code>event_type</Code> 取 <Code>PAYMENT_CONFIRMED</Code> / <Code>PAYMENT_DISPUTED</Code> /{" "}
        <Code>REFUND_UPDATED</Code>，带 <Code>order_id</Code>、<Code>merchant_order_no</Code>、三档金额与{" "}
        <Code>payment_status</Code>。处理成功必须返回 HTTP 200 +{" "}
        <Code>application/json</Code>，body 严格为{" "}
        <Code>{'{"schema":"perpay:webhook-ack:v1","ack":true,"event_id":"…","delivery_id":"…"}'}</Code>。
        非 200 或 5xx/429/3xx 会指数退避重试（最多 8 次，总额度受发送限制），其它 4xx 直接终止。
      </>
    ),
  },
  {
    title: "5. 备选：易支付 V1 / V2",
    body: (
      <>
        旧项目可沿用易支付协议：先在应用详情页 <Code>易支付凭据</Code> 区写入 <Code>v1Key</Code> /{" "}
        <Code>v2PrivateKey</Code> / <Code>v2AppPublicKey</Code> 与 <Code>epay 商户号（pid）</Code>。V1：{" "}
        <Code>/submit.php</Code>、<Code>/mapi.php</Code>、<Code>/api.php</Code>（MD5 签名）；V2：{" "}
        <Code>/api/pay/submit|create|query|close</Code>（RSA-SHA256 + ±300s 时间窗）。
      </>
    ),
  },
  {
    title: "6. 渠道与回调域规则",
    body: (
      <>
        下单的 <Code>notify_url</Code> 必须与应用的 <Code>通知回调域</Code> 同主机、<Code>return_url</Code> 必须与{" "}
        <Code>回跳域</Code> 同主机，均须 https（开发环境允许 localhost）；应用未配置回跳域/回调域时下单返回 422{" "}
        <Code>webhook_target_invalid</Code>。未绑定启用渠道返回 422 <Code>pay_channel_unavailable</Code>；
        金额槽位（原价 ±0.10 元，优先幸运红包）耗尽返回 503 <Code>pay_slots_exhausted</Code>（带 Retry-After）。
      </>
    ),
  },
];

function PromptBlock({
  label,
  value,
  testId,
}: {
  label: string;
  value: string;
  testId: string;
}) {
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-1.5 text-sm font-medium">
          <CircleHelpIcon className="size-4 text-muted-foreground" />
          {label}
        </div>
        <CopyButton value={value} label={`复制${label}`} showLabel size="sm" className={PAY_TOUCH_BUTTON} />
      </div>
      <pre
        data-testid={testId}
        className="max-h-72 overflow-auto rounded-lg border bg-muted/50 p-3 text-xs leading-relaxed whitespace-pre-wrap select-text"
      >
        {value}
      </pre>
    </div>
  );
}

function StepList({ items }: { items: Array<{ title: string; detail: string }> }) {
  return (
    <ol className="flex flex-col gap-2 text-sm">
      {items.map((item, index) => (
        <li key={item.title} className="flex gap-2">
          <span className="mt-0.5 inline-flex size-5 shrink-0 items-center justify-center rounded-full border text-xs font-medium">
            {index + 1}
          </span>
          <span className="min-w-0">
            <span className="font-medium">{item.title}</span>
            <span className="block text-xs text-muted-foreground">{item.detail}</span>
          </span>
        </li>
      ))}
    </ol>
  );
}

const CHANNEL_STEPS: Array<{ title: string; detail: string }> = [
  {
    title: "准备支付宝开放平台网页应用",
    detail:
      "在支付宝开放平台创建网页/移动应用，开通「账务查询」相关接口，生成应用 RSA2 密钥对：得到应用私钥（PEM）与支付宝公钥（PEM）。AppID 即支付宝应用 ID。",
  },
  {
    title: "取个人收款码链接",
    detail:
      "支付宝 App → 收钱 → 保存收款码，把二维码内容解析为链接文本（https://qr.alipay.com/… 或 alipays://…）。这是「收款码内容（payload）」，不是图片。",
  },
  {
    title: "按金额收款码（可选）",
    detail:
      "如需按实付金额命中不同收款码：准备多张个人收款码，金额覆盖原价 −0.10..+0.10 元区间（优先原价 −0.01..−0.10 元的「幸运红包」，正向为「手续费」；商品二维码池按价格±0.10 从这些码动态过滤），在渠道表单「按金额收款码」按「9.99=https://qr.alipay.com/…」每行一条录入（最多 1000 条，金额不可重复）。",
  },
  {
    title: "在 Hive 新建渠道",
    detail:
      "「渠道」页 →「新建渠道」→ 渠道类型选「支付宝个人收款码」→ 填渠道名称、支付宝应用 ID、应用私钥、支付宝公钥、收款码内容（及按金额收款码）→「创建渠道」。私钥只写不回显。",
  },
  {
    title: "测试连通性与局部修改",
    detail:
      "渠道列表点进详情页 →「测试连通性」确认查账正常；之后只改按金额收款码时点「编辑配置」，其余四项留空保持不变，或勾选「清空现有按金额收款码」清空。",
  },
  {
    title: "应用绑定渠道",
    detail:
      "「应用」页 → 打开应用（或「新建应用」，填名称/通知回调域/回跳域）→「渠道绑定」→「添加渠道」→ 选渠道、分配模式（固定/随机/加权）、启用 →「保存绑定」。应用需至少绑定一个启用渠道才能下单。",
  },
];

export function PayHelpDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const [tab, setTab] = useState<"channel" | "app">("channel");
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent layout="split" className="sm:max-w-3xl" data-testid="pay-help-dialog">
        <DialogHeader>
          <DialogTitle className="flex items-center gap-2">
            <BookOpenIcon className="size-4 text-muted-foreground" />
            PAY 使用帮助
          </DialogTitle>
          <DialogDescription className="sr-only">
            优先提供可直接复制的 AI 提示词，其次给出人工步骤与协议文档。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <Tabs value={tab} onValueChange={(value) => setTab(value as "channel" | "app")} className="gap-3">
          <TabsList variant="line" aria-label="PAY 帮助主题" className="w-full justify-start">
            <TabsTrigger value="channel" className="max-md:h-11 pointer-coarse:h-11" data-testid="pay-help-tab-channel">
              绑定渠道
            </TabsTrigger>
            <TabsTrigger value="app" className="max-md:h-11 pointer-coarse:h-11" data-testid="pay-help-tab-app">
              创建应用后如何使用
            </TabsTrigger>
          </TabsList>

          <TabsContent value="channel" className="flex flex-col gap-4 pt-1">
            <Alert>
              <CopyCheckIcon />
              <AlertTitle>先复制提示词给 AI 浏览器助手</AlertTitle>
              <AlertDescription>
                把下面整段提示词粘贴给能操控浏览器的 AI（它需要能访问 hive.fde2e.com 并已登录管理员账号）；它会按步骤创建渠道、测试连通性并绑定到应用。
              </AlertDescription>
            </Alert>
            <PromptBlock label="绑定渠道提示词（AI 浏览器助手）" value={BIND_CHANNEL_PROMPT} testId="pay-help-channel-prompt" />
            <Separator />
            <div className="flex flex-col gap-2">
              <div className="text-sm font-medium">人工步骤（也能照着做）</div>
              <StepList items={CHANNEL_STEPS} />
            </div>
            <Separator />
            <div className="flex flex-col gap-2 text-xs text-muted-foreground">
              <div className="text-sm font-medium text-foreground">字段速查</div>
              <p>
                <span className="font-medium text-foreground">应用私钥</span>：支付宝开放平台「接口加签方式」的应用私钥（RSA2 ≥2048 位 PEM，保密，只写不回显）。
              </p>
              <p>
                <span className="font-medium text-foreground">支付宝公钥</span>：同一处配置里的「支付宝公钥」（不是应用公钥）。
              </p>
              <p>
                <span className="font-medium text-foreground">收款码内容（payload）</span>：二维码链接文本；收银台据此渲染二维码。
              </p>
              <p>
                <span className="font-medium text-foreground">按金额收款码</span>：金额=二维码链接，按订单实付金额命中；不命中时回退默认收款码。
              </p>
            </div>
          </TabsContent>

          <TabsContent value="app" className="flex flex-col gap-4 pt-1">
            <Alert>
              <CopyCheckIcon />
              <AlertTitle>先复制提示词给 AI 编码助手</AlertTitle>
              <AlertDescription>
                把下面整段提示词粘贴给负责写代码的 AI。它会实现下单签名、收银台跳转、回调验签与 ACK；记得把提示词里的 appid、API 密钥、通知签名密钥占位替换为应用详情页的真实值（密钥只放服务端环境变量）。
              </AlertDescription>
            </Alert>
            <PromptBlock label="应用对接提示词（AI 编码助手）" value={INTEGRATE_APP_PROMPT} testId="pay-help-app-prompt" />
            <Separator />
            <div className="flex flex-col gap-3">
              <div className="text-sm font-medium">对接文档</div>
              {DOC_SECTIONS.map((section) => (
                <div key={section.title} className="flex flex-col gap-1 text-sm">
                  <div className="font-medium">{section.title}</div>
                  <div className="text-xs leading-relaxed text-muted-foreground">
                    {section.body}
                  </div>
                </div>
              ))}
            </div>
          </TabsContent>
        </Tabs>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
