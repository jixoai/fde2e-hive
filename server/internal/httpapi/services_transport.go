package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

var errServiceAuthorizationInvalid = errors.New("service authorization is invalid")

const (
	serviceWSReadLimit                  = 256 << 10
	serviceWSTextLimit                  = 16 << 10
	servicePairTimeout                  = 30 * time.Second
	serviceDownloadPollInterval         = 5 * time.Second
	serviceP2PTimeout                   = 45 * time.Second
	serviceP2PMaxDuration               = 6 * time.Hour
	serviceWSIdleTimeout                = 60 * time.Second
	serviceWSMaxDuration                = 6 * time.Hour
	serviceWSMinChunk                   = 4 << 10
	serviceWSWriteTimeout               = 30 * time.Second
	serviceWSAuthInterval               = 15 * time.Second
	serviceMaxActiveTransfers           = 256
	serviceMaxActiveTransfersPerAccount = 16
	serviceMaxProviderLeases            = 32
)

type serviceEvent struct {
	Type             string   `json:"type"`
	JobID            string   `json:"jobId,omitempty"`
	TransferID       string   `json:"transferId,omitempty"`
	ServiceID        string   `json:"serviceId,omitempty"`
	SigningKeyID     string   `json:"signingKeyId,omitempty"`
	LineageRootID    string   `json:"lineageRootId,omitempty"`
	LineageKeyIDs    []string `json:"lineageKeyIds,omitempty"`
	Name             string   `json:"name,omitempty"`
	Preset           string   `json:"preset,omitempty"`
	AndroidPackageID string   `json:"androidPackageId,omitempty"`
	InputBytes       int64    `json:"inputBytes,omitempty"`
	InputSHA256      string   `json:"inputSha256,omitempty"`
	InputFormat      string   `json:"inputFormat,omitempty"`
	InputPresent     bool     `json:"inputPresent,omitempty"`
	Args             []string `json:"args,omitempty"`
	Failure          string   `json:"failure,omitempty"`
	State            string   `json:"state,omitempty"`
	LeaseToken       string   `json:"leaseToken,omitempty"`
}

type serviceProviderConn struct {
	device         string
	credentialHash string
	auth           session.Snapshot
	conn           *websocket.Conn
	leaseOwner     string
	mu             sync.Mutex
	claimMu        sync.Mutex
	leaseMu        sync.RWMutex
	leaseTokens    map[string]string
}

type serviceTransferKey struct {
	id        string
	transport string
}

// serviceP2PReadyTracker arms the fixed P2P transmission window exactly once,
// when both peers report ready for the first time. Repeated p2p_ready frames
// must not extend the quota/transfer lifetime.
type serviceP2PReadyTracker struct {
	ready map[string]bool
	armed bool
}

func (t *serviceP2PReadyTracker) markReady(side string) bool {
	if t.ready == nil {
		t.ready = make(map[string]bool, 2)
	}
	t.ready[side] = true
	if t.armed || !t.ready["caller"] || !t.ready["provider"] {
		return false
	}
	t.armed = true
	return true
}

type serviceTransferPair struct {
	id             string
	transport      string
	jobID          string
	serviceID      string
	leaseTokenHash string
	mu             sync.Mutex
	peers          map[string]*websocket.Conn
	devices        map[string]struct{}
	auth           map[string]session.Snapshot
	credentials    map[string]string
	ready          chan struct{}
	done           chan struct{}
	readyOnce      sync.Once
	doneOnce       sync.Once
	relayOnce      sync.Once
	relayCtx       context.Context
	cancelRelay    context.CancelFunc
}

func (p *serviceTransferPair) key() serviceTransferKey {
	return serviceTransferKey{id: p.id, transport: p.transport}
}

func (p *serviceTransferPair) snapshotPeers() []*websocket.Conn {
	p.mu.Lock()
	defer p.mu.Unlock()
	conns := make([]*websocket.Conn, 0, len(p.peers))
	for _, conn := range p.peers {
		conns = append(conns, conn)
	}
	return conns
}

type serviceHub struct {
	mu                   sync.RWMutex
	providers            map[string]map[*serviceProviderConn]struct{}
	transfers            map[serviceTransferKey]*serviceTransferPair
	transferReservations map[string]serviceTransferReservation
	activeTransfers      int
	activeByAccount      map[string]int
}

type serviceTransferReservation struct {
	accountID string
	refs      int
}

func newServiceHub() *serviceHub {
	return &serviceHub{
		providers: make(map[string]map[*serviceProviderConn]struct{}), transfers: make(map[serviceTransferKey]*serviceTransferPair),
		transferReservations: make(map[string]serviceTransferReservation), activeByAccount: make(map[string]int),
	}
}

func (h *serviceHub) reserveTransfer(id, accountID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if reservation, ok := h.transferReservations[id]; ok {
		if reservation.accountID != accountID {
			return false
		}
		reservation.refs++
		h.transferReservations[id] = reservation
		return true
	}
	if h.activeTransfers >= serviceMaxActiveTransfers || h.activeByAccount[accountID] >= serviceMaxActiveTransfersPerAccount {
		return false
	}
	h.activeTransfers++
	h.activeByAccount[accountID]++
	h.transferReservations[id] = serviceTransferReservation{accountID: accountID, refs: 1}
	return true
}

func (h *serviceHub) releaseTransfer(id, accountID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	reservation, ok := h.transferReservations[id]
	if !ok || reservation.accountID != accountID {
		return
	}
	if reservation.refs <= 1 {
		delete(h.transferReservations, id)
		h.activeTransfers--
		h.activeByAccount[accountID]--
		if h.activeByAccount[accountID] <= 0 {
			delete(h.activeByAccount, accountID)
		}
		return
	}
	reservation.refs--
	h.transferReservations[id] = reservation
}

func (h *serviceHub) online(device string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.providers[device]) > 0
}

func (h *serviceHub) disconnect(device string) {
	h.mu.Lock()
	connections := h.providers[device]
	delete(h.providers, device)
	var affected []*serviceTransferPair
	var transferConns []*websocket.Conn
	for _, pair := range h.transfers {
		pair.mu.Lock()
		_, participates := pair.devices[device]
		if participates {
			affected = append(affected, pair)
			for _, conn := range pair.peers {
				transferConns = append(transferConns, conn)
			}
		}
		pair.mu.Unlock()
	}
	h.mu.Unlock()
	for conn := range connections {
		_ = conn.conn.CloseNow()
	}
	for _, conn := range transferConns {
		_ = conn.CloseNow()
	}
	for _, pair := range affected {
		h.leaveTransfer(pair)
	}
}

func (h *serviceHub) disconnectService(serviceID string) {
	if serviceID == "" {
		return
	}
	h.mu.Lock()
	var pairs []*serviceTransferPair
	var conns []*websocket.Conn
	for _, pair := range h.transfers {
		pair.mu.Lock()
		if pair.serviceID == serviceID {
			pairs = append(pairs, pair)
			for _, conn := range pair.peers {
				conns = append(conns, conn)
			}
		}
		pair.mu.Unlock()
	}
	h.mu.Unlock()
	for _, conn := range conns {
		_ = conn.CloseNow()
	}
	for _, pair := range pairs {
		h.leaveTransfer(pair)
	}
}

func (h *serviceHub) publish(device string, event serviceEvent) {
	h.mu.RLock()
	connections := make([]*serviceProviderConn, 0, len(h.providers[device]))
	for conn := range h.providers[device] {
		connections = append(connections, conn)
	}
	h.mu.RUnlock()
	if len(connections) == 0 {
		return
	}
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	for _, conn := range connections {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		conn.mu.Lock()
		err := conn.conn.Write(ctx, websocket.MessageText, data)
		conn.mu.Unlock()
		cancel()
		if err != nil {
			h.removeProvider(conn)
			_ = conn.conn.CloseNow()
		}
	}
}

func (h *serviceHub) providerConnections(device string) []*serviceProviderConn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	connections := make([]*serviceProviderConn, 0, len(h.providers[device]))
	for conn := range h.providers[device] {
		connections = append(connections, conn)
	}
	return connections
}

func (h *serviceHub) clearLeaseToken(deviceID, jobID string) {
	for _, provider := range h.providerConnections(deviceID) {
		provider.clearLeaseToken(jobID)
	}
}

func (h *serviceHub) publishToProvider(conn *serviceProviderConn, event serviceEvent) error {
	data, err := json.Marshal(event)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn.mu.Lock()
	err = conn.conn.Write(ctx, websocket.MessageText, data)
	conn.mu.Unlock()
	if err != nil {
		h.removeProvider(conn)
		_ = conn.conn.CloseNow()
	}
	return err
}

func (conn *serviceProviderConn) setLeaseToken(jobID, token string) {
	conn.leaseMu.Lock()
	if conn.leaseTokens == nil {
		conn.leaseTokens = make(map[string]string)
	}
	conn.leaseTokens[jobID] = token
	conn.leaseMu.Unlock()
}

