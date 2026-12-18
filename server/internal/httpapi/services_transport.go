package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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
)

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

type serviceTransferPair struct {
	id             string
	transport      string
	jobID          string
	serviceID      string
	leaseTokenHash string
	mu             sync.Mutex
	peers          map[string]*websocket.Conn
	devices        map[string]struct{}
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
	if transport == "" {
		transport = "ws"
	}
	key := serviceTransferKey{id: id, transport: transport}
	h.mu.Lock()
	pair := h.transfers[key]
	if pair == nil {
		relayCtx, cancelRelay := context.WithCancel(context.Background())
		pair = &serviceTransferPair{id: id, transport: transport, peers: make(map[string]*websocket.Conn), devices: make(map[string]struct{}), ready: make(chan struct{}), done: make(chan struct{}), relayCtx: relayCtx, cancelRelay: cancelRelay}
		h.transfers[key] = pair
	}
	h.mu.Unlock()

	pair.mu.Lock()
	if _, exists := pair.peers[side]; exists {
		pair.mu.Unlock()
		return nil, false, fmt.Errorf("duplicate %s peer", side)
	}
	pair.peers[side] = conn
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
	return &serviceWSOutput{Body: func(hctx huma.Context) {
		req, writer := humachi.Unwrap(hctx)
		s.listenProvider(hctx.Context(), writer, req, actor, hashSecret(in.DeviceSecret))
	}}, nil
}

func (s *serviceAPI) listenProvider(ctx context.Context, writer http.ResponseWriter, req *http.Request, actor serviceActor, credentialHash string) {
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
	provider := &serviceProviderConn{device: actor.device, credentialHash: credentialHash, conn: conn, leaseOwner: leaseOwner, leaseTokens: make(map[string]string)}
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
	ticker := time.NewTicker(30 * time.Second)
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
				s.logger.Warn("private service: renew execution leases", "error", err)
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

func (s *serviceAPI) providerCredentialValid(ctx context.Context, provider *serviceProviderConn) (bool, error) {
	var valid bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM service_devices
		WHERE id=$1 AND revoked_at IS NULL AND
		((secret_hash=$2 AND secret_expires_at>now()) OR
		 (previous_secret_hash=$2 AND previous_secret_expires_at>now())))`,
		provider.device, provider.credentialHash).Scan(&valid)
	return valid, err
}

func (s *serviceAPI) renewServiceLeases(ctx context.Context, provider *serviceProviderConn) error {
	valid, err := s.providerCredentialValid(ctx, provider)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf("provider device was revoked or its credential expired")
	}
	_, err = s.pool.Exec(ctx, `UPDATE service_jobs j SET execution_lease_expires_at=now()+($3 * interval '1 second')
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
		t.expected_bytes,CASE WHEN t.direction='upload' THEN j.input_hash ELSE j.output_hash END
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
		&access.JobID, &access.ServiceID, &access.Direction, &access.CallerID, &access.ProviderID, &access.Expected, &access.ExpectedHash)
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
	return &serviceWSOutput{Body: func(hctx huma.Context) {
		defer s.hub.releaseTransfer(in.ID, actor.account)
		req, writer := humachi.Unwrap(hctx)
		s.openTransfer(hctx.Context(), writer, req, in.ID, in.Side, in.Transport, access)
	}}, nil
}

