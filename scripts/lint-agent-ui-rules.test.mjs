// agent-ui lint 规则自测（3 条新规则：no-app-icon-crop / no-tabs-geometry-override / require-app-nav-icon）
//
// 运行：node --test scripts/lint-agent-ui-rules.test.mjs
// 用仓库内已安装的 oxlint（vite-plus 邻接依赖）对 mkdtemp 临时 fixture 断言：坏样例逐条报 error、
// 好样例 0 error。fixture 不落仓（临时目录跑完删除），不触真实后端。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(HERE, "..");
const PLUGIN = path.join(REPO_ROOT, "tools/lint/agent-ui-plugin.mjs");

function findOxlint() {
  const candidates = [
    path.join(REPO_ROOT, "node_modules/.pnpm/node_modules/oxlint/bin/oxlint"),
    path.join(REPO_ROOT, "node_modules/oxlint/bin/oxlint"),
  ];
  const hit = candidates.find((candidate) => fs.existsSync(candidate));
  assert.ok(hit, `找不到 oxlint 可执行文件（已查：${candidates.join(", ")}）`);
  return hit;
}

const OXLINT = findOxlint();

function withFixture(files, callback) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "agent-ui-lint-"));
  try {
    fs.writeFileSync(
      path.join(dir, ".oxlintrc.json"),
      JSON.stringify(
        {
          jsPlugins: [PLUGIN],
          rules: {
            "agent-ui/no-app-icon-crop": "error",
            "agent-ui/no-tabs-geometry-override": "error",
            "agent-ui/require-app-nav-icon": "error",
            "agent-ui/require-external-app-links": "error",
            "agent-ui/external-link-rel": "error",
          },
        },
        null,
        2,
      ),
    );
    const paths = [];
    for (const [rel, content] of Object.entries(files)) {
      const abs = path.join(dir, rel);
      fs.mkdirSync(path.dirname(abs), { recursive: true });
      fs.writeFileSync(abs, content);
      paths.push(abs);
    }
    return callback(dir, paths);
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

function runOxlint(dir, paths) {
  const result = spawnSync(OXLINT, ["-c", path.join(dir, ".oxlintrc.json"), ...paths], {
    encoding: "utf8",
  });
  return {
    status: result.status,
    output: `${result.stdout ?? ""}\n${result.stderr ?? ""}`,
  };
}

function ruleCount(output, rule) {
  const escaped = rule.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  return (output.match(new RegExp(`agent-ui\\(${escaped}\\)`, "g")) ?? []).length;
}

/* ———————————————————————————— no-app-icon-crop ———————————————————————————— */

test("no-app-icon-crop：AppIcon className 带 rounded-*/overflow-hidden/object-cover → error", () => {
  withFixture(
    {
      "src/BadIcon.tsx": `import { AppIcon } from "@/components/blocks/app-icon";
export function BadIcon() {
  return (
    <div>
      <AppIcon appKey="chat" className="size-8 rounded-xl" />
      <AppIcon appKey="chat" className="size-8 overflow-hidden" />
      <AppIcon appKey="chat" className="size-8 object-cover" />
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, `坏样例应退出非 0：${output}`);
      assert.equal(ruleCount(output, "no-app-icon-crop"), 3, output);
    },
  );
});

test("no-app-icon-crop：裸 img 使用 /icons/ 或 appIconUrl、手写 data-slot=app-icon → error", () => {
  withFixture(
    {
      "src/BadRaw.tsx": `import { appIconUrl } from "@/lib/app-icon";
export function BadRaw({ key }: { key: string }) {
  return (
    <div>
      <img src="/icons/chat/64.png" alt="" />
      <img src={appIconUrl("chat", 64)} alt="" />
      <span data-slot="app-icon" className="size-10 rounded-xl">tile</span>
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "no-app-icon-crop"), 3, output);
    },
  );
});

test("no-app-icon-crop：经变量/模板/表达式 className 与 iconSource 间接 img src 也报错", () => {
  withFixture(
    {
      "src/BadIndirect.tsx": `import { appIconUrl } from "@/lib/app-icon";
import { iconSource } from "@/routes/admin/center-page";
const source = iconSource(app, icon);
const taintedImg = \`/icons/\${key}/64.png\`;
export function BadIndirect({ cls, key }: { cls: string; key: string }) {
  const conditional = cls ? "rounded-xl" : "";
  const templated = \`size-8 \${cls} rounded-xl\`;
  const arr = ["size-8", cls ? "rounded-xl" : ""];
  const obj = { "overflow-hidden": Boolean(cls), "size-8": true };
  return (
    <div>
      <img src={source} alt="" />
      <img src={taintedImg} alt="" />
      <img src={appIconUrl("chat", 64)} alt="" />
      <AppIcon appKey="chat" className={conditional} />
      <AppIcon appKey="chat" className={templated} />
      <AppIcon appKey="chat" className={cn("size-8", cls ? "rounded-xl" : "")} />
      <AppIcon appKey="chat" className={clsx(obj)} />
      <AppIcon appKey="chat" className={arr.includes(cls) ? "object-cover" : "size-8"} />
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      /* 3 个 img + 5 个 AppIcon 裁剪类各一条 error。 */
      assert.equal(ruleCount(output, "no-app-icon-crop"), 8, output);
    },
  );
});

test("no-app-icon-crop：AppIcon 合法用法、app-icon.tsx 自身 img 与标准件定义不报错", () => {
  withFixture(
    {
      "src/components/blocks/app-icon.tsx": `export function AppIcon({ appKey }: { appKey: string }) {
  return <span data-slot="app-icon"><img src={"/icons/" + appKey + "/64.png"} alt="" className="size-full object-contain" /></span>;
}
`,
      "src/GoodIcon.tsx": `import { AppIcon } from "@/components/blocks/app-icon";
export function GoodIcon() {
  return <AppIcon appKey="chat" className="size-8" inline />;
}
`,
      "src/OtherImage.tsx": `export function OtherImage() {
  return <img src="/account-icon/icon-256.png" alt="" className="size-8 object-contain" />;
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "no-app-icon-crop"), 0, output);
    },
  );
});

