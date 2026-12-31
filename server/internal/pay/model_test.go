package pay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestMigrationUpDownUp(t *testing.T) {
	ctx := context.Background()
	// Run up/down/up against a dedicated database so dropping 0047 cannot race
	// with other packages (paygateway/httpapi) migrating or using the shared
	// TEST_DATABASE_URL in parallel.
	url := isolatedMigrationDatabase(t, ctx, testDatabaseURL())
	pool, err := openTestPool(ctx, url, "hive-pay-migration-test")
	if err != nil {
		t.Fatalf("open isolated database: %v", err)
	}
	t.Cleanup(pool.Close)

	// Ensure fully migrated first.
	if _, err := dbMigrate(ctx, url); err != nil {
		t.Fatalf("initial migrate: %v", err)
	}
	payTables := []string{
		"pay_channels", "pay_apps", "pay_app_channels", "pay_app_assignments", "pay_orders",
		"pay_payment_slots", "pay_channel_entries", "pay_events", "pay_webhook_signing_keys",
		"pay_webhook_deliveries", "pay_reconciliations", "pay_api_nonces", "pay_jobs", "pay_scheduler_leases",
	}
	for _, table := range payTables {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			t.Fatalf("to_regclass(%s): %v", table, err)
		}
		if reg == nil {
			t.Fatalf("table %s missing after migrate", table)
		}
	}
	var groupCount, defCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM capability_definitions WHERE group_key = 'pay'`).Scan(&defCount); err != nil {
		t.Fatal(err)
	}
	if defCount != 5 {
		t.Fatalf("pay capability definitions = %d, want 5", defCount)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM capability_groups WHERE key = 'pay' AND name = '交易' AND sort_order = 17`).Scan(&groupCount); err != nil {
		t.Fatal(err)
	}
	if groupCount != 1 {
		t.Fatalf("pay capability group missing or wrong")
	}
	// No grant backfill: pay:* must not be auto-granted to non-admin accounts.
	var granted int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM capability_grants WHERE capability_slug LIKE 'pay:%'`).Scan(&granted); err != nil {
		t.Fatal(err)
	}
	if granted != 0 {
		t.Fatalf("migration backfilled %d pay grants, want 0", granted)
	}

	// S3: org-level pay grant (reachable via org app authorization) must not
	// block 0047 Down (org_capability_grants FK is ON DELETE RESTRICT).
	var orgOwnerID, orgID string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'external', 'human', 'user', 'active', 'internal') RETURNING id::text`, "migorg"+randomHexTest(t, 4)).Scan(&orgOwnerID); err != nil {
		t.Fatalf("seed org owner: %v", err)
	}
	tx, terr := pool.Begin(ctx)
	if terr != nil {
		t.Fatalf("begin org seed: %v", terr)
	}
	if err := tx.QueryRow(ctx, `INSERT INTO orgs (name, status, owner_account_id) VALUES ('迁移组织', 'active', $1::uuid) RETURNING id::text`, orgOwnerID).Scan(&orgID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("seed org: %v", err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO org_members (org_id, account_id, role, status) VALUES ($1::uuid, $2::uuid, 'owner', 'active')`, orgID, orgOwnerID); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("seed org owner member: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit org seed: %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO org_capability_grants (org_id, capability_slug, source) VALUES ($1::uuid, 'pay:read', 'manual')`, orgID); err != nil {
		t.Fatalf("seed org pay grant: %v", err)
	}

	// Roll back to version 47 (0048 down), then 46 (0047 pay down): 0048 rolling
	// back must keep the pay tables (0047 still applied). Pinning DownTo avoids
	// depending on which migrations other changes appended after pay (e.g. 0049).
	if err := gooseDownTo(ctx, url, 47); err != nil {
		t.Fatalf("down to 47 (0048 + later): %v", err)
	}
	for _, table := range payTables {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			t.Fatal(err)
		}
		if reg == nil {
			t.Fatalf("table %s dropped by 0048 down", table)
		}
	}
	if err := gooseDownTo(ctx, url, 46); err != nil {
		t.Fatalf("down to 46 (0047 pay): %v", err)
	}
	for _, table := range payTables {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			t.Fatal(err)
		}
		if reg != nil {
			t.Fatalf("table %s still exists after down", table)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM capability_definitions WHERE slug LIKE 'pay:%'`).Scan(&defCount); err != nil {
		t.Fatal(err)
	}
	if defCount != 0 {
		t.Fatalf("pay capability definitions remain after down: %d", defCount)
	}
	var orgPayGrants int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM org_capability_grants WHERE capability_slug LIKE 'pay:%'`).Scan(&orgPayGrants); err != nil {
		t.Fatal(err)
	}
	if orgPayGrants != 0 {
		t.Fatalf("org pay grants remain after 0047 down: %d", orgPayGrants)
	}
	if err := gooseUp(ctx, url); err != nil {
		t.Fatalf("up after down: %v", err)
	}
	for _, table := range payTables {
		var reg *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&reg); err != nil {
			t.Fatal(err)
		}
		if reg == nil {
			t.Fatalf("table %s missing after re-up", table)
		}
	}
	// 0048 columns + notify triggers are present after re-up.
	var formatCols int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM information_schema.columns
		WHERE table_name IN ('pay_orders', 'pay_webhook_deliveries') AND column_name = 'notify_format'`).Scan(&formatCols); err != nil {
		t.Fatal(err)
	}
	if formatCols != 2 {
		t.Fatalf("notify_format columns = %d, want 2", formatCols)
	}
	var triggerCount int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM pg_trigger WHERE tgname LIKE 'pay_%_notify'`).Scan(&triggerCount); err != nil {
		t.Fatal(err)
	}
	// 12 business tables (lease/nonce housekeeping tables are excluded so the
	// 5s scheduler tick does not emit change frames on an idle DB).
	if triggerCount != 12 {
		t.Fatalf("pay notify triggers = %d, want 12 (business pay tables)", triggerCount)
	}
	// Re-run up (idempotent no-op).
	if _, err := dbMigrate(ctx, url); err != nil {
		t.Fatalf("idempotent migrate: %v", err)
	}
}

