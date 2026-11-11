// Auth settings (GET/PUT /api/admin/settings/auth): registration policy and
// the initial-password TTL. Reads apply the baseline defaults; writes validate
// the same ranges the Node console enforces and audit the change in the same
// transaction.
package httpapi

import (
	"context"
	"net/http"

	"github.com/danielgtaylor/huma/v2"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

const (
	settingRegistrationMode   = "auth.registration_mode"
	settingInitialPasswordTTL = "auth.initial_password_ttl_hours"

	initialPasswordTTLMinHours = 1
	initialPasswordTTLMaxHours = 720 // 24*30, same cap as Node
	registrationModeOpen       = "open"
	registrationModeInvite     = "invite"
	registrationModeClosed     = "closed"
)

var registrationModes = map[string]bool{
	registrationModeOpen:   true,
	registrationModeInvite: true,
	registrationModeClosed: true,
}

type authSettingsDTO struct {
	RegistrationMode        string `json:"registrationMode" enum:"open,invite,closed" doc:"注册策略原始值"`
	InitialPasswordTtlHours int    `json:"initialPasswordTtlHours" doc:"初始密码有效小时数（1-720）"`
}

type authSettingsGetOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         authSettingsDTO
}

type authSettingsPutInput struct {
	Body struct {
		RegistrationMode        *string `json:"registrationMode,omitempty" doc:"注册策略（open|invite|closed）"`
		InitialPasswordTtlHours *int    `json:"initialPasswordTtlHours,omitempty" doc:"初始密码有效小时数（1-720）"`
	}
}

type authSettingsPutOutput struct {
	CacheControl string `header:"Cache-Control"`
	Body         authSettingsDTO
}

func registerSecuritySettings(humaAPI huma.API, a *api) {
	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-admin-settings-auth-get",
		Method:      http.MethodGet,
		Path:        "/api/admin/settings/auth",
		Summary:     "读取认证设置（管理员）",
		Description: "返回注册策略与初始密码有效期；缺失的行按基线默认值（open / 72 小时）返回。",
		Tags:        []string{"security", "admin"},
		Middlewares: noStore,
		Errors:      []int{401, 403, 500, 503},
	}, a.getAuthSettings)

	huma.Register(humaAPI, huma.Operation{
		OperationID: "security-admin-settings-auth-put",
		Method:      http.MethodPut,
		Path:        "/api/admin/settings/auth",
		Summary:     "更新认证设置（管理员）",
		Description: "至少提供一项设置；registrationMode ∈ open|invite|closed，initialPasswordTtlHours ∈ 1..720。写入与审计同事务。",
		Tags:        []string{"security", "admin"},
		Middlewares: noStore,
		Errors:      []int{400, 401, 403, 500, 503},
	}, a.putAuthSettings)
}

func (a *api) getAuthSettings(ctx context.Context, _ *struct{}) (*authSettingsGetOutput, error) {
	if _, err := requireAdminConsole(ctx); err != nil {
		return nil, err
	}
	row, err := a.queries.GetAuthSettings(ctx)
	if err != nil {
		return nil, internalError(a.logger, "read auth settings", err)
	}
	return &authSettingsGetOutput{
		CacheControl: "no-store",
		Body: authSettingsDTO{
			RegistrationMode:        row.RegistrationMode,
			InitialPasswordTtlHours: int(row.InitialPasswordTtlHours),
		},
	}, nil
}

func (a *api) putAuthSettings(ctx context.Context, in *authSettingsPutInput) (*authSettingsPutOutput, error) {
	snap, err := requireAdminConsole(ctx)
	if err != nil {
		return nil, err
	}
	if in.Body.RegistrationMode == nil && in.Body.InitialPasswordTtlHours == nil {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：至少提供一项设置").
			WithDetails(apierr.Detail{Message: "registrationMode 或 initialPasswordTtlHours", Location: "body"})
	}
	if in.Body.RegistrationMode != nil && !registrationModes[*in.Body.RegistrationMode] {
		return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：registrationMode 非法").
			WithDetails(apierr.Detail{Message: "允许值：open / invite / closed", Location: "body.registrationMode"})
	}
	if in.Body.InitialPasswordTtlHours != nil {
		ttl := *in.Body.InitialPasswordTtlHours
		if ttl < initialPasswordTTLMinHours || ttl > initialPasswordTTLMaxHours {
			return nil, apierr.New(http.StatusBadRequest, apierr.CodeValidation, "参数校验失败：initialPasswordTtlHours 须在 1-720 之间").
				WithDetails(apierr.Detail{Message: "初始密码有效期 1-720 小时", Location: "body.initialPasswordTtlHours"})
		}
	}

	meta := requestMetaFrom(ctx)
	operator := snap.Account
	var final sqlcgen.GetAuthSettingsRow

	txErr := db.WithTx(ctx, a.pool, func(ctx context.Context, q *sqlcgen.Queries) error {
		if in.Body.RegistrationMode != nil {
			value, encodeErr := encodeJSONValue(*in.Body.RegistrationMode)
			if encodeErr != nil {
				return encodeErr
			}
			if _, upsertErr := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
				Key:   settingRegistrationMode,
				Value: value,
			}); upsertErr != nil {
				return upsertErr
			}
		}
		if in.Body.InitialPasswordTtlHours != nil {
			value, encodeErr := encodeJSONValue(*in.Body.InitialPasswordTtlHours)
			if encodeErr != nil {
				return encodeErr
			}
			if _, upsertErr := q.UpsertSetting(ctx, sqlcgen.UpsertSettingParams{
				Key:   settingInitialPasswordTTL,
				Value: value,
			}); upsertErr != nil {
				return upsertErr
			}
		}
		read, readErr := q.GetAuthSettings(ctx)
		if readErr != nil {
			return readErr
		}
		final = read

		auditMeta := map[string]any{
			"registrationMode":        nil,
			"initialPasswordTtlHours": nil,
		}
		if in.Body.RegistrationMode != nil {
			auditMeta["registrationMode"] = *in.Body.RegistrationMode
		}
		if in.Body.InitialPasswordTtlHours != nil {
			auditMeta["initialPasswordTtlHours"] = *in.Body.InitialPasswordTtlHours
		}
		return audit.Insert(ctx, q, audit.Event{
			AccountID: &snap.AccountID,
			ActorName: operator.Username,
			EventType: "settings.update",
			Summary:   audit.Summary("settings.update", ""),
			Severity:  audit.SeverityInfo,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
			Meta:      auditMeta,
		})
	})
	if txErr != nil {
		return nil, internalError(a.logger, "update auth settings", txErr)
	}

	return &authSettingsPutOutput{
		CacheControl: "no-store",
		Body: authSettingsDTO{
			RegistrationMode:        final.RegistrationMode,
			InitialPasswordTtlHours: int(final.InitialPasswordTtlHours),
		},
	}, nil
}
