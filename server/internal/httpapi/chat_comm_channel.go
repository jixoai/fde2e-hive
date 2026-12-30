// 零存储频道（广播/群聊）：ML-DSA-65 验签 + channel 派生 + ts 窗。
//
// 帧：{"v":1,"channel":"<b64url(sha3_256(signPubRaw))>","seq":<unixms或单调数>,
//
//	"ts":<unixms>,"payload":<任意JSON>,"signPubKey":"<ML-DSA-65公钥base64url>",
//	"sig":"<ML-DSA-65签名base64url>"}
//
// 签名串：fde2e-channel-v1\n<channel>\n<seq>\n<ts>\n<base64url(sha3_256(utf8(payloadJSON)))>
//
// 服务端用 json.RawMessage 保留 payload 原始字节后重算哈希并 crypto/mldsa 验签，
// 并校验 channel == base64url(sha3_256(signPubRaw))（无 padding）。频道 settings 由
// 频道主在 payload 内签名发布（"ts"/"allow"），服务端不存不强制。
package httpapi

import (
	"context"
	"crypto/mldsa"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

const (
	channelCanonicalPrefix = "fde2e-channel-v1"
	channelMaxSkewDefault  = 5 * time.Minute
	// Channel frames share the universal 6MiB frame cap (relay cap), bounded
	// by the WebSocket read limit.
	channelMaxFrameBytes = commMaxFrameBytes
)

// channelFrame is the signed channel frame wire shape. Payload keeps raw bytes.
type channelFrame struct {
	V          int             `json:"v"`
	Channel    string          `json:"channel"`
	Seq        json.RawMessage `json:"seq"`
	Ts         json.RawMessage `json:"ts"`
	Payload    json.RawMessage `json:"payload"`
	SignPubKey string          `json:"signPubKey"`
	Sig        string          `json:"sig"`
}

// validateChannelFrame parses and verifies a channel frame. When
// expectPublicKey is non-empty it must equal frame.channel AND the derived
// channel. Error codes: "E_VALIDATION" (shape/hash/ts/channel mismatch) or
// "E_CHANNEL_SIGNATURE_INVALID" (signature invalid).
func validateChannelFrame(frameRaw []byte, now time.Time, expectPublicKey string) (channelFrame, string) {
	var frame channelFrame
	if len(frameRaw) == 0 || len(frameRaw) > channelMaxFrameBytes || !json.Valid(frameRaw) {
		return frame, "E_VALIDATION"
	}
	if err := json.Unmarshal(frameRaw, &frame); err != nil {
		return frame, "E_VALIDATION"
	}
	if frame.V != 1 {
		return frame, "E_VALIDATION"
	}
	if frame.Channel == "" || !channelKeyPattern.MatchString(frame.Channel) {
		return frame, "E_VALIDATION"
	}
	if expectPublicKey != "" && frame.Channel != expectPublicKey {
		return frame, "E_VALIDATION"
	}
	seq, ok := parseJSONInt64(frame.Seq)
	if !ok {
		return frame, "E_VALIDATION"
	}
	ts, ok := parseJSONInt64(frame.Ts)
	if !ok {
		return frame, "E_VALIDATION"
	}
	if len(frame.Payload) == 0 {
		return frame, "E_VALIDATION"
	}
	tsTime := time.UnixMilli(ts)
	if tsTime.Sub(now).Abs() > channelMaxSkewDefault {
		return frame, "E_VALIDATION"
	}
	signRaw, ok := base64URLDecode(frame.SignPubKey)
	if !ok || len(signRaw) != mldsa.MLDSA65PublicKeySize {
		return frame, "E_VALIDATION"
	}
	pub, err := mldsa.NewPublicKey(mldsa.MLDSA65(), signRaw)
	if err != nil {
		return frame, "E_VALIDATION"
	}
	// channel == base64url(sha3_256(signPubRaw)) (no padding).
	channelHash := sha3.Sum256(signRaw)
	if frame.Channel != base64.RawURLEncoding.EncodeToString(channelHash[:]) {
		return frame, "E_VALIDATION"
	}
	sig, ok := base64URLDecode(frame.Sig)
	if !ok || len(sig) != mldsa.MLDSA65SignatureSize {
		return frame, "E_CHANNEL_SIGNATURE_INVALID"
	}
	payloadHash := sha3.Sum256(frame.Payload)
	canonical := channelCanonical(frame.Channel, seq, ts, base64.RawURLEncoding.EncodeToString(payloadHash[:]))
	if mldsa.Verify(pub, []byte(canonical), sig, nil) != nil {
		return frame, "E_CHANNEL_SIGNATURE_INVALID"
	}
	return frame, ""
}

func channelCanonical(channel string, seq, ts int64, payloadHashB64 string) string {
	return channelCanonicalPrefix + "\n" + channel + "\n" +
		strconv.FormatInt(seq, 10) + "\n" + strconv.FormatInt(ts, 10) + "\n" + payloadHashB64
}

func parseJSONInt64(raw json.RawMessage) (int64, bool) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ---------------------------------------------------------------------------
// REST channel endpoints (share the same hub and verification as WS)
// ---------------------------------------------------------------------------

func init() { registerAPISlice("chat-channel", registerChatChannelOperations) }

func registerChatChannelOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID:      "chat-channel-publish",
		Method:           http.MethodPost,
		Path:             "/api/chat/channel/{publicKey}",
		Summary:          "发布签名频道帧",
		Description:      "chat Bearer。body 为完整签名帧 JSON {v:1,channel,seq,ts,payload,signPubKey,sig}。路径 publicKey 必须等于 frame.channel 且等于 base64url(sha3_256(signPubRaw))（无 padding）；服务端用 payload 原始字节重算 SHA3-256 哈希并以 ML-DSA-65 验签，ts 与服务器时间差超过 5 分钟拒绝。成功投递给该频道的 WS 订阅连接（{type:\"channel.frame\",frame}）与 SSE 订阅连接，返回 {delivered,online}。验签失败 401 E_CHANNEL_SIGNATURE_INVALID；hash/ts/channel 不匹配 400 E_VALIDATION。频道白名单（settings）由频道主签名在 payload 内发布，服务端不存不强制。",
		Tags:             []string{"chat", "channel"},
		Middlewares:      noStore,
		DefaultStatus:    http.StatusOK,
		MaxBodyBytes:     channelMaxFrameBytes + 4096,
		SkipValidateBody: true,
		Errors:           []int{400, 401, 403, 413, 500, 503},
	}, a.chatChannelPublish)
}