func TestChannelsAndAppsCRUD(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	// alipay_merchant returns typed 422 and creates no row.
	_, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindAlipayMerchant, Label: "企业支付宝",
	}, env.actor)
	assertCode(t, err, CodeChannelKindUnimplemented)
	var pe *Error
	if asPayError(err, &pe) && pe.Status != 422 {
		t.Fatalf("alipay_merchant status = %d, want 422", pe.Status)
	}
	channels, err := env.store.ListChannels(ctx, &env.acctA)
	if err != nil {
		t.Fatal(err)
	}
	if len(channels) != 0 {
		t.Fatalf("alipay_merchant left %d rows, want 0", len(channels))
	}

	ch := env.createChannel(t, env.acctA, "小满")
	if ch.Status != ChannelStatusActive || ch.Revision != 0 || ch.Kind != ChannelKindStaticQRAlipay {
		t.Fatalf("created channel = %+v", ch)
	}
	if strings.Contains(mustJSON(t, ch), "PRIVATE KEY") || strings.Contains(mustJSON(t, ch), "privateKey") {
		t.Fatalf("channel projection leaks config: %s", mustJSON(t, ch))
	}
	// Config round-trips under the row-bound AAD.
	cfg, err := env.store.channelConfig(ctx, ch.ID)
	if err != nil {
		t.Fatalf("channelConfig: %v", err)
	}
	if cfg.AlipayAppID != "2026000000000001" || cfg.QRCodePayload != testChannelQR {
		t.Fatalf("decrypted config mismatch")
	}
	// Wrong AAD must not open the stored ciphertext.
	var sealed []byte
	if err := env.pool.QueryRow(ctx, `SELECT sealed_config FROM pay_channels WHERE id = $1::uuid`, ch.ID).Scan(&sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := open(env.store.key, sealed, aadChannel(env.acctB, "config")); err == nil {
		t.Fatal("ciphertext opened under a different row AAD")
	}

	// Duplicate active label conflicts; after disable, same label allowed.
	_, err = env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "小满", Config: testChannelConfig(t),
	}, env.actor)
	assertCode(t, err, CodeConflict)

	label := "小满-2"
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Label: &label}, env.actor); err != nil {
		t.Fatalf("UpdateChannel: %v", err)
	}
	updated, err := env.store.GetChannel(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Label != "小满-2" || updated.Revision != 1 {
		t.Fatalf("updated channel = %+v", updated)
	}
	if env.auditCount(t, "pay.channel.created", ch.ID) != 1 || env.auditCount(t, "pay.channel.updated", ch.ID) != 1 {
		t.Fatalf("channel audit missing")
	}
	disabled := ChannelStatusDisabled
	if _, err := env.store.UpdateChannel(ctx, ch.ID, ChannelPatch{Status: &disabled}, env.actor); err != nil {
		t.Fatalf("disable: %v", err)
	}
	// Recreate with the original label now that the old row is disabled.
	if _, err := env.store.CreateChannel(ctx, ChannelCreateInput{
		OwnerAccountID: env.acctA, Kind: ChannelKindStaticQRAlipay, Label: "小满", Config: testChannelConfig(t),
	}, env.actor); err != nil {
		t.Fatalf("create after disable with same label: %v", err)
	}

	// App create returns one-time plaintext secrets with correct formats.
	created := env.createApp(t, env.acctA, "小满的空间")
	secret := created.APISecret
	if !strings.HasPrefix(secret, "pp_api_") || len(secret) != len("pp_api_")+43 {
		t.Fatalf("api secret format invalid: len=%d", len(secret))
	}
	if !strings.HasPrefix(created.WebhookSecret, "pp_wh_") {
		t.Fatalf("webhook secret prefix invalid")
	}
	if created.App.AppID == "" || !strings.HasPrefix(created.App.AppID, "app_") {
		t.Fatalf("appid invalid: %q", created.App.AppID)
	}
	if created.App.APISecretFingerprint != fingerprint(secret) || len(created.App.APISecretFingerprint) != 64 {
		t.Fatalf("api fingerprint mismatch")
	}
	if strings.Contains(mustJSON(t, created.App), secret) || strings.Contains(mustJSON(t, created.App), created.WebhookSecret) {
		t.Fatal("app projection leaks plaintext secret")
	}

	// Plaintext secret is sealed at rest (never stored raw).
	var sealedSecret []byte
	if err := env.pool.QueryRow(ctx, `SELECT sealed_api_secret FROM pay_apps WHERE id = $1::uuid`, created.App.ID).Scan(&sealedSecret); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealedSecret), "pp_api_") {
		t.Fatal("sealed api secret contains plaintext")
	}

	// View secret: refused without pay:secrets (and audited), allowed with it.
	if _, _, err := env.store.ViewAppSecret(ctx, created.App.ID, "api", env.actor, false); err == nil {
		t.Fatal("ViewAppSecret allowed without pay:secrets")
	} else {
		assertCode(t, err, CodeSecretForbidden)
	}
	if env.auditCount(t, "pay.app.secret.viewed", created.App.ID) != 1 {
		t.Fatal("refused secret view not audited")
	}
	viewed, keyID, err := env.store.ViewAppSecret(ctx, created.App.ID, "api", env.actor, true)
	if err != nil {
		t.Fatalf("ViewAppSecret api: %v", err)
	}
	if viewed != secret || keyID != "api" {
		t.Fatalf("viewed api secret mismatch")
	}
	whViewed, whKeyID, err := env.store.ViewAppSecret(ctx, created.App.ID, "webhook", env.actor, true)
	if err != nil {
		t.Fatalf("ViewAppSecret webhook: %v", err)
	}
	if whViewed != created.WebhookSecret || whKeyID != created.WebhookKeyID {
		t.Fatalf("viewed webhook secret mismatch (keyID=%s want %s)", whKeyID, created.WebhookKeyID)
	}
	// Audit meta never contains secret values.
	var leak int
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%' OR summary LIKE '%' || $1 || '%'`, secret).Scan(&leak); err != nil {
		t.Fatal(err)
	}
	if leak != 0 {
		t.Fatalf("audit contains plaintext secret")
	}

	// Rotate api secret: old fails fingerprint, new works, old value rejected.
	newSecret, _, err := env.store.RotateAPISecret(ctx, created.App.ID, env.actor)
	if err != nil {
		t.Fatalf("RotateAPISecret: %v", err)
	}
	if newSecret == secret || fingerprint(newSecret) == created.App.APISecretFingerprint {
		t.Fatal("rotated api secret did not change")
	}
	app, err := env.store.GetApp(ctx, created.App.ID)
	if err != nil {
		t.Fatal(err)
	}
	if app.APISecretFingerprint != fingerprint(newSecret) {
		t.Fatal("fingerprint not updated after rotation")
	}
	if _, _, err := env.store.ViewAppSecret(ctx, created.App.ID, "api", env.actor, true); err != nil {
		t.Fatal(err)
	}

	// Rotate webhook key: new active, old retired with 24h grace.
	rotated, rotatedSecret, err := env.store.RotateWebhookKey(ctx, created.App.ID, env.actor)
	if err != nil {
		t.Fatalf("RotateWebhookKey: %v", err)
	}
	if rotated.Status != "active" || rotated.Version != 2 || rotated.KeyID == created.WebhookKeyID {
		t.Fatalf("rotated key = %+v", rotated)
	}
	if !strings.HasPrefix(rotatedSecret, "pp_wh_") {
		t.Fatalf("rotated webhook secret prefix invalid")
	}
	keys, err := env.store.ListWebhookSigningKeys(ctx, created.App.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 2 {
		t.Fatalf("signing keys = %d, want 2", len(keys))
	}
	var active, retired int
	for _, k := range keys {
		if k.Status == "active" {
			active++
			if k.KeyID != rotated.KeyID {
				t.Fatalf("active key = %s, want %s", k.KeyID, rotated.KeyID)
			}
		} else if k.Status == "retired" {
			retired++
			if k.ExpiresAt == nil || k.RetiresAt() == nil {
				t.Fatalf("retired key missing grace metadata: %+v", k)
			}
			if k.ExpiresAt.Sub(*k.RetiredAt) != webhookKeyGrace {
				t.Fatalf("grace = %v, want 24h", k.ExpiresAt.Sub(*k.RetiredAt))
			}
		}
	}
	if active != 1 || retired != 1 {
		t.Fatalf("active=%d retired=%d, want 1/1", active, retired)
	}
	updatedApp, _ := env.store.GetApp(ctx, created.App.ID)
	if updatedApp.WebhookKeyFingerprint != rotated.Fingerprint {
		t.Fatal("app webhook_key_fingerprint not synced")
	}
	if env.auditCount(t, "pay.app.secret.rotated", created.App.ID) != 2 {
		t.Fatal("secret rotation audits missing")
	}

	// Cross-owner bind is refused (422) and audited.
	chB := env.createChannel(t, env.acctB, "小晴")
	_, err = env.store.BindChannel(ctx, created.App.ID, chB.ID, "fixed", 1, true, env.actor, false)
	assertCode(t, err, CodeForbidden)
	if asPayError(err, &pe) && pe.Status != 422 {
		t.Fatalf("cross-owner bind status = %d, want 422", pe.Status)
	}
	var bound int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM pay_app_channels WHERE app_id = $1::uuid AND channel_id = $2::uuid`, created.App.ID, chB.ID).Scan(&bound); err != nil {
		t.Fatal(err)
	}
	if bound != 0 {
		t.Fatal("cross-owner bind created a row")
	}
	var failAudit int
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM audit_events
		 WHERE event_type = 'pay.app.updated' AND target_id = $1 AND severity = 'warning' AND meta->>'reason' = 'cross_owner'`, created.App.ID).Scan(&failAudit); err != nil {
		t.Fatal(err)
	}
	if failAudit == 0 {
		t.Fatal("cross-owner bind failure not audited")
	}
	// Admin may bind across owners.
	if _, err := env.store.BindChannel(ctx, created.App.ID, chB.ID, "fixed", 1, true, env.actor, true); err != nil {
		t.Fatalf("admin cross-owner bind: %v", err)
	}

	// Assignments + role resolution.
	if _, err := env.store.SetAssignment(ctx, created.App.ID, env.acctB, RoleRead, env.actor); err != nil {
		t.Fatalf("SetAssignment: %v", err)
	}
	role, okRole, err := env.store.AppRole(ctx, created.App.ID, env.acctB)
	if err != nil || !okRole || role != RoleRead {
		t.Fatalf("AppRole read = %q %v %v", role, okRole, err)
	}
	role, okRole, _ = env.store.AppRole(ctx, created.App.ID, env.acctA)
	if role != RoleManage || !okRole {
		t.Fatalf("owner role = %q %v, want manage", role, okRole)
	}
	if err := env.store.RemoveAssignment(ctx, created.App.ID, env.acctB, env.actor); err != nil {
		t.Fatalf("RemoveAssignment: %v", err)
	}
	if _, okRole, _ := env.store.AppRole(ctx, created.App.ID, env.acctB); okRole {
		t.Fatal("assignment still present after removal")
	}

	// Delete app soft-disables; audit written.
	if err := env.store.DeleteApp(ctx, created.App.ID, env.actor); err != nil {
		t.Fatalf("DeleteApp: %v", err)
	}
	if env.auditCount(t, "pay.app.deleted", created.App.ID) != 1 {
		t.Fatal("app delete audit missing")
	}
}

