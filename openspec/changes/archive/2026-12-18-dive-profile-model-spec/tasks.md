# dive-profile-model-spec — Tasks

## 1. 实现

- [x] 1.1 `dive-config.ts`：模型字段改用 `DIVE_MODEL_SPEC_PATTERN`（允许 `vendor:model` 的 `/ : @ + ~` 等），`base_urls`/`api_keys` 仍使用 `DIVE_VENDOR_PATTERN`
- [x] 1.2 `dive-profile-dialog.tsx`：按字段展示模型规格 placeholder

## 2. 验证

- [x] 2.1 `apps/web/src/routes/apps/dive/dive-app.test.tsx` 新增完整模型规格保存测试
- [x] 2.2 `pnpm --filter @fde2e-hive/web test` 通过（63 files / 614 tests）