// chatChannelPublishFrame documents the signed channel frame request body.
type chatChannelPublishFrame struct {
	V          int             `json:"v" doc:"协议版本，固定 1"`
	Channel    string          `json:"channel" doc:"base64url(sha3_256(signPubRaw))，须等于路径 publicKey"`
	Seq        json.RawMessage `json:"seq" doc:"unixms 或单调数"`
	Ts         json.RawMessage `json:"ts" doc:"unixms；与服务器时间差 > 5min 拒绝"`
	Payload    json.RawMessage `json:"payload" doc:"任意 JSON（原始字节参与哈希）"`
	SignPubKey string          `json:"signPubKey" doc:"ML-DSA-65 公钥 base64url（无 padding）"`
	Sig        string          `json:"sig" doc:"ML-DSA-65 签名 base64url（无 padding）"`
}

type chatChannelPublishInput struct {
	PublicKey string `path:"publicKey" doc:"频道公钥指纹：base64url(sha3_256(signPubRaw))"`
	// Body documents the frame contract; RawBody carries the exact bytes so
	// payload serialization reaches hash+signature verification untouched.
	Body    chatChannelPublishFrame `json:"body"`
	RawBody []byte                  `hidden:"true"`
}

type chatChannelPublishOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         struct {
		Delivered bool `json:"delivered"`
		Online    bool `json:"online"`
	}
}

