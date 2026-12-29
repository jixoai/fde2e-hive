package aliyunrpc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// CallerIdentity is the STS GetCallerIdentity result (no RegionId needed).
type CallerIdentity struct {
	AccountID    string
	UserID       string
	ARN          string
	IdentityType string
	PrincipalID  string
	RequestID    string
}

type callerIdentityResponse struct {
	AccountID    string `json:"AccountId"`
	UserID       string `json:"UserId"`
	ARN          string `json:"Arn"`
	IdentityType string `json:"IdentityType"`
	PrincipalID  string `json:"PrincipalId"`
	RequestID    string `json:"RequestId"`
	Code         string `json:"Code"`
}

// GetCallerIdentity validates credentials with the general Aliyun STS probe.
// Success requires HTTP 200, empty or OK Code, and a non-empty AccountId.
// STS responses usually omit Code; errors use fixed text and never echo the
// upstream Message.
func GetCallerIdentity(ctx context.Context, cfg Config) (CallerIdentity, error) {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		cfg.Endpoint = STSDefaultEndpoint
	}
	cfg.RegionID = ""
	env, err := Call(ctx, "GetCallerIdentity", STSActionVersion, nil, cfg)
	if err != nil {
		var ae *Error
		if errors.As(err, &ae) {
			ae.Message = ErrorText(ae.Code)
			return CallerIdentity{}, ae
		}
		return CallerIdentity{}, &Error{Code: "invalid_response", Message: ErrorText("invalid_response")}
	}
	var parsed callerIdentityResponse
	if decodeErr := json.Unmarshal(env.Raw, &parsed); decodeErr != nil {
		return CallerIdentity{}, &Error{Code: "invalid_response", Message: ErrorText("invalid_response"), HTTPStatus: http.StatusOK}
	}
	if code := strings.TrimSpace(parsed.Code); code != "" && code != "OK" {
		return CallerIdentity{}, &Error{Code: code, Message: ErrorText(code), HTTPStatus: http.StatusOK}
	}
	if strings.TrimSpace(parsed.AccountID) == "" {
		return CallerIdentity{}, &Error{Code: "invalid_response", Message: ErrorText("invalid_response"), HTTPStatus: http.StatusOK}
	}
	requestID := parsed.RequestID
	if requestID == "" {
		requestID = env.RequestID
	}
	return CallerIdentity{
		AccountID:    parsed.AccountID,
		UserID:       parsed.UserID,
		ARN:          parsed.ARN,
		IdentityType: parsed.IdentityType,
		PrincipalID:  parsed.PrincipalID,
		RequestID:    requestID,
	}, nil
}