func (s *serviceAPI) openTransfer(ctx context.Context, writer http.ResponseWriter, req *http.Request, transferID, side, transport string, access serviceTransferAccess) {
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
	pair, _, err := s.hub.joinTransfer(transferID, transport, side, conn, access.JobID, access.ServiceID, leaseTokenHash, access.CallerID, access.ProviderID)
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "duplicate peer")
		return
	}
	defer s.hub.leaveTransfer(pair)
	if !s.serviceTransferPeersAuthorizedForMode(ctx, transferID, access, transport == "ws", side == "provider") {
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
		pair.mu.Unlock()
		pair.relayOnce.Do(func() {
			if !s.activatePairedTransfer(ctx, transferID, transport, access) {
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
				WHERE id=$1 AND completed_at IS NULL AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID)
			_ = conn.Write(writeCtx, websocket.MessageText, []byte(`{"type":"p2p_fallback","reason":"peer_timeout"}`))
			writeCancel()
			s.hub.leaveTransfer(pair)
			_ = conn.Close(websocket.StatusServiceRestart, "retry using websocket relay")
		} else {
			writeCtx, writeCancel := context.WithTimeout(context.Background(), serviceWSWriteTimeout)
			_, _ = s.pool.Exec(writeCtx, `UPDATE service_transfers SET transport=NULL,started_at=NULL,failure='peer_timeout'
				WHERE id=$1 AND completed_at IS NULL AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID)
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

func (s *serviceAPI) activatePairedTransfer(ctx context.Context, transferID, transport string, access serviceTransferAccess) bool {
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
		tag, err := tx.Exec(ctx, `UPDATE service_transfers SET transport=$2,started_at=COALESCE(started_at,now()),failure='' WHERE id=$1 AND completed_at IS NULL`, transferID, transport)
		if err != nil {
			return err
		}
		activated = tag.RowsAffected() == 1
		return nil
	})
	return err == nil && activated
}

func (s *serviceAPI) transferStillAuthorized(ctx context.Context, transferID string, access serviceTransferAccess) bool {
	return s.serviceTransferPeersAuthorizedForMode(ctx, transferID, access, false, true)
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

func (s *serviceAPI) completeServiceTransfer(ctx context.Context, transferID string, access serviceTransferAccess, transport string, bytes int64) (bool, error) {
	completed := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		deviceIDs := []string{access.CallerID, access.ProviderID}
		sort.Strings(deviceIDs)
		for i, id := range deviceIDs {
			if i > 0 && id == deviceIDs[i-1] {
				continue
			}
			var lockedID string
			if err := tx.QueryRow(ctx, `SELECT id::text FROM service_devices WHERE id=$1 AND revoked_at IS NULL FOR SHARE`, id).Scan(&lockedID); err != nil {
				if isNoRows(err) {
					return nil
				}
				return err
			}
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
			AND t.direction=$5 AND t.expected_bytes=$6 AND t.completed_at IS NULL AND t.failure='' AND j.expires_at>now()
			AND (t.direction<>'upload' OR ($7<>'' AND EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
				AND leased.execution_lease_hash=$7 AND leased.execution_lease_expires_at>now()
				AND leased.finished_at IS NULL AND leased.state='uploading')))
			AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
			FOR UPDATE OF t,j`, transferID, access.JobID, access.ServiceID, access.CallerID, access.Direction, bytes, access.LeaseTokenHash).Scan(&lockedTransfer); err != nil {
			if isNoRows(err) {
				return nil
			}
			return err
		}
		commandTag, err := tx.Exec(ctx, `UPDATE service_transfers SET transport=$2,
			relayed_bytes=CASE WHEN $2='p2p' THEN 0 ELSE $3 END,
			transferred_bytes=$3,completed_at=now(),failure=''
			WHERE id=$1 AND completed_at IS NULL`, transferID, transport, bytes)
		if err != nil {
			return err
		}
		completed = commandTag.RowsAffected() == 1
		return nil
	})
	return completed, err
}

