package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// authTestPool mirrors the external integration helper but lives in package
// httpapi so the unexported revalidation helpers can be exercised directly.
// It migrates an isolated schema so package-local tests never depend on the
// shared public schema's out-of-band state.
const authTestSchema = "hive_httpapi_authz_test"

var (
	authDBOnce sync.Once
	authDBPool *pgxpool.Pool
)

func authTestPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	authDBOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		pool, err := openAuthSchemaPool(ctx)
		if err != nil {
			if os.Getenv("TEST_DATABASE_URL") != "" {
				t.Fatalf("prepare isolated auth test schema: %v", err)
			}
			t.Logf("DB integration tests skipped: %v", err)
			return
		}
		authDBPool = pool
	})
	if authDBPool == nil {
		t.Skip("isolated auth test schema is unavailable")
	}
	return authDBPool
}

func openAuthSchemaPool(ctx context.Context) (*pgxpool.Pool, error) {
	base := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if base == "" {
		base = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"
	}
	admin, err := pgx.Connect(ctx, base)
	if err != nil {
		return nil, err
	}
	defer func() { _ = admin.Close(ctx) }()
	if _, err := admin.Exec(ctx, `DROP SCHEMA IF EXISTS `+authTestSchema+` CASCADE`); err != nil {
		return nil, err
	}
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+authTestSchema); err != nil {
		return nil, err
	}
	parsed, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	query := parsed.Query()
	query.Set("search_path", authTestSchema)
	parsed.RawQuery = query.Encode()
	isolated := parsed.String()
	if _, err := db.Migrate(ctx, isolated); err != nil {
		return nil, err
	}
	return db.Open(ctx, db.Options{URL: isolated, MaxConns: 4, ApplicationName: "hive-httpapi-authz-test"})
}

func authTestSuffix(t *testing.T) string {
	t.Helper()
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw[:])
}

func TestServiceAuthValidRejectsRevokedExpiredAndScopelessIdentities(t *testing.T) {
	pool := authTestPool(t)
	ctx := context.Background()
	suffix := authTestSuffix(t)
	var accountID string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts(username,display_name,kind,role,status,created_via)
		VALUES ($1,$1,'personal','user','active','open') RETURNING id::text`, "authz"+suffix).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, accountID) })
	s := &serviceAPI{api: &api{pool: pool, sessions: session.NewManager(pool, session.Config{})}}

	sessionHash := session.HashToken("session-" + suffix)
	if _, err := pool.Exec(ctx, `INSERT INTO sessions(token_hash,account_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')`, sessionHash, accountID); err != nil {
		t.Fatal(err)
	}
	sessionAuth := session.Snapshot{AccountID: accountID, TokenHash: sessionHash, AuthSource: session.AuthSourceSession}
	if err := s.serviceAuthValid(ctx, sessionAuth, serviceManage); err != nil {
		t.Fatalf("active browser session rejected: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE sessions SET expires_at=now()-interval '1 minute' WHERE token_hash=$1`, sessionHash); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, sessionAuth, serviceManage); err == nil {
		t.Fatal("expired browser session was accepted")
	}

	tokenHash := session.HashToken("pat-" + suffix)
	var tokenID string
	if err := pool.QueryRow(ctx, `INSERT INTO api_tokens(account_id,name,prefix,token_hash,scopes)
		VALUES ($1,'authz','hvt_authz',$2,'{services:manage}') RETURNING id::text`, accountID, tokenHash).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	tokenAuth := session.Snapshot{AccountID: accountID, TokenID: tokenID, TokenHash: tokenHash, AuthSource: session.AuthSourceToken}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceManage); err != nil {
		t.Fatalf("active PAT rejected: %v", err)
	}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceUse); err == nil {
		t.Fatal("PAT missing services:use was accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET scopes='{services:use}' WHERE id=$1`, tokenID); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceManage); err == nil {
		t.Fatal("PAT whose scope was narrowed was accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET scopes='{services:manage}',expires_at=now()-interval '1 minute' WHERE id=$1`, tokenID); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceManage); err == nil {
		t.Fatal("expired PAT was accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET expires_at=NULL,revoked_at=now() WHERE id=$1`, tokenID); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceManage); err == nil {
		t.Fatal("revoked PAT was accepted")
	}

	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at=NULL WHERE id=$1`, tokenID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET status='banned' WHERE id=$1`, accountID); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, tokenAuth, serviceManage); err == nil {
		t.Fatal("PAT on a banned account was accepted")
	}
	if err := s.serviceAuthValid(ctx, session.Snapshot{AccountID: accountID, TokenHash: sessionHash, AuthSource: session.AuthSourceSession}, serviceManage); err == nil {
		t.Fatal("banned account browser session was accepted")
	}
}

