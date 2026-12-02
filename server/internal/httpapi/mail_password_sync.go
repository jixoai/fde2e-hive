package httpapi

import (
	"context"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// syncMailboxPasswordNow performs the propagation synchronously for
// credential-rotation paths where returning before the old mailbox password is
// revoked would leave a credential valid. It still never persists plaintext.
func (a *api) syncMailboxPasswordNow(ctx context.Context, accountID, actorName, password string) bool {
	if a.mail == nil || !a.mail.Enabled() {
		return false
	}
	meta := requestMetaFrom(ctx)
	syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	return a.mail.SyncPasswordFromHive(syncCtx, accountID, password, mail.Actor{
		AccountID: &accountID,
		Name:      actorName,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
	})
}

// syncMailboxPassword propagates a just-verified Hive password to the
// account's active mailbox when it follows Hive. It runs detached from the
// request context so a client disconnect cannot cancel the sync, and it never
// blocks login/password-change success: failures are logged/audited by the mail
// service and retried on the next successful Hive password login.
func (a *api) syncMailboxPassword(ctx context.Context, accountID, actorName, password string) {
	if a.mail == nil || !a.mail.Enabled() {
		return
	}
	meta := requestMetaFrom(ctx)
	go func() {
		syncCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		a.mail.SyncPasswordFromHive(syncCtx, accountID, password, mail.Actor{
			AccountID: &accountID,
			Name:      actorName,
			IP:        meta.IP,
			UserAgent: meta.UserAgent,
		})
	}()
}
