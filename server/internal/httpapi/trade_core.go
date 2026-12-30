// Trade points P2P (change trade-points-p2p): shared crypto/shape helpers,
// DTOs, event hub and event dispatch.
//
// 边界：服务端只验证抗量子公钥形状（ML-KEM-768 ek / ML-DSA-65 pub）、ML-DSA-65
// 签名与 v2 密文信封形状/大小；不存交易密码/私钥，不解密信封，不把密文/签名原文
// 写入审计或日志。
package httpapi

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	tradeMaxAmountCents   = 100000000
	tradeMaxMemoRunes     = 200
	tradeMaxEnvelopeBytes = 64 * 1024
	tradeMaxInputSchema   = 4 * 1024
	tradeMaxPublishBytes  = 32 * 1024
	tradeIntentTTL        = 10 * time.Minute
	// Post-quantum E2EE contract (change chat-contacts-e2ee-messaging, v2):
	// ML-KEM-768 (FIPS 203) + ML-DSA-65 (FIPS 204) + SHA3-256 + HKDF + AES-256-GCM.
	// Envelope: {v:2, alg:"MLKEM768-HKDF-SHA3-AES256GCM", kemCt, iv, ct};
	// client-side AAD/KDF info = "fde2e-trade-envelope-v2" (see tradeEnvelope).
	tradeConfirmPrefix      = "fde2e-trade-confirm-v2"
	tradeRotatePrefix       = "fde2e-trade-rotate-v2"
	tradeEnvelopeAlg        = "MLKEM768-HKDF-SHA3-AES256GCM"
	tradeEnvelopeVersion    = 2
	tradeKemPublicKeySize   = mlkem.EncapsulationKeySize768
	tradeKemCiphertextSize  = mlkem.CiphertextSize768
	tradeSignPublicKeySize  = mldsa.MLDSA65PublicKeySize
	tradeSignatureSize      = mldsa.MLDSA65SignatureSize
	tradeEnvelopeIVSize     = 12
	tradeEnvelopeMinCTBytes = 17 // 16-byte GCM tag + at least 1 byte payload
	tradeDefaultGroupKey    = "normal"
	tradeDefaultGroupName   = "普通组"
	tradeDefaultConcurrency = 4
	tradeListLimitDefault   = 20
	tradeListLimitMax       = 100
)

var tradeIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var tradeSubidPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,64}$`)
var tradeTopicPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

// ---------------------------------------------------------------------------
// error helpers
// ---------------------------------------------------------------------------

func tradeValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func tradeConflict(message string, code apierr.Code) *apierr.Error {
	return apierr.New(http.StatusConflict, code, message)
}

func tradeNotFound(message string) *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, message)
}

// ---------------------------------------------------------------------------
// base64url / post-quantum public keys & signatures / envelope helpers
// ---------------------------------------------------------------------------

// tradeBase64URLDecode decodes unpadded base64url only (the contract's noble
// b64u encoding). Padded values are rejected: mixing decoders would make a
// padded key decode inconsistently between validation and fingerprinting.
func tradeBase64URLDecode(value string) ([]byte, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.ContainsRune(value, '=') {
		return nil, false
	}
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return nil, false
	}
	return data, true
}

// tradeValidateKemPublicKey validates an ML-KEM-768 encapsulation key (1184
// bytes) encoded as unpadded base64url and returns its decoded bytes.
func tradeValidateKemPublicKey(value string) ([]byte, bool) {
	raw, ok := tradeBase64URLDecode(value)
	if !ok || len(raw) != tradeKemPublicKeySize {
		return nil, false
	}
	if _, err := mlkem.NewEncapsulationKey768(raw); err != nil {
		return nil, false
	}
	return raw, true
}

// tradeValidateSignPublicKey validates an ML-DSA-65 public key (1952 bytes)
// encoded as unpadded base64url and returns its decoded bytes.
func tradeValidateSignPublicKey(value string) ([]byte, bool) {
	raw, ok := tradeBase64URLDecode(value)
	if !ok || len(raw) != tradeSignPublicKeySize {
		return nil, false
	}
	if _, err := mldsa.NewPublicKey(mldsa.MLDSA65(), raw); err != nil {
		return nil, false
	}
	return raw, true
}

// tradeKeyFingerprint is base64url(sha3-256(kemPublicKeyRaw || signPublicKeyRaw))[:16].
func tradeKeyFingerprint(publicKeyEnc, publicKeySign string) string {
	encRaw, _ := tradeBase64URLDecode(publicKeyEnc)
	signRaw, _ := tradeBase64URLDecode(publicKeySign)
	h := sha3.New256()
	h.Write(encRaw)
	h.Write(signRaw)
	sum := h.Sum(nil)
	return base64.RawURLEncoding.EncodeToString(sum[:16])
}

// tradeVerifySignature verifies an ML-DSA-65 signature (3309 raw bytes,
// base64url no padding) over the canonical string against the account's
// registered sign public key. Go verifies both deterministic and randomized
// FIPS 204 signatures (noble signs with extraEntropy:false deterministically).
func tradeVerifySignature(publicKeySignB64, canonical, signatureB64 string) bool {
	signRaw, ok := tradeValidateSignPublicKey(publicKeySignB64)
	if !ok {
		return false
	}
	pub, err := mldsa.NewPublicKey(mldsa.MLDSA65(), signRaw)
	if err != nil {
		return false
	}
	sig, ok := tradeBase64URLDecode(signatureB64)
	if !ok || len(sig) != tradeSignatureSize {
		return false
	}
	return mldsa.Verify(pub, []byte(canonical), sig, nil) == nil
}

func tradeConfirmCanonical(intentID, kind, fromAccountID, toAccountID string, amountCents int64, nonce string) string {
	return tradeConfirmPrefix + "\n" + intentID + "\n" + kind + "\n" + fromAccountID + "\n" +
		toAccountID + "\n" + itoa64(amountCents) + "\n" + nonce
}

func tradeRotateCanonical(accountID, newPublicKeyEnc, newPublicKeySign string) string {
	return tradeRotatePrefix + "\n" + accountID + "\n" + newPublicKeyEnc + "\n" + newPublicKeySign
}

func itoa64(v int64) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

// randomUUIDv4 returns a RFC 4122 v4 UUID string for rows whose id we mint in
// Go rather than relying on gen_random_uuid() in SQL.
func randomUUIDv4() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand failure is fatal for security-sensitive ids; fall back
		// to time-based uniqueness is unacceptable, so panic (never expected).
		panic("httpapi: crypto/rand unavailable: " + err.Error())
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func tradeRandomNonce() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// tradeEnvelope is the client E2EE envelope shape (server never decrypts it):
//
//	{v:2, alg:"MLKEM768-HKDF-SHA3-AES256GCM", kemCt:<1088B b64u>, iv:<12B b64u>, ct:<AES-GCM ct+tag b64u>}
//
// Client derivation: ML-KEM-768 encapsulate(recipient ek) -> sharedSecret;
// HKDF-SHA3-256(secret=sharedSecret, salt=kemCt||recipientKemPub, info="fde2e-trade-envelope-v2", 32)
// -> AES-256-GCM(key, iv, plaintext, AAD="fde2e-trade-envelope-v2").
type tradeEnvelope struct {
	V     int    `json:"v"`
	Alg   string `json:"alg"`
	KemCt string `json:"kemCt"`
	Iv    string `json:"iv"`
	Ct    string `json:"ct"`
}

// tradeValidateEnvelope validates the envelope's shape and size only (≤64KB,
// v=2, alg=MLKEM768-HKDF-SHA3-AES256GCM, kemCt 1088-byte ML-KEM-768
// ciphertext, iv 12 bytes, non-empty ct). raw is preserved verbatim in the database.
func tradeValidateEnvelope(raw json.RawMessage, location string) (json.RawMessage, *apierr.Error) {
	if len(raw) == 0 {
		return nil, tradeValidationError("密文信封必填", location)
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, tradeValidationError("密文信封必须是合法 JSON 对象", location)
	}
	compact := json.RawMessage(buf.Bytes())
	if len(compact) > tradeMaxEnvelopeBytes {
		return nil, tradeValidationError("密文信封超过 64KB 上限", location)
	}
	var env tradeEnvelope
	if err := json.Unmarshal(compact, &env); err != nil {
		return nil, tradeValidationError("密文信封必须是 JSON 对象 {v,alg,kemCt,iv,ct}", location)
	}
	if env.V != tradeEnvelopeVersion {
		return nil, tradeValidationError("密文信封 v 必须为 2", location+".v")
	}
	if env.Alg != tradeEnvelopeAlg {
		return nil, tradeValidationError("密文信封 alg 必须为 MLKEM768-HKDF-SHA3-AES256GCM", location+".alg")
	}
	kemCt, ok := tradeBase64URLDecode(env.KemCt)
	if !ok || len(kemCt) != tradeKemCiphertextSize {
		return nil, tradeValidationError("密文信封 kemCt 必须是 1088 字节 ML-KEM-768 密文（base64url）", location+".kemCt")
	}
	iv, ok := tradeBase64URLDecode(env.Iv)
	if !ok || len(iv) != tradeEnvelopeIVSize {
		return nil, tradeValidationError("密文信封 iv 必须是 12 字节（base64url）", location+".iv")
	}
	ct, ok := tradeBase64URLDecode(env.Ct)
	if !ok || len(ct) < tradeEnvelopeMinCTBytes {
		return nil, tradeValidationError("密文信封 ct 必须包含 GCM tag（base64url）", location+".ct")
	}
	return compact, nil
}

// tradeValidateInputSchema validates an optional product inputSchema: must be
// a JSON object and ≤4KB; empty/nil returns `{}`.
func tradeValidateInputSchema(raw json.RawMessage, location string) (json.RawMessage, *apierr.Error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return json.RawMessage(`{}`), nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return nil, tradeValidationError("inputSchema 必须是 JSON 对象", location)
	}
	compact := buf.String()
	if len(compact) > tradeMaxInputSchema {
		return nil, tradeValidationError("inputSchema 超过 4KB 上限", location)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(json.RawMessage(compact), &obj); err != nil || obj == nil {
		return nil, tradeValidationError("inputSchema 必须是 JSON 对象", location)
	}
	return json.RawMessage(compact), nil
}

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type tradeAccountRefDTO struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type tradePointsDTO struct {
	BalanceCents int    `json:"balanceCents"`
	GroupKey     string `json:"groupKey"`
	GroupName    string `json:"groupName"`
	Concurrency  int    `json:"concurrency"`
}

type tradeKeyInfoDTO struct {
	KeyRegistered  bool    `json:"keyRegistered"`
	KeyFingerprint *string `json:"keyFingerprint"`
	PublicKeyEnc   *string `json:"publicKeyEnc"`
	PublicKeySign  *string `json:"publicKeySign"`
}

type tradeKeyResponseDTO struct {
	KeyRegistered  bool   `json:"keyRegistered"`
	KeyFingerprint string `json:"keyFingerprint"`
	PublicKeyEnc   string `json:"publicKeyEnc"`
	PublicKeySign  string `json:"publicKeySign"`
	Created        bool   `json:"created"`
}

type tradeLookupItemDTO struct {
	AccountID      string `json:"accountId"`
	Username       string `json:"username"`
	DisplayName    string `json:"displayName"`
	TradeReady     bool   `json:"tradeReady"`
	KeyFingerprint string `json:"keyFingerprint,omitempty"`
	PublicKeyEnc   string `json:"publicKeyEnc,omitempty"`
}

type tradeCounterpartyDTO struct {
	AccountID      string `json:"accountId"`
	Username       string `json:"username"`
	DisplayName    string `json:"displayName"`
	PublicKeyEnc   string `json:"publicKeyEnc"`
	PublicKeySign  string `json:"publicKeySign,omitempty"`
	KeyFingerprint string `json:"keyFingerprint"`
}

type tradeIntentDTO struct {
	ID              string     `json:"id"`
	Kind            string     `json:"kind"`
	Status          string     `json:"status"`
	FromAccountID   string     `json:"fromAccountId"`
	FromUsername    string     `json:"fromUsername"`
	FromDisplayName string     `json:"fromDisplayName"`
	ToAccountID     string     `json:"toAccountId"`
	ToUsername      string     `json:"toUsername"`
	ToDisplayName   string     `json:"toDisplayName"`
	AmountCents     int        `json:"amountCents"`
	Memo            string     `json:"memo"`
	RefOrderID      string     `json:"refOrderId,omitempty"`
	CreatedAt       time.Time  `json:"createdAt"`
	CompletedAt     *time.Time `json:"completedAt,omitempty"`
	CancelledAt     *time.Time `json:"cancelledAt,omitempty"`
	ExpiresAt       *time.Time `json:"expiresAt,omitempty"`
}

// tradeIntentFullDTO adds confirmNonce and canonicalString; it is returned only
// to the creator in create-responses (never in list/get projections).
type tradeIntentFullDTO struct {
	tradeIntentDTO
	ConfirmNonce    string `json:"confirmNonce"`
	CanonicalString string `json:"canonicalString"`
}

type tradeLedgerEntryDTO struct {
	ID                    string    `json:"id"`
	DeltaCents            int       `json:"deltaCents"`
	BalanceAfterCents     int       `json:"balanceAfterCents"`
	CounterpartyAccountID *string   `json:"counterpartyAccountId"`
	CounterpartyUsername  *string   `json:"counterpartyUsername"`
	Reason                string    `json:"reason"`
	RefID                 string    `json:"refId"`
	CreatedAt             time.Time `json:"createdAt"`
}

type tradeProductDTO struct {
	ID                string          `json:"id"`
	SellerAccountID   string          `json:"sellerAccountId"`
	SellerUsername    string          `json:"sellerUsername"`
	SellerDisplayName string          `json:"sellerDisplayName"`
	Name              string          `json:"name"`
	Description       string          `json:"description"`
	PriceCents        int             `json:"priceCents"`
	InputSchema       json.RawMessage `json:"inputSchema"`
	PublicKeyEnc      string          `json:"publicKeyEnc"`
	SellerOnline      bool            `json:"sellerOnline"`
	Status            string          `json:"status"`
	CreatedAt         time.Time       `json:"createdAt"`
}

type tradeOrderDTO struct {
	ID                string          `json:"id"`
	ProductID         string          `json:"productId"`
	ProductName       string          `json:"productName"`
	SellerAccountID   string          `json:"sellerAccountId"`
	SellerUsername    string          `json:"sellerUsername"`
	SellerDisplayName string          `json:"sellerDisplayName"`
	BuyerAccountID    string          `json:"buyerAccountId"`
	BuyerUsername     string          `json:"buyerUsername"`
	BuyerDisplayName  string          `json:"buyerDisplayName"`
	PriceCents        int             `json:"priceCents"`
	Status            string          `json:"status"`
	RefIntentID       *string         `json:"refIntentId"`
	BuyerInputCipher  json.RawMessage `json:"buyerInputCipher,omitempty"`
	DeliveryCipher    json.RawMessage `json:"deliveryCipher,omitempty"`
	BuyerPublicKeyEnc string          `json:"buyerPublicKeyEnc"`
	CreatedAt         time.Time       `json:"createdAt"`
	PaidAt            *time.Time      `json:"paidAt,omitempty"`
	DeliveredAt       *time.Time      `json:"deliveredAt,omitempty"`
}

type tradeSubscriptionDTO struct {
	Subid     string    `json:"subid"`
	From      string    `json:"from"`
	Topic     string    `json:"topic"`
	CreatedAt time.Time `json:"createdAt"`
}

// ---------------------------------------------------------------------------
// intent / order DTO mapping
// ---------------------------------------------------------------------------

func (a *api) tradeIntentDTOFromRow(row sqlcgen.GetTradeIntentByIDRow) tradeIntentDTO {
	return tradeIntentDTO{
		ID:              row.ID,
		Kind:            row.Kind,
		Status:          row.Status,
		FromAccountID:   row.FromAccountID,
		FromUsername:    row.FromUsername,
		FromDisplayName: row.FromDisplayName,
		ToAccountID:     row.ToAccountID,
		ToUsername:      row.ToUsername,
		ToDisplayName:   row.ToDisplayName,
		AmountCents:     int(row.AmountCents),
		Memo:            row.Memo,
		RefOrderID:      row.RefOrderID,
		CreatedAt:       row.CreatedAt.Time,
		CompletedAt:     timePtr(row.CompletedAt),
		CancelledAt:     timePtr(row.CancelledAt),
		ExpiresAt:       timePtr(row.ExpiresAt),
	}
}

func (a *api) tradeIntentFullFromRow(row sqlcgen.GetTradeIntentByIDRow) tradeIntentFullDTO {
	dto := a.tradeIntentDTOFromRow(row)
	return tradeIntentFullDTO{
		tradeIntentDTO:  dto,
		ConfirmNonce:    row.ConfirmNonce,
		CanonicalString: tradeConfirmCanonical(row.ID, row.Kind, row.FromAccountID, row.ToAccountID, int64(row.AmountCents), row.ConfirmNonce),
	}
}

func tradeIntentDTOFromFull(full tradeIntentFullDTO) tradeIntentDTO { return full.tradeIntentDTO }

func (a *api) tradeOrderDTOFromRow(row sqlcgen.GetTradeOrderByIDRow, viewer string) tradeOrderDTO {
	dto := tradeOrderDTO{
		ID:                row.ID,
		ProductID:         row.ProductID,
		ProductName:       row.ProductName,
		SellerAccountID:   row.SellerAccountID,
		SellerUsername:    row.SellerUsername,
		SellerDisplayName: row.SellerDisplayName,
		BuyerAccountID:    row.BuyerAccountID,
		BuyerUsername:     row.BuyerUsername,
		BuyerDisplayName:  row.BuyerDisplayName,
		PriceCents:        int(row.PriceCents),
		Status:            row.Status,
		BuyerPublicKeyEnc: row.BuyerPublicKeyEnc,
		CreatedAt:         row.CreatedAt.Time,
		PaidAt:            timePtr(row.PaidAt),
		DeliveredAt:       timePtr(row.DeliveredAt),
	}
	if row.RefIntentID != "" {
		ref := row.RefIntentID
		dto.RefIntentID = &ref
	}
	if viewer == row.BuyerAccountID || viewer == row.SellerAccountID {
		if len(row.BuyerInputCipher) > 0 && string(row.BuyerInputCipher) != "null" {
			dto.BuyerInputCipher = row.BuyerInputCipher
		}
		if len(row.DeliveryCipher) > 0 && string(row.DeliveryCipher) != "null" {
			dto.DeliveryCipher = row.DeliveryCipher
		}
	}
	return dto
}

func tradeLedgerEntryFromRow(row sqlcgen.ListPointsLedgerForAccountRow) tradeLedgerEntryDTO {
	entry := tradeLedgerEntryDTO{
		ID:                row.ID,
		DeltaCents:        int(row.DeltaCents),
		BalanceAfterCents: int(row.BalanceAfterCents),
		Reason:            row.Reason,
		RefID:             row.RefID,
		CreatedAt:         row.CreatedAt.Time,
	}
	if row.CounterpartyAccountID != "" {
		cp := row.CounterpartyAccountID
		entry.CounterpartyAccountID = &cp
	}
	if row.CounterpartyUsername != "" {
		cp := row.CounterpartyUsername
		entry.CounterpartyUsername = &cp
	}
	return entry
}

func tradeLedgerEntryFromInsert(row sqlcgen.InsertPointsLedgerRow) tradeLedgerEntryDTO {
	entry := tradeLedgerEntryDTO{
		ID:                row.ID,
		DeltaCents:        int(row.DeltaCents),
		BalanceAfterCents: int(row.BalanceAfterCents),
		Reason:            row.Reason,
		RefID:             row.RefID,
		CreatedAt:         row.CreatedAt.Time,
	}
	if row.CounterpartyAccountID != "" {
		cp := row.CounterpartyAccountID
		entry.CounterpartyAccountID = &cp
	}
	if row.CounterpartyUsername != "" {
		cp := row.CounterpartyUsername
		entry.CounterpartyUsername = &cp
	}
	return entry
}

// ---------------------------------------------------------------------------
// event hub (live SSE connections per account)
// ---------------------------------------------------------------------------

// dmRelayEventName is the SSE event name used for transient DM relay frames.
// They share the tradeEventFrame JSON shape but are never persisted/replayed.
const dmRelayEventName = "dm-relay"

// dmRelaySeqBase keeps process-local relay seqs far away from event_log seqs.
const dmRelaySeqBase int64 = 1_000_000_000

type tradeEventFrame struct {
	// EventName selects the SSE `event:` field; empty means "trade-event".
	// It is never serialized into the frame data JSON.
	EventName string          `json:"-"`
	Seq       int64           `json:"seq"`
	Topic     string          `json:"topic"`
	Subid     string          `json:"subid"`
	From      string          `json:"from"`
	Data      json.RawMessage `json:"data"`
	CreatedAt time.Time       `json:"createdAt"`
}

// isRelay reports whether the frame is a transient DM relay frame (its seq is
// process-local and must not participate in event_log replay/dedupe).
func (f tradeEventFrame) isRelay() bool { return f.EventName == dmRelayEventName }

const (
	// dmRelayQueueSlots is the per-connection dm-relay frame queue depth. It is
	// separate from the trade-event queue so a full relay queue never evicts
	// trade-event frames.
	dmRelayQueueSlots = 8
	// tradeEventMaxConnsPerAccount / tradeEventMaxConnsTotal cap live SSE
	// connections per account and process-wide so slow consumers cannot pin an
	// unbounded number of kernel sockets/buffers.
	tradeEventMaxConnsPerAccount = 4
	tradeEventMaxConnsTotal      = 128
	// tradeConnMaxQueuedBytes bounds the buffered trade-event bytes per SSE
	// connection (128 slots; event_log frames are <= ~64KB each, so the 8MB
	// cap equals the old slot-only worst case).
	tradeConnMaxQueuedBytes = 8 << 20
	// tradeMaxQueuedBytesPerAccount / tradeMaxQueuedBytesTotal bound buffered
	// trade-event bytes per account and process-wide. They are separate from
	// the dm-relay budgets: relay saturation never evicts trade-event frames,
	// and one account's slow consumers cannot consume the whole process budget
	// (the fair-share admit below keeps room for every other connecting
	// account). Data frames are shared slices across fan-out, so bytes are
	// charged once per queued frame reference (identical Data pointers are not
	// double-counted).
	// tradeMaxQueuedBytesPerAccount=8MiB = the old per-connection cap:
	// per-account delivery still admits two 4MiB frames, while two accounts'
	// slow consumers can each hold 8MiB (total 16MiB).
	tradeMaxQueuedBytesPerAccount = 8 << 20
	// tradeMaxQueuedBytesTotal covers all accounts: 16MiB. Small on purpose:
	// the overall live budget (trade queue 16MB + relay queue 12MB + in-flight
	// 12MB + one 8MB body buffer) roughly fits the API container's 48m
	// mem_limit / GOMEMLIMIT=24MiB, and old per-connection 4MB behavior holds.
	tradeMaxQueuedBytesTotal = 16 << 20
	// dmRelayEnvelopeOverhead is the fixed allowance for the server-built
	// dm-relay envelope fields around the raw client frame. The actual wrapper
	// is ~160-230 bytes; 512 gives safe slack.
	dmRelayEnvelopeOverhead = 512
	// dmRelayMaxRelayEnvelopeBytes is the largest wrapped frame accepted: the
	// raw client frame (<=6MiB) plus the envelope overhead. All relay byte
	// budgets below are expressed in wrapped-frame bytes, so two maximum 6MiB
	// frames fit exactly.
	dmRelayMaxRelayEnvelopeBytes = dmRelayMaxFrameBytes + dmRelayEnvelopeOverhead
	// dmRelayMaxQueuedBytesPerConn bounds queued (or currently blocked-in-write)
	// relay payload bytes per SSE connection: two maximum frames fit, further
	// frames are DROPPED.
	dmRelayMaxQueuedBytesPerConn = 2 * dmRelayMaxRelayEnvelopeBytes
	// dmRelayMaxRelayQueuedBytesTotal bounds queued (or currently blocked-in-write)
	// relay payload bytes across all SSE connections in the process: at most two
	// maximum frames fit process-wide; further frames are DROPPED.
	dmRelayMaxRelayQueuedBytesTotal = 2 * dmRelayMaxRelayEnvelopeBytes
	// dmRelayMaxQueuedBytesPerAccount bounds queued relay payload bytes across
	// one target account's connections (a shared Data slice counts once per
	// account). Two maximum frames fit per account, derived from the process
	// budget rather than allowing one account to exhaust the whole process.
	dmRelayMaxQueuedBytesPerAccount = 2 * dmRelayMaxRelayEnvelopeBytes
	// dmRelayMaxInFlightBytesPerAccount / dmRelayMaxInFlightBytesTotal bound
	// relay payload bytes being wrapped/queued concurrently per target account
	// and process-wide (separate from queued budgets; both count toward the
	// 48m container). They fit two maximum frames each.
	dmRelayMaxInFlightBytesPerAccount = 2 * dmRelayMaxRelayEnvelopeBytes
	dmRelayMaxInFlightBytesTotal      = 2 * dmRelayMaxRelayEnvelopeBytes
	// dmRelayMaxConcurrentRequests caps concurrent authenticated relay handlers
	// (including their huma body-read buffers) to one; other relay requests
	// get 429 busy. This keeps worst-case live heap bounded under the API
	// container's GOMEMLIMIT=24MiB / mem_limit 48m.
	dmRelayMaxConcurrentRequests = 1
)

type tradeEventConn struct {
	accountID string
	// frames carries persisted event_log trade-event frames.
	frames chan tradeEventFrame
	// relayFrames carries transient dm-relay frames (separate queue).
	relayFrames chan tradeEventFrame
	closed      chan struct{}
	// queuedBytes / relayQueuedBytes count payload bytes owned by this
	// connection's queues AND the frame currently being written. Producer
	// adds before enqueue under hub.mu; consumer subtracts only AFTER
	// writeFrame returns (so a slow/blocked write stays charged).
	queuedBytes      atomic.Int64
	relayQueuedBytes atomic.Int64
}

type tradeEventHub struct {
	mu       sync.Mutex
	conns    map[string]map[*tradeEventConn]struct{}
	relaySeq atomic.Int64
	// tradeQueuedTotal / relayQueuedTotal are process-wide queued/blocked byte
	// counters (producer adds under mu; consumer subtracts after write).
	tradeQueuedTotal atomic.Int64
	relayQueuedTotal atomic.Int64
	// tradeQueuedByAccount / relayQueuedByAccount keep per-account totals so a
	// single account's slow consumers cannot exhaust the process budget or
	// borrow more than its share.
	tradeQueuedByAccount map[string]int64
	relayQueuedByAccount map[string]int64
	// tradeShared / relayShared reference-count in-memory JSON payload buffers
	// that fan out to several connections (or subscriptions) as the SAME slice.
	// The backing bytes exist once, so per-account and process totals charge a
	// payload once per account/process while at least one queued reference
	// exists (rather than once per connection). Per-connection counters still
	// charge the full frame size, which bounds what each connection may hold.
	tradeShared map[payloadKey]*sharedPayload
	relayShared map[payloadKey]*sharedPayload
	// inFlightByAccount / inFlightTotal track relay payload bytes currently
	// being wrapped/queued by handlers (reserved under mu; separate from the
	// queued budgets above).
	inFlightByAccount map[string]int64
	inFlightTotal     int64
}

// payloadKey identifies a shared JSON buffer by its first byte address and
// length. Fan-out copies the same slice header, so the key matches; entries
// are removed when the last reference is released (so GC address reuse cannot
// collide with a live entry).
type payloadKey struct {
	ptr *byte
	n   int
}

func payloadKeyOf(data json.RawMessage) (payloadKey, bool) {
	if len(data) == 0 {
		return payloadKey{}, false
	}
	return payloadKey{ptr: &data[0], n: len(data)}, true
}

// sharedPayload tracks queued references to one in-memory payload buffer.
type sharedPayload struct {
	size     int64
	refs     int
	accounts map[string]int // queued references per account (conn copies)
}

func newTradeEventHub() *tradeEventHub {
	return &tradeEventHub{
		conns:                map[string]map[*tradeEventConn]struct{}{},
		tradeQueuedByAccount: map[string]int64{},
		relayQueuedByAccount: map[string]int64{},
		tradeShared:          map[payloadKey]*sharedPayload{},
		relayShared:          map[payloadKey]*sharedPayload{},
		inFlightByAccount:    map[string]int64{},
	}
}

// register adds a new SSE connection for accountID. It returns nil when the
// account or process connection limit is reached (caller answers 429).
func (h *tradeEventHub) register(accountID string) (*tradeEventConn, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	existing := len(h.conns[accountID])
	if existing >= tradeEventMaxConnsPerAccount {
		return nil, false
	}
	total := 0
	for _, set := range h.conns {
		total += len(set)
	}
	if total >= tradeEventMaxConnsTotal {
		return nil, false
	}
	conn := &tradeEventConn{
		accountID:   accountID,
		frames:      make(chan tradeEventFrame, 128),
		relayFrames: make(chan tradeEventFrame, dmRelayQueueSlots),
		closed:      make(chan struct{}),
	}
	if h.conns[accountID] == nil {
		h.conns[accountID] = map[*tradeEventConn]struct{}{}
	}
	h.conns[accountID][conn] = struct{}{}
	return conn, true
}

func (h *tradeEventHub) unregister(conn *tradeEventConn) {
	if conn == nil {
		return
	}
	h.mu.Lock()
	if set := h.conns[conn.accountID]; set != nil {
		delete(set, conn)
		if len(set) == 0 {
			delete(h.conns, conn.accountID)
		}
	}
	// Drain frames still queued on a closing connection and return their bytes
	// to the budget counters (no producer can enqueue after removal under mu;
	// the SSE writer has already exited before unregister runs).
	for {
		select {
		case frame := <-conn.frames:
			h.unchargeTradeFrameLocked(conn, frame)
			continue
		default:
		}
		break
	}
	for {
		select {
		case frame := <-conn.relayFrames:
			h.unchargeRelayFrameLocked(conn, frame)
			continue
		default:
		}
		break
	}
	h.mu.Unlock()
	select {
	case <-conn.closed:
	default:
		close(conn.closed)
	}
}

func (h *tradeEventHub) online(accountID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.conns[accountID]) > 0
}

// canChargeTradeLocked reports whether conn can accept frame under the
// per-connection, per-account and process-wide trade-event budgets. Shared
// payloads already referenced by the same account/process do not add bytes
// again (their backing buffer exists once).
func (h *tradeEventHub) canChargeTradeLocked(conn *tradeEventConn, frame tradeEventFrame) bool {
	size := int64(len(frame.Data))
	if size <= 0 {
		return true
	}
	if conn.queuedBytes.Load()+size > tradeConnMaxQueuedBytes {
		return false
	}
	key, shared := payloadKeyOf(frame.Data)
	accountHas := false
	exists := false
	if shared {
		if p := h.tradeShared[key]; p != nil {
			exists = true
			accountHas = p.accounts[conn.accountID] > 0
		}
	}
	if !accountHas && h.tradeQueuedByAccount[conn.accountID]+size > tradeMaxQueuedBytesPerAccount {
		return false
	}
	if !exists && h.tradeQueuedTotal.Load()+size > tradeMaxQueuedBytesTotal {
		return false
	}
	return true
}

// chargeTradeFrameLocked adds frame's bytes to the connection, account and
// process budgets (shared buffer charged once per account/process).
func (h *tradeEventHub) chargeTradeFrameLocked(conn *tradeEventConn, frame tradeEventFrame) {
	size := int64(len(frame.Data))
	if size <= 0 {
		return
	}
	conn.queuedBytes.Add(size)
	key, shared := payloadKeyOf(frame.Data)
	if !shared {
		h.tradeQueuedTotal.Add(size)
		h.tradeQueuedByAccount[conn.accountID] += size
		return
	}
	p := h.tradeShared[key]
	if p == nil {
		p = &sharedPayload{size: size, accounts: map[string]int{}}
		h.tradeShared[key] = p
		h.tradeQueuedTotal.Add(size)
	}
	if p.accounts[conn.accountID] == 0 {
		h.tradeQueuedByAccount[conn.accountID] += size
	}
	p.accounts[conn.accountID]++
	p.refs++
}

// unchargeTradeFrameLocked returns frame's bytes to the counters after a write
// or a failed enqueue.
func (h *tradeEventHub) unchargeTradeFrameLocked(conn *tradeEventConn, frame tradeEventFrame) {
	size := int64(len(frame.Data))
	if size <= 0 {
		return
	}
	if remaining := conn.queuedBytes.Add(-size); remaining < 0 {
		conn.queuedBytes.Store(0)
	}
	key, shared := payloadKeyOf(frame.Data)
	if !shared {
		if remaining := h.tradeQueuedTotal.Add(-size); remaining < 0 {
			h.tradeQueuedTotal.Store(0)
		}
		if rem := h.tradeQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.tradeQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.tradeQueuedByAccount, conn.accountID)
		}
		return
	}
	p := h.tradeShared[key]
	if p == nil {
		// Defensive: should never happen for a charged frame.
		if remaining := h.tradeQueuedTotal.Add(-size); remaining < 0 {
			h.tradeQueuedTotal.Store(0)
		}
		if rem := h.tradeQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.tradeQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.tradeQueuedByAccount, conn.accountID)
		}
		return
	}
	if p.accounts[conn.accountID] <= 1 {
		delete(p.accounts, conn.accountID)
		if rem := h.tradeQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.tradeQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.tradeQueuedByAccount, conn.accountID)
		}
	} else {
		p.accounts[conn.accountID]--
	}
	p.refs--
	if p.refs <= 0 {
		delete(h.tradeShared, key)
		if remaining := h.tradeQueuedTotal.Add(-size); remaining < 0 {
			h.tradeQueuedTotal.Store(0)
		}
	}
}

func (h *tradeEventHub) deliver(accountID string, frame tradeEventFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for conn := range h.conns[accountID] {
		if !h.canChargeTradeLocked(conn, frame) {
			// Per-connection, per-account or process-wide byte budget exhausted:
			// drop rather than pinning memory. The event remains in event_log
			// for replay on reconnect.
			continue
		}
		h.chargeTradeFrameLocked(conn, frame)
		select {
		case conn.frames <- frame:
		default:
			// Slow consumer: drop rather than blocking settlement/dispatch.
			h.unchargeTradeFrameLocked(conn, frame)
		}
	}
}

func (h *tradeEventHub) canChargeRelayLocked(conn *tradeEventConn, frame tradeEventFrame) bool {
	size := int64(len(frame.Data))
	if size <= 0 {
		return true
	}
	if conn.relayQueuedBytes.Load()+size > dmRelayMaxQueuedBytesPerConn {
		return false
	}
	key, shared := payloadKeyOf(frame.Data)
	accountHas := false
	exists := false
	if shared {
		if p := h.relayShared[key]; p != nil {
			exists = true
			accountHas = p.accounts[conn.accountID] > 0
		}
	}
	if !accountHas && h.relayQueuedByAccount[conn.accountID]+size > dmRelayMaxQueuedBytesPerAccount {
		return false
	}
	if !exists && h.relayQueuedTotal.Load()+size > dmRelayMaxRelayQueuedBytesTotal {
		return false
	}
	return true
}

func (h *tradeEventHub) chargeRelayFrameLocked(conn *tradeEventConn, frame tradeEventFrame) {
	size := int64(len(frame.Data))
	if size <= 0 {
		return
	}
	conn.relayQueuedBytes.Add(size)
	key, shared := payloadKeyOf(frame.Data)
	if !shared {
		h.relayQueuedTotal.Add(size)
		h.relayQueuedByAccount[conn.accountID] += size
		return
	}
	p := h.relayShared[key]
	if p == nil {
		p = &sharedPayload{size: size, accounts: map[string]int{}}
		h.relayShared[key] = p
		h.relayQueuedTotal.Add(size)
	}
	if p.accounts[conn.accountID] == 0 {
		h.relayQueuedByAccount[conn.accountID] += size
	}
	p.accounts[conn.accountID]++
	p.refs++
}

func (h *tradeEventHub) unchargeRelayFrameLocked(conn *tradeEventConn, frame tradeEventFrame) {
	size := int64(len(frame.Data))
	if size <= 0 {
		return
	}
	if remaining := conn.relayQueuedBytes.Add(-size); remaining < 0 {
		conn.relayQueuedBytes.Store(0)
	}
	key, shared := payloadKeyOf(frame.Data)
	if !shared {
		if remaining := h.relayQueuedTotal.Add(-size); remaining < 0 {
			h.relayQueuedTotal.Store(0)
		}
		if rem := h.relayQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.relayQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.relayQueuedByAccount, conn.accountID)
		}
		return
	}
	p := h.relayShared[key]
	if p == nil {
		if remaining := h.relayQueuedTotal.Add(-size); remaining < 0 {
			h.relayQueuedTotal.Store(0)
		}
		if rem := h.relayQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.relayQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.relayQueuedByAccount, conn.accountID)
		}
		return
	}
	if p.accounts[conn.accountID] <= 1 {
		delete(p.accounts, conn.accountID)
		if rem := h.relayQueuedByAccount[conn.accountID] - size; rem > 0 {
			h.relayQueuedByAccount[conn.accountID] = rem
		} else {
			delete(h.relayQueuedByAccount, conn.accountID)
		}
	} else {
		p.accounts[conn.accountID]--
	}
	p.refs--
	if p.refs <= 0 {
		delete(h.relayShared, key)
		if remaining := h.relayQueuedTotal.Add(-size); remaining < 0 {
			h.relayQueuedTotal.Store(0)
		}
	}
}

// releaseQueuedBytes subtracts a trade-event frame's payload bytes AFTER the
// SSE writer has finished writing it (or dropped it as duplicate/failed).
func (h *tradeEventHub) releaseQueuedBytes(conn *tradeEventConn, frame tradeEventFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unchargeTradeFrameLocked(conn, frame)
}

// releaseRelayQueuedBytes subtracts a relay frame's payload bytes AFTER the
// SSE writer has finished writing it (slow writes stay charged).
func (h *tradeEventHub) releaseRelayQueuedBytes(conn *tradeEventConn, frame tradeEventFrame) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unchargeRelayFrameLocked(conn, frame)
}

// nextRelaySeq returns the next process-local transient frame seq. It starts at
// dmRelaySeqBase+1 and is not persisted or comparable across restarts/replicas.
func (h *tradeEventHub) nextRelaySeq() int64 {
	return dmRelaySeqBase + h.relaySeq.Add(1)
}

// deliverRelay delivers a transient frame to every live connection of the
// target account without persisting anything. It reports whether at least one
// connection accepted the frame. Full queues or exhausted per-connection /
// per-account / process-wide relay byte budgets drop the frame on that
// connection only (fan-out is partial: delivered=true means >=1 connection
// accepted); shared payload bytes count once per account/process so one
// maximum frame reaches all target connections. Never affects the separate
// trade-event queue.
func (h *tradeEventHub) deliverRelay(accountID string, frame tradeEventFrame) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	delivered := false
	for conn := range h.conns[accountID] {
		if !h.canChargeRelayLocked(conn, frame) {
			continue
		}
		h.chargeRelayFrameLocked(conn, frame)
		select {
		case conn.relayFrames <- frame:
			delivered = true
		default:
			// Slow consumer / full relay queue: drop rather than block.
			h.unchargeRelayFrameLocked(conn, frame)
		}
	}
	return delivered
}

// reserveRelay reserves in-flight relay payload bytes for a target account
// before the handler wraps/queues a frame. It returns false when the per-account
// or process-wide budget would be exceeded.
func (h *tradeEventHub) reserveRelay(accountID string, size int64) bool {
	if size <= 0 {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.inFlightTotal+size > dmRelayMaxInFlightBytesTotal ||
		h.inFlightByAccount[accountID]+size > dmRelayMaxInFlightBytesPerAccount {
		return false
	}
	h.inFlightTotal += size
	h.inFlightByAccount[accountID] += size
	return true
}

// releaseRelay releases in-flight relay bytes reserved by reserveRelay.
func (h *tradeEventHub) releaseRelay(accountID string, size int64) {
	if size <= 0 {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.inFlightTotal -= size
	if h.inFlightTotal < 0 {
		h.inFlightTotal = 0
	}
	if remaining := h.inFlightByAccount[accountID] - size; remaining > 0 {
		h.inFlightByAccount[accountID] = remaining
	} else {
		delete(h.inFlightByAccount, accountID)
	}
}

// tradeEventEnvelope is the queued event to be broadcast after commit.
type tradeEventEnvelope struct {
	Seq          int64
	Topic        string
	AccountScope string
	Data         json.RawMessage
	CreatedAt    time.Time
}

// tradeInsertEvent inserts one event_log row through q (transaction-bound
// during settlement) and returns the envelope to broadcast after commit.
func tradeInsertEvent(ctx context.Context, q *sqlcgen.Queries, topic, accountScope string, data json.RawMessage) (tradeEventEnvelope, error) {
	var scope *string
	if accountScope != "" {
		s := accountScope
		scope = &s
	}
	row, err := q.InsertEventLog(ctx, sqlcgen.InsertEventLogParams{
		Topic:        topic,
		AccountScope: scope,
		Data:         data,
	})
	if err != nil {
		return tradeEventEnvelope{}, err
	}
	return tradeEventEnvelope{
		Seq:          row.Seq,
		Topic:        row.Topic,
		AccountScope: row.AccountScope,
		Data:         row.Data,
		CreatedAt:    row.CreatedAt.Time,
	}, nil
}

func (a *api) tradeBroadcastEvent(ctx context.Context, env tradeEventEnvelope) {
	if a.tradeEvents == nil {
		return
	}
	// account:<id> topics are delivered to every live connection of that
	// account (implicit subscription; frame subid/from are empty).
	if strings.HasPrefix(env.Topic, "account:") {
		accountID := strings.TrimPrefix(env.Topic, "account:")
		a.tradeEvents.deliver(accountID, tradeEventFrame{
			Seq:       env.Seq,
			Topic:     env.Topic,
			Data:      env.Data,
			CreatedAt: env.CreatedAt,
		})
		return
	}
	subs, err := a.queries.ListEventSubscriptionsByTopic(ctx, env.Topic)
	if err != nil {
		a.logger.Error("trade: list subscriptions for dispatch failed", "error", err, "topic", env.Topic)
		return
	}
	for _, sub := range subs {
		if env.AccountScope != "" && sub.AccountID != env.AccountScope {
			continue
		}
		a.tradeEvents.deliver(sub.AccountID, tradeEventFrame{
			Seq:       env.Seq,
			Topic:     env.Topic,
			Subid:     sub.Subid,
			From:      sub.FromRef,
			Data:      env.Data,
			CreatedAt: env.CreatedAt,
		})
	}
}

func (a *api) tradeBroadcastEvents(ctx context.Context, envs []tradeEventEnvelope) {
	for _, env := range envs {
		a.tradeBroadcastEvent(ctx, env)
	}
}

// tradeSellerOnline reports whether the seller has a subscription for
// product:<productId>:orders AND at least one active SSE connection.
func (a *api) tradeSellerOnline(ctx context.Context, productID, sellerAccountID string) bool {
	if a.tradeEvents == nil || !a.tradeEvents.online(sellerAccountID) {
		return false
	}
	rows, err := a.queries.ListEventSubscriptionsByTopic(ctx, "product:"+productID+":orders")
	if err != nil {
		a.logger.Error("trade: sellerOnline subscription lookup failed", "error", err)
		return false
	}
	for _, row := range rows {
		if row.AccountID == sellerAccountID {
			return true
		}
	}
	return false
}

// ---------------------------------------------------------------------------
// audit helper (never stores ciphertext/signature bytes, only lengths)
// ---------------------------------------------------------------------------

func buildTradeAudit(ctx context.Context, snap session.Snapshot, eventType, targetID, summary string, meta map[string]any) audit.Event {
	rm := requestMetaFrom(ctx)
	accountID := snap.AccountID
	return audit.Event{
		AccountID:  &accountID,
		ActorName:  snap.Account.Username,
		EventType:  eventType,
		TargetKind: "account",
		TargetID:   stringPtrIf(targetID),
		Summary:    summary,
		Severity:   audit.SeverityInfo,
		IP:         rm.IP,
		UserAgent:  rm.UserAgent,
		Meta:       meta,
	}
}

func (a *api) tradeAudit(ctx context.Context, q *sqlcgen.Queries, ev audit.Event) error {
	return audit.Insert(ctx, q, ev)
}

// ---------------------------------------------------------------------------
// pagination cursor helpers (opaque base64url of "RFC3339Nano|uuid")
// ---------------------------------------------------------------------------

func tradeEncodeCursor(createdAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func tradeDecodeCursor(raw string) (pgtype.Timestamptz, *string, *apierr.Error) {
	if strings.TrimSpace(raw) == "" {
		return pgtype.Timestamptz{}, nil, nil
	}
	data, ok := tradeBase64URLDecode(raw)
	if !ok {
		return pgtype.Timestamptz{}, nil, tradeValidationError("cursor 非法", "query.cursor")
	}
	parts := strings.SplitN(string(data), "|", 2)
	if len(parts) != 2 || !tradeIDPattern.MatchString(parts[1]) {
		return pgtype.Timestamptz{}, nil, tradeValidationError("cursor 非法", "query.cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return pgtype.Timestamptz{}, nil, tradeValidationError("cursor 非法", "query.cursor")
	}
	id := parts[1]
	return pgtype.Timestamptz{Time: t, Valid: true}, &id, nil
}

func tradeClampLimit(limit int) int {
	if limit <= 0 {
		return tradeListLimitDefault
	}
	if limit > tradeListLimitMax {
		return tradeListLimitMax
	}
	return limit
}
