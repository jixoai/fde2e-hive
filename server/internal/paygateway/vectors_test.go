package paygateway

import (
	"strconv"
	"testing"
	"time"

	"github.com/jixoai/pay-kit/sign"
	"github.com/jixoai/pay-kit/testkit"
	"github.com/jixoai/pay-kit/webhook"
)

// TestPayKitFrozenVectors pins Hive's gateway-facing protocol implementation
// to the exact vectors embedded in the locked pay-kit version. A kit upgrade
// that changes vectors or canonicalization fails here instead of silently
// shifting behavior.
func TestPayKitFrozenVectors(t *testing.T) {
	bundle, err := testkit.Vectors()
	if err != nil {
		t.Fatalf("testkit.Vectors: %v", err)
	}

	// Native API signature vector: sign.Sign reproduces the frozen signature
	// and canonical target.
	api := bundle.API
	secret, err := testkit.DecodeSecret(api.SecretBase64URL)
	if err != nil {
		t.Fatalf("api secret: %v", err)
	}
	if _, err := testkit.APICanonicalText(api); err != nil {
		t.Fatalf("api canonical: %v", err)
	}
	auth, err := sign.Sign(sign.SignInput{
		Secret:    secret,
		Method:    api.Method,
		Target:    api.Target,
		Body:      []byte(api.BodyUTF8),
		ClientID:  api.ClientID,
		Timestamp: api.Timestamp,
		Nonce:     api.Nonce,
	})
	if err != nil {
		t.Fatalf("sign.Sign vector: %v", err)
	}
	testkit.RequireEqual(t, "api signature", auth.Signature, api.Signature)
	verified, err := sign.Verify(sign.VerifyInput{
		Secret: secret,
		Method: api.Method,
		Target: api.Target,
		Body:   []byte(api.BodyUTF8),
		Authentication: sign.Authentication{
			Version:   auth.Version,
			ClientID:  auth.ClientID,
			Timestamp: auth.Timestamp,
			Nonce:     auth.Nonce,
			Signature: auth.Signature,
		},
	}, sign.WithVerificationTime(time.Unix(1786708800, 0)))
	if err != nil {
		t.Fatalf("sign.Verify vector: %v", err)
	}
	testkit.RequireEqual(t, "api canonical target", verified.CanonicalTarget, api.CanonicalTarget)

	// Outbound webhook vector: webhook.Verify accepts the frozen signature at
	// its own timestamp.
	wh := bundle.Webhook
	if _, err := testkit.WebhookCanonicalText(wh); err != nil {
		t.Fatalf("webhook canonical: %v", err)
	}
	whSecret, err := testkit.DecodeSecret(wh.SecretBase64URL)
	if err != nil {
		t.Fatalf("webhook secret: %v", err)
	}
	headers := webhook.Headers{
		Version:    webhook.ProtocolVersion,
		KeyID:      wh.KeyID,
		Timestamp:  strconv.FormatInt(wh.Timestamp, 10),
		DeliveryID: wh.DeliveryID,
		EventID:    wh.EventID,
		Attempt:    strconv.Itoa(wh.Attempt),
		Signature:  wh.Signature,
	}
	whVerified, err := webhook.Verify(
		webhook.VerifyInput{Secret: whSecret, Headers: headers, Body: []byte(wh.BodyUTF8)},
		webhook.WithVerificationTime(time.UnixMilli(wh.Timestamp)),
	)
	if err != nil {
		t.Fatalf("webhook.Verify vector: %v", err)
	}
	testkit.RequireEqual(t, "webhook event id", whVerified.EventID, wh.EventID)
	testkit.RequireEqual(t, "webhook delivery id", whVerified.DeliveryID, wh.DeliveryID)
}
