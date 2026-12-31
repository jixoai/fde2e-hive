# account-attributes-hardening — Tasks

- [ ] 1.1 单源 `isAccountAttributesPath`（`account_attributes.go`），三处共用（middleware/origin/chat_auth）；删 `chatBearerAttributesPath`
- [ ] 1.2 入口拒绝编码斜杠/点段（`%2f`/`%5c`/`..`/`%2e%2e`）→ 400 `E_VALIDATION`；测试 `/api/me/attributes/..%2forgs` 400、正常路径不变
- [ ] 1.3 `hash` canonical 校验（re-encode 相等；否则 400 不落库）+ 测试（`AAAA…AAB` 被拒）
- [ ] 1.4 `me-attribute-put` `MaxBodyBytes: 8192` + 测试（8KB 内合法 200、超限 413）
- [ ] 1.5 删 `tradePasswordVerifier` 死类型
- [ ] 1.6 `server/docs/contract.md`：CORS 头对齐 `setChatCORS`；补无效 cookie 回退语义段落
- [ ] 1.7 门禁：`go build ./... && go vet ./...`；`go test ./internal/httpapi -run TestAccountAttributes -count=1`（临时库）；
      `spec check` / `lint-cli` / `gen --check`；`openspec validate account-attributes-hardening --strict --json`
- [ ] 1.8 独立子代理复核（禁 Codex）→ `VERDICT: MERGE`