func (conn *serviceProviderConn) hasLeaseCapacity() bool {
	conn.leaseMu.RLock()
	defer conn.leaseMu.RUnlock()
	return len(conn.leaseTokens) < serviceMaxProviderLeases
}

func (conn *serviceProviderConn) clearLeaseToken(jobID string) {
	conn.leaseMu.Lock()
	delete(conn.leaseTokens, jobID)
	conn.leaseMu.Unlock()
}

func (conn *serviceProviderConn) leaseToken(jobID string) string {
	conn.leaseMu.RLock()
	defer conn.leaseMu.RUnlock()
	return conn.leaseTokens[jobID]
}

func (h *serviceHub) addProvider(conn *serviceProviderConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.providers[conn.device] == nil {
		h.providers[conn.device] = make(map[*serviceProviderConn]struct{})
	}
	h.providers[conn.device][conn] = struct{}{}
}

func (h *serviceHub) removeProvider(conn *serviceProviderConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	connections := h.providers[conn.device]
	delete(connections, conn)
	if len(connections) == 0 {
		delete(h.providers, conn.device)
	}
}

func (h *serviceHub) hasActiveTransfer(id string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	_, ws := h.transfers[serviceTransferKey{id: id, transport: "ws"}]
	_, p2p := h.transfers[serviceTransferKey{id: id, transport: "p2p"}]
	return ws || p2p
}

func (h *serviceHub) joinTransfer(id, transport, side string, conn *websocket.Conn, jobID, serviceID, leaseTokenHash string, devices ...string) (*serviceTransferPair, bool, error) {
	return h.joinTransferWithAuth(id, transport, side, conn, jobID, serviceID, leaseTokenHash, session.Snapshot{}, "", devices...)
}

func (h *serviceHub) joinTransferWithAuth(id, transport, side string, conn *websocket.Conn, jobID, serviceID, leaseTokenHash string, auth session.Snapshot, credentialHash string, devices ...string) (*serviceTransferPair, bool, error) {
	if transport == "" {
		transport = "ws"
	}
	key := serviceTransferKey{id: id, transport: transport}
	h.mu.Lock()
	pair := h.transfers[key]
	if pair == nil {
		relayCtx, cancelRelay := context.WithCancel(context.Background())
		pair = &serviceTransferPair{id: id, transport: transport, peers: make(map[string]*websocket.Conn), devices: make(map[string]struct{}), auth: make(map[string]session.Snapshot), credentials: make(map[string]string), ready: make(chan struct{}), done: make(chan struct{}), relayCtx: relayCtx, cancelRelay: cancelRelay}
		h.transfers[key] = pair
	}
	h.mu.Unlock()

	pair.mu.Lock()
	if _, exists := pair.peers[side]; exists {
		pair.mu.Unlock()
		return nil, false, fmt.Errorf("duplicate %s peer", side)
	}
	pair.peers[side] = conn
	if auth.AccountID != "" {
		pair.auth[side] = auth
	}
	if credentialHash != "" {
		pair.credentials[side] = credentialHash
	}
	pair.jobID = jobID
	pair.serviceID = serviceID
	if leaseTokenHash != "" {
		pair.leaseTokenHash = leaseTokenHash
	}
	for _, device := range devices {
		if device != "" {
			pair.devices[device] = struct{}{}
		}
	}
	ready := len(pair.peers) == 2
	if ready {
		pair.readyOnce.Do(func() { close(pair.ready) })
	}
	pair.mu.Unlock()
	return pair, ready, nil
}

func (h *serviceHub) leaveTransfer(pair *serviceTransferPair) {
	pair.doneOnce.Do(func() {
		if pair.cancelRelay != nil {
			pair.cancelRelay()
		}
		close(pair.done)
	})
	h.mu.Lock()
	if h.transfers[pair.key()] == pair {
		delete(h.transfers, pair.key())
	}
	h.mu.Unlock()
}

type serviceWSOutput struct {
	Body func(huma.Context)
}

type serviceListenEventInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
}

type serviceTransferInput struct {
	DeviceSecret string `header:"X-Hive-Device" required:"true" maxLength:"128"`
	ID           string `path:"id" format:"uuid"`
	Side         string `query:"side" enum:"caller,provider"`
	Transport    string `query:"transport" enum:"ws,p2p"`
	LeaseToken   string `header:"X-Hive-Execution-Lease" maxLength:"128" doc:"提供端领取任务时收到的执行租约令牌；仅上传传输需要"`
}

type serviceP2PSignal struct {
	Type string `json:"type"`
	Kind string `json:"kind,omitempty"`
	Data string `json:"data,omitempty"`
}

type serviceP2PComplete struct {
	Type   string `json:"type"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256"`
}

type serviceTransferAccess struct {
	JobID          string
	ServiceID      string
	Direction      string
	CallerID       string
	ProviderID     string
	SourceSide     string
	Expected       int64
	ExpectedHash   string
	LeaseTokenHash string
	// CallerAuth/ProviderAuth and the presented credential hashes are captured
	// when the pair is joined and re-checked at every authorization interval and
	// commit. Empty values fail closed for authenticated HTTP paths.
	CallerAuth             session.Snapshot
	ProviderAuth           session.Snapshot
	CallerCredentialHash   string
	ProviderCredentialHash string
	// AttemptGeneration identifies this transfer attempt. It is captured at
	// request time and advanced on each successful pair activation; every
	// transfer write from a superseded attempt affects zero rows.
	AttemptGeneration int
}

type serviceTransferVerifier struct {
	expectedBytes int64
	expectedHash  string
	bytes         int64
	digest        hash.Hash
}

func newServiceTransferVerifier(expectedBytes int64, expectedHash string) *serviceTransferVerifier {
	return &serviceTransferVerifier{expectedBytes: expectedBytes, expectedHash: expectedHash, digest: sha256.New()}
}

func readServiceTransferFrame(ctx context.Context, source *websocket.Conn, idleTimeout time.Duration) (websocket.MessageType, []byte, error) {
	readCtx, cancel := context.WithTimeout(ctx, idleTimeout)
	defer cancel()
	return source.Read(readCtx)
}

func serviceTransferContext(ctx context.Context, maxDuration time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, maxDuration)
}

func validServiceWSChunk(chunkBytes, transferredBytes, expectedBytes int64) bool {
	if chunkBytes <= 0 || transferredBytes < 0 || expectedBytes < 0 || transferredBytes+chunkBytes > expectedBytes {
		return false
	}
	return chunkBytes >= serviceWSMinChunk || transferredBytes+chunkBytes == expectedBytes
}

func (v *serviceTransferVerifier) Write(chunk []byte) error {
	if int64(len(chunk)) > v.expectedBytes-v.bytes {
		return fmt.Errorf("transfer exceeded expected length")
	}
	v.bytes += int64(len(chunk))
	_, _ = v.digest.Write(chunk)
	return nil
}

func (v *serviceTransferVerifier) Complete() bool {
	return v.bytes == v.expectedBytes && hex.EncodeToString(v.digest.Sum(nil)) == v.expectedHash
}

func (s *serviceAPI) expireJobs(ctx context.Context) error {
	_, err := s.expireJobsBatch(ctx)
	return err
}

func (s *serviceAPI) expireJobsBatch(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `WITH expired AS (
		SELECT id FROM service_jobs
		WHERE finished_at IS NULL AND expires_at<=now()
		ORDER BY expires_at,id LIMIT 100 FOR UPDATE SKIP LOCKED
	)
	UPDATE service_jobs j SET state='failed',failure='timeout',finished_at=now(),
		execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
		callback_status=CASE WHEN j.callback_status='armed' THEN 'pending' ELSE j.callback_status END,
		callback_next_attempt_at=CASE WHEN j.callback_status='armed' THEN now() ELSE j.callback_next_attempt_at END
	FROM expired WHERE j.id=expired.id AND j.finished_at IS NULL`)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() > 0 {
		s.notifyCallbackDispatch()
	}
	return tag.RowsAffected(), nil
}

func (s *serviceAPI) listen(ctx context.Context, in *serviceListenEventInput) (*serviceWSOutput, error) {
	actor, err := s.actor(ctx, in.DeviceSecret, serviceManage)
	if err != nil {
		return nil, err
	}
	snap, _ := SessionFromContext(ctx)
	return &serviceWSOutput{Body: func(hctx huma.Context) {
		req, writer := humachi.Unwrap(hctx)
		s.listenProvider(hctx.Context(), writer, req, actor, hashSecret(in.DeviceSecret), snap)
	}}, nil
}