/* ———————————————————————————— no-tabs-geometry-override ———————————————————————————— */

test("no-tabs-geometry-override：h-auto / flex-wrap / max-md:h- / max-md:min-h- / min-h- → error", () => {
  withFixture(
    {
      "src/BadTabs.tsx": `import { TabsList, TabsTrigger } from "@/components/ui/tabs";
const TOUCH = "max-md:h-11 pointer-coarse:h-11";
export function BadTabs() {
  return (
    <div>
      <TabsList className="h-auto max-w-full flex-wrap">
        <TabsTrigger value="a" className="max-md:min-h-11 pointer-coarse:min-h-11">A</TabsTrigger>
        <TabsTrigger value="b" className="max-md:h-11">B</TabsTrigger>
        <TabsTrigger value="c" className={TOUCH}>C</TabsTrigger>
      </TabsList>
      <TabsList className="min-h-11">D</TabsList>
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "no-tabs-geometry-override"), 5, output);
    },
  );
});

test("no-tabs-geometry-override：page-tabs.tsx 标准件与卡片/对话框默认 Tabs 不报错", () => {
  withFixture(
    {
      "src/components/blocks/page-tabs.tsx": `import { TabsList } from "@/components/ui/tabs";
const LIST = "h-8 max-md:h-12 p-0 border-b border-transparent w-fit max-w-full min-w-0 justify-start overflow-x-auto";
export function PageTabs() {
  return <TabsList className={LIST}><span /></TabsList>;
}
`,
      "src/GoodTabs.tsx": `import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
export function GoodTabs() {
  return (
    <Tabs value="a">
      <TabsList variant="line" aria-label="视图" className="max-w-full">
        <TabsTrigger value="a">A</TabsTrigger>
      </TabsList>
    </Tabs>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "no-tabs-geometry-override"), 0, output);
    },
  );
});

/* ———————————————————————————— require-app-nav-icon ———————————————————————————— */

test("require-app-nav-icon：有 appKey 又写 icon、应用组已知应用缺 appKey → error", () => {
  withFixture(
    {
      "src/components/blocks/nav-items.ts": `import { InboxIcon, WalletIcon } from "lucide-react";
export const GROUPS = [
  {
    label: "应用",
    items: [
      { title: "交易", url: "/pay", appKey: "pay", icon: WalletIcon },
      { title: "联系线索", url: "/contact", icon: InboxIcon },
    ],
  },
  {
    label: "系统",
    items: [{ title: "API 令牌", url: "/tokens", icon: InboxIcon }],
  },
];
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "require-app-nav-icon"), 2, output);
    },
  );
});

test("require-app-nav-icon：有 appKey 不写 icon、/apps 目录与非应用组条目走 lucide → 0 error", () => {
  withFixture(
    {
      "src/components/blocks/nav-items.ts": `import { InboxIcon, LayoutGridIcon } from "lucide-react";
export const GROUPS = [
  {
    label: "应用",
    items: [
      { title: "应用目录", url: "/apps", icon: LayoutGridIcon },
      { title: "交易", url: "/pay", appKey: "pay" },
      { title: "联系线索", url: "/contact", appKey: "contact" },
      { title: "短信服务", url: "/sms", icon: InboxIcon },
    ],
  },
  {
    label: "系统",
    items: [{ title: "API 令牌", url: "/tokens", icon: InboxIcon }],
  },
];
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "require-app-nav-icon"), 0, output);
    },
  );
});