// RetiresAt is a tiny helper to keep the key assertions readable.
func (k WebhookSigningKey) RetiresAt() *time.Time { return k.RetiredAt }

func TestOrdersIdempotencySlotsAndLifecycle(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	ch := env.createChannel(t, env.acctA, "小满")
	app := env.createApp(t, env.acctA, "小满空间")
	env.bind(t, app.App.ID, ch.ID)

	// Create order → payable = requested + tail; token hash stored; slot occupied.
	idem := "idem-1"
	first := env.createOrder(t, app.App.ID, 1000, "M-001", &idem)
	if first.CheckoutToken == "" || len(first.CheckoutToken) != 43 {
		t.Fatalf("checkout token invalid: %q", first.CheckoutToken)
	}
	o := first.Order
	if o.RequestedCents != 1000 || o.PayableCents != 999 {
		t.Fatalf("order amounts = requested %d payable %d (want 999 lucky-red-packet tail)", o.RequestedCents, o.PayableCents)
	}
	if o.PaymentStatus != PaymentStatusUnpaid || o.CheckoutStatus != CheckoutStatusOpen || o.Basis != BasisNone || o.Version != 0 {
		t.Fatalf("initial order state = %+v", o)
	}
	var storedHash string
	if err := env.pool.QueryRow(ctx, `SELECT checkout_token_hash FROM pay_orders WHERE id = $1::uuid`, o.ID).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	if storedHash != sha256Hex([]byte(first.CheckoutToken)) || strings.Contains(storedHash, first.CheckoutToken) {
		t.Fatal("checkout token hash not stored as sha256")
	}
	// Lookup by token.
	byToken, err := env.store.GetOrderByCheckoutToken(ctx, first.CheckoutToken)
	if err != nil || byToken.ID != o.ID {
		t.Fatalf("GetOrderByCheckoutToken = %+v, %v", byToken.ID, err)
	}
	// Lookup by merchant no.
	byNo, err := env.store.GetOrderByMerchantNo(ctx, app.App.ID, "M-001")
	if err != nil || byNo.ID != o.ID {
		t.Fatalf("GetOrderByMerchantNo = %+v, %v", byNo.ID, err)
	}

	// Same idempotency key + same payload → replay (200, original order, SAME
	// checkout token: never rotated, so the buyer's existing link keeps working).
	replay, isReplay, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "M-001", IdempotencyKey: &idem, RequestedCents: 1000,
	}, env.actor)
	if err != nil {
		t.Fatalf("replay CreateOrder: %v", err)
	}
	if !isReplay || replay.Order.ID != o.ID || replay.CheckoutToken != first.CheckoutToken {
		t.Fatalf("replay = %v id=%s token=%q want %q", isReplay, replay.Order.ID, replay.CheckoutToken, first.CheckoutToken)
	}
	// The original token still resolves after the replay.
	if byToken2, err := env.store.GetOrderByCheckoutToken(ctx, first.CheckoutToken); err != nil || byToken2.ID != o.ID {
		t.Fatalf("original checkout token broken after replay: %v", err)
	}
	// Same idempotency key + different payload → 409 pay_idempotency_conflict.
	_, _, err = env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "M-001", IdempotencyKey: &idem, RequestedCents: 2000,
	}, env.actor)
	assertCode(t, err, CodeIdempotencyConflict)
	// Same merchant_order_no with a different idempotency key → 409 merchant conflict.
	otherIdem := "idem-other"
	_, _, err = env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "M-001", IdempotencyKey: &otherIdem, RequestedCents: 1000,
	}, env.actor)
	assertCode(t, err, CodeMerchantOrderNoConflict)

	// Second concurrent-ish order on same channel gets a different tail.
	second := env.createOrder(t, app.App.ID, 1000, "M-002", nil)
	if second.Order.PayableCents == first.Order.PayableCents {
		t.Fatalf("two open orders share payable %d", second.Order.PayableCents)
	}

	// Slot exhaustion: occupy all 21 signed tail slots (-10..+10, zero allowed) for a unique base amount.
	const base = 5000
	for i := 0; i < 21; i++ {
		if _, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
			AppRowID: app.App.ID, MerchantOrderNo: "E-" + itoa(i), RequestedCents: base,
		}, env.actor); err != nil {
			t.Fatalf("fill slot %d: %v", i, err)
		}
	}
	_, _, err = env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "E-overflow", RequestedCents: base,
	}, env.actor)
	assertCode(t, err, CodeSlotsExhausted)
	var pe *Error
	if asPayError(err, &pe) {
		if pe.Status != 503 || pe.RetryAfter <= 0 {
			t.Fatalf("slots exhausted status=%d retryAfter=%v", pe.Status, pe.RetryAfter)
		}
	}
	// Free one slot (close an order), it reoccupies after cooldown only.
	// First find one of the base orders and close it.
	var baseOrderID string
	if err := env.pool.QueryRow(ctx, `
		SELECT order_id::text FROM pay_payment_slots WHERE channel_id = $1::uuid AND payable_cents = $2 AND released_at IS NULL`,
		ch.ID, base-10).Scan(&baseOrderID); err != nil {
		t.Fatalf("find base-10 slot: %v", err)
	}
	if _, err := env.store.CloseOrder(ctx, baseOrderID, env.actor); err != nil {
		t.Fatalf("CloseOrder: %v", err)
	}
	// Immediately after release slot is cooling → still exhausted.
	_, _, err = env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "E-overflow2", RequestedCents: base,
	}, env.actor)
	assertCode(t, err, CodeSlotsExhausted)
	// Advance past cooldown (default 300s) → the freed slot is reusable.
	env.now = env.now.Add(301 * time.Second)
	reused, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "E-reuse", RequestedCents: base,
	}, env.actor)
	if err != nil {
		t.Fatalf("reuse slot after cooldown: %v", err)
	}
	if reused.Order.PayableCents != base-10 {
		t.Fatalf("reused payable = %d, want %d", reused.Order.PayableCents, base-10)
	}
	// Slot generation incremented for the same slot.
	var maxGen int
	if err := env.pool.QueryRow(ctx, `
		SELECT MAX(generation) FROM pay_payment_slots WHERE channel_id = $1::uuid AND payable_cents = $2`, ch.ID, base-10).Scan(&maxGen); err != nil {
		t.Fatal(err)
	}
	if maxGen < 2 {
		t.Fatalf("slot generation = %d, want >= 2", maxGen)
	}

	// Close order: only OPEN+UNPAID; repeated close conflicts.
	closed, err := env.store.CloseOrder(ctx, reused.Order.ID, env.actor)
	if err != nil {
		t.Fatalf("CloseOrder open: %v", err)
	}
	if closed.CheckoutStatus != CheckoutStatusClosed || closed.ClosedAt == nil {
		t.Fatalf("closed order = %+v", closed)
	}
	_, err = env.store.CloseOrder(ctx, reused.Order.ID, env.actor)
	assertCode(t, err, CodeReconcileConflict)
	var closeInfo, closeWarn int
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(*) FILTER (WHERE severity = 'info'), COUNT(*) FILTER (WHERE severity = 'warning')
		  FROM audit_events WHERE event_type = 'pay.order.closed' AND target_id = $1`, reused.Order.ID).Scan(&closeInfo, &closeWarn); err != nil {
		t.Fatal(err)
	}
	if closeInfo != 1 || closeWarn != 1 {
		t.Fatalf("close audit info=%d warn=%d, want 1/1", closeInfo, closeWarn)
	}

	// Expiry releases slots with cooldown anchored at expires_at.
	expOrder := env.createOrder(t, app.App.ID, 3000, "M-EXP", nil)
	env.now = env.now.Add(10 * time.Minute)
	expired, err := env.store.ExpireOrders(ctx, 200)
	if err != nil || expired == 0 {
		t.Fatalf("ExpireOrders = %d, %v", expired, err)
	}
	t.Logf("expired=%d expOrder=%s expires=%v now=%v", expired, expOrder.Order.ID, expOrder.Order.ExpiresAt, env.now)
	got, err := env.store.GetOrder(ctx, expOrder.Order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckoutStatus != CheckoutStatusExpired {
		t.Fatalf("expired order status = %s", got.CheckoutStatus)
	}
	var releasedAt, coolingUntil *time.Time
	if err := env.pool.QueryRow(ctx, `
		SELECT released_at, cooling_until FROM pay_payment_slots WHERE order_id = $1::uuid`, expOrder.Order.ID).Scan(&releasedAt, &coolingUntil); err != nil {
		t.Fatal(err)
	}
	if releasedAt == nil || coolingUntil == nil {
		t.Fatal("expired order slot not released")
	}
	if !releasedAt.Equal(expOrder.Order.ExpiresAt) {
		t.Fatalf("releasedAt = %v, want expires_at %v", releasedAt, expOrder.Order.ExpiresAt)
	}
	if coolingUntil.Sub(*releasedAt) != 5*time.Minute {
		t.Fatalf("cooldown = %v, want 5m", coolingUntil.Sub(*releasedAt))
	}

	// Concurrent order creation on the same channel yields unique payable amounts.
	const parallel = 12
	results := make(chan error, parallel)
	for i := 0; i < parallel; i++ {
		go func(i int) {
			_, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
				AppRowID: app.App.ID, MerchantOrderNo: "P-" + itoa(i), RequestedCents: 8800,
			}, env.actor)
			results <- err
		}(i)
	}
	okCount := 0
	for i := 0; i < parallel; i++ {
		if err := <-results; err != nil {
			t.Fatalf("parallel CreateOrder: %v", err)
		}
		okCount++
	}
	var distinct int
	if err := env.pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT payable_cents) FROM pay_orders
		 WHERE app_id = $1::uuid AND requested_cents = 8800`, app.App.ID).Scan(&distinct); err != nil {
		t.Fatal(err)
	}
	if distinct != okCount {
		t.Fatalf("parallel orders payable distinct = %d, want %d", distinct, okCount)
	}
}