func (s *serviceAPI) listenProvider(ctx context.Context, writer http.ResponseWriter, req *http.Request, actor serviceActor, credentialHash string, auth session.Snapshot) {
	conn, err := websocket.Accept(writer, req, nil)
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "provider disconnected")
	conn.SetReadLimit(4096)
	leaseOwner, err := newOpaqueToken(32)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "could not create execution lease owner")
		return
	}
	provider := &serviceProviderConn{device: actor.device, credentialHash: credentialHash, auth: auth, conn: conn, leaseOwner: leaseOwner, leaseTokens: make(map[string]string)}
	if err := s.serviceAuthValid(ctx, provider.auth, serviceManage); err != nil {
		s.logger.Warn("private service: provider registration rejected", "device_id", actor.device, "error", err)
		_ = conn.Close(websocket.StatusPolicyViolation, "Hive identity is no longer authorized")
		return
	}
	if err := s.registerServiceProvider(ctx, provider); err != nil {
		s.logger.Warn("private service: provider registration rejected", "device_id", actor.device, "error", err)
		_ = conn.Close(websocket.StatusPolicyViolation, "provider device is no longer authorized")
		return
	}
	defer s.hub.removeProvider(provider)
	_, _ = s.pool.Exec(ctx, `UPDATE service_devices SET last_seen_at=now() WHERE id=$1 AND revoked_at IS NULL`, actor.device)

	if err := s.publishPendingJobs(ctx, provider); err != nil {
		s.logger.Warn("private service: publish pending jobs", "error", err)
	}
	if err := s.publishPendingDownloads(ctx, provider); err != nil {
		s.logger.Warn("private service: replay pending downloads", "error", err)
	}
	ticker := time.NewTicker(serviceWSAuthInterval)
	defer ticker.Stop()
	downloadTicker := time.NewTicker(serviceDownloadPollInterval)
	defer downloadTicker.Stop()
	read := make(chan error, 1)
	go func() {
		for {
			_, _, err := conn.Read(ctx)
			if err != nil {
				read <- err
				return
			}
		}
	}()
	for {
		select {
		case err := <-read:
			if err != nil {
				return
			}
		case <-downloadTicker.C:
			if err := s.publishPendingDownloads(ctx, provider); err != nil {
				s.logger.Warn("private service: replay pending downloads", "error", err)
			}
		case <-ticker.C:
			pingCtx, cancelPing := context.WithTimeout(ctx, 5*time.Second)
			pingErr := conn.Ping(pingCtx)
			cancelPing()
			if pingErr != nil {
				return
			}
			if _, err := s.pool.Exec(ctx, `UPDATE service_devices SET last_seen_at=now() WHERE id=$1 AND revoked_at IS NULL`, actor.device); err != nil {
				return
			}
			if err := s.renewServiceLeases(ctx, provider); err != nil {
				if errors.Is(err, errServiceAuthorizationInvalid) {
					s.failProviderJobs(ctx, provider, "unavailable")
				}
				s.logger.Warn("private service: renew execution leases", "device_id", actor.device, "error", err)
				return
			}
			if err := s.publishPendingJobs(ctx, provider); err != nil {
				s.logger.Warn("private service: replay pending jobs", "error", err)
			}
			if err := s.publishPendingDownloads(ctx, provider); err != nil {
				s.logger.Warn("private service: replay pending downloads", "error", err)
			}
		case <-ctx.Done():
			return
		}
	}
}

func (s *serviceAPI) registerServiceProvider(ctx context.Context, provider *serviceProviderConn) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var deviceID string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM service_devices
			WHERE id=$1 AND revoked_at IS NULL AND
			((secret_hash=$2 AND secret_expires_at>now()) OR
			 (previous_secret_hash=$2 AND previous_secret_expires_at>now()))
			FOR SHARE`, provider.device, provider.credentialHash).Scan(&deviceID); err != nil {
			return err
		}
		// Keep the shared device lock until the in-memory provider entry exists.
		// Device revocation takes FOR UPDATE before removing provider entries.
		s.hub.addProvider(provider)
		return nil
	})
}

const serviceExecutionLeaseDuration = 90 * time.Second

func (s *serviceAPI) publishPendingJobs(ctx context.Context, provider *serviceProviderConn) error {
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		return err
	}
	if err := s.expireJobs(ctx); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT j.id::text
		FROM service_jobs j
		JOIN private_services p ON p.id=j.service_id
		LEFT JOIN service_transfers t ON t.job_id=j.id AND t.direction='upload'
		WHERE p.provider_id=$1 AND p.removed_at IS NULL AND j.state IN ('uploading','running')
		AND j.expires_at>now()
		ORDER BY j.created_at LIMIT $2`, provider.device, serviceMaxProviderLeases)
	if err != nil {
		return err
	}
	jobIDs := make([]string, 0)
	for rows.Next() {
		var jobID string
		if err := rows.Scan(&jobID); err != nil {
			rows.Close()
			return err
		}
		jobIDs = append(jobIDs, jobID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, jobID := range jobIDs {
		if _, err := s.claimAndPublishJob(ctx, provider, jobID); err != nil {
			return err
		}
	}
	return nil
}

func (s *serviceAPI) claimAndPublishJob(ctx context.Context, provider *serviceProviderConn, jobID string) (bool, error) {
	provider.claimMu.Lock()
	defer provider.claimMu.Unlock()
	if !provider.hasLeaseCapacity() {
		return false, nil
	}
	// Revalidate immediately before a task leaves Hive. A provider may have
	// been admitted before its PAT/session or device credential was revoked.
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		return false, err
	}
	event, claimed, err := s.claimProviderJob(ctx, provider, jobID)
	if err != nil || !claimed {
		return false, err
	}
	if err := s.hub.publishToProvider(provider, *event); err != nil {
		provider.clearLeaseToken(event.JobID)
		releaseCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.pool.Exec(releaseCtx, `UPDATE service_jobs SET execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL
			WHERE id=$1 AND execution_lease_hash=$2 AND execution_lease_owner_hash=$3`, event.JobID, hashServiceLeaseToken(event.LeaseToken), hashServiceLeaseToken(provider.leaseOwner))
		return false, err
	}
	return true, nil
}

func (s *serviceAPI) publishJobToOnlineProvider(ctx context.Context, providerID, jobID string) error {
	var lastErr error
	for _, provider := range s.hub.providerConnections(providerID) {
		claimed, err := s.claimAndPublishJob(ctx, provider, jobID)
		if err != nil {
			lastErr = err
		}
		if claimed {
			return lastErr
		}
	}
	return lastErr
}