test("require-external-app-links：/apps 目录引用 adminApps / AppManageDialog / 管理应用 → 报 error；外部注册表合法 → 0 error", () => {
  withFixture(
    {
      "src/routes/admin/apps-catalog-page.tsx": `export function AdminAppsPage() {
  const q = api.adminApps();
  return <div>管理应用</div>;
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.ok(ruleCount(output, "require-external-app-links") >= 1, output);
    },
  );
  withFixture(
    {
      "src/lib/app-directory.ts": `export const EXTERNAL_APP_DIRECTORY = [
  { key: "chat", origin: () => "https://chat.fde2e.com" },
  { key: "tokenapi", origin: () => envOrigin("VITE_TOKENAPI_ORIGIN", "https://token-api.fde2e.com") },
];
`,
      "src/routes/admin/apps-catalog-page.tsx": `export function AdminAppsPage() {
  const items = EXTERNAL_APP_DIRECTORY.map((entry) => ({ entry, href: externalUrl(entry) }));
  return <AppDirectoryCard href={items[0]?.href ?? null} />;
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "require-external-app-links"), 0, output);
    },
  );
  withFixture(
    {
      "src/lib/app-directory.ts": `export const EXTERNAL_APP_DIRECTORY = [
  { key: "bad", origin: () => "https://hive.fde2e.com/apps" },
];
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "require-external-app-links"), 1, output);
    },
  );
  withFixture(
    {
      "src/lib/app-directory.ts": `export const EXTERNAL_APP_DIRECTORY = [
  { key: "bad", origin: () => envOrigin("VITE_X", "http://chat.fde2e.com") },
];
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "require-external-app-links"), 1, output);
    },
  );
  for (const bad of ['"/relative"', '"javascript:alert(1)"', '"https://alpha-hive.fde2e.com"', '"chat.fde2e.com"']) {
    withFixture(
      {
        "src/lib/app-directory.ts": `export const EXTERNAL_APP_DIRECTORY = [
  { key: "bad", origin: () => ${bad} },
];
`,
      },
      (dir, paths) => {
        const { status, output } = runOxlint(dir, paths);
        assert.ok(status !== 0, `坏样例 ${bad} 应报 error：${output}`);
        assert.equal(ruleCount(output, "require-external-app-links"), 1, output);
      },
    );
  }
  withFixture(
    {
      "src/lib/app-directory.ts": `export const EXTERNAL_APP_DIRECTORY = [
  { key: "tokenapi", origin: () => envOrigin("VITE_TOKENAPI_ORIGIN", "https://token-api.fde2e.com") },
  { key: "chat", origin: () => chatOrigin() },
];
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "require-external-app-links"), 0, output);
    },
  );
});

test("external-link-rel：target=_blank 缺 rel / rel 不含 noopener|noreferrer → error；rel 合法 / 经 ExternalAppLink → 0 error", () => {
  withFixture(
    {
      "src/routes/x.tsx": `export function X() {
  return (
    <div>
      <a href="https://chat.fde2e.com" target="_blank">bad</a>
      <a href="https://chat.fde2e.com" target="_blank" rel="external">bad</a>
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.ok(status !== 0, output);
      assert.equal(ruleCount(output, "external-link-rel"), 2, output);
    },
  );
  withFixture(
    {
      "src/routes/x.tsx": `const REL = "noopener noreferrer";
export function X() {
  return (
    <div>
      <a href="https://chat.fde2e.com" target="_blank" rel="noopener noreferrer">ok</a>
      <a href="https://chat.fde2e.com" target="_blank" rel={REL}>ok</a>
      <a href="/pay">internal</a>
    </div>
  );
}
`,
    },
    (dir, paths) => {
      const { status, output } = runOxlint(dir, paths);
      assert.equal(status, 0, output);
      assert.equal(ruleCount(output, "external-link-rel"), 0, output);
    },
  );
});