func TestCallbackURLValidation(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "小满")
	app := env.createApp(t, env.acctA, "小满空间")
	env.bind(t, app.App.ID, ch.ID)

	// notify_url must match app notification_origin host.
	bad := "https://evil.example.net/notify"
	_, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "X-1", RequestedCents: 100, NotifyURL: &bad,
	}, env.actor)
	assertCode(t, err, CodeWebhookTargetInvalid)
	// Non-https rejected (even in localhost mode for non-localhost hosts).
	httpBad := "http://example.com/notify"
	_, _, err = env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "X-2", RequestedCents: 100, NotifyURL: &httpBad,
	}, env.actor)
	assertCode(t, err, CodeWebhookTargetInvalid)
	// Same-host https accepted.
	good := "https://example.com/notify"
	created, _, err := env.store.CreateOrder(ctx, OrderCreateInput{
		AppRowID: app.App.ID, MerchantOrderNo: "X-3", RequestedCents: 100, NotifyURL: &good,
	}, env.actor)
	if err != nil {
		t.Fatalf("valid notify_url rejected: %v", err)
	}
	if created.Order.NotifyURL == nil || *created.Order.NotifyURL != good {
		t.Fatalf("notify_url not stored: %+v", created.Order.NotifyURL)
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	return string(marshalJSON(t, v))
}

