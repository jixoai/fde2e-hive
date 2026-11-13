package db_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/bandwidth"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func isCheckViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514"
}

// TestEndpointBandwidthModes covers the fixed/elastic allocation contract at
// the query layer: the migration default, the mode-aware constraints, the quota
// aggregation (fixed only) and the effective-share parity between SQL and the
// Go arithmetic.
func TestEndpointBandwidthModes(t *testing.T) {
	pool := requireDatabase(t)
	q := sqlcgen.New(pool)
	ctx := context.Background()
	suffix := queryTestSuffix(t)

	ownerID := seedQueryAccount(t, pool, queryTestUsername(suffix, "bw"), "user", "active", "personal", nil)
	target := "https://example.com"

	// Product example: 20000 total, 2000 TURN, 4000 fixed, two elastic 1/3.
	if _, err := pool.Exec(ctx,
		`UPDATE accounts SET bandwidth_kbps = 20000, turn_bandwidth_kbps = 2000 WHERE id = $1::uuid`,
		ownerID); err != nil {
		t.Fatalf("set account pool: %v", err)
	}

	create := func(label, mode string, kbps int32, weight int32) (sqlcgen.CreateEndpointRow, error) {
		return q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
			AccountID:        ownerID,
			Label:            label + "-" + suffix,
			Fqdn:             label + "-" + suffix + ".site.fde2e.com",
			Mode:             "proxy",
			Protocol:         "https",
			TargetUrl:        &target,
			UpstreamPathMode: "prefix",
			BandwidthKbps:    kbps,
			BandwidthMode:    mode,
			BandwidthWeight:  weight,
		})
	}

	fixedRow, err := create("fixed", bandwidth.ModeFixed, 4000, 1)
	if err != nil {
		t.Fatalf("create fixed: %v", err)
	}
	if fixedRow.BandwidthMode != bandwidth.ModeFixed || fixedRow.BandwidthWeight != 1 || fixedRow.BandwidthKbps != 4000 {
		t.Fatalf("fixed row = %+v", fixedRow)
	}
	elasticOne, err := create("el1", bandwidth.ModeElastic, 0, 1)
	if err != nil {
		t.Fatalf("create elastic 1: %v", err)
	}
	elasticThree, err := create("el3", bandwidth.ModeElastic, 0, 3)
	if err != nil {
		t.Fatalf("create elastic 3: %v", err)
	}

	// Quota aggregation counts only fixed reservations and sums elastic weights.
	usage, err := q.GetAccountEndpointBandwidthUsage(ctx, ownerID)
	if err != nil || usage.FixedKbps != 4000 || usage.ElasticWeightTotal != 4 {
		t.Fatalf("usage = %+v, %v; want fixed 4000 weight 4", usage, err)
	}

	// Effective shares come from the SQL read path (the API/console source).
	poolState := bandwidth.Pool{
		LimitKbps: 20000, TurnKbps: 2000, FixedKbps: usage.FixedKbps,
		ElasticWeightTotal: usage.ElasticWeightTotal,
	}
	wantOne := int32(poolState.EffectiveKbps(bandwidth.ModeElastic, 0, 1))
	wantThree := int32(poolState.EffectiveKbps(bandwidth.ModeElastic, 0, 3))
	if wantOne != 3500 || wantThree != 10500 {
		t.Fatalf("go arithmetic = %d/%d, want 3500/10500", wantOne, wantThree)
	}
	for name, tc := range map[string]struct {
		id   string
		want int32
	}{
		"fixed":     {fixedRow.ID, 4000},
		"elastic-1": {elasticOne.ID, wantOne},
		"elastic-3": {elasticThree.ID, wantThree},
	} {
		detail, detailErr := q.GetEndpointByID(ctx, tc.id)
		if detailErr != nil {
			t.Fatalf("detail %s: %v", name, detailErr)
		}
		if detail.EffectiveBandwidthKbps != tc.want {
			t.Errorf("%s effective = %d, want %d", name, detail.EffectiveBandwidthKbps, tc.want)
		}
	}

	// The frps auth snapshot (tunnel rows only) uses the same arithmetic.
	tunnelTarget := "127.0.0.1"
	tunnelPort := int32(8788)
	tokenHash := sha256HexOf("bw-tunnel-" + suffix)
	tunnelRow, err := q.CreateEndpoint(ctx, sqlcgen.CreateEndpointParams{
		AccountID: ownerID, Label: "tunnel-" + suffix, Fqdn: "tunnel-" + suffix + ".site.fde2e.com",
		Mode: "tunnel", Protocol: "http", UpstreamPathMode: "prefix",
		TargetHost: &tunnelTarget, TargetPort: &tunnelPort, TokenHash: &tokenHash,
		BandwidthKbps: 0, BandwidthMode: bandwidth.ModeElastic, BandwidthWeight: 1,
	})
	if err != nil {
		t.Fatalf("create elastic tunnel: %v", err)
	}
	auth, err := q.GetEndpointAuthByID(ctx, tunnelRow.ID)
	if err != nil {
		t.Fatalf("auth: %v", err)
	}
	// Adding the tunnel (weight 1) changes the shared weight total to 5.
	wantAuth := int32(int64(14000) * 1 / 5)
	if auth.EffectiveBandwidthKbps != wantAuth {
		t.Errorf("auth effective = %d, want %d (SQL/Go parity)", auth.EffectiveBandwidthKbps, wantAuth)
	}
	if auth.BandwidthMode != bandwidth.ModeElastic || auth.BandwidthWeight != 1 {
		t.Errorf("auth mode/weight = %s/%d", auth.BandwidthMode, auth.BandwidthWeight)
	}

	// Elastic does not consume quota; fixed does — aggregate stays fixed-only.
	if usage, err = q.GetAccountEndpointBandwidthUsage(ctx, ownerID); err != nil ||
		usage.FixedKbps != 4000 || usage.ElasticWeightTotal != 5 {
		t.Fatalf("usage after tunnel = %+v, %v; want fixed 4000 weight 5", usage, err)
	}

	// Mode-aware constraints (database is the last line of defence).
	if _, err := create("bad-fixed", bandwidth.ModeFixed, 0, 1); !isCheckViolation(err) {
		t.Errorf("fixed with 0 kbps error = %v, want check violation", err)
	}
	if _, err := create("bad-fixed-w", bandwidth.ModeFixed, 4000, 2); !isCheckViolation(err) {
		t.Errorf("fixed with weight 2 error = %v, want check violation", err)
	}
	if _, err := create("bad-elastic", bandwidth.ModeElastic, 1000, 1); !isCheckViolation(err) {
		t.Errorf("elastic with kbps error = %v, want check violation", err)
	}
	if _, err := create("bad-weight", bandwidth.ModeElastic, 0, 101); !isCheckViolation(err) {
		t.Errorf("elastic weight 101 error = %v, want check violation", err)
	}

	// Migration default: a row inserted without the new columns is fixed/weight 1
	// (the legacy INSERT shape every old client uses).
	var mode string
	var weight int32
	if err := pool.QueryRow(ctx,
		`INSERT INTO endpoints (account_id, label, fqdn, mode, protocol, target_url, bandwidth_kbps)
		 VALUES ($1::uuid, $2, $3, 'proxy', 'https', $4, 1000)
		 RETURNING bandwidth_mode, bandwidth_weight`,
		ownerID, "legacy-"+suffix, "legacy-"+suffix+".site.fde2e.com", target,
	).Scan(&mode, &weight); err != nil {
		t.Fatalf("legacy-shaped insert: %v", err)
	}
	if mode != bandwidth.ModeFixed || weight != 1 {
		t.Errorf("legacy defaults = %s/%d, want fixed/1", mode, weight)
	}

	// Switching fixed -> elastic releases the reservation in the aggregate.
	if _, err := q.UpdateEndpoint(ctx, sqlcgen.UpdateEndpointParams{
		Protocol: "https", TargetUrl: &target, UpstreamPathMode: "prefix",
		BandwidthKbps: 0, BandwidthMode: bandwidth.ModeElastic, BandwidthWeight: 2,
		EndpointID: fixedRow.ID,
	}); err != nil {
		t.Fatalf("switch fixed->elastic: %v", err)
	}
	if usage, err = q.GetAccountEndpointBandwidthUsage(ctx, ownerID); err != nil ||
		usage.FixedKbps != 1000 || usage.ElasticWeightTotal != 7 {
		t.Fatalf("usage after switch = %+v, %v; want fixed 1000 weight 7", usage, err)
	}
}