func (s *serviceAPI) publishLeasedJobEvent(ctx context.Context, providerID string, event serviceEvent) {
	for _, provider := range s.hub.providerConnections(providerID) {
		token := provider.leaseToken(event.JobID)
		if token == "" {
			continue
		}
		var valid bool
		err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_jobs j JOIN private_services p ON p.id=j.service_id
			WHERE j.id=$1 AND p.provider_id=$2 AND j.execution_lease_hash=$3
			AND j.execution_lease_owner_hash=$4 AND j.execution_lease_expires_at>now()
			AND j.finished_at IS NULL)`, event.JobID, providerID, hashServiceLeaseToken(token), hashServiceLeaseToken(provider.leaseOwner)).Scan(&valid)
		if err == nil && valid {
			event.LeaseToken = token
			if err := s.hub.publishToProvider(provider, event); err != nil {
				s.logger.Warn("private service: publish leased job event", "job_id", event.JobID, "error", err)
			}
			return
		}
		if err != nil {
			s.logger.Warn("private service: verify execution lease", "job_id", event.JobID, "error", err)
		}
		provider.clearLeaseToken(event.JobID)
	}
}

func (s *serviceAPI) publishUploadedJobReady(ctx context.Context, jobID, transferID string) {
	var event serviceEvent
	var providerID string
	var encryptedArgs []byte
	err := s.pool.QueryRow(ctx, `SELECT j.id::text,t.id::text,p.id::text,p.name,p.preset,COALESCE(p.android_package_id,''),
		COALESCE(p.signing_key_id::text,''),COALESCE(p.lineage_root_id::text,''),COALESCE(p.lineage_key_ids,'{}'::uuid[]),
		j.input_bytes,j.input_hash,j.input_format,j.input_present,j.input_args_enc,j.state,p.provider_id::text
		FROM service_jobs j JOIN private_services p ON p.id=j.service_id
		JOIN service_transfers t ON t.job_id=j.id AND t.id=$2 AND t.direction='upload'
		WHERE j.id=$1 AND t.completed_at IS NOT NULL AND t.failure=''`, jobID, transferID).Scan(
		&event.JobID, &event.TransferID, &event.ServiceID, &event.Name, &event.Preset, &event.AndroidPackageID,
		&event.SigningKeyID, &event.LineageRootID, &event.LineageKeyIDs,
		&event.InputBytes, &event.InputSHA256, &event.InputFormat, &event.InputPresent, &encryptedArgs, &event.State, &providerID)
	if err != nil {
		s.logger.Warn("private service: load completed upload event", "job_id", jobID, "error", err)
		return
	}
	event.Type = "input_ready"
	event.Args, err = s.decryptServiceArgs(event.JobID, event.ServiceID, encryptedArgs)
	if err != nil {
		event.Type = "job_error"
		event.Failure = "arguments_unavailable"
	}
	s.publishLeasedJobEvent(ctx, providerID, event)
}

func (s *serviceAPI) claimProviderJob(ctx context.Context, provider *serviceProviderConn, jobID string) (*serviceEvent, bool, error) {
	token, err := newOpaqueToken(32)
	if err != nil {
		return nil, false, err
	}
	var event serviceEvent
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockServiceDevices(ctx, tx, provider.device); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		var serviceID string
		if err := tx.QueryRow(ctx, `SELECT p.id::text FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id
			WHERE j.id=$1 AND p.provider_id=$2 AND p.removed_at IS NULL`, jobID, provider.device).Scan(&serviceID); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		var lockedService string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM private_services
			WHERE id=$1 AND provider_id=$2 AND removed_at IS NULL FOR SHARE`, serviceID, provider.device).Scan(&lockedService); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		var state string
		var encryptedArgs []byte
		var uploadComplete bool
		var leaseExpiresAt, leaseNow time.Time
		if err := tx.QueryRow(ctx, `SELECT j.id::text,COALESCE(t.id::text,''),p.id::text,p.name,p.preset,COALESCE(p.android_package_id,''),
			COALESCE(p.signing_key_id::text,''),COALESCE(p.lineage_root_id::text,''),COALESCE(p.lineage_key_ids,'{}'::uuid[]),
			j.input_bytes,j.input_hash,j.input_format,j.input_present,j.input_args_enc,j.state,(j.input_present=false OR t.completed_at IS NOT NULL),
			COALESCE(j.execution_lease_expires_at,to_timestamp(0)),clock_timestamp()
			FROM service_jobs j
			JOIN private_services p ON p.id=j.service_id
			LEFT JOIN service_transfers t ON t.job_id=j.id AND t.direction='upload'
			WHERE j.id=$1 AND p.provider_id=$2 AND p.removed_at IS NULL
			AND j.state IN ('uploading','running') AND j.finished_at IS NULL AND j.expires_at>now()
			FOR UPDATE OF j SKIP LOCKED`, jobID, provider.device).Scan(
			&event.JobID, &event.TransferID, &event.ServiceID, &event.Name, &event.Preset, &event.AndroidPackageID, &event.SigningKeyID, &event.LineageRootID, &event.LineageKeyIDs,
			&event.InputBytes, &event.InputSHA256, &event.InputFormat, &event.InputPresent, &encryptedArgs, &state, &uploadComplete, &leaseExpiresAt, &leaseNow); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		if !serviceLeaseCanClaim(state, false, leaseExpiresAt, leaseNow) {
			return nil
		}
		commandTag, err := tx.Exec(ctx, `UPDATE service_jobs SET execution_lease_hash=$2,execution_lease_owner_hash=$3,
			execution_lease_expires_at=now()+($4 * interval '1 second')
			WHERE id=$1 AND (execution_lease_expires_at IS NULL OR execution_lease_expires_at<=clock_timestamp())`,
			jobID, hashServiceLeaseToken(token), hashServiceLeaseToken(provider.leaseOwner), serviceExecutionLeaseDuration.Seconds())
		if err != nil {
			return err
		}
		if commandTag.RowsAffected() != 1 {
			return nil
		}
		event.State = state
		event.LeaseToken = token
		event.Type = "job"
		if state == "running" {
			event.Type = "resume_running"
		} else if event.InputPresent && uploadComplete {
			event.Type = "input_ready"
		}
		if event.Args, err = s.decryptServiceArgs(event.JobID, event.ServiceID, encryptedArgs); err != nil {
			event.Type = "job_error"
			event.Failure = "arguments_unavailable"
		}
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if event.LeaseToken == "" {
		return nil, false, nil
	}
	provider.setLeaseToken(event.JobID, token)
	return &event, true, nil
}

// serviceIdentityQuerier lets the same authorization checks run against the
// pool (short-lived requests) and inside a transaction (transfer commit).
type serviceIdentityQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func invalidServiceAuthorization(format string, args ...any) error {
	return fmt.Errorf("%w: %s", errServiceAuthorizationInvalid, fmt.Sprintf(format, args...))
}

// validateServiceAuth re-resolves the Hive-side identity captured when a
// long-lived service connection was admitted. Invalid credentials return an
// error wrapping errServiceAuthorizationInvalid; database/context failures are
// returned unchanged so callers do not mistake a dependency outage for a
// revocation. When lock is true the identity and account rows are locked FOR
// SHARE, serializing the caller with logout/revoke/ban transactions.
func validateServiceAuth(ctx context.Context, q serviceIdentityQuerier, auth session.Snapshot, scope string, lock bool) error {
	if auth.TokenHash == "" || auth.AccountID == "" {
		return invalidServiceAuthorization("missing Hive identity snapshot")
	}
	if auth.Machine() {
		query := `SELECT t.account_id::text,a.status,t.scopes
			FROM api_tokens t JOIN accounts a ON a.id=t.account_id
			WHERE t.token_hash=$1 AND t.revoked_at IS NULL
			AND (t.expires_at IS NULL OR t.expires_at>now())`
		if lock {
			query += ` FOR SHARE OF t,a`
		}
		var accountID, status string
		var scopes []string
		err := q.QueryRow(ctx, query, auth.TokenHash).Scan(&accountID, &status, &scopes)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalidServiceAuthorization("Hive PAT revoked or expired")
		}
		if err != nil {
			return fmt.Errorf("query Hive PAT identity: %w", err)
		}
		if accountID != auth.AccountID {
			return invalidServiceAuthorization("Hive PAT account changed")
		}
		if status == "banned" {
			return invalidServiceAuthorization("Hive account is banned")
		}
		if scope != "" {
			for _, got := range scopes {
				if got == scope {
					return nil
				}
			}
			return invalidServiceAuthorization("Hive PAT missing %s scope", scope)
		}
		return nil
	}
	query := `SELECT s.account_id::text,a.status
		FROM sessions s JOIN accounts a ON a.id=s.account_id
		WHERE s.token_hash=$1 AND s.expires_at>now()`
	if lock {
		query += ` FOR SHARE OF s,a`
	}
	var accountID, status string
	err := q.QueryRow(ctx, query, auth.TokenHash).Scan(&accountID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return invalidServiceAuthorization("Hive session logged out or expired")
	}
	if err != nil {
		return fmt.Errorf("query Hive session identity: %w", err)
	}
	if accountID != auth.AccountID || status == "banned" {
		return invalidServiceAuthorization("Hive session identity is no longer valid")
	}
	return nil
}

func (s *serviceAPI) serviceAuthValid(ctx context.Context, auth session.Snapshot, scope string) error {
	return validateServiceAuth(ctx, s.pool, auth, scope, false)
}

func (s *serviceAPI) providerCredentialValid(ctx context.Context, provider *serviceProviderConn) (bool, error) {
	var valid bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_devices
		WHERE id=$1 AND revoked_at IS NULL AND
		((secret_hash=$2 AND secret_expires_at>now()) OR
		 (previous_secret_hash=$2 AND previous_secret_expires_at>now())))`,
		provider.device, provider.credentialHash).Scan(&valid)
	return valid, err
}

func (s *serviceAPI) providerStillAuthorized(ctx context.Context, provider *serviceProviderConn) error {
	if err := s.serviceAuthValid(ctx, provider.auth, serviceManage); err != nil {
		return err
	}
	valid, err := s.providerCredentialValid(ctx, provider)
	if err != nil {
		return err
	}
	if !valid {
		return invalidServiceAuthorization("provider device revoked or credential expired")
	}
	return nil
}

// failProviderJobs terminates every unfinished job owned by this provider
// connection. It is used when Hive-side identity revalidation fails: jobs that
// can no longer finish must fail and arm their configured terminal callbacks
// instead of waiting for an unrelated lease expiry.
func (s *serviceAPI) failProviderJobs(ctx context.Context, provider *serviceProviderConn, failure string) int {
	tag, err := s.pool.Exec(ctx, `UPDATE service_jobs SET state='failed',failure=$2,finished_at=now(),
		execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
		callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
		callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
		WHERE execution_lease_owner_hash=$1 AND finished_at IS NULL`, hashServiceLeaseToken(provider.leaseOwner), failure)
	if err != nil {
		s.logger.Warn("private service: fail revoked provider jobs", "device_id", provider.device, "error", err)
		return 0
	}
	if tag.RowsAffected() > 0 {
		s.notifyCallbackDispatch()
	}
	return int(tag.RowsAffected())
}

func (s *serviceAPI) renewServiceLeases(ctx context.Context, provider *serviceProviderConn) error {
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE service_jobs j SET execution_lease_expires_at=now()+($3 * interval '1 second')
		WHERE j.execution_lease_owner_hash=$1 AND j.execution_lease_expires_at>now()
		AND j.state IN ('uploading','running') AND j.finished_at IS NULL AND j.expires_at>now()
		AND EXISTS(SELECT 1 FROM private_services p JOIN service_devices d ON d.id=p.provider_id
			WHERE p.id=j.service_id AND p.provider_id=$2 AND p.removed_at IS NULL AND d.revoked_at IS NULL)`,
		hashServiceLeaseToken(provider.leaseOwner), provider.device, serviceExecutionLeaseDuration.Seconds())
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `SELECT j.id::text FROM service_jobs j
		JOIN private_services p ON p.id=j.service_id
		WHERE j.execution_lease_owner_hash=$1 AND j.execution_lease_expires_at>now()
		AND j.state IN ('uploading','running') AND j.finished_at IS NULL AND j.expires_at>now()
		AND p.provider_id=$2 AND p.removed_at IS NULL`, hashServiceLeaseToken(provider.leaseOwner), provider.device)
	if err != nil {
		return err
	}
	active := make(map[string]struct{}, serviceMaxProviderLeases)
	for rows.Next() {
		var jobID string
		if err := rows.Scan(&jobID); err != nil {
			rows.Close()
			return err
		}
		active[jobID] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	provider.leaseMu.Lock()
	for jobID := range provider.leaseTokens {
		if _, ok := active[jobID]; !ok {
			delete(provider.leaseTokens, jobID)
		}
	}
	provider.leaseMu.Unlock()
	return nil
}