func TestProviderStillAuthorizedChecksCredentialOverlap(t *testing.T) {
	pool := authTestPool(t)
	ctx := context.Background()
	suffix := authTestSuffix(t)
	var accountID, deviceID string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts(username,display_name,kind,role,status,created_via)
		VALUES ($1,$1,'personal','user','active','open') RETURNING id::text`, "cred"+suffix).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, accountID) })
	currentHash := strings.Repeat("c", 64)
	previousHash := strings.Repeat("d", 64)
	if err := pool.QueryRow(ctx, `INSERT INTO service_devices(account_id,name,group_name,secret_hash,secret_expires_at,previous_secret_hash,previous_secret_expires_at)
		VALUES ($1,$2,'default',$3,now()-interval '1 minute',$4,now()+interval '1 hour') RETURNING id::text`,
		accountID, "provider-"+suffix, currentHash, previousHash).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	sessionHash := session.HashToken("cred-session-" + suffix)
	if _, err := pool.Exec(ctx, `INSERT INTO sessions(token_hash,account_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')`, sessionHash, accountID); err != nil {
		t.Fatal(err)
	}
	s := &serviceAPI{api: &api{pool: pool, sessions: session.NewManager(pool, session.Config{})}}
	auth := session.Snapshot{AccountID: accountID, TokenHash: sessionHash, AuthSource: session.AuthSourceSession}
	provider := &serviceProviderConn{device: deviceID, credentialHash: previousHash, auth: auth, leaseOwner: "owner-" + suffix}
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		t.Fatalf("rotation-overlap credential rejected while still valid: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE service_devices SET previous_secret_expires_at=now()-interval '1 minute' WHERE id=$1`, deviceID); err != nil {
		t.Fatal(err)
	}
	if err := s.providerStillAuthorized(ctx, provider); err == nil {
		t.Fatal("expired previous credential was accepted")
	}
	if _, err := pool.Exec(ctx, `UPDATE service_devices SET secret_hash=$2,secret_expires_at=now()+interval '1 hour' WHERE id=$1`, deviceID, previousHash); err != nil {
		t.Fatal(err)
	}
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		t.Fatalf("promoted credential rejected: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE service_devices SET revoked_at=now() WHERE id=$1`, deviceID); err != nil {
		t.Fatal(err)
	}
	if err := s.providerStillAuthorized(ctx, provider); err == nil {
		t.Fatal("revoked provider device was accepted")
	}
}

func TestServiceAuthValidDistinguishesInvalidIdentityFromDependencyErrors(t *testing.T) {
	pool := authTestPool(t)
	ctx := context.Background()
	suffix := authTestSuffix(t)
	var accountID string
	if err := pool.QueryRow(ctx, `INSERT INTO accounts(username,display_name,kind,role,status,created_via)
		VALUES ($1,$1,'personal','user','active','open') RETURNING id::text`, "trans"+suffix).Scan(&accountID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id=$1`, accountID) })
	sessionHash := session.HashToken("trans-session-" + suffix)
	if _, err := pool.Exec(ctx, `INSERT INTO sessions(token_hash,account_id,expires_at) VALUES ($1,$2,now()+interval '1 hour')`, sessionHash, accountID); err != nil {
		t.Fatal(err)
	}
	auth := session.Snapshot{AccountID: accountID, TokenHash: sessionHash, AuthSource: session.AuthSourceSession}
	s := &serviceAPI{api: &api{pool: pool, sessions: session.NewManager(pool, session.Config{})}}
	if err := s.serviceAuthValid(ctx, auth, serviceManage); err != nil {
		t.Fatalf("active session rejected: %v", err)
	}
	// A cancelled context simulates a transient dependency failure; it must not be
	// classified as an invalid identity.
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err := s.serviceAuthValid(cancelled, auth, serviceManage)
	if err == nil {
		t.Fatal("cancelled authorization query returned nil")
	}
	if errors.Is(err, errServiceAuthorizationInvalid) {
		t.Fatalf("dependency failure was classified as invalid identity: %v", err)
	}
	credentialHash := strings.Repeat("a", 64)
	var deviceID string
	if err := pool.QueryRow(ctx, `INSERT INTO service_devices(account_id,name,group_name,secret_hash)
		VALUES ($1,$2,'default',$3) RETURNING id::text`, accountID, "provider-"+suffix, credentialHash).Scan(&deviceID); err != nil {
		t.Fatal(err)
	}
	provider := &serviceProviderConn{device: deviceID, credentialHash: credentialHash, auth: auth, leaseOwner: "owner-" + suffix}
	if err := s.providerStillAuthorized(cancelled, provider); err == nil || errors.Is(err, errServiceAuthorizationInvalid) {
		t.Fatalf("cancelled provider authorization error = %v, want operational error", err)
	}
	if err := s.renewServiceLeases(ctx, provider); err != nil {
		t.Fatalf("active provider lease renewal failed: %v", err)
	}
	if err := s.renewServiceLeases(cancelled, provider); err == nil || errors.Is(err, errServiceAuthorizationInvalid) {
		t.Fatalf("cancelled lease renewal error = %v, want operational error", err)
	}
	// Revoking the session is a definitive invalid identity.
	if _, err := pool.Exec(ctx, `UPDATE sessions SET expires_at=now()-interval '1 minute' WHERE token_hash=$1`, sessionHash); err != nil {
		t.Fatal(err)
	}
	if err := s.serviceAuthValid(ctx, auth, serviceManage); !errors.Is(err, errServiceAuthorizationInvalid) {
		t.Fatalf("expired session error = %v, want invalid authorization", err)
	}
	if err := s.renewServiceLeases(ctx, provider); !errors.Is(err, errServiceAuthorizationInvalid) {
		t.Fatalf("lease renewal with revoked session error = %v, want invalid authorization", err)
	}
}
