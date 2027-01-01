// 零存储通讯共享工具：积分账本常量/DTO、base64url 解码、游标分页、
// UUID 生成与统一校验错误。服务端只做「内存通讯中继 + 积分账本（唯一写库）」。
package httpapi

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

const (
	pointsMaxAmountCents   = 100000000
	pointsMaxMemoRunes     = 200
	pointsMaxRefIDRunes    = 128
	pointsIntentTTL        = 10 * time.Minute
	pointsDefaultGroupKey  = "normal"
	pointsDefaultGroupName = "普通组"
	pointsDefaultConcur    = 4
	pointsListLimitDefault = 20
	pointsListLimitMax     = 100
	pointsIntentRecallTTL  = 30 * time.Minute
	pointsPendingMaxSize   = 4096
)

var (
	pointsIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
	// channelKeyPattern is base64url(sha3_256(32B)) without padding: 43 chars.
	channelKeyPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)
)

func pointsValidationError(message, location string) *apierr.Error {
	return apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败："+message).
		WithDetails(apierr.Detail{Message: message, Location: location})
}

func pointsConflict(message string, code apierr.Code) *apierr.Error {
	return apierr.New(http.StatusConflict, code, message)
}

func pointsNotFound(message string) *apierr.Error {
	return apierr.New(http.StatusNotFound, apierr.CodeNotFound, message)
}

// base64URLDecode decodes unpadded base64url only (the contract's noble b64u
// encoding). Padded values are rejected: mixing decoders would make a padded
// key decode inconsistently between validation and fingerprinting.
func base64URLDecode(value string) ([]byte, bool) {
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

// pagination cursor helpers (opaque base64url of "RFC3339Nano|uuid")
func pointsEncodeCursor(createdAt time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(createdAt.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func pointsDecodeCursor(raw string) (pgtype.Timestamptz, *string, *apierr.Error) {
	if strings.TrimSpace(raw) == "" {
		return pgtype.Timestamptz{}, nil, nil
	}
	data, ok := base64URLDecode(raw)
	if !ok {
		return pgtype.Timestamptz{}, nil, pointsValidationError("cursor 非法", "query.cursor")
	}
	parts := strings.SplitN(string(data), "|", 2)
	if len(parts) != 2 || !pointsIDPattern.MatchString(parts[1]) {
		return pgtype.Timestamptz{}, nil, pointsValidationError("cursor 非法", "query.cursor")
	}
	t, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return pgtype.Timestamptz{}, nil, pointsValidationError("cursor 非法", "query.cursor")
	}
	id := parts[1]
	return pgtype.Timestamptz{Time: t, Valid: true}, &id, nil
}

func pointsClampLimit(limit int) int {
	if limit <= 0 {
		return pointsListLimitDefault
	}
	if limit > pointsListLimitMax {
		return pointsListLimitMax
	}
	return limit
}

// pointsAccountRefDTO is the minimal public account projection used by points
// and channel payloads.
type pointsAccountRefDTO struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
}

type pointsBalanceDTO struct {
	BalanceCents   int        `json:"balanceCents" doc:"积分上限（分；即 Magpie total cost 上限，不等于剩余）"`
	UsedCents      int        `json:"usedCents" doc:"已用积分（分；同步自 Magpie used.cost）"`
	RemainingCents *int       `json:"remainingCents" nullable:"true" doc:"剩余积分（分；上限−已用，同步自 Magpie used.costLeft；null＝未知/无限）"`
	UsageSyncedAt  *time.Time `json:"usageSyncedAt" nullable:"true" doc:"用量缓存最近同步时间（尚未同步为 null）"`
	GroupKey       string     `json:"groupKey"`
	GroupName      string     `json:"groupName"`
	Concurrency    int        `json:"concurrency"`
}

func defaultPointsBalanceDTO() pointsBalanceDTO {
	zero := 0
	return pointsBalanceDTO{
		BalanceCents:   0,
		UsedCents:      0,
		RemainingCents: &zero,
		GroupKey:       pointsDefaultGroupKey,
		GroupName:      pointsDefaultGroupName,
		Concurrency:    pointsDefaultConcur,
	}
}

func pointsSessionAccountDTO(snap session.Snapshot) pointsAccountRefDTO {
	return pointsAccountRefDTO{
		ID:          snap.AccountID,
		Username:    snap.Account.Username,
		DisplayName: snap.Account.DisplayName,
	}
}