func (s *serviceAPI) publishPendingDownloads(ctx context.Context, provider *serviceProviderConn) error {
	if err := s.providerStillAuthorized(ctx, provider); err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `WITH due AS (
		SELECT t.id,t.job_id
		FROM service_transfers t JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices requester ON requester.id=t.requester_id AND requester.revoked_at IS NULL
		WHERE p.provider_id=$1 AND p.removed_at IS NULL AND j.state='succeeded'
		AND j.expires_at>now() AND t.direction='download' AND t.completed_at IS NULL AND t.failure=''
		AND (t.started_at IS NULL OR t.started_at<now()-interval '2 minutes')
		AND (requester.id::text=ANY(p.allowed_devices) OR p.provider_id=requester.id)
		ORDER BY t.created_at LIMIT 32 FOR UPDATE OF t SKIP LOCKED
	), marked AS (
		UPDATE service_transfers t SET started_at=now()
		FROM due WHERE t.id=due.id
		RETURNING t.id::text AS transfer_id,t.job_id
	)
	SELECT marked.transfer_id,marked.job_id::text FROM marked ORDER BY marked.job_id`, provider.device)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var transferID, jobID string
		if err := rows.Scan(&transferID, &jobID); err != nil {
			return err
		}
		if s.hub.hasActiveTransfer(transferID) {
			continue
		}
		if err := s.hub.publishToProvider(provider, serviceEvent{Type: "download", JobID: jobID, TransferID: transferID}); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (s *serviceAPI) transfer(ctx context.Context, in *serviceTransferInput) (*serviceWSOutput, error) {
	scope := serviceUse
	if in.Side == "provider" {
		scope = serviceManage
	}
	actor, err := s.actor(ctx, in.DeviceSecret, scope)
	if err != nil {
		return nil, err
	}
	if in.Side != "caller" && in.Side != "provider" {
		return nil, validationError("side 必须是 caller 或 provider", "query.side")
	}
	if in.Transport == "" {
		in.Transport = "ws"
	}
	var access serviceTransferAccess
	err = s.pool.QueryRow(ctx, `SELECT j.id::text,p.id::text,t.direction,
		CASE WHEN t.direction='download' THEN t.requester_id::text ELSE j.caller_id::text END,p.provider_id::text,
		t.expected_bytes,CASE WHEN t.direction='upload' THEN j.input_hash ELSE j.output_hash END,
		t.attempt_generation
		FROM service_transfers t JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices d ON d.id=$2 AND d.revoked_at IS NULL
		JOIN service_devices provider_device ON provider_device.id=p.provider_id AND provider_device.revoked_at IS NULL
		WHERE t.id=$1 AND d.account_id=j.account_id AND d.group_name=j.group_name
		AND p.removed_at IS NULL
		AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
		AND (( $3='provider' AND d.id=p.provider_id) OR
			($3='caller' AND ((t.direction='upload' AND d.id=j.caller_id) OR
				(t.direction='download' AND t.requester_id=d.id
				AND (d.id::text=ANY(p.allowed_devices) OR p.provider_id=d.id)))))
		AND t.completed_at IS NULL AND (t.failure='' OR ($4='ws' AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))) AND j.expires_at>now()
		FOR SHARE OF t,j,p,d,provider_device`, in.ID, actor.device, in.Side, in.Transport).Scan(
		&access.JobID, &access.ServiceID, &access.Direction, &access.CallerID, &access.ProviderID, &access.Expected, &access.ExpectedHash, &access.AttemptGeneration)
	if err != nil {
		if isNoRows(err) {
			return nil, notFoundError("传输不存在、已结束或无权访问")
		}
		return nil, databaseError(err)
	}
	access.SourceSide = "caller"
	if access.Direction == "download" {
		access.SourceSide = "provider"
	}
	expectedDevice := access.CallerID
	if in.Side == "provider" {
		expectedDevice = access.ProviderID
	}
	if actor.device != expectedDevice || access.Expected < 0 || access.Expected > serviceMaxFileBytes || !validateServiceHash(access.ExpectedHash) {
		return nil, serviceDenied()
	}
	if in.Side == "provider" && access.Direction == "upload" {
		if in.LeaseToken == "" {
			return nil, conflictError("上传传输需要当前提供端执行租约")
		}
		var leaseValid bool
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_jobs j
			WHERE j.id=$1 AND j.execution_lease_hash=$2 AND j.execution_lease_expires_at>now()
			AND j.finished_at IS NULL AND j.state='uploading')`, access.JobID, hashServiceLeaseToken(in.LeaseToken)).Scan(&leaseValid); err != nil {
			return nil, databaseError(err)
		}
		if !leaseValid {
			return nil, conflictError("上传传输的执行租约已失效或不匹配")
		}
		access.LeaseTokenHash = hashServiceLeaseToken(in.LeaseToken)
	}
	if !s.hub.reserveTransfer(in.ID, actor.account) {
		return nil, apierr.New(http.StatusTooManyRequests, apierr.CodeRateLimited, "当前设备服务传输连接数已达上限，请稍后重试")
	}
	snap, _ := SessionFromContext(ctx)
	return &serviceWSOutput{Body: func(hctx huma.Context) {
		defer s.hub.releaseTransfer(in.ID, actor.account)
		req, writer := humachi.Unwrap(hctx)
		s.openTransfer(hctx.Context(), writer, req, in.ID, in.Side, in.Transport, access, snap, hashSecret(in.DeviceSecret))
	}}, nil
}

func (s *serviceAPI) openTransfer(ctx context.Context, writer http.ResponseWriter, req *http.Request, transferID, side, transport string, access serviceTransferAccess, auth session.Snapshot, credentialHash string) {
	conn, err := websocket.Accept(writer, req, nil)
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "transfer finished")
	conn.SetReadLimit(serviceWSReadLimit)
	if transport == "" {
		transport = "ws"
	}
	leaseTokenHash := ""
	if side == "provider" && access.Direction == "upload" {
		leaseTokenHash = access.LeaseTokenHash
	}
	pair, _, err := s.hub.joinTransferWithAuth(transferID, transport, side, conn, access.JobID, access.ServiceID, leaseTokenHash, auth, credentialHash, access.CallerID, access.ProviderID)
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "duplicate peer")
		return
	}
	defer s.hub.leaveTransfer(pair)
	pair.mu.Lock()
	access.CallerAuth, access.ProviderAuth = pair.auth["caller"], pair.auth["provider"]
	access.CallerCredentialHash, access.ProviderCredentialHash = pair.credentials["caller"], pair.credentials["provider"]
	pair.mu.Unlock()
	authorized, authErr := s.serviceTransferPeersAuthorizedForMode(ctx, transferID, access, transport == "ws", side == "provider", false)
	if authErr != nil || !authorized {
		s.hub.leaveTransfer(pair)
		_ = conn.Close(websocket.StatusPolicyViolation, "transfer is no longer authorized")
		return
	}
	timer := time.NewTimer(servicePairTimeout)
	defer timer.Stop()
	select {
	case <-pair.ready:
		pair.mu.Lock()
		access.LeaseTokenHash = pair.leaseTokenHash
		access.CallerAuth, access.ProviderAuth = pair.auth["caller"], pair.auth["provider"]
		access.CallerCredentialHash, access.ProviderCredentialHash = pair.credentials["caller"], pair.credentials["provider"]
		pair.mu.Unlock()
		pair.relayOnce.Do(func() {
			activated, activateErr := s.activatePairedTransfer(ctx, transferID, transport, &access)
			if activateErr != nil {
				// Dependency failure: close this pair without writing a terminal
				// failure so lease/republish recovery can take over.
				s.hub.leaveTransfer(pair)
				for _, peer := range pair.snapshotPeers() {
					_ = peer.CloseNow()
				}
				return
			}
			if !activated {
				if transport != "p2p" || !s.serviceTransferHasRecoverableP2PFailure(ctx, transferID, access) {
					s.failTransfer(ctx, transferID, access, 0, "unavailable")
				}
				s.hub.leaveTransfer(pair)
				for _, peer := range pair.snapshotPeers() {
					_ = peer.CloseNow()
				}
				return
			}
			if transport == "p2p" {
				go s.relayServiceP2PSignals(pair.relayCtx, transferID, pair, access)
			} else {
				go s.relayTransfer(pair.relayCtx, transferID, pair, access)
			}
		})
	case <-pair.done:
		return
	case <-timer.C:
		if transport == "p2p" {
			writeCtx, writeCancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_, _ = s.pool.Exec(writeCtx, `UPDATE service_transfers SET transport=NULL,started_at=NULL,failure='peer_timeout'
				WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$2 AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID, access.AttemptGeneration)
			_ = conn.Write(writeCtx, websocket.MessageText, []byte(`{"type":"p2p_fallback","reason":"peer_timeout"}`))
			writeCancel()
			s.hub.leaveTransfer(pair)
			_ = conn.Close(websocket.StatusServiceRestart, "retry using websocket relay")
		} else {
			writeCtx, writeCancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_, _ = s.pool.Exec(writeCtx, `UPDATE service_transfers SET transport=NULL,started_at=NULL,failure='peer_timeout'
				WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$2 AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID, access.AttemptGeneration)
			_ = conn.Write(writeCtx, websocket.MessageText, []byte(`{"type":"error","failure":"peer_timeout"}`))
			writeCancel()
			_ = conn.Close(websocket.StatusPolicyViolation, "peer did not connect")
		}
		return
	case <-ctx.Done():
		return
	}
	select {
	case <-pair.done:
	case <-ctx.Done():
	}
}

func (s *serviceAPI) activatePairedTransfer(ctx context.Context, transferID, transport string, access *serviceTransferAccess) (bool, error) {
	activated := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockServiceDevices(ctx, tx, access.CallerID, access.ProviderID); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		var lockedTransfer string
		err := tx.QueryRow(ctx, `SELECT t.id::text FROM service_transfers t
		JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices caller ON caller.id=CASE WHEN t.direction='download' THEN t.requester_id ELSE j.caller_id END
		JOIN service_devices provider ON provider.id=p.provider_id
		WHERE t.id=$1 AND j.id=$2 AND caller.id=$3 AND p.provider_id=$4 AND p.id=$5
		AND caller.account_id=j.account_id AND caller.group_name=j.group_name AND caller.revoked_at IS NULL
		AND (t.direction='upload' OR caller.id::text=ANY(p.allowed_devices) OR p.provider_id=caller.id)
		AND provider.revoked_at IS NULL AND p.removed_at IS NULL
		AND j.expires_at>now() AND t.completed_at IS NULL
		AND (t.failure='' OR ($7='ws' AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal')))
		AND (t.direction<>'upload' OR ($6<>'' AND EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
			AND leased.execution_lease_hash=$6 AND leased.execution_lease_expires_at>now()
			AND leased.finished_at IS NULL AND leased.state='uploading')))
		AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
		FOR UPDATE OF t,j`, transferID, access.JobID, access.CallerID, access.ProviderID, access.ServiceID, access.LeaseTokenHash, transport).Scan(&lockedTransfer)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		var generation int
		err = tx.QueryRow(ctx, `UPDATE service_transfers SET transport=$2,started_at=COALESCE(started_at,now()),failure='',attempt_generation=attempt_generation+1
			WHERE id=$1 AND completed_at IS NULL RETURNING attempt_generation`, transferID, transport).Scan(&generation)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		access.AttemptGeneration = generation
		activated = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return activated, nil
}

func (s *serviceAPI) transferStillAuthorized(ctx context.Context, transferID string, access serviceTransferAccess) (bool, error) {
	return s.serviceTransferPeersAuthorizedForMode(ctx, transferID, access, false, true, true)
}

func (s *serviceAPI) serviceTransferHasRecoverableP2PFailure(ctx context.Context, transferID string, access serviceTransferAccess) bool {
	var recoverable bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(
		SELECT 1 FROM service_transfers t
		JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices caller ON caller.id=CASE WHEN t.direction='download' THEN t.requester_id ELSE j.caller_id END
		JOIN service_devices provider ON provider.id=p.provider_id
		WHERE t.id=$1 AND j.id=$2 AND p.id=$3
		AND caller.id=$4 AND provider.id=$5
		AND caller.account_id=j.account_id AND caller.group_name=j.group_name AND caller.revoked_at IS NULL
		AND (t.direction='upload' OR caller.id::text=ANY(p.allowed_devices) OR p.provider_id=caller.id)
		AND provider.revoked_at IS NULL AND p.removed_at IS NULL
		AND ((t.direction='upload' AND j.state='uploading' AND j.finished_at IS NULL) OR (t.direction='download' AND j.state='succeeded'))
		AND j.expires_at>now()
		AND t.completed_at IS NULL AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal')
	)`, transferID, access.JobID, access.ServiceID, access.CallerID, access.ProviderID).Scan(&recoverable)
	return err == nil && recoverable
}

// lockServiceTransferIdentityTx locks and verifies both transfer peers' Hive
// identities and device credentials inside the caller's transaction. Identity
// rows are locked before device rows so revocation transactions (logout, PAT
// revoke, account ban, device rotate/revoke) serialize with the commit.
func (s *serviceAPI) lockServiceTransferIdentityTx(ctx context.Context, tx pgx.Tx, access serviceTransferAccess, requireBoth bool) error {
	if access.CallerAuth.TokenHash != "" {
		if err := validateServiceAuth(ctx, tx, access.CallerAuth, serviceUse, true); err != nil {
			return err
		}
	} else if requireBoth {
		return invalidServiceAuthorization("caller auth snapshot missing")
	}
	if access.ProviderAuth.TokenHash != "" {
		if err := validateServiceAuth(ctx, tx, access.ProviderAuth, serviceManage, true); err != nil {
			return err
		}
	} else if requireBoth {
		return invalidServiceAuthorization("provider auth snapshot missing")
	}
	if requireBoth && (access.CallerCredentialHash == "" || access.ProviderCredentialHash == "") {
		return invalidServiceAuthorization("transfer credential hash missing")
	}
	type deviceCheck struct {
		id     string
		hashes []string
	}
	checks := make([]deviceCheck, 0, 2)
	add := func(id, hash string) {
		if id == "" {
			return
		}
		for i := range checks {
			if checks[i].id == id {
				if hash != "" {
					checks[i].hashes = append(checks[i].hashes, hash)
				}
				return
			}
		}
		check := deviceCheck{id: id}
		if hash != "" {
			check.hashes = append(check.hashes, hash)
		}
		checks = append(checks, check)
	}
	add(access.CallerID, access.CallerCredentialHash)
	add(access.ProviderID, access.ProviderCredentialHash)
	if len(checks) == 0 {
		return invalidServiceAuthorization("transfer devices missing")
	}
	sort.Slice(checks, func(i, j int) bool { return checks[i].id < checks[j].id })
	for _, check := range checks {
		var secretHash string
		var secretExpiresAt time.Time
		var previousHash *string
		var previousExpiresAt *time.Time
		var now time.Time
		err := tx.QueryRow(ctx, `SELECT secret_hash,secret_expires_at,previous_secret_hash,previous_secret_expires_at,now()
			FROM service_devices WHERE id=$1 AND revoked_at IS NULL FOR SHARE`, check.id).Scan(
			&secretHash, &secretExpiresAt, &previousHash, &previousExpiresAt, &now)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalidServiceAuthorization("transfer device revoked or missing")
		}
		if err != nil {
			return fmt.Errorf("lock transfer device: %w", err)
		}
		for _, hash := range check.hashes {
			valid := (hash == secretHash && secretExpiresAt.After(now)) ||
				(previousHash != nil && hash == *previousHash && previousExpiresAt != nil && previousExpiresAt.After(now))
			if !valid {
				return invalidServiceAuthorization("transfer device credential expired or mismatched")
			}
		}
	}
	return nil
}