func (s *serviceAPI) serviceTransferPeersAuthorizedForMode(ctx context.Context, transferID string, access serviceTransferAccess, allowRecoverableFailure, requireUploadLease bool) bool {
	var authorized bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := lockServiceDevices(ctx, tx, access.CallerID, access.ProviderID); err != nil {
			if isNoRows(err) {
				return nil
			}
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
		AND (t.direction='upload' OR caller.id::text=ANY(p.allowed_devices) OR p.provider_id=caller.id)
		AND provider.revoked_at IS NULL AND p.removed_at IS NULL
		AND j.expires_at>now() AND t.completed_at IS NULL
		AND (t.failure='' OR ($7 AND t.failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal')))
		AND ((NOT $8 AND $6='') OR t.direction<>'upload' OR ($6<>'' AND EXISTS(SELECT 1 FROM service_jobs leased WHERE leased.id=j.id
			AND leased.execution_lease_hash=$6 AND leased.execution_lease_expires_at>now()
			AND leased.finished_at IS NULL AND leased.state='uploading')))
		AND ((t.direction='upload' AND j.state='uploading') OR (t.direction='download' AND j.state='succeeded'))
		FOR SHARE OF t,j,p,caller,provider`, transferID, access.JobID, access.CallerID, access.ProviderID, access.ServiceID, access.LeaseTokenHash, allowRecoverableFailure, requireUploadLease).Scan(&transfer)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		authorized = true
		return nil
	})
	return err == nil && authorized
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
			if !s.transferStillAuthorized(relayCtx, transferID, access) {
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
			if _, err := s.pool.Exec(relayCtx, `UPDATE service_transfers SET relayed_bytes=$2,transferred_bytes=$2 WHERE id=$1 AND completed_at IS NULL`, transferID, verifier.bytes); err != nil {
				s.failTransfer(relayCtx, transferID, access, verifier.bytes, "unavailable")
				return
			}
		}
	}
	if !completed {
		s.failTransfer(relayCtx, transferID, access, verifier.bytes, "integrity_mismatch")
		return
	}
	if !s.transferStillAuthorized(relayCtx, transferID, access) {
		s.failTransfer(relayCtx, transferID, access, verifier.bytes, "unavailable")
		_ = destination.CloseNow()
		return
	}
	committed, err := s.completeServiceTransfer(relayCtx, transferID, access, "ws", verifier.bytes)
	if err != nil || !committed {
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
				WHERE id=$1 AND completed_at IS NULL AND (failure='' OR failure IN ('peer_timeout','p2p_timeout','signaling_disconnected','invalid_signal','unsupported_signal'))`, transferID, reason)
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
	ready := make(map[string]bool, 2)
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
			if !s.transferStillAuthorized(relayCtx, transferID, access) {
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
				ready[frame.side] = true
				peer := peers[oppositeServiceSide(frame.side)]
				if err := peer.Write(relayCtx, websocket.MessageText, frame.data); err != nil {
					fallback("signaling_disconnected")
					return
				}
				if ready["caller"] && ready["provider"] {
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
					if !s.transferStillAuthorized(relayCtx, transferID, access) {
						fallback("unavailable")
						return
					}
					committed, err := s.completeServiceTransfer(relayCtx, transferID, access, "p2p", access.Expected)
					if err != nil || !committed {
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

func (s *serviceAPI) failTransfer(ctx context.Context, transferID string, access serviceTransferAccess, bytes int64, failure string) {
	writeCtx := ctx
	var cancel context.CancelFunc
	if ctx.Err() != nil {
		writeCtx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
	}
	_, _ = s.pool.Exec(writeCtx, `UPDATE service_transfers SET relayed_bytes=$2,transferred_bytes=$2,failure=$3 WHERE id=$1 AND completed_at IS NULL`, transferID, bytes, failure)
	if access.Direction == "upload" {
		tag, err := s.pool.Exec(writeCtx, `UPDATE service_jobs SET state='failed',failure=$2,finished_at=now(),
			execution_lease_hash=NULL,execution_lease_owner_hash=NULL,execution_lease_expires_at=NULL,
			callback_status=CASE WHEN callback_status='armed' THEN 'pending' ELSE callback_status END,
			callback_next_attempt_at=CASE WHEN callback_status='armed' THEN now() ELSE callback_next_attempt_at END
			WHERE id=$1 AND state='uploading' AND finished_at IS NULL`, access.JobID, failure)
		if err == nil && tag.RowsAffected() > 0 {
			s.notifyCallbackDispatch()
		}
	}
}
