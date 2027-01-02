// Provenance: 原样收编自 fde2e-omni-v1/tools/lint/agent-ui-plugin.mjs @2026-11-06
// （规则逐字不改；本仓无需路径适配——components/ui 与 agent-ui-react 判定天然兼容）。
/**
 * agent-ui/* —— shadcn 一致性 lint 规则（Oxlint JS plugin）
 *
 * 规则目标（Owner 2026-11-03）：把「UI 组件只来自 shadcn 官方一手、视觉语言同源」
 * 变成可执行门禁。存量违规进 baseline（warn），新增/改动文件按 strict 配置全 error；
 * 任何 disable 必须写 `-- 原因`。
 *
 * 规则：
 * - no-handrolled-selectable-row：手写 role=radio/menuitemradio/switch 等可选项行
 * - no-official-geometry-override：官方组件 className 覆盖圆角/内距/高度/gap/字号
 * - no-nested-card：Card 套 Card 双层容器
 * - no-card-single-control：Card 只包一个原生控件
 * - no-inline-style：JSX inline style
 * - no-important-class：Tailwind `!` 强制类
 * - no-raw-arbitrary-value：非令牌 arbitrary 值（`[...]`）
 * - no-hardcoded-color：硬编码色值/原始调色板类
 * - require-disable-reason：oxlint/eslint disable 无 `-- 原因`
 * - no-mixed-row-primitives：同文件同时出现官方 Item/Radio 行与手写可选项行
 */

import { definePlugin, defineRule } from 'vite-plus/lint/plugins';

const OFFICIAL_COMPONENTS = new Set([
  'Button',
  'InputGroupButton',
  'Item',
  'ItemGroup',
  'ItemMedia',
  'ItemContent',
  'ItemActions',
  'ItemTitle',
  'ItemDescription',
  'ModeList',
  'ModeMenuItems',
  'ModeDropdownMenuItems',
  'ContextMenuRadioItem',
  'ContextMenuItem',
  'ContextMenuContent',
  'ContextMenuTrigger',
  'ContextMenuSubTrigger',
  'ContextMenuSubContent',
  'DropdownMenuRadioItem',
  'DropdownMenuItem',
  'SelectTrigger',
  'SelectItem',
  'Input',
  'Textarea',
]);

const GEOMETRY_RE =
  /(?:^|\s)(?:rounded(?!-full)(?:-[a-z0-9[\]().,%_-]+)?|p[xytblr]?-(?:\[[^\]]+\]|\d+(?:\.\d+)?|px)|h-\[[^\]]+\]|h-\d+|gap-(?:\[[^\]]+\]|\d+(?:\.\d+)?)|text-(?:xs|sm|base|lg|xl)(?=\s|$)|text-\[[^\]]*(?:px|rem|em|vw|vh|%|clamp|calc)[^\]]*\])(?=\s|$)/;

const RAW_ARBITRARY_RE = /\[(?!var\(--|--)[^\]]+\]/;

const RAW_PALETTE_RE =
  /(?:^|[\s:])(?:bg|text|border|ring|fill|stroke|from|via|to|divide|outline|decoration|placeholder|caret|accent)-(?:slate|gray|zinc|neutral|stone|red|orange|amber|yellow|lime|green|emerald|teal|cyan|sky|blue|indigo|violet|purple|fuchsia|pink|rose|black|white)(?:-\d{2,3})?(?:\/\d+)?(?=\s|$)/;