func (s *serviceAPI) completeServiceTransfer(ctx context.Context, transferID string, access serviceTransferAccess, transport string, bytes int64) (bool, error) {
	completed := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// The final authorization decision belongs to this transaction; a
		// revocation committed before this lock is acquired must win.
		if err := s.lockServiceTransferIdentityTx(ctx, tx, access, true); err != nil {
			return err
		}
		var lockedService string
		if err := tx.QueryRow(ctx, `SELECT id::text FROM private_services WHERE id=$1 AND provider_id=$2 AND removed_at IS NULL FOR SHARE`, access.ServiceID, access.ProviderID).Scan(&lockedService); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		var lockedTransfer string
		if err := tx.QueryRow(ctx, `SELECT t.id::text FROM service_transfers t
			JOIN service_jobs j ON j.id=t.job_id
			WHERE t.id=$1 AND j.id=$2 AND j.service_id=$3
			AND ((t.direction='upload' AND j.caller_id=$4) OR (t.direction='download' AND t.requester_id=$4))
			AND t.direction=$5 AND t.expected_bytes=$6 AND t.completed_at IS NULL AND t.failure='' AND t.attempt_generation=$8 AND j.expires_at>now()
			AND (t.direction<>'upload' OR ($7<>'' AND EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
				AND leased.execution_lease_hash=$7 AND leased.execution_lease_expires_at>now()
				AND leased.finished_at IS NULL AND leased.state='uploading')))
			AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
			FOR UPDATE OF t,j`, transferID, access.JobID, access.ServiceID, access.CallerID, access.Direction, bytes, access.LeaseTokenHash, access.AttemptGeneration).Scan(&lockedTransfer); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		commandTag, err := tx.Exec(ctx, `UPDATE service_transfers SET transport=$2,
			relayed_bytes=CASE WHEN $2='p2p' THEN 0 ELSE $3 END,
			transferred_bytes=$3,completed_at=now(),failure=''
			WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$4`, transferID, transport, bytes, access.AttemptGeneration)
		if err != nil {
			return err
		}
		completed = commandTag.RowsAffected() == 1
		return nil
	})
	if errors.Is(err, errServiceAuthorizationInvalid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return completed, nil
}