func (a *api) chatChannelPublish(ctx context.Context, in *chatChannelPublishInput) (*chatChannelPublishOutput, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	publicKey := strings.TrimSpace(in.PublicKey)
	if !channelKeyPattern.MatchString(publicKey) {
		return nil, pointsValidationError("publicKey 非法", "path.publicKey")
	}
	if len(in.RawBody) > channelMaxFrameBytes {
		return nil, apierr.New(http.StatusRequestEntityTooLarge, apierr.CodeValidation, "频道帧超过大小上限")
	}
	frame, code := validateChannelFrame(in.RawBody, time.Now(), publicKey)
	switch code {
	case "":
	case "E_CHANNEL_SIGNATURE_INVALID":
		return nil, apierr.New(http.StatusUnauthorized, apierr.CodeChannelSignatureInvalid,
			"频道签名校验失败").WithHint("签名必须覆盖 fde2e-channel-v1 规范串")
	default:
		return nil, pointsValidationError("频道帧校验失败（channel/ts/格式）", "body")
	}
	online, delivered := a.commHub.publishChannel(frame.Channel, []byte(strings.TrimSpace(string(in.RawBody))))
	out := &chatChannelPublishOutput{CacheControl: "no-store"}
	out.Body.Delivered = delivered
	out.Body.Online = online
	return out, nil
}

// ---------------------------------------------------------------------------
// SSE channel subscription
// ---------------------------------------------------------------------------

func init() { registerAPISlice("chat-channel-sse", registerChatChannelSSEOperations) }

func registerChatChannelSSEOperations(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "chat-channel-subscribe",
		Method:      http.MethodGet,
		Path:        "/api/chat/channel/{publicKey}/subscribe",
		Summary:     "订阅频道帧（SSE）",
		Description: "chat Bearer SSE：Content-Type text/event-stream，事件 `event: channel-frame`，data 为 {\"frame\":<原帧>}，无 id:、无补发、断线即失；只推送 frame.channel 匹配 publicKey 的帧；每 15s `: keep-alive` 心跳；连接计入内存预算。",
		Tags:        []string{"chat", "channel"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 429, 500, 503},
		Responses: map[string]*huma.Response{
			"200": {
				Description: "SSE 频道帧流（event: channel-frame）",
				Content: map[string]*huma.MediaType{
					"text/event-stream": {Schema: &huma.Schema{Type: huma.TypeString}},
				},
			},
		},
	}, a.chatChannelSSESubscribe)
}

type chatChannelSubscribeInput struct {
	PublicKey string `path:"publicKey" doc:"频道公钥指纹：base64url(sha3_256(signPubRaw))"`
}

func (a *api) chatChannelSSESubscribe(ctx context.Context, in *chatChannelSubscribeInput) (*huma.StreamResponse, error) {
	if _, apiErr := a.chatRequireSession(ctx); apiErr != nil {
		return nil, apiErr
	}
	publicKey := strings.TrimSpace(in.PublicKey)
	if !channelKeyPattern.MatchString(publicKey) {
		return nil, pointsValidationError("publicKey 非法", "path.publicKey")
	}
	sub := newSSESubscriber()
	a.commHub.subscribeChannel(publicKey, sub)
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		defer a.commHub.removeSubscriber(sub)
		hctx.SetHeader("Content-Type", "text/event-stream; charset=utf-8")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		writer := hctx.BodyWriter()
		if _, err := io.WriteString(writer, ": connected\n\n"); err != nil {
			return
		}
		flushWriter(writer)
		heartbeat := time.NewTicker(commChannelHeartbeatPeriod)
		defer heartbeat.Stop()
		for {
			select {
			case <-hctx.Context().Done():
				return
			case <-sub.closed:
				return
			case payload := <-sub.sse:
				sub.sseQueued.Add(-int64(len(payload)))
				// Only frames whose channel matches publicKey are delivered
				// (subscription is keyed by channel, and we double-check here).
				if !sseFrameMatchesChannel(payload, publicKey) {
					continue
				}
				if _, err := io.WriteString(writer, "event: "+channelFrameEventName+"\ndata: "); err != nil {
					return
				}
				if _, err := writer.Write(payload); err != nil {
					return
				}
				if _, err := io.WriteString(writer, "\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			case <-heartbeat.C:
				if _, err := io.WriteString(writer, ": keep-alive\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			}
		}
	}}, nil
}

const channelFrameEventName = "channel-frame"

func sseFrameMatchesChannel(payload []byte, publicKey string) bool {
	var envelope struct {
		Frame struct {
			Channel string `json:"channel"`
		} `json:"frame"`
	}
	if json.Unmarshal(payload, &envelope) != nil {
		return false
	}
	return envelope.Frame.Channel == publicKey
}
