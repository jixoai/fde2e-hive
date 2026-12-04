package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/bootstrap"
	"github.com/jixoai/fde2e-hive/server/internal/config"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/logging"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// adminEnv is the administrator identity read from the process environment.
type adminEnv struct {
	Username    string
	Password    string
	DisplayName string
}

// resolveAdminEnv prefers the HIVE_ADMIN_* contract keys and falls back to the
// legacy ADMIN_* names used by bootstrap-admin. Passwords are returned as-is
// (no trimming) and are never logged.
func resolveAdminEnv(lookup func(string) (string, bool)) (adminEnv, error) {
	pick := func(primary, fallback string) string {
		if v, ok := lookup(primary); ok && strings.TrimSpace(v) != "" {
			return v
		}
		if v, ok := lookup(fallback); ok {
			return v
		}
		return ""
	}

	env := adminEnv{
		Username:    strings.TrimSpace(pick("HIVE_ADMIN_USERNAME", "ADMIN_USERNAME")),
		Password:    pick("HIVE_ADMIN_PASSWORD", "ADMIN_PASSWORD"),
		DisplayName: strings.TrimSpace(pick("HIVE_ADMIN_DISPLAY_NAME", "ADMIN_DISPLAY_NAME")),
	}

	var missing []string
	if env.Username == "" {
		missing = append(missing, "HIVE_ADMIN_USERNAME (legacy ADMIN_USERNAME)")
	}
	if env.Password == "" {
		missing = append(missing, "HIVE_ADMIN_PASSWORD (legacy ADMIN_PASSWORD)")
	}
	if len(missing) > 0 {
		return adminEnv{}, fmt.Errorf("missing required environment: %s", strings.Join(missing, ", "))
	}
	return env, nil
}

func newAdminCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "admin",
		Short: "Administrative account operations",
	}
	cmd.AddCommand(newAdminSetPasswordCmd())
	return cmd
}

func newAdminSetPasswordCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set-password",
		Short: "Create, promote or reset the administrator from HIVE_ADMIN_* env (idempotent)",
		Long: "Reads HIVE_ADMIN_USERNAME, HIVE_ADMIN_PASSWORD and optional HIVE_ADMIN_DISPLAY_NAME\n" +
			"(legacy ADMIN_* names are accepted as fallbacks). Creates the account when missing,\n" +
			"promotes an existing non-admin and resets the password when it differs from the\n" +
			"environment value. Credential rotation revokes sessions and personal API tokens and\n" +
			"writes an audit fact. The plaintext password is never printed or logged.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			in, err := resolveAdminEnv(os.LookupEnv)
			if err != nil {
				return err
			}

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			logger := logging.New(cfg.LogLevel, serviceName)

			ctx, cancel := context.WithTimeout(cmd.Context(), 60*time.Second)
			defer cancel()

			pool, err := db.Open(ctx, db.Options{
				URL:             cfg.DatabaseURL,
				MaxConns:        2,
				ConnectTimeout:  cfg.DB.ConnectTimeout,
				ApplicationName: serviceName,
			})
			if err != nil {
				return err
			}
			defer pool.Close()

			result, err := bootstrap.SyncAdmin(ctx, pool, bootstrap.SyncAdminInput{
				Username:    in.Username,
				Password:    in.Password,
				DisplayName: in.DisplayName,
			})
			if err != nil {
				return err
			}

			// A reset must revoke the old mailbox password too when the mailbox
			// follows Hive; otherwise Webmail/IMAP keep accepting the old value.
			if result.PasswordReset && cfg.Mail.Enabled {
				mailCfg := mail.Config{
					Enabled:           true,
					EngineURL:         cfg.Mail.EngineURL,
					AdminUser:         cfg.Mail.AdminUser,
					AdminPassword:     cfg.Mail.AdminPassword,
					Domain:            cfg.Mail.Domain,
					Domains:           cfg.Mail.Domains,
					Hostname:          cfg.Mail.Hostname,
					RelayHost:         cfg.Mail.RelayHost,
					RelayPort:         cfg.Mail.RelayPort,
					RelayUser:         cfg.Mail.RelayUser,
					RelayPassword:     cfg.Mail.RelayPassword,
					RelaySecurity:     cfg.Mail.RelaySecurity,
					AutoProvision:     cfg.Mail.AutoProvision,
					DefaultQuotaBytes: cfg.Mail.DefaultQuotaBytes,
					MaxQuotaBytes:     cfg.Mail.MaxQuotaBytes,
					DailySendLimit:    cfg.Mail.DailySendLimit,
					WebmailURL:        cfg.Mail.WebmailURL,
				}
				mailSvc := mail.New(pool, mailCfg, mail.NewStalwartEngine(mailCfg), logger)
				actorID := result.AccountID
				if !mailSvc.SyncPasswordFromHive(ctx, result.AccountID, in.Password, mail.Actor{
					AccountID: &actorID,
					Name:      "admin set-password",
				}) {
					logger.Warn("admin set-password: mailbox password sync skipped or failed",
						"account_id", result.AccountID)
				}
			}

			switch {
			case result.Created:
				fmt.Printf("[admin] 已创建管理员「%s」（id %s），密码来自环境变量\n",
					result.Username, result.AccountID)
			case result.PasswordReset:
				fmt.Printf("[admin] 已重置管理员「%s」（id %s）密码；吊销会话 %d、API 令牌 %d\n",
					result.Username, result.AccountID, result.SessionsRevoked, result.APITokensRevoked)
			default:
				fmt.Printf("[admin] 幂等跳过：管理员「%s」密码与环境变量一致（id %s）\n",
					result.Username, result.AccountID)
			}
			if result.Promoted {
				fmt.Printf("[admin] 已将已有账号「%s」提升为 admin\n", result.Username)
			}
			if result.Status == "banned" {
				fmt.Fprintf(os.Stderr,
					"[admin] 警告：账号「%s」当前为 banned，凭据已同步但登录会被拒绝；请先解禁\n",
					result.Username)
			}

			logger.Info("admin set-password complete",
				"username", result.Username,
				"account_id", result.AccountID,
				"created", result.Created,
				"promoted", result.Promoted,
				"password_reset", result.PasswordReset,
				"sessions_revoked", result.SessionsRevoked,
				"api_tokens_revoked", result.APITokensRevoked,
				"status", result.Status)
			return nil
		},
	}
}