func (s *serviceAPI) serviceTransferPeersAuthorizedForMode(ctx context.Context, transferID string, access serviceTransferAccess, allowRecoverableFailure, requireUploadLease, requireBothAuth bool) (bool, error) {
	// Re-resolve both Hive identities before trusting the transfer row. The
	// device hashes below bind each side to the exact credential presented at
	// join time, so an expired rotation overlap also stops the transfer. Before
	// the second peer joins, only the side that just connected has an identity;
	// the relay interval and commit points pass requireBothAuth=true.
	var authorized bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := s.lockServiceTransferIdentityTx(ctx, tx, access, requireBothAuth); err != nil {
			return err
		}
		var transfer string
		err := tx.QueryRow(ctx, `SELECT t.id::text FROM service_transfers t
		JOIN service_jobs j ON j.id=t.job_id
		JOIN private_services p ON p.id=j.service_id
		JOIN service_devices caller ON caller.id=CASE WHEN t.direction='download' THEN t.requester_id ELSE j.caller_id END
		JOIN service_devices provider ON provider.id=p.provider_id
		WHERE t.id=$1 AND j.id=$2 AND caller.id=$3 AND p.provider_id=$4 AND p.id=$5
		AND caller.account_id=j.account_id AND caller.group_name=j.group_name AND caller.revoked_at IS NULL
		AND ($9='' OR (caller.secret_hash=$9 AND caller.secret_expires_at>now())
			OR (caller.previous_secret_hash=$9 AND caller.previous_secret_expires_at>now()))
		AND (t.direction='upload' OR caller.id::text=ANY(p.allowed_devices) OR p.provider_id=caller.id)
		AND provider.revoked_at IS NULL AND p.removed_at IS NULL
		AND ($10='' OR (provider.secret_hash=$10 AND provider.secret_expires_at>now())
			OR (provider.previous_secret_hash=$10 AND provider.previous_secret_expires_at>now()))
		AND j.expires_at>now() AND t.completed_at IS NULL AND (NOT $12 OR t.attempt_generation=$11)
		AND (t.failure='' OR ($7 AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal')))
		AND ((NOT $8 AND $6='') OR t.direction<>'upload' OR ($6<>'' AND EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
			AND leased.execution_lease_hash=$6 AND leased.execution_lease_expires_at>now()
			AND leased.finished_at IS NULL AND leased.state='uploading')))
		AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
		FOR SHARE OF t,j,p,caller,provider`, transferID, access.JobID, access.CallerID, access.ProviderID, access.ServiceID, access.LeaseTokenHash, allowRecoverableFailure, requireUploadLease, access.CallerCredentialHash, access.ProviderCredentialHash, access.AttemptGeneration, requireBothAuth).Scan(&transfer)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		authorized = true
		return nil
	})
	if errors.Is(err, errServiceAuthorizationInvalid) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return authorized, nil
}

func (s *serviceAPI) relayTransfer(ctx context.Context, transferID string, pair *serviceTransferPair, access serviceTransferAccess) {
	defer s.hub.leaveTransfer(pair)
	relayCtx, cancel := serviceTransferContext(ctx, serviceWSMaxDuration)
	defer cancel()
	pair.mu.Lock()
	source, destination := pair.peers[access.SourceSide], pair.peers[oppositeServiceSide(access.SourceSide)]
	pair.mu.Unlock()
	if source == nil || destination == nil {
		return
	}
	verifier := newServiceTransferVerifier(access.Expected, access.ExpectedHash)
	completed := false
	lastAuthorized := time.Time{}
	for {
		if lastAuthorized.IsZero() || time.Since(lastAuthorized) >= serviceWSAuthInterval {
			authorized, authErr := s.transferStillAuthorized(relayCtx, transferID, access)
			if authErr != nil {
				// Dependency unavailable: stop relaying without writing a
				// terminal failure so lease/republish recovery can continue.
				_ = destination.CloseNow()
				return
			}
			if !authorized {
				s.failTransfer(relayCtx, transferID, access, verifier.bytes, "unavailable")
				_ = destination.CloseNow()
				return
			}
			lastAuthorized = time.Now()
		}
		typ, payload, err := readServiceTransferFrame(relayCtx, source, serviceWSIdleTimeout)
		if err != nil {
			if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				completed = verifier.Complete()
			}
			if completed {
				break
			}
			failure := "connection_lost"
			if verifier.bytes != access.Expected || websocket.CloseStatus(err) == websocket.StatusNormalClosure {
				failure = "integrity_mismatch"
			}
			s.failTransfer(relayCtx, transferID, access, verifier.bytes, failure)
			writeCtx, writeCancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_ = destination.Write(writeCtx, websocket.MessageText, []byte(`{"type":"error","failure":"`+failure+`"}`))
			writeCancel()
			_ = destination.Close(websocket.StatusPolicyViolation, "transfer incomplete")
			return
		}
		if typ != websocket.MessageBinary {
			s.failTransfer(relayCtx, transferID, access, verifier.bytes, "invalid_frame")
			writeCtx, writeCancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_ = destination.Write(writeCtx, websocket.MessageText, []byte(`{"type":"error","failure":"invalid_frame"}`))
			writeCancel()
			_ = destination.Close(websocket.StatusPolicyViolation, "invalid transfer frame")
			_ = source.Close(websocket.StatusPolicyViolation, "invalid transfer frame")
			return
		}
		if !validServiceWSChunk(int64(len(payload)), verifier.bytes, access.Expected) {
			s.failTransfer(relayCtx, transferID, access, verifier.bytes, "invalid_frame")
			_ = destination.Close(websocket.StatusPolicyViolation, "invalid transfer chunk")
			_ = source.Close(websocket.StatusPolicyViolation, "invalid transfer chunk")
			return
		}
		if err := verifier.Write(payload); err != nil || verifier.bytes > serviceMaxFileBytes {
			s.failTransfer(relayCtx, transferID, access, verifier.bytes, "integrity_mismatch")
			_ = destination.Close(websocket.StatusPolicyViolation, "integrity mismatch")
			_ = source.Close(websocket.StatusPolicyViolation, "integrity mismatch")
			return
		}
		writeCtx, writeCancel := context.WithTimeout(relayCtx, serviceWSWriteTimeout)
		writeErr := destination.Write(writeCtx, typ, payload)
		writeCancel()
		if writeErr != nil {
			s.failTransfer(relayCtx, transferID, access, verifier.bytes, "connection_lost")
			return
		}
		if verifier.bytes%(16<<20) < int64(len(payload)) {
			if _, err := s.pool.Exec(relayCtx, `UPDATE service_transfers SET relayed_bytes=$2,transferred_bytes=$2 WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$3`, transferID, verifier.bytes, access.AttemptGeneration); err != nil {
				// Progress accounting is best-effort; a transient DB error must
				// not turn into a terminal credential/transfer failure.
				s.logger.Warn("private service: update transfer progress", "transfer_id", transferID, "error", err)
			}
		}
	}
	if !completed {
		s.failTransfer(relayCtx, transferID, access, verifier.bytes, "integrity_mismatch")
		return
	}
	committed, err := s.completeServiceTransfer(relayCtx, transferID, access, "ws", verifier.bytes)
	if err != nil {
		// Commit failed operationally; fail closed but do not mark the
		// transfer/job terminally failed so recovery can retry.
		_ = destination.CloseNow()
		return
	}
	if !committed {
		s.failTransfer(relayCtx, transferID, access, verifier.bytes, "unavailable")
		_ = destination.CloseNow()
		return
	}
	if access.Direction == "upload" {
		s.publishUploadedJobReady(relayCtx, access.JobID, transferID)
	}
	_ = destination.Close(websocket.StatusNormalClosure, "transfer complete")
}

