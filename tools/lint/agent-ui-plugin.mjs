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
  },
});