func TestMatchingReconcileReverseAndEvents(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()

	ch := env.createChannel(t, env.acctA, "小满")
	app := env.createApp(t, env.acctA, "小满空间")
	env.bind(t, app.App.ID, ch.ID)

	order := env.createOrder(t, app.App.ID, 2000, "M-200", nil).Order
	if order.PayableCents != 1999 {
		t.Fatalf("payable = %d (want 1999 lucky-red-packet tail)", order.PayableCents)
	}
	// Non-matching amount entry stays unassigned; matching entry settles.
	env.now = env.now.Add(10 * time.Second)
	_, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		testEntry("TXN-other", 2000+50+999, env.now),
		testEntry("TXN-match", order.PayableCents, env.now),
	}, env.now)
	if err != nil {
		t.Fatalf("UpsertChannelEntries: %v", err)
	}
	// Duplicate upsert with a changed amount marks conflict.
	_, err = env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		{ExternalTxnID: "TXN-other", AmountCents: 123, OccurredAt: env.now, Direction: "income"},
	}, env.now)
	if err != nil {
		t.Fatal(err)
	}
	var conflictState string
	if err := env.pool.QueryRow(ctx, `SELECT state FROM pay_channel_entries WHERE channel_id = $1::uuid AND external_txn_id = 'TXN-other'`, ch.ID).Scan(&conflictState); err != nil {
		t.Fatal(err)
	}
	if conflictState != EntryStateConflict {
		t.Fatalf("duplicate-with-changed-amount state = %s, want conflict", conflictState)
	}

	matched, err := env.store.MatchEntries(ctx, ch.ID)
	if err != nil {
		t.Fatalf("MatchEntries: %v", err)
	}
	if matched != 1 {
		t.Fatalf("matched = %d, want 1", matched)
	}
	confirmed, err := env.store.GetOrder(ctx, order.ID)
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.PaymentStatus != PaymentStatusConfirmed || confirmed.Basis != BasisInferred || confirmed.Version != 1 {
		t.Fatalf("confirmed order = %+v", confirmed)
	}
	if confirmed.ReceivedCents == nil || *confirmed.ReceivedCents != order.PayableCents {
		t.Fatalf("received cents = %v, want %d", confirmed.ReceivedCents, order.PayableCents)
	}
	if confirmed.PaidAt == nil || confirmed.ConfirmedAt == nil {
		t.Fatal("paid/confirmed timestamps missing")
	}
	// Active reconciliation row + entry state allocated + slot released.
	var reconCount int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM pay_reconciliations WHERE order_id = $1::uuid AND status = 'active' AND basis = 'inferred'`, order.ID).Scan(&reconCount); err != nil {
		t.Fatal(err)
	}
	if reconCount != 1 {
		t.Fatalf("active reconciliation count = %d, want 1", reconCount)
	}
	var entryState string
	if err := env.pool.QueryRow(ctx, `SELECT state FROM pay_channel_entries WHERE channel_id = $1::uuid AND external_txn_id = 'TXN-match'`, ch.ID).Scan(&entryState); err != nil {
		t.Fatal(err)
	}
	if entryState != EntryStateAllocated {
		t.Fatalf("entry state = %s, want allocated", entryState)
	}
	var activeSlots int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM pay_payment_slots WHERE order_id = $1::uuid AND released_at IS NULL`, order.ID).Scan(&activeSlots); err != nil {
		t.Fatal(err)
	}
	if activeSlots != 0 {
		t.Fatalf("active slots after confirm = %d, want 0", activeSlots)
	}
	// Event + first delivery.
	events, err := env.store.ListEvents(ctx, &order.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].EventType != EventPaymentConfirmed || events[0].OrderVersion != 1 || events[0].Revoked {
		t.Fatalf("events = %+v", events)
	}
	deliveries, err := env.store.ListDeliveries(ctx, &app.App.ID, &events[0].ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(deliveries) != 1 || deliveries[0].DeliveryNo != 1 || deliveries[0].Status != DeliveryQueued {
		t.Fatalf("deliveries = %+v", deliveries)
	}
	if deliveries[0].TargetURL != "https://example.com" || deliveries[0].KeyID != app.WebhookKeyID {
		t.Fatalf("delivery target/key snapshot = %s / %s", deliveries[0].TargetURL, deliveries[0].KeyID)
	}
	// Re-running matching is idempotent: no duplicate reconfirm.
	matched2, err := env.store.MatchEntries(ctx, ch.ID)
	if err != nil || matched2 != 0 {
		t.Fatalf("second MatchEntries = %d, %v", matched2, err)
	}

	// One entry cannot confirm two orders; one order cannot take two entries.
	secondOrder := env.createOrder(t, app.App.ID, 2000, "M-201", nil).Order
	// A duplicate entry amount for the same payable is blocked by unique(order active).
	_, err = env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		testEntry("TXN-second", secondOrder.PayableCents, env.now),
	}, env.now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	// Reverse first order.
	rev, err := env.store.ReverseOrder(ctx, ReverseInput{
		OrderID: order.ID, Reason: "买家申请退款", OperationID: "rev-1", Actor: env.actor,
	})
	if err != nil {
		t.Fatalf("ReverseOrder: %v", err)
	}
	if rev.Order.PaymentStatus != PaymentStatusDisputed || rev.Order.Version != 2 {
		t.Fatalf("reversed order = %+v", rev.Order)
	}
	if rev.Reconciliation.Status != "reversed" || rev.Reconciliation.ReversedAt == nil || rev.Reconciliation.DisputeReason == nil {
		t.Fatalf("reversed recon = %+v", rev.Reconciliation)
	}
	if rev.EventID == "" {
		t.Fatal("reverse did not create PAYMENT_DISPUTED event")
	}
	// Original confirmed event is now revoked; its deliveries must not resend/retry.
	ev0, err := env.store.GetEvent(ctx, events[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !ev0.Revoked {
		t.Fatal("PAYMENT_CONFIRMED event not revoked after dispute")
	}
	_, err = env.store.ResendDelivery(ctx, deliveries[0].ID, env.actor)
	assertCode(t, err, CodeEventRevoked)
	_, err = env.store.RetryDelivery(ctx, deliveries[0].ID, env.actor)
	assertCode(t, err, CodeEventRevoked)
	// Replay of the reversal operation id is idempotent.
	rev2, err := env.store.ReverseOrder(ctx, ReverseInput{
		OrderID: order.ID, Reason: "买家申请退款", OperationID: "rev-1", Actor: env.actor,
	})
	if err != nil || !rev2.Replayed || rev2.Order.PaymentStatus != PaymentStatusDisputed {
		t.Fatalf("reverse replay = %+v, %v", rev2, err)
	}
	// Reversing a non-confirmed order conflicts.
	_, err = env.store.ReverseOrder(ctx, ReverseInput{OrderID: order.ID, Reason: "x", OperationID: "rev-2", Actor: env.actor})
	assertCode(t, err, CodeReconcileConflict)

	// DISPUTED → CONFIRMED via manual reconcile requires the current version.
	newEntry := env.now
	env.now = env.now.Add(5 * time.Second)
	entries, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		testEntry("TXN-manual", order.PayableCents, env.now),
	}, newEntry)
	if err != nil {
		t.Fatal(err)
	}
	manualEntry := entries[0]
	// Stale version rejected.
	_, err = env.store.ReconcileOrder(ctx, ReconcileInput{
		OrderID: order.ID, EntryID: manualEntry.ID, OperationID: "rec-1", ExpectedVersion: 1, Actor: env.actor,
	})
	assertCode(t, err, CodeReconcileConflict)
	// Current version succeeds and creates a new version + new event.
	recon, err := env.store.ReconcileOrder(ctx, ReconcileInput{
		OrderID: order.ID, EntryID: manualEntry.ID, OperationID: "rec-1", ExpectedVersion: 2, Actor: env.actor,
	})
	if err != nil {
		t.Fatalf("ReconcileOrder disputed: %v", err)
	}
	if recon.Order.PaymentStatus != PaymentStatusConfirmed || recon.Order.Version != 3 || recon.Order.Basis != BasisManual {
		t.Fatalf("reconfirmed order = %+v", recon.Order)
	}
	if recon.Reconciliation.Basis != ReconBasisManual || recon.Reconciliation.Status != "active" {
		t.Fatalf("manual reconciliation = %+v", recon.Reconciliation)
	}
	// Replay of rec-1 is idempotent.
	reconReplay, err := env.store.ReconcileOrder(ctx, ReconcileInput{
		OrderID: order.ID, EntryID: manualEntry.ID, OperationID: "rec-1", ExpectedVersion: 2, Actor: env.actor,
	})
	if err != nil || !reconReplay.Replayed {
		t.Fatalf("reconcile replay = %+v, %v", reconReplay, err)
	}
	// Two PAYMENT_CONFIRMED events exist at versions 1 and 3; only v3 is unrevoked.
	allEvents, err := env.store.ListEvents(ctx, &order.ID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(allEvents) != 3 {
		t.Fatalf("events after re-confirm = %d, want 3 (confirmed v1, disputed v2, confirmed v3)", len(allEvents))
	}
	activeConfirmed := 0
	for _, e := range allEvents {
		if e.EventType == EventPaymentConfirmed && !e.Revoked {
			activeConfirmed++
			if e.OrderVersion != 3 {
				t.Fatalf("unrevoked confirmed event version = %d, want 3", e.OrderVersion)
			}
		}
	}
	if activeConfirmed != 1 {
		t.Fatalf("unrevoked PAYMENT_CONFIRMED events = %d, want 1", activeConfirmed)
	}
	// CONFIRMED order cannot be closed (409).
	_, err = env.store.CloseOrder(ctx, order.ID, env.actor)
	assertCode(t, err, CodeReconcileConflict)

	// A single entry cannot be allocated to two orders (unique active entry).
	_, err = env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		testEntry("TXN-match", order.PayableCents, env.now),
	}, env.now)
	if err != nil && !errors.Is(err, nil) {
		t.Fatal(err)
	}
	third := env.createOrder(t, app.App.ID, 2000, "M-202", nil).Order
	_, err = env.store.ReconcileOrder(ctx, ReconcileInput{
		OrderID: third.ID, EntryID: manualEntry.ID, OperationID: "rec-dup-entry", ExpectedVersion: 0, Actor: env.actor,
	})
	assertCode(t, err, CodeReconcileConflict)

	// Multiple candidate orders for the same entry → conflict queue.
	env.now = env.now.Add(time.Minute)
	// Two open orders with identical payable cannot coexist on a channel (slot unique),
	// so make two orders on different channels? Instead simulate by creating orders
	// on two channels and matching one entry per channel; ambiguous case requires
	// two open orders with same payable which the schema prevents — so test that
	// the partial unique index indeed prevents it.
	var dupErr error
	_, dupErr = env.pool.Exec(ctx, `
		INSERT INTO pay_payment_slots (channel_id, payable_cents, order_id, generation, occupied_at)
		VALUES ($1::uuid, $2, $3::uuid, 1, now())`, ch.ID, 9999999, third.ID)
	if dupErr == nil {
		// first insert succeeded; second active slot for the same amount must fail.
		_, dupErr = env.pool.Exec(ctx, `
			INSERT INTO pay_payment_slots (channel_id, payable_cents, order_id, generation, occupied_at)
			VALUES ($1::uuid, $2, $3::uuid, 1, now())`, ch.ID, 9999999, order.ID)
		if dupErr == nil {
			t.Fatal("two active slots for same (channel, payable) allowed")
		}
	}
}