func (s *serviceAPI) relayServiceP2PSignals(ctx context.Context, transferID string, pair *serviceTransferPair, access serviceTransferAccess) {
	relayCtx, cancelRelay := context.WithCancel(ctx)
	defer func() {
		cancelRelay()
		s.hub.leaveTransfer(pair)
	}()
	pair.mu.Lock()
	caller, provider := pair.peers["caller"], pair.peers["provider"]
	pair.mu.Unlock()
	if caller == nil || provider == nil {
		return
	}
	peers := map[string]*websocket.Conn{"caller": caller, "provider": provider}
	fallback := func(reason string) {
		writeCtx, cancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
		if isServiceP2PFallbackReason(reason) {
			_, _ = s.pool.Exec(writeCtx, `UPDATE service_transfers SET transport=NULL,started_at=NULL,failure=$2
				WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$3 AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID, reason, access.AttemptGeneration)
		} else {
			s.failTransfer(writeCtx, transferID, access, 0, reason)
		}
		cancel()
		payloadType := "p2p_fallback"
		if !isServiceP2PFallbackReason(reason) {
			payloadType = "error"
		}
		payload, _ := json.Marshal(map[string]string{"type": payloadType, "reason": reason, "failure": reason})
		for _, conn := range peers {
			writeCtx, cancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_ = conn.Write(writeCtx, websocket.MessageText, payload)
			cancel()
		}
		s.hub.leaveTransfer(pair)
		for _, conn := range peers {
			_ = conn.Close(websocket.StatusServiceRestart, "retry using websocket relay")
		}
	}
	iceServers := []map[string][]string{}
	if s.stun != "" {
		iceServers = append(iceServers, map[string][]string{"urls": {s.stun}})
	}
	config, _ := json.Marshal(map[string]any{"type": "p2p_config", "iceServers": iceServers})
	for _, conn := range peers {
		if err := conn.Write(relayCtx, websocket.MessageText, config); err != nil {
			fallback("signaling_disconnected")
			return
		}
	}
	frames := make(chan struct {
		side string
		typ  websocket.MessageType
		data []byte
		err  error
	}, 2)
	var readers sync.WaitGroup
	defer func() {
		cancelRelay()
		readers.Wait()
	}()
	for side, conn := range peers {
		readers.Add(1)
		go func(side string, conn *websocket.Conn) {
			defer readers.Done()
			for {
				typ, data, err := conn.Read(relayCtx)
				frame := struct {
					side string
					typ  websocket.MessageType
					data []byte
					err  error
				}{side: side, typ: typ, data: data, err: err}
				select {
				case frames <- frame:
				case <-relayCtx.Done():
					return
				}
				if err != nil {
					return
				}
			}
		}(side, conn)
	}
	timer := time.NewTimer(serviceP2PTimeout)
	defer timer.Stop()
	timerC := timer.C
	completed := make(map[string]bool, 2)
	ready := &serviceP2PReadyTracker{}
	for {
		select {
		case <-relayCtx.Done():
			fallback("signaling_disconnected")
			return
		case <-timerC:
			fallback("p2p_timeout")
			return
		case frame := <-frames:
			if frame.err != nil {
				fallback("signaling_disconnected")
				return
			}
			if frame.typ != websocket.MessageText || len(frame.data) > serviceWSTextLimit {
				fallback("invalid_signal")
				return
			}
			authorized, authErr := s.transferStillAuthorized(relayCtx, transferID, access)
			if authErr != nil {
				// Transient dependency failure: retry on websocket without
				// declaring a terminal authorization failure.
				fallback("signaling_disconnected")
				return
			}
			if !authorized {
				if s.serviceTransferHasRecoverableP2PFailure(relayCtx, transferID, access) {
					return
				}
				fallback("unavailable")
				return
			}
			var envelope struct {
				Type   string `json:"type"`
				Kind   string `json:"kind"`
				Data   string `json:"data"`
				Bytes  int64  `json:"bytes"`
				SHA256 string `json:"sha256"`
			}
			if err := json.Unmarshal(frame.data, &envelope); err != nil {
				fallback("invalid_signal")
				return
			}
			switch envelope.Type {
			case "p2p_ready":
				peer := peers[oppositeServiceSide(frame.side)]
				if err := peer.Write(relayCtx, websocket.MessageText, frame.data); err != nil {
					fallback("signaling_disconnected")
					return
				}
				if ready.markReady(frame.side) {
					if !timer.Stop() {
						select {
						case <-timer.C:
						default:
						}
					}
					timer.Reset(serviceP2PMaxDuration)
					timerC = timer.C
				}
			case "p2p_signal":
				if (envelope.Kind != "offer" && envelope.Kind != "answer" && envelope.Kind != "candidate") || len(envelope.Data) == 0 || len(envelope.Data) > serviceWSTextLimit {
					fallback("invalid_signal")
					return
				}
				peer := peers[oppositeServiceSide(frame.side)]
				if err := peer.Write(relayCtx, websocket.MessageText, frame.data); err != nil {
					fallback("signaling_disconnected")
					return
				}
			case "p2p_complete":
				if envelope.Bytes != access.Expected || envelope.SHA256 != access.ExpectedHash {
					fallback("integrity_mismatch")
					return
				}
				completed[frame.side] = true
				if completed["caller"] && completed["provider"] {
					committed, err := s.completeServiceTransfer(relayCtx, transferID, access, "p2p", access.Expected)
					if err != nil {
						// Operational failure: keep the transfer recoverable instead of
						// treating a dependency outage as credential revocation.
						fallback("signaling_disconnected")
						return
					}
					if !committed {
						fallback("unavailable")
						return
					}
					payload := []byte(`{"type":"p2p_committed"}`)
					for _, conn := range peers {
						_ = conn.Write(relayCtx, websocket.MessageText, payload)
						_ = conn.Close(websocket.StatusNormalClosure, "p2p transfer committed")
					}
					if access.Direction == "upload" {
						s.publishUploadedJobReady(relayCtx, access.JobID, transferID)
					}
					return
				}
			default:
				fallback("unsupported_signal")
				return
			}
		}
	}
}

func isServiceP2PFallbackReason(reason string) bool {
	switch reason {
	case "peer_timeout", "p2p_timeout", "signaling_disconnected", "invalid_signal", "unsupported_signal":
		return true
	default:
		return false
	}
}

func oppositeServiceSide(side string) string {
	if side == "caller" {
		return "provider"
	}
	return "caller"
}

// failTransfer records a terminal transfer failure for the current attempt.
// Writes are compare-and-set on the attempt generation; upload jobs are only
// failed when this attempt still holds the live execution lease, so a late
// failure from a superseded worker cannot kill a newer worker's job or
// transfer.
func (s *serviceAPI) failTransfer(ctx context.Context, transferID string, access serviceTransferAccess, bytes int64, failure string) {
	writeCtx := ctx
	var cancel context.CancelFunc
	if ctx.Err() != nil {
		writeCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	notified := false
	err := pgx.BeginFunc(writeCtx, s.pool, func(tx pgx.Tx) error {
		if access.Direction == "upload" {
			if access.LeaseTokenHash == "" {
				return nil
			}
			var completed, jobFinished, leaseValid bool
			var generation int
			var jobState, leaseHash string
			err := tx.QueryRow(writeCtx, `SELECT t.completed_at IS NOT NULL,t.attempt_generation,
				j.state,j.finished_at IS NOT NULL,COALESCE(j.execution_lease_hash,''),
				COALESCE(j.execution_lease_expires_at>now(),false)
				FROM service_transfers t JOIN service_jobs j ON j.id=t.job_id
				WHERE t.id=$1 FOR UPDATE OF t,j`, transferID).Scan(
				&completed, &generation, &jobState, &jobFinished, &leaseHash, &leaseValid)
			if isNoRows(err) {
				return nil
			}
			if err != nil {
				return err
			}
			if completed || generation != access.AttemptGeneration || jobFinished || jobState != "uploading" ||
				!leaseValid || leaseHash != access.LeaseTokenHash {
				return nil
			}
			tag, err := tx.Exec(writeCtx, `UPDATE service_transfers SET relayed_bytes=$2,transferred_bytes=$2,failure=$3
				WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$4`, transferID, bytes, failure, access.AttemptGeneration)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return nil
			}
			tag, err = tx.Exec(writeCtx, `UPDATE service_jobs SET state='failed',failure=$2,finished_at=now(),
				execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
				callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
				callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
				WHERE id=$1 AND state='uploading' AND finished_at IS NULL AND execution_lease_hash=$3 AND execution_lease_expires_at>now()`, access.JobID, failure, access.LeaseTokenHash)
			if err != nil {
				return err
			}
			notified = tag.RowsAffected() > 0
			return nil
		}
		_, err := tx.Exec(writeCtx, `UPDATE service_transfers SET relayed_bytes=$2,transferred_bytes=$2,failure=$3
			WHERE id=$1 AND completed_at IS NULL AND attempt_generation=$4`, transferID, bytes, failure, access.AttemptGeneration)
		return err
	})
	if err != nil {
		if writeCtx.Err() == nil {
			s.logger.Warn("private service: fail transfer", "transfer_id", transferID, "error", err)
		}
		return
	}
	if notified {
		s.notifyCallbackDispatch()
	}
}