const HARD_COLOR_RE = /(?:^|\s)(?:#[0-9a-fA-F]{3,8}\b|(?:rgb|hsl|oklch|color)\([^)]*\))/;

const HANDROLLED_ROLES = new Set(['radio', 'menuitemradio']);

function jsxName(node) {
  const n = node?.name;
  if (n === undefined || n === null) return '';
  if (n.type === 'JSXIdentifier') return n.name;
  if (n.type === 'JSXMemberExpression') return `${jsxName({ name: n.object })}.${n.property?.name ?? ''}`;
  return '';
}

function attrName(attr) {
  return attr?.type === 'JSXAttribute' && attr.name?.type === 'JSXIdentifier' ? attr.name.name : '';
}

function staticString(attr) {
  if (attr?.value === null || attr?.value === undefined) return null;
  if (attr.value.type === 'Literal' && typeof attr.value.value === 'string') return attr.value.value;
  if (attr.value.type === 'JSXExpressionContainer') {
    const e = attr.value.expression;
    if (e?.type === 'Literal' && typeof e.value === 'string') return e.value;
    if (e?.type === 'TemplateLiteral' && e.expressions.length === 0) {
      return e.quasis.map((q) => q.value.cooked ?? q.value.raw).join('');
    }
  }
  return null;
}

function classAttrs(node) {
  return (node.attributes ?? []).filter((a) => attrName(a) === 'className');
}

function classStrings(node) {
  return classAttrs(node)
    .map((a) => staticString(a))
    .filter((s) => s !== null);
}

function insideItemRender(node) {
  let cur = node;
  for (let i = 0; i < 8 && cur !== undefined && cur !== null; i += 1) {
    if (cur.type === 'JSXOpeningElement' && ['Item', 'ModeList', 'ModeMenuItems', 'ModeDropdownMenuItems'].includes(jsxName(cur))) {
      return true;
    }
    cur = cur.parent;
  }
  return false;
}

function isStaticStyle(attr) {
  if (attr?.value === null || attr?.value === undefined) return false;
  if (attr.value.type === 'Literal' && typeof attr.value.value === 'string') return true;
  if (attr.value.type !== 'JSXExpressionContainer') return false;
  const e = attr.value.expression;
  if (e?.type !== 'ObjectExpression') return false;
  return (e.properties ?? []).every((prop) => {
    if (prop.type !== 'Property') return false;
    const v = prop.value;
    if (v?.type === 'Literal') return true;
    return v?.type === 'TemplateLiteral' && v.expressions.length === 0;
  });
}

function isOfficialName(name) {
  if (OFFICIAL_COMPONENTS.has(name)) return true;
  const last = name.split('.').at(-1);
  return OFFICIAL_COMPONENTS.has(last);
}

function isComputedArbitrary(src) {
  return /\[(?:[^\]]*)(?:var\(|calc\(|env\(|min\(|max\(|clamp\()[^\]]*\]/.test(src);
}

function reportClassMatch(context, node, src, regex, messageId) {
  if (regex.test(src)) {
    context.report({ node, messageId });
    return true;
  }
  return false;
}


/* —— 共享 AST 工具（新规则：AppIcon 无裁剪 / PageTabs 几何 / nav.items appKey） —— */

/** 返回调用表达式的被调用名（Identifier 或 obj.method 的末段）。 */
function calleeName(expr) {
  const callee = expr?.callee;
  if (callee?.type === 'Identifier') return callee.name;
  if (callee?.type === 'MemberExpression' && callee.property?.type === 'Identifier') {
    return callee.property.name;
  }
  return '';
}

/** 官方应用图标来源函数（其返回值是图标库母图 URL，裸 img 直发即绕过 AppIcon 无裁剪路径）。 */
const ICON_SOURCE_CALLEES = new Set(['appIconUrl', 'iconSource', 'iconLibrarySource']);

/** 文件内 const 字符串常量表（解析 className={TOUCH} / cn(TOUCH, ...) 这类本文件引用）。 */
function collectConstStrings(programNode) {
  const map = new Map();
  const visit = (node) => {
    if (node === null || node === undefined || typeof node !== 'object') return;
    if (node.type === 'VariableDeclaration') {
      for (const decl of node.declarations ?? []) {
        if (decl.id?.type !== 'Identifier') continue;
        const init = decl.init;
        if (init?.type === 'Literal' && typeof init.value === 'string') {
          map.set(decl.id.name, init.value);
        } else if (init?.type === 'TemplateLiteral' && init.expressions.length === 0) {
          map.set(decl.id.name, init.quasis.map((q) => q.value.cooked ?? q.value.raw).join(''));
        } else if (init !== null && init !== undefined) {
          const resolved = resolveExprStrings(init, map, 0);
          if (resolved.length > 0) map.set(decl.id.name, resolved.join(' '));
        }
      }
    }
    for (const key of Object.keys(node)) {
      if (key === 'parent') continue;
      const child = node[key];
      if (Array.isArray(child)) {
        for (const item of child) visit(item);
      } else if (child !== null && typeof child === 'object' && typeof child.type === 'string') {
        visit(child);
      }
    }
  };
  visit(programNode);
  return map;
}

/**
 * 图标库来源污点变量表：`const source = iconSource(...)` / `const u = appIconUrl(...)` /
 * `const t = \`/icons/${key}/64.png\`` / 传递复制（`const s2 = source`）的标识符集合。
 * 用于捕获裸 `<img src={source}>`（间接引用，不只是一眼可见的 `/icons/` 字面量）。
 */
function collectIconSourceTainted(programNode, consts) {
  const declarators = [];
  const visit = (node) => {
    if (node === null || node === undefined || typeof node !== 'object') return;
    if (
      node.type === 'VariableDeclarator' &&
      node.id?.type === 'Identifier' &&
      node.init !== null &&
      node.init !== undefined
    ) {
      declarators.push(node);
    }
    for (const key of Object.keys(node)) {
      if (key === 'parent') continue;
      const child = node[key];
      if (Array.isArray(child)) {
        for (const item of child) visit(item);
      } else if (child !== null && typeof child === 'object' && typeof child.type === 'string') {
        visit(child);
      }
    }
  };
  visit(programNode);
  const tainted = new Set();
  /* 迭代到不动点（变量按声明顺序解析，也覆盖前向传递）。 */
  for (let round = 0; round < 6; round += 1) {
    let changed = false;
    for (const decl of declarators) {
      const name = decl.id.name;
      if (tainted.has(name)) continue;
      if (exprUsesIconLibrary(decl.init, consts, tainted, 0)) {
        tainted.add(name);
        changed = true;
      }
    }
    if (!changed) break;
  }
  return tainted;
}

/**
 * 把 className 的表达式解析为可静态识别的类串：
 * literal / 静态与含插值模板（取静态片段 + 递归表达式）/ const 引用 / cn/clsx/twMerge /
 * 拼接 / 条件 / 逻辑 / 数组 / 对象键（clsx({ "rounded-xl": cond })）/ TS 断言。
 */
function resolveExprStrings(expr, consts, depth = 0) {
  if (expr === null || expr === undefined || depth > 5) return [];
  if (expr.type === 'Literal' && typeof expr.value === 'string') return [expr.value];
  if (expr.type === 'TemplateLiteral') {
    /* 静态片段照常解析（`size-8 ${cls} rounded-xl` 里的 rounded-xl 必须被识别）；插值递归。 */
    const quasis = expr.quasis.map((q) => q.value.cooked ?? q.value.raw);
    const exprs = (expr.expressions ?? []).flatMap((e) => resolveExprStrings(e, consts, depth + 1));
    return [...quasis, ...exprs].filter((part) => part !== '');
  }
  if (expr.type === 'Identifier') return consts.get(expr.name) ? [consts.get(expr.name)] : [];
  if (expr.type === 'CallExpression') {
    const name = calleeName(expr);
    if (name === 'cn' || name === 'clsx' || name === 'twMerge') {
      return (expr.arguments ?? []).flatMap((arg) => resolveExprStrings(arg, consts, depth + 1));
    }
    return [];
  }
  if (expr.type === 'BinaryExpression' && expr.operator === '+') {
    return [...resolveExprStrings(expr.left, consts, depth + 1), ...resolveExprStrings(expr.right, consts, depth + 1)];
  }
  if (expr.type === 'ConditionalExpression') {
    return [
      ...resolveExprStrings(expr.consequent, consts, depth + 1),
      ...resolveExprStrings(expr.alternate, consts, depth + 1),
    ];
  }
  if (expr.type === 'LogicalExpression') {
    return [...resolveExprStrings(expr.left, consts, depth + 1), ...resolveExprStrings(expr.right, consts, depth + 1)];
  }
  if (expr.type === 'TSAsExpression' || expr.type === 'TSSatisfiesExpression' || expr.type === 'TSNonNullExpression') {
    return resolveExprStrings(expr.expression, consts, depth + 1);
  }
  if (expr.type === 'ArrayExpression') {
    return (expr.elements ?? []).flatMap((el) => resolveExprStrings(el, consts, depth + 1));
  }
  if (expr.type === 'ObjectExpression') {
    return (expr.properties ?? []).flatMap((prop) => {
      if (prop?.type !== 'Property') return [];
      if (prop.key?.type === 'Identifier') return [prop.key.name];
      if (prop.key?.type === 'Literal' && typeof prop.key.value === 'string') return [prop.key.value];
      return [];
    });
  }
  return [];
}

function attrExpr(attr) {
  if (attr?.value?.type === 'JSXExpressionContainer') return attr.value.expression;
  return null;
}

function resolvedClassStrings(node, consts) {
  const out = [];
  for (const attr of classAttrs(node)) {
    if (attr.value === null || attr.value === undefined) continue;
    if (attr.value.type === 'Literal' && typeof attr.value.value === 'string') {
      out.push(attr.value.value);
    } else if (attr.value.type === 'JSXExpressionContainer') {
      out.push(...resolveExprStrings(attr.value.expression, consts, 0));
    }
  }
  return out;
}

/**
 * 表达式里是否引用官方图标库来源：`/icons/` 字面量或模板（含静态片段/插值递归）、
 * `appIconUrl`/`iconSource`/`iconLibrarySource` 调用、污点变量、以及 `cn(...)` 等组合。
 */
function exprUsesIconLibrary(expr, consts, tainted = new Set(), depth = 0) {
  if (expr === null || expr === undefined || depth > 7) return false;
  if (expr.type === 'Literal' && typeof expr.value === 'string') return expr.value.includes('/icons/');
  if (expr.type === 'TemplateLiteral') {
    return (
      expr.quasis.some((q) => (q.value.cooked ?? q.value.raw).includes('/icons/')) ||
      (expr.expressions ?? []).some((e) => exprUsesIconLibrary(e, consts, tainted, depth + 1))
    );
  }
  if (expr.type === 'Identifier') {
    if (expr.name === 'appIconUrl') return true;
    if (tainted.has(expr.name)) return true;
    const value = consts.get(expr.name);
    return typeof value === 'string' && value.includes('/icons/');
  }
  if (expr.type === 'CallExpression') {
    const name = calleeName(expr);
    if (ICON_SOURCE_CALLEES.has(name)) return true;
    if (name === 'cn' || name === 'clsx' || name === 'twMerge' || name === 'String') {
      return (expr.arguments ?? []).some((arg) => exprUsesIconLibrary(arg, consts, tainted, depth + 1));
    }
    return false;
  }
  if (expr.type === 'MemberExpression') {
    if (expr.property?.type === 'Identifier' && ICON_SOURCE_CALLEES.has(expr.property.name)) return true;
    return exprUsesIconLibrary(expr.object, consts, tainted, depth + 1);
  }
  for (const key of Object.keys(expr)) {
    if (key === 'parent') continue;
    const child = expr[key];
    if (Array.isArray(child)) {
      if (
        child.some(
          (item) =>
            item !== null &&
            typeof item === 'object' &&
            exprUsesIconLibrary(item, consts, tainted, depth + 1),
        )
      ) {
        return true;
      }
    } else if (child !== null && typeof child === 'object' && typeof child.type === 'string') {
      if (exprUsesIconLibrary(child, consts, tainted, depth + 1)) return true;
    }
  }
  return false;
}

const ICON_CROP_TOKEN_RE = /^(?:[a-z0-9-]+:)*(?:rounded(?:-[a-z0-9[\]().,%_-]+)?|overflow-hidden|object-cover)$/;

function hasIconCropToken(src) {
  return src
    .split(/\s+/)
    .filter(Boolean)
    .some((token) => ICON_CROP_TOKEN_RE.test(token));
}

const TABS_GEOMETRY_TOKEN_RE =
  /^(?:[a-z0-9[\]().,%_=-]+:)*(?:h-auto|flex-wrap|min-h-[a-z0-9[\]().]+)$/;

function hasTabsGeometryToken(src) {
  return src
    .split(/\s+/)
    .filter(Boolean)
    .some(
      (token) =>
        TABS_GEOMETRY_TOKEN_RE.test(token) ||
        token.startsWith('max-md:h-') ||
        token.startsWith('max-md:min-h-'),
    );
}

function propName(prop) {
  if (prop?.type !== 'Property') return '';
  if (prop.key?.type === 'Identifier') return prop.key.name;
  if (prop.key?.type === 'Literal' && typeof prop.key.value === 'string') return prop.key.value;
  return '';
}

function findProp(obj, name) {
  return (obj?.properties ?? []).find((prop) => propName(prop) === name) ?? null;
}

const noHandrolledSelectableRow = defineRule({
  meta: {
    messages: {
      handrolled:
        '手写可选项行（role="{{role}}"）——使用官方 Item+render / ModeList / RadioItem 组合，不要仿制。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    if (filename.includes('/components/ui/') || filename.includes('/agent-ui-react/')) return {};
    return {
      JSXAttribute(node) {
        if (attrName(node) !== 'role') return;
        const value = staticString(node);
        if (value === null || !HANDROLLED_ROLES.has(value)) return;
        const opening = node.parent;
        /* 官方 Item 组合（render=button + role=radio）是合法落地形态。 */
        if (opening?.type === 'JSXOpeningElement' && jsxName(opening) === 'Item') return;
        /* 无子节点的色板/图标 swatch 不是列表行（无文本结构可 Item 化）。 */
        const element = opening?.parent;
        const hasChildren =
          element?.type === 'JSXElement' &&
          (element.children ?? []).some((c) => c.type === 'JSXElement' || c.type === 'JSXExpressionContainer');
        if (!hasChildren) return;
        context.report({ node, messageId: 'handrolled', data: { role: value } });
      },
    };
  },
});

const noOfficialGeometryOverride = defineRule({
  meta: {
    messages: {
      geometry:
        '覆盖官方组件几何（rounded/padding/height/gap/font-size）——保留 registry 默认值；业务布局放容器外层。',
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        if (!isOfficialName(jsxName(node))) return;
        for (const src of classStrings(node)) {
          reportClassMatch(context, node, src, GEOMETRY_RE, 'geometry');
        }
      },
    };
  },
});

const noNestedCard = defineRule({
  meta: { messages: { nested: 'Card 嵌套 Card（双层容器）——移除内层 Card，用分区标题/分隔。' } },
  create(context) {
    const stack = [];
    const enter = (node) => {
      const name = jsxName(node);
      if (name !== 'Card') return;
      if (stack.length > 0) context.report({ node, messageId: 'nested' });
      stack.push(node);
    };
    const leave = (node) => {
      if (jsxName(node) === 'Card') stack.pop();
    };
    return {
      JSXOpeningElement: enter,
      JSXClosingElement: leave,
    };
  },
});

const noCardSingleControl = defineRule({
  meta: {
    messages: {
      single:
        'Card 只包一个原生控件——改为官方 Item/Field 或直接使用控件，不要用 Card 做单控件外壳。',
    },
  },
  create(context) {
    return {
      JSXElement(node) {
        if (jsxName(node.openingElement) !== 'Card') return;
        const children = (node.children ?? []).filter(
          (c) => c.type === 'JSXElement' || c.type === 'JSXExpressionContainer',
        );
        if (children.length !== 1) return;
        const only = children[0];
        const inner = only.type === 'JSXElement' ? jsxName(only.openingElement) : null;
        if (inner !== null && ['input', 'select', 'textarea', 'Input', 'Select', 'Textarea'].includes(inner)) {
          context.report({ node, messageId: 'single' });
        }
      },
    };
  },
});

const noInlineStyle = defineRule({
  meta: {
    messages: {
      inline:
        'JSX inline style——静态样式改主题类；动态值（CSS 变量/测量值）保留处写 oxlint-disable-next-line agent-ui/no-inline-style -- 原因。',
    },
  },
  create(context) {
    return {
      JSXAttribute(node) {
        if (attrName(node) === 'style' && isStaticStyle(node)) {
          context.report({ node, messageId: 'inline' });
        }
      },
    };
  },
});

const noImportantClass = defineRule({
  meta: { messages: { important: 'Tailwind `!` 强制类——修官方组件来源或容器布局，不要用 important 压。' } },
  create(context) {
    const check = (node) => {
      for (const src of classStrings(node)) {
        if (/(?:^|\s)![a-z]/.test(src)) context.report({ node, messageId: 'important' });
      }
    };
    return { JSXOpeningElement: check };
  },
});

const noRawArbitraryValue = defineRule({
  meta: {
    messages: {
      arbitrary:
        '非令牌 arbitrary 值 `[...]`——优先主题令牌/官方尺寸；确需时写 oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 原因。',
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        for (const src of classStrings(node)) {
          /* 任意变体选择器（[&>svg]、[&_svg]、[&[cmdk-item]]）不是「原始值」。 */
          if (/\[[&>+~:_]/.test(src)) continue;
          /* 功能属性（动画/过渡/遮罩/滤镜/阴影/浏览器前缀）是能力表达式，不是设计原始值。 */
          if (/(?:grid-cols|grid-rows|cols|rows)-\[/.test(src) || /\[(?:animation|transition|transform|mask|filter|backdrop|shadow|drop-shadow|will-change)[-:]/.test(src) || /(?:animation|transition|transform|mask|filter|backdrop|shadow|drop-shadow|will-change)-[a-z-]*\[/.test(src) || /\[-webkit-/.test(src)) continue;
          /* 容器查询断点与 data/aria 变体是 Tailwind 合法变体语法，不是原始值。 */
          const normalized = src
            .replaceAll(/@(?:min|max)?-?\[[^\]]+\]/g, '')
            .replaceAll(/(?:data|aria|group-data|peer-data)-\[[^\]]+\]/g, '');
          if (RAW_ARBITRARY_RE.test(normalized) && !isComputedArbitrary(normalized)) {
            context.report({ node, messageId: 'arbitrary' });
          }
        }
      },
    };
  },
});

const noHardcodedColor = defineRule({
  meta: {
    messages: {
      color:
        '硬编码颜色/原始调色板类——使用主题令牌（bg-*/text-*/border-* 语义类）；视觉特效白名单需 -- 原因。',
    },
  },
  create(context) {
    return {
      JSXOpeningElement(node) {
        for (const src of classStrings(node)) {
          if (HARD_COLOR_RE.test(src) || RAW_PALETTE_RE.test(src)) {
            context.report({ node, messageId: 'color' });
          }
        }
      },
    };
  },
});

const requireDisableReason = defineRule({
  meta: {
    messages: { reason: 'disable 注释必须带原因：`// oxlint-disable-next-line agent-ui/<rule> -- 原因`。' },
  },
  create(context) {
    return {
      Program() {
        const comments = context.sourceCode.getAllComments?.() ?? [];
        for (const comment of comments) {
          const text = comment.value.trim();
          if (!/^(?:oxlint|eslint)-disable(?:-next-line|-line)?\b/.test(text)) continue;
          if (!text.includes('--')) context.report({ loc: comment.loc, messageId: 'reason' });
        }
      },
    };
  },
});

const noMixedRowPrimitives = defineRule({
  meta: {
    messages: { mixed: '同文件混用官方行原语与手写可选项行——统一走 Item/ModeList/RadioItem。' },
  },
  create(context) {
    let official = false;
    let handrolled = null;
    return {
      ImportDeclaration(node) {
        const src = node.source?.value;
        if (
          typeof src === 'string' &&
          (src.includes('agent-ui-react') || src.includes('/ui/item') || src.includes('/ui/dropdown-menu') || src.includes('/ui/select'))
        ) {
          for (const spec of node.specifiers ?? []) {
            const imported = spec.imported?.name ?? spec.local?.name ?? '';
            if (/^(Item|ItemGroup|ModeList|DropdownMenuRadioItem|ContextMenuRadioItem|SelectItem)$/.test(imported)) {
              official = true;
            }
          }
        }
      },
      JSXAttribute(node) {
        if (!official || handrolled !== null || attrName(node) !== 'role') return;
        if (insideItemRender(node.parent)) return;
        const value = staticString(node);
        if (value !== null && HANDROLLED_ROLES.has(value)) handrolled = node;
      },
      'Program:exit'() {
        if (handrolled !== null) context.report({ node: handrolled, messageId: 'mixed' });
      },
    };
  },
});


const noAppIconCrop = defineRule({
  meta: {
    messages: {
      crop:
        '应用图标 MUST NOT 叠 CSS 圆角裁剪（rounded-*/overflow-hidden/object-cover）——图标库母图是预成型超椭圆资产，形状交给资产自身；AppIcon 调用方 className 只写尺寸/布局，移除裁剪类。',
      rawImg:
        '官方应用图标母图只用 `<AppIcon appKey=… />`（components/blocks/app-icon.tsx）——直接写 `<img src="/icons/…">` / `appIconUrl(…)` / `AppIcon` 之外的图标 tile 会绕过统一的无裁剪路径。',
      handTile:
        '手写 `data-slot="app-icon"` 图标 tile——使用标准件 `<AppIcon>`（components/blocks/app-icon.tsx）。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    if (filename.includes('/components/ui/') || filename.includes('/agent-ui-react/')) return {};
    const isAppIconFile = filename.includes('/components/blocks/app-icon.tsx');
    let consts = new Map();
    let tainted = new Set();
    return {
      Program(node) {
        consts = collectConstStrings(node);
        tainted = collectIconSourceTainted(node, consts);
      },
      JSXOpeningElement(node) {
        const name = jsxName(node);
        if (name === 'AppIcon') {
          for (const src of resolvedClassStrings(node, consts)) {
            if (hasIconCropToken(src)) {
              context.report({ node, messageId: 'crop' });
              break;
            }
          }
          return;
        }
        if (isAppIconFile) return;
        if (name === 'img') {
          const srcAttr = (node.attributes ?? []).find((a) => attrName(a) === 'src');
          if (srcAttr !== null && srcAttr !== undefined) {
            const expr = attrExpr(srcAttr);
            const lit = staticString(srcAttr);
            if ((lit !== null && lit.includes('/icons/')) || exprUsesIconLibrary(expr, consts, tainted, 0)) {
              context.report({ node, messageId: 'rawImg' });
            }
          }
        }
        const slotAttr = (node.attributes ?? []).find((a) => attrName(a) === 'data-slot');
        if (slotAttr !== undefined && staticString(slotAttr) === 'app-icon') {
          context.report({ node, messageId: 'handTile' });
        }
      },
    };
  },
});

const noTabsGeometryOverride = defineRule({
  meta: {
    messages: {
      tabs:
        'TabsList/TabsTrigger 几何覆盖（h-auto/flex-wrap/max-md:h-/max-md:min-h-/min-h-）导致移动端折行/压缩——页面级筛选统一用 `<PageTabs>`（components/blocks/page-tabs.tsx）；卡片/对话框内 Tabs 保留官方 h-8 默认几何；确需例外时写 oxlint-disable-next-line agent-ui/no-tabs-geometry-override -- 原因。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    if (filename.includes('/components/blocks/page-tabs.tsx')) return {};
    if (filename.includes('/components/ui/tabs.tsx')) return {};
    let consts = new Map();
    return {
      Program(node) {
        consts = collectConstStrings(node);
      },
      JSXOpeningElement(node) {
        const name = jsxName(node);
        if (name !== 'TabsList' && name !== 'TabsTrigger') return;
        for (const src of resolvedClassStrings(node, consts)) {
          if (hasTabsGeometryToken(src)) {
            context.report({ node, messageId: 'tabs' });
            break;
          }
        }
      },
    };
  },
});

/** 应用组里对应真实应用的已知 canonical 路径（/apps 应用目录本身除外：那是导航入口，走 lucide 网格）。 */
const KNOWN_APP_URLS = new Set([
  '/apps/center',
  '/contact',
  '/pay',
  '/apps/bugsink',
  '/apps/skills',
  '/apps/dive',
  '/apps/models',
  '/apps/token-api',
  '/domains',
  '/tunnels',
  '/webrtc',
  '/apps/chat',
  '/apps/magpie',
  '/tokens',
  '/mail',
]);

const requireAppNavIcon = defineRule({
  meta: {
    messages: {
      conflict: 'nav 条目已写 appKey——MUST NOT 再写 lucide `icon`（侧栏与命令面板统一走 AppIcon）。',
      missing: '「应用」组条目 {{url}} 对应真实应用——MUST 写 `appKey`（侧栏用标准应用图标 AppIcon），不再用 lucide `icon`。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    if (!filename.endsWith('/components/blocks/nav-items.ts')) return {};
    return {
      Property(node) {
        if (propName(node) !== 'items') return;
        const arr = node.value?.type === 'ArrayExpression' ? node.value : null;
        if (arr === null) return;
        const isAppGroup = node.parent?.type === 'ObjectExpression' && (() => {
          const label = findProp(node.parent, 'label');
          return staticString(label) === '应用';
        })();
        for (const item of arr.elements ?? []) {
          if (item?.type !== 'ObjectExpression') continue;
          const appKeyProp = findProp(item, 'appKey');
          const iconProp = findProp(item, 'icon');
          if (appKeyProp !== null && iconProp !== null) {
            context.report({ node: iconProp, messageId: 'conflict' });
          }
          const urlProp = findProp(item, 'url');
          const url = staticString(urlProp);
          if (isAppGroup && appKeyProp === null && url !== null && KNOWN_APP_URLS.has(url)) {
            context.report({ node: item, messageId: 'missing', data: { url } });
          }
        }
      },
    };
  },
});

const requireExternalAppLinks = defineRule({
  meta: {
    messages: {
      origin:
        '外部应用目录 origin MUST 是 https 外部绝对地址（不得 http/相对路径/hive.*/account.* 内部域）——在 lib/app-directory.ts 的 EXTERNAL_APP_DIRECTORY 中声明，由 externalUrl() 统一校验。',
      catalogApi:
        '/apps 应用目录是外部应用链接目录——MUST NOT 引用 adminApps / AppManageDialog / 「管理应用」（发布状态/灰度/授权管理已迁 /apps/manage）。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    const isDirectoryFile = filename.endsWith('/lib/app-directory.ts');
    const isCatalogPage = filename.endsWith('/routes/admin/apps-catalog-page.tsx');
    if (!isDirectoryFile && !isCatalogPage) return {};
    const literalUrls = (n, out) => {
      if (n === null || n === undefined || typeof n !== 'object') return;
      if (n.type === 'Literal' && typeof n.value === 'string') out.push(n.value);
      for (const key of Object.keys(n)) {
        if (key === 'parent') continue;
        const v = n[key];
        if (Array.isArray(v)) v.forEach((x) => literalUrls(x, out));
        else if (v && typeof v === 'object') literalUrls(v, out);
      }
    };
    const INTERNAL_HOST_RE = /(^|[/@]|:)((?:[a-z0-9-]+[-.])*)(hive|account)\.fde2e\.com([/?#:]|$)/;
    return {
      Identifier(node) {
        if (!isCatalogPage) return;
        if (node.name === 'adminApps' || node.name === 'AppManageDialog') {
          context.report({ node, messageId: 'catalogApi' });
        }
      },
      JSXText(node) {
        if (!isCatalogPage) return;
        if (/管理应用/.test(node.value ?? '')) {
          context.report({ node, messageId: 'catalogApi' });
        }
      },
      Property(node) {
        if (!isDirectoryFile) return;
        if (propName(node) !== 'origin') return;
        if (node.value === null || node.value === undefined) return;
        const urls = [];
        literalUrls(node.value, urls);
        for (const lit of urls) {
          /* 只校验「像 URL/路径/主机」的字面量（跳过 VITE_* 环境变量名）；这些必须是 https 外部绝对地址。 */
          const isUrlLike =
            /^[a-z][a-z0-9+.-]*:/i.test(lit) ||
            lit.startsWith('/') ||
            /^[a-z0-9-]+(\.[a-z0-9-]+)+([/:]|$)/i.test(lit);
          if (!isUrlLike) continue;
          if (!lit.startsWith('https://') || INTERNAL_HOST_RE.test(lit)) {
            context.report({ node, messageId: 'origin' });
            return;
          }
        }
      },
    };
  },
});

const externalLinkRel = defineRule({
  meta: {
    messages: {
      rel: '新标签外链 `<a target="_blank">` MUST 带 rel 含 noopener 或 noreferrer（或改用标准件 ExternalAppLink / AppDirectoryCard）；否则目标站点可通过 window.opener 控制本页。',
    },
  },
  create(context) {
    const filename = context.filename.replaceAll('\\', '/');
    if (filename.includes('/components/blocks/external-app-link.tsx')) return {};
    if (filename.includes('/components/ui/')) return {};
    let consts = new Map();
    return {
      Program(node) {
        consts = collectConstStrings(node);
      },
      JSXOpeningElement(node) {
        if (jsxName(node) !== 'a') return;
        const attrs = node.attributes ?? [];
        const target = attrs.find((a) => attrName(a) === 'target');
        if (target === undefined || staticString(target) !== '_blank') return;
        const rel = attrs.find((a) => attrName(a) === 'rel');
        if (rel === undefined) {
          context.report({ node, messageId: 'rel' });
          return;
        }
        const parts = [];
        const lit = staticString(rel);
        if (lit !== null) parts.push(lit);
        if (rel.value?.type === 'JSXExpressionContainer') {
          const e = rel.value.expression;
          if (e.type === 'Literal' && typeof e.value === 'string') parts.push(e.value);
          else if (e.type === 'TemplateLiteral') {
            for (const q of e.quasis ?? []) parts.push(q.value?.cooked ?? q.value?.raw ?? '');
          } else if (e.type === 'Identifier') {
            const found = consts.get(e.name);
            if (found !== undefined) parts.push(found);
          }
        }
        if (!/noopener|noreferrer/.test(parts.join(' '))) {
          context.report({ node, messageId: 'rel' });
        }
      },
    };
  },
});

export default definePlugin({
  meta: { name: 'agent-ui' },
  rules: {
    'no-handrolled-selectable-row': noHandrolledSelectableRow,
    'no-official-geometry-override': noOfficialGeometryOverride,
    'no-nested-card': noNestedCard,
    'no-card-single-control': noCardSingleControl,
    'no-inline-style': noInlineStyle,
    'no-important-class': noImportantClass,
    'no-raw-arbitrary-value': noRawArbitraryValue,
    'no-hardcoded-color': noHardcodedColor,
    'require-disable-reason': requireDisableReason,
    'no-mixed-row-primitives': noMixedRowPrimitives,
    'no-app-icon-crop': noAppIconCrop,
    'no-tabs-geometry-override': noTabsGeometryOverride,
    'require-app-nav-icon': requireAppNavIcon,
    'require-external-app-links': requireExternalAppLinks,
    'external-link-rel': externalLinkRel,
  },
});