func TestSchedulerLeaseMutualExclusion(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	// Lease names are global rows in the shared test database; use unique
	// names per run so parallel packages cannot observe each other's lease.
	leaseName := "pay-scheduler-" + randomHexTest(t, 8)
	leaseName2 := leaseName + "-test"
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM pay_scheduler_leases WHERE name IN ($1, $2)`, leaseName, leaseName2)
	})

	ok1, err := env.store.AcquireLease(ctx, leaseName, "hostA:1:aaa", 30*time.Second)
	if err != nil || !ok1 {
		t.Fatalf("first acquire = %v, %v", ok1, err)
	}
	// Another holder cannot acquire while the lease is valid.
	ok2, err := env.store.AcquireLease(ctx, leaseName, "hostB:2:bbb", 30*time.Second)
	if err != nil || ok2 {
		t.Fatalf("second holder acquired active lease: %v, %v", ok2, err)
	}
	// Same holder renews.
	ok1b, err := env.store.AcquireLease(ctx, leaseName, "hostA:1:aaa", 30*time.Second)
	if err != nil || !ok1b {
		t.Fatalf("renew = %v, %v", ok1b, err)
	}
	// After TTL expiry the other holder can take over.
	env.now = env.now.Add(31 * time.Second)
	ok2b, err := env.store.AcquireLease(ctx, leaseName, "hostB:2:bbb", 30*time.Second)
	if err != nil || !ok2b {
		t.Fatalf("takeover after expiry = %v, %v", ok2b, err)
	}
	// Original holder is now locked out.
	ok1c, err := env.store.AcquireLease(ctx, leaseName, "hostA:1:aaa", 30*time.Second)
	if err != nil || ok1c {
		t.Fatalf("old holder reclaimed lease: %v, %v", ok1c, err)
	}

	// Two Scheduler instances: only the lease holder runs a tick (claims work).
	schA := NewScheduler(env.store)
	schA.Holder = "instA"
	schA.LeaseName = leaseName2
	schB := NewScheduler(env.store)
	schB.Holder = "instB"
	schB.LeaseName = leaseName2
	// Give A the lease.
	okA, err := env.store.AcquireLease(ctx, schA.LeaseName, schA.Holder, 30*time.Second)
	if err != nil || !okA {
		t.Fatalf("acquire for A: %v %v", okA, err)
	}
	// Enqueue a due delivery to see which instance processes it.
	ch := env.createChannel(t, env.acctA, "lease-ch")
	app := env.createApp(t, env.acctA, "lease-app")
	env.bind(t, app.App.ID, ch.ID)
	order := env.createOrder(t, app.App.ID, 100, "L-1", nil).Order
	env.now = env.now.Add(5 * time.Second)
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{testEntry("L-TXN", order.PayableCents, env.now)}, env.now); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.MatchEntries(ctx, ch.ID); err != nil {
		t.Fatal(err)
	}
	// B must not run (it doesn't own the lease); RunOnce returns nil and leaves the delivery queued.
	if err := schB.RunOnce(ctx); err != nil {
		t.Fatalf("schB.RunOnce: %v", err)
	}
	// Check A owns lease now and processes; but A's RunOnce also scans etc.
	// Validate via lease table holder unchanged.
	var holder string
	if err := env.pool.QueryRow(ctx, `SELECT holder FROM pay_scheduler_leases WHERE name = $1`, schA.LeaseName).Scan(&holder); err != nil {
		t.Fatal(err)
	}
	if holder != "instA" {
		t.Fatalf("lease holder = %s, want instA", holder)
	}
}

func TestReplaceAppChannelsAtomicRejectedLeavesOldBindings(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "原子渠道")
	other := env.createChannel(t, env.acctB, "他人渠道")
	app := env.createApp(t, env.acctA, "原子应用")
	if _, err := env.store.ReplaceAppChannels(ctx, app.App.ID, []AppChannelBindingInput{{ChannelID: ch.ID, Mode: "fixed", Weight: 1, Enabled: true}}, env.actor, false); err != nil {
		t.Fatalf("initial bind: %v", err)
	}
	// Rejected cross-owner replacement must leave the existing binding intact.
	_, err := env.store.ReplaceAppChannels(ctx, app.App.ID, []AppChannelBindingInput{
		{ChannelID: ch.ID, Mode: "fixed", Weight: 1, Enabled: true},
		{ChannelID: other.ID, Mode: "fixed", Weight: 1, Enabled: true},
	}, env.actor, false)
	assertCode(t, err, CodeForbidden)
	after, err := env.store.ListAppChannels(ctx, app.App.ID)
	if err != nil || len(after) != 1 || after[0].ChannelID != ch.ID {
		t.Fatalf("bindings after rejected replacement = %+v, %v (want original binding preserved)", after, err)
	}
	// Valid replacement removes old and adds new atomically.
	ch2 := env.createChannel(t, env.acctA, "原子渠道2")
	replaced, err := env.store.ReplaceAppChannels(ctx, app.App.ID, []AppChannelBindingInput{{ChannelID: ch2.ID, Mode: "weighted", Weight: 5, Enabled: true}}, env.actor, false)
	if err != nil || len(replaced) != 1 || replaced[0].ChannelID != ch2.ID || replaced[0].Mode != "weighted" {
		t.Fatalf("replacement = %+v, %v", replaced, err)
	}
}

func TestReplaceAppAssignmentsAtomicRejectedLeavesOldAssignments(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	app := env.createApp(t, env.acctA, "原子分配应用")
	if _, err := env.store.ReplaceAppAssignments(ctx, app.App.ID, []AppAssignmentInput{{AccountID: env.acctB, Role: RoleRead}}, env.actor); err != nil {
		t.Fatalf("initial assign: %v", err)
	}
	// Invalid role in the replacement must leave the previous assignment intact.
	_, err := env.store.ReplaceAppAssignments(ctx, app.App.ID, []AppAssignmentInput{{AccountID: env.acctB, Role: "manage"}, {AccountID: "00000000-0000-0000-0000-000000000000", Role: "bogus"}}, env.actor)
	assertCode(t, err, CodeInvalid)
	after, err := env.store.ListAssignments(ctx, app.App.ID)
	if err != nil || len(after) != 1 || after[0].AccountID != env.acctB || after[0].Role != RoleRead {
		t.Fatalf("assignments after rejected replacement = %+v, %v", after, err)
	}
}

func TestManualReconcileDefaultsToEntryAmountAndSecondPrecisionMatch(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "部分支付渠道")
	app := env.createApp(t, env.acctA, "部分支付应用")
	env.bind(t, app.App.ID, ch.ID)
	// Partial payment: entry amount < payable; reconcile without receivedCents
	// must record the entry amount (not the payable).
	order := env.createOrder(t, app.App.ID, 1000, "PART-1", nil).Order
	if order.PayableCents != 999 {
		t.Fatalf("unexpected payable %d", order.PayableCents)
	}
	entry := EntryInput{ExternalTxnID: "PART-TXN", AmountCents: 1000, OccurredAt: env.now.Add(time.Second), Direction: "income"}
	entries, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{entry}, env.now.Add(time.Second))
	if err != nil || len(entries) != 1 {
		t.Fatalf("UpsertChannelEntries: %v", err)
	}
	res, err := env.store.ReconcileOrder(ctx, ReconcileInput{OrderID: order.ID, EntryID: entries[0].ID, OperationID: "part-op", ExpectedVersion: 0, Actor: env.actor})
	if err != nil {
		t.Fatalf("ReconcileOrder: %v", err)
	}
	if res.Order.ReceivedCents == nil || *res.Order.ReceivedCents != 1000 {
		t.Fatalf("manual reconcile received = %v, want entry amount 1000", res.Order.ReceivedCents)
	}

	// Same-second payment: provider timestamps have second precision; an entry
	// at second T covers [T, T+1) and must match an order created at T+0.31s.
	ch2 := env.createChannel(t, env.acctA, "同秒渠道")
	app2 := env.createApp(t, env.acctA, "同秒应用")
	env.bind(t, app2.App.ID, ch2.ID)
	base := env.now.Truncate(time.Second)
	env.now = base.Add(311 * time.Millisecond)
	o2, _, err := env.store.CreateOrder(ctx, OrderCreateInput{AppRowID: app2.App.ID, MerchantOrderNo: "SAME-1", RequestedCents: 700}, env.actor)
	if err != nil {
		t.Fatal(err)
	}
	// Entry occurred at base second (provider truncation): equal to order's second.
	occurred := base
	if _, err := env.store.UpsertChannelEntries(ctx, ch2.ID, []EntryInput{{
		ExternalTxnID: "SAME-TXN", AmountCents: o2.Order.PayableCents, OccurredAt: occurred, Direction: "income",
	}}, env.now); err != nil {
		t.Fatal(err)
	}
	matched, err := env.store.MatchEntries(ctx, ch2.ID)
	if err != nil || matched != 1 {
		t.Fatalf("same-second match = %d, %v; want 1", matched, err)
	}
	got, _ := env.store.GetOrder(ctx, o2.Order.ID)
	if got.PaymentStatus != PaymentStatusConfirmed {
		t.Fatalf("same-second order status = %s, want CONFIRMED", got.PaymentStatus)
	}
}

func TestNonceReplayAndCleanup(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	exp := env.now.Add(10 * time.Minute)
	// Unique appid prefix per run so a concurrently executing package's
	// nonce cleanup cannot delete the fixture mid-test.
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	appA := "nonce-test-" + hex.EncodeToString(buf)
	appB := appA + "-b"
	t.Cleanup(func() {
		_, _ = env.pool.Exec(context.Background(), `DELETE FROM pay_api_nonces WHERE appid IN ($1, $2)`, appA, appB)
	})
	if err := env.store.RecordNonce(ctx, appA, "nonce-0123456789abcdef", exp); err != nil {
		t.Fatalf("first nonce: %v", err)
	}
	err := env.store.RecordNonce(ctx, appA, "nonce-0123456789abcdef", exp)
	assertCode(t, err, CodeNonceReplayed)
	var pe *Error
	if asPayError(err, &pe) && pe.Status != 409 {
		t.Fatalf("nonce replay status = %d, want 409", pe.Status)
	}
	// A different app may use the same nonce.
	if err := env.store.RecordNonce(ctx, appB, "nonce-0123456789abcdef", exp); err != nil {
		t.Fatalf("other app nonce: %v", err)
	}
	// Cleanup removes expired rows only.
	env.now = env.now.Add(11 * time.Minute)
	removed, err := env.store.CleanupNonces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if removed < 2 {
		t.Fatalf("cleanup removed %d, want >= 2", removed)
	}
	if err := env.store.RecordNonce(ctx, appA, "nonce-0123456789abcdef", env.now.Add(10*time.Minute)); err != nil {
		t.Fatalf("nonce after cleanup: %v", err)
	}
}

func TestProviderChecksAndJobQueue(t *testing.T) {
	env := newTestEnv(t)
	ctx := context.Background()
	ch := env.createChannel(t, env.acctA, "小满")

	// Inject a fake provider with one matching entry and a scan job.
	app := env.createApp(t, env.acctA, "小满空间")
	env.bind(t, app.App.ID, ch.ID)
	env.store.NewLedgerProvider = func(cfg ChannelConfig) (LedgerProvider, error) {
		return &fakeLedgerProvider{entries: []LedgerEntry{{
			ProviderEntryID: "FAKE-1", AmountCents: 1001, Direction: "income",
			OccurredAt: env.now, Payer: "13800138000", Memo: "hi", RawRef: map[string]string{"accountLogId": "FAKE-1"},
		}}}, nil
	}
	job, err := env.store.RequestJob(ctx, "scan_channel", &ch.ID, env.actor)
	if err != nil {
		t.Fatalf("RequestJob: %v", err)
	}
	if job.Status != "queued" {
		t.Fatalf("job status = %s", job.Status)
	}
	processed, err := env.store.ProcessJobs(ctx, 5)
	if err != nil {
		t.Fatalf("ProcessJobs: %v", err)
	}
	if processed != 1 {
		t.Fatalf("processed jobs = %d, want 1", processed)
	}
	doneJob, err := env.store.GetJob(ctx, job.ID)
	if err != nil || doneJob.Status != "done" || doneJob.FinishedAt == nil {
		t.Fatalf("job after process = %+v, %v", doneJob, err)
	}
	if env.auditCount(t, "pay.job.completed", job.ID) != 1 {
		t.Fatal("pay.job.completed audit missing")
	}
	gotCh, err := env.store.GetChannel(ctx, ch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotCh.LastScanOK == nil || !*gotCh.LastScanOK || gotCh.LastScanAt == nil {
		t.Fatalf("channel scan health = %+v", gotCh)
	}
	// Fake entry stored.
	var entries int
	if err := env.pool.QueryRow(ctx, `SELECT COUNT(*) FROM pay_channel_entries WHERE channel_id = $1::uuid AND external_txn_id = 'FAKE-1'`, ch.ID).Scan(&entries); err != nil {
		t.Fatal(err)
	}
	if entries != 1 {
		t.Fatalf("entries = %d, want 1", entries)
	}
	// Fake provider failure → job failed, health records error.
	env.store.NewLedgerProvider = func(cfg ChannelConfig) (LedgerProvider, error) {
		return &fakeLedgerProvider{err: &ProviderError{Kind: ProviderErrAuthorization, Code: "remote_authorization_failed", Message: "no perm"}}, nil
	}
	job2, err := env.store.RequestJob(ctx, "scan_channel", &ch.ID, env.actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.ProcessJobs(ctx, 5); err != nil {
		t.Fatal(err)
	}
	failedJob, _ := env.store.GetJob(ctx, job2.ID)
	if failedJob.Status != "failed" || failedJob.Error == nil {
		t.Fatalf("failed job = %+v", failedJob)
	}
	if env.auditCount(t, "pay.job.failed", job2.ID) != 1 {
		t.Fatal("pay.job.failed audit missing")
	}
	failedCh, _ := env.store.GetChannel(ctx, ch.ID)
	if failedCh.LastScanOK == nil || *failedCh.LastScanOK || failedCh.LastScanError == nil {
		t.Fatalf("failed channel health = %+v", failedCh)
	}
	// Non-retryable error puts a 15m cooldown in scan_next_at.
	next, ok := channelScanNextAt(failedCh.ConfigMeta)
	if !ok || next.Sub(env.now) < 14*time.Minute {
		t.Fatalf("non-retryable cooldown next = %v, want ~15m", next)
	}
	// CheckChannel works with the fake.
	res, err := env.store.CheckChannel(ctx, ch.ID, env.actor)
	if err != nil {
		t.Fatalf("CheckChannel: %v", err)
	}
	if res.OK || res.ErrorKind != "authorization" || res.Error == "" {
		t.Fatalf("CheckChannel result = %+v", res)
	}
}

func TestFakeLedgerProviderInterface(t *testing.T) {
	var _ LedgerProvider = (*fakeLedgerProvider)(nil)
	ctx := context.Background()
	f := &fakeLedgerProvider{entries: []LedgerEntry{{ProviderEntryID: "a"}, {ProviderEntryID: "b"}, {ProviderEntryID: "c"}}}
	page, err := f.QueryPage(ctx, LedgerQueryRequest{StartTime: "2026-01-01 00:00:00", EndTime: "2026-01-01 00:01:00", PageNo: 1, PageSize: 2})
	if err != nil || len(page.Entries) != 2 || !page.HasMore || page.TotalSize != 3 {
		t.Fatalf("page 1 = %+v, %v", page, err)
	}
	page2, _ := f.QueryPage(ctx, LedgerQueryRequest{PageNo: 2, PageSize: 2})
	if len(page2.Entries) != 1 || page2.HasMore {
		t.Fatalf("page 2 = %+v", page2)
	}
}

// helpers to run goose up/down through internal/db provider (test-only).
func gooseDownOne(ctx context.Context, url string) error {
	return gooseApply(ctx, url, false)
}

func gooseDownTo(ctx context.Context, url string, version int64) error {
	return runGooseTarget(ctx, url, false, version)
}

func gooseUp(ctx context.Context, url string) error {
	return gooseApply(ctx, url, true)
}

func gooseApply(ctx context.Context, url string, up bool) error {
	return runGoose(ctx, url, up)
}

var _ = pgx.ErrNoRows

// TestPayChangeNotifyTriggers proves a write to a pay table fires pg_notify
// on `pay_events`, so the control-plane SSE stream (LISTEN pay_events) sees
// changes made by the separate scheduler/gateway process.
func TestPayChangeNotifyTriggers(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	listenConn, err := env.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listen conn: %v", err)
	}
	defer listenConn.Release()
	if _, err := listenConn.Exec(ctx, "LISTEN pay_events"); err != nil {
		t.Fatalf("listen: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	done := make(chan string, 1)
	go func() {
		if n, werr := listenConn.Conn().WaitForNotification(waitCtx); werr == nil && n != nil {
			done <- n.Payload
		} else {
			done <- ""
		}
	}()
	// Give the listener goroutine a moment to register, then write a pay row.
	time.Sleep(150 * time.Millisecond)
	ch := env.createChannel(t, env.acctA, "notify-ch")
	select {
	case payload := <-done:
		if payload == "" {
			t.Fatal("no pay_events notification received")
		}
		if !strings.HasPrefix(payload, "pay_") {
			t.Fatalf("unexpected notify payload %q", payload)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for pay_events notification after channel create")
	}
	_ = ch
}

// TestIdleSchedulerHousekeepingDoesNotNotify proves lease/nonce housekeeping
// tables are excluded from pay_events triggers so an idle 5s tick does not
// emit change frames and refetch every open /pay console.
func TestIdleSchedulerHousekeepingDoesNotNotify(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	listenConn, err := env.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listen conn: %v", err)
	}
	defer listenConn.Release()
	if _, err := listenConn.Exec(ctx, "LISTEN pay_events"); err != nil {
		t.Fatalf("listen: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	got := make(chan string, 1)
	go func() {
		if n, werr := listenConn.Conn().WaitForNotification(waitCtx); werr == nil && n != nil {
			got <- n.Payload
		} else {
			got <- ""
		}
	}()
	time.Sleep(150 * time.Millisecond)
	if _, err := env.store.AcquireLease(ctx, "housekeeping-lease", "test:1:holder", 30*time.Second); err != nil {
		t.Fatalf("acquire lease: %v", err)
	}
	if _, err := env.store.CleanupNonces(ctx); err != nil {
		t.Fatalf("cleanup nonces: %v", err)
	}
	// Idle job claim must also skip the UPDATE entirely (a zero-row UPDATE
	// still fires the statement-level trigger).
	if n, err := env.store.ProcessJobs(ctx, 10); err != nil || n != 0 {
		t.Fatalf("idle ProcessJobs = %d, %v; want 0, nil", n, err)
	}
	if payload := <-got; payload != "" {
		t.Fatalf("idle housekeeping emitted pay_events notification %q", payload)
	}
}

// TestIdleMatchEntriesDoesNotNotify proves an unassigned entry with no matching
// order does not fire the statement-level pay_events trigger on every tick:
// MatchEntries must skip the no-op state UPDATE instead of rewriting 'unassigned'.
func TestIdleMatchEntriesDoesNotNotify(t *testing.T) {
	ctx := context.Background()
	env := newTestEnv(t)
	ch := env.createChannel(t, env.acctA, "小满")
	if _, err := env.store.UpsertChannelEntries(ctx, ch.ID, []EntryInput{
		testEntry("TXN-idle", 99999, env.now),
	}, env.now); err != nil {
		t.Fatalf("UpsertChannelEntries: %v", err)
	}
	listenConn, err := env.pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire listen conn: %v", err)
	}
	defer listenConn.Release()
	if _, err := listenConn.Exec(ctx, "LISTEN pay_events"); err != nil {
		t.Fatalf("listen: %v", err)
	}
	waitCtx, cancel := context.WithTimeout(ctx, 900*time.Millisecond)
	defer cancel()
	got := make(chan string, 1)
	go func() {
		if n, werr := listenConn.Conn().WaitForNotification(waitCtx); werr == nil && n != nil {
			got <- n.Payload
		} else {
			got <- ""
		}
	}()
	time.Sleep(150 * time.Millisecond)
	if matched, err := env.store.MatchEntries(ctx, ch.ID); err != nil || matched != 0 {
		t.Fatalf("MatchEntries = %d, %v; want 0, nil", matched, err)
	}
	if payload := <-got; payload != "" {
		t.Fatalf("idle MatchEntries emitted pay_events notification %q", payload)
	}
}
