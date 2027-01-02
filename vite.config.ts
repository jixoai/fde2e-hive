import { defineConfig } from 'vite-plus';

/**
 * FDE2E Hive 根配置（agent-ui lint 门禁，vite-plus）。
 *
 * 收编自 fde2e-omni-v1 的 lint 基础设施（2026-11-06 基线）；
 * 这里只承载 lint；`apps/web` 的 dev/build 仍用其自身 vite.config.ts。
 * agent-ui/* 为自定义 Oxlint JS 规则：apps/web 基线清零，全 error＋deny-warnings。
 */
export default defineConfig({
  lint: {
    jsPlugins: ['./tools/lint/agent-ui-plugin.mjs'],
    ignorePatterns: [
      '**/node_modules/**',
      '**/dist/**',
      '**/build/**',
      '**/coverage/**',
      '**/.worktrees/**',
      '**/vendor/**',
      '**/deploy/**',
      '**/scripts/**',
      '**/public/**',
      '**/*.d.ts',
      '**/e2e/**',
      'docs/**',
      'openspec/**',
      'apps/api/**',
      /* spike 是已冻结的实验沙盒（历史提交，不属产品面）；不纳入 UI 门禁。 */
      '**/spike/**',
    ],
    options: {
      reportUnusedDisableDirectives: 'error',
    },
    rules: {
      'agent-ui/no-handrolled-selectable-row': 'error',
      'agent-ui/no-official-geometry-override': 'error',
      'agent-ui/no-nested-card': 'error',
      'agent-ui/no-card-single-control': 'error',
      'agent-ui/no-inline-style': 'error',
      'agent-ui/no-important-class': 'error',
      'agent-ui/no-raw-arbitrary-value': 'error',
      'agent-ui/no-hardcoded-color': 'error',
      'agent-ui/require-disable-reason': 'error',
      'agent-ui/no-mixed-row-primitives': 'error',
      'agent-ui/no-app-icon-crop': 'error',
      'agent-ui/no-tabs-geometry-override': 'error',
      'agent-ui/require-app-nav-icon': 'error',
      'agent-ui/require-external-app-links': 'error',
      'agent-ui/external-link-rel': 'error',
    },
  },
});
