package testfixture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// Cleanup removes every trace of a fixture run, idempotently and safely under
// concurrency:
//
//  1. Claim the run: a session advisory lock keyed on the run id serialises
//     cleaners across processes. Already-cleaned runs return success; while
//     another cleaner holds the lock the caller waits (bounded) and then
//     reports the finished result or a retryable conflict. The row then moves
//     active|failed|cleaning -> cleaning.
//  2. Phase A (mail engine safety): EVERY mailbox owned by a run account is
//     considered, including ones created behind the fixture's back (e.g. the
//     background auto-provision scan on a run account without a mailbox) and
//     already-soft-deleted ones whose delete job has not reached 'done' yet.
//     Live mailboxes are soft-deleted, their aliases deleted and a
//     mail_jobs 'delete' job enqueued. The mail engine is then driven through
//     the TARGETED mail.Service.ProcessMailboxJobs for exactly these mailbox
//     ids — never the global ReconcileOnce — so unrelated accounts and run
//     accounts without a mailbox are never auto-provisioned. A mailbox that
//     ever had a provider_account_id (or while the mail service is configured)
//     MUST NOT be deleted, nor may its account, before the engine destruction
//     is confirmed: returning early with a retryable error prevents orphan
//     Stalwart engine accounts. When no mail service is configured and a
//     mailbox has no provider id, no engine account can exist, so its address
//     rows and mailbox row are removed directly and cleanup never hangs.
//  3. Pre-delete re-check: right before deleting accounts, the cleanup
//     re-reads every mailbox of the run accounts under the same transaction
//     and refuses (retryable) if any live mailbox or unconfirmed engine
//     deletion remains. This closes the race where a mailbox appeared after
//     the initial snapshot (e.g. background auto-provision).
//  4. Phase B: delete the run accounts (cascades credentials/tokens/grants/
//     attributes/sessions/chat sessions/attachments/account_emails). FK
//     RESTRICT references (orgs.owner_account_id / pay apps) are outside the
//     fixture contract: they surface as a TERMINAL failure (run stays 'failed'
//     with meta.terminal=true; the janitor never retries it automatically,
//     only an explicit DELETE after the reference is cleared does).
//  5. Remove fixture-generated audit noise: rows whose account_id is a run
//     account OR whose target_id is a run account, ANY mailbox owned by a run
//     account (including soft-deleted history rows), a run token or a run
//     attachment. Then write ONE summary audit fact test_fixture.run.cleanup.
//     Finally mark the run 'cleaned' (cleaned_at set, row kept for history).
//
// Failure classification: retryable failures (mail not drained / mail service
// disabled / timeout / pre-delete recheck) leave the run in state 'failed'
// with meta.retryable=true so the TTL janitor and explicit DELETE can retry;
// terminal failures leave meta.terminal=true and are not auto-retried. Every
// run writes at most ONE test_fixture.run.cleanup.fail audit fact (never one
// per tick).
func Cleanup(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, runID string, opts Options) (*CleanupResult, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	runID = strings.TrimSpace(runID)
	if !uuidLike(runID) {
		return nil, runNotFound()
	}

	// Acquire the run's advisory lock (wait bounded so a concurrent caller can
	// report the finished result instead of failing).
	conn, lockErr := pool.Acquire(ctx)
	if lockErr != nil {
		return nil, databaseError(lockErr)
	}
	locked := false
	defer func() {
		if locked {
			unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer cancel()
			_, _ = conn.Exec(unlockCtx, `SELECT pg_advisory_unlock($1)`, advisoryKey(runID))
		}
		conn.Release()
	}()
	deadline := time.Now().Add(opts.cleanupWait())
	for {
		var got bool
		if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, advisoryKey(runID)).Scan(&got); err != nil {
			return nil, databaseError(err)
		}
		if got {
			locked = true
			break
		}
		if time.Now().After(deadline) {
			// Not cleaned by the other caller within the bound: report what we
			// can observe (cleaned => idempotent success, otherwise retryable).
			state, _, _, loadErr := loadRunState(ctx, pool, runID)
			if loadErr != nil {
				if errors.Is(loadErr, pgx.ErrNoRows) {
					return nil, runNotFound()
				}
				return nil, databaseError(loadErr)
			}
			if state == StateCleaned {
				return alreadyCleaned(runID), nil
			}
			// Do not overwrite the in-flight run's state: just report retryable.
			return nil, cleanupRetryable("另一清理任务正在进行，请稍后重试")
		}
		if sleepErr := sleepCtx(ctx, 150*time.Millisecond); sleepErr != nil {
			return nil, databaseError(sleepErr)
		}
	}

	// Load the run row under the lock.
	var state, runErr string
	var metaRaw json.RawMessage
	if err := conn.QueryRow(ctx, `SELECT state, error, meta FROM test_fixture_runs WHERE id = $1::uuid FOR UPDATE`, runID).
		Scan(&state, &runErr, &metaRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, runNotFound()
		}
		return nil, databaseError(err)
	}
	switch state {
	case StateCleaned:
		return alreadyCleaned(runID), nil
	case StateActive, StateFailed, StateCleaning:
		// active = fresh; failed = previous attempt failed (retryable or an
		// explicit operator retry of a terminal failure); cleaning = a previous
		// cleaner returned retryable (engine not drained) or crashed. We hold
		// the lock, so nobody else is actively cleaning it right now: resume.
	default:
		return nil, apierr.New(http.StatusConflict, apierr.CodeConflict, "夹具运行状态不支持清理")
	}

	now := opts.now()
	// Mark the claim and record cleaningSince (a retry keeps the original
	// cleaningSince; it is only used for stale-claim recovery by the janitor).
	meta := parseRunMeta(metaRaw)
	if meta.CleaningSince == nil {
		t := now.UTC()
		meta.CleaningSince = &t
	}
	meta.Attempts++
	attemptAt := now.UTC()
	meta.LastAttemptAt = &attemptAt
	updatedMeta, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具元数据失败")
	}
	if _, execErr := conn.Exec(ctx, `
		UPDATE test_fixture_runs SET state = 'cleaning', error = '', meta = $2::jsonb WHERE id = $1::uuid`,
		runID, string(updatedMeta)); execErr != nil {
		return nil, databaseError(execErr)
	}

	result, cleanupErr := runCleanupClaimed(ctx, pool, mailSvc, actor, runID, now, opts)
	if cleanupErr != nil {
		markCleanupFailed(ctx, pool, actor, runID, cleanupErr, now)
		return nil, cleanupErr
	}
	return result, nil
}

func alreadyCleaned(runID string) *CleanupResult {
	return &CleanupResult{RunID: runID, State: StateCleaned}
}

func advisoryKey(runID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("testfixture:run:" + runID))
	return int64(h.Sum64())
}

// runMailbox is one mailbox row owned by a run account (any status).
type runMailbox struct {
	id       string
	address  string
	provider *string
	status   string
}

// loadRunAccounts returns the account ids mapped to the run.
func loadRunAccounts(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, runID string) ([]string, error) {
	rows, err := db.Query(ctx, `SELECT account_id::text FROM test_fixture_accounts WHERE run_id = $1::uuid ORDER BY account_key`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make([]string, 0, 8)
	for rows.Next() {
		var id string
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, scanErr
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// loadRunMailboxes returns EVERY mailbox owned by the run accounts (live and
// soft-deleted history), ordered by creation.
func loadRunMailboxes(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, accountIDs []string) ([]runMailbox, error) {
	if len(accountIDs) == 0 {
		return nil, nil
	}
	rows, err := db.Query(ctx, `
		SELECT id::text, address, provider_account_id, status
		FROM mailboxes
		WHERE owner_account_id = ANY($1::uuid[])
		ORDER BY created_at`, accountIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]runMailbox, 0, 4)
	for rows.Next() {
		var m runMailbox
		if scanErr := rows.Scan(&m.id, &m.address, &m.provider, &m.status); scanErr != nil {
			return nil, scanErr
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// deleteJobDone reports whether a mailbox has a completed delete job.
func deleteJobDone(ctx context.Context, db interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, mailboxID string) (bool, error) {
	rows, err := db.Query(ctx, `SELECT 1 FROM mail_jobs WHERE mailbox_id = $1::uuid AND action = 'delete' AND status = 'done' LIMIT 1`, mailboxID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	return rows.Next(), rows.Err()
}

// runCleanupClaimed performs the two-phase cleanup for a claimed run.
func runCleanupClaimed(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, runID string, now time.Time, opts Options) (*CleanupResult, *apierr.Error) {
	mailEnabled := mailSvc != nil && mailSvc.Enabled()

	accountIDs, err := loadRunAccounts(ctx, pool, runID)
	if err != nil {
		return nil, databaseError(err)
	}
	mailboxes, err := loadRunMailboxes(ctx, pool, accountIDs)
	if err != nil {
		return nil, databaseError(err)
	}

	// Phase A: classify every run mailbox.
	//   - live rows (status <> 'deleted'): soft-delete + aliases + enqueue delete.
	//   - deleted rows whose delete job is not 'done' (previous retryable run):
	//     keep driving the engine deletion.
	//   - deleted rows with delete job done: settled.
	needsEngineDelete := make([]string, 0, len(mailboxes))
	mailboxesDeleted := 0
	liveBoxes := make([]runMailbox, 0, len(mailboxes))
	unsettled := make([]runMailbox, 0, len(mailboxes))
	for _, box := range mailboxes {
		if box.status != "deleted" {
			liveBoxes = append(liveBoxes, box)
			continue
		}
		done, doneErr := deleteJobDone(ctx, pool, box.id)
		if doneErr != nil {
			return nil, databaseError(doneErr)
		}
		if !done {
			unsettled = append(unsettled, box)
		}
	}
	if len(liveBoxes) > 0 {
		tx, beginErr := pool.Begin(ctx)
		if beginErr != nil {
			return nil, databaseError(beginErr)
		}
		defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
		for _, box := range liveBoxes {
			if _, execErr := tx.Exec(ctx, `
				UPDATE mailboxes SET status='deleted', suspended_by_ban=false, updated_at=now()
				WHERE id=$1::uuid`, box.id); execErr != nil {
				return nil, databaseError(execErr)
			}
			if _, execErr := tx.Exec(ctx, `
				UPDATE mail_aliases SET status='deleted', updated_at=now()
				WHERE mailbox_id=$1::uuid AND status='active'`, box.id); execErr != nil {
				return nil, databaseError(execErr)
			}
			// Enqueue the delete job unconditionally: the reconciler treats a
			// missing provider id as "look up by local part" and is idempotent.
			if _, execErr := tx.Exec(ctx, `
				INSERT INTO mail_jobs (action, mailbox_id) VALUES ('delete', $1::uuid)
				ON CONFLICT DO NOTHING`, box.id); execErr != nil {
				return nil, databaseError(execErr)
			}
		}
		if commitErr := tx.Commit(ctx); commitErr != nil {
			return nil, databaseError(commitErr)
		}
	}
	for _, box := range liveBoxes {
		mailboxesDeleted++
		if mailEnabled || box.provider != nil {
			needsEngineDelete = append(needsEngineDelete, box.id)
		} else {
			// No mail service and no engine account: a delete job would never
			// run in this process, so release the address and remove the row now.
			if apiErr := releaseNoEngineMailbox(ctx, pool, box.id); apiErr != nil {
				return nil, apiErr
			}
		}
	}
	for _, box := range unsettled {
		mailboxesDeleted++
		if mailEnabled || box.provider != nil {
			needsEngineDelete = append(needsEngineDelete, box.id)
		} else {
			if apiErr := releaseNoEngineMailbox(ctx, pool, box.id); apiErr != nil {
				return nil, apiErr
			}
		}
	}

	// Phase A.2: drive the targeted mail outbox until engine deletions are
	// confirmed. NEVER the global ReconcileOnce.
	if len(needsEngineDelete) > 0 {
		if mailSvc == nil || !mailSvc.Enabled() {
			// Provider-backed mailbox without a mail service: never delete the
			// account while the engine account may still be alive.
			return nil, cleanupRetryable(fmt.Sprintf(
				"本 run 有 %d 个带邮件引擎账号的邮箱，但当前邮件服务未启用；为避免孤儿引擎账号暂不删除账号，请启用邮件服务后重试", len(needsEngineDelete)))
		}
		if apiErr := waitMailDeletesDrained(ctx, pool, mailSvc, needsEngineDelete, opts); apiErr != nil {
			return nil, apiErr
		}
	}

	// Phase B: pre-delete re-check + delete accounts + audit cleanup + mark
	// cleaned, all in one transaction.
	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		return nil, databaseError(beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	q := sqlcgen.New(tx)

	// Re-read every mailbox under the run accounts right before deleting the
	// accounts. If anything is still live or has an unconfirmed engine deletion
	// (e.g. a background auto-provision created a mailbox after the snapshot),
	// re-enqueue and return retryable instead of cascading the delete into an
	// orphan engine account.
	if len(accountIDs) > 0 {
		boxRows, boxErr := tx.Query(ctx, `
			SELECT m.id::text, m.status, m.provider_account_id,
			       EXISTS (SELECT 1 FROM mail_jobs j WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'done') AS delete_done
			FROM mailboxes m
			WHERE m.owner_account_id = ANY($1::uuid[])
			ORDER BY m.created_at`, accountIDs)
		if boxErr != nil {
			return nil, databaseError(boxErr)
		}
		unresolved := make([]string, 0)
		for boxRows.Next() {
			var id, status string
			var provider *string
			var deleteDone bool
			if scanErr := boxRows.Scan(&id, &status, &provider, &deleteDone); scanErr != nil {
				boxRows.Close()
				return nil, databaseError(scanErr)
			}
			if status != "deleted" {
				unresolved = append(unresolved, id)
				continue
			}
			if (provider != nil || mailEnabled) && !deleteDone {
				unresolved = append(unresolved, id)
			}
		}
		boxRows.Close()
		if rowsErr := boxRows.Err(); rowsErr != nil {
			return nil, databaseError(rowsErr)
		}
		if len(unresolved) > 0 {
			// Roll back (nothing changed yet on the account side): re-enqueue
			// delete jobs so a retry drives them, then answer retryable.
			_ = tx.Rollback(ctx)
			for _, id := range unresolved {
				_, _ = pool.Exec(ctx, `
					UPDATE mailboxes SET status='deleted', suspended_by_ban=false, updated_at=now()
					WHERE id=$1::uuid AND status <> 'deleted'`, id)
				_, _ = pool.Exec(ctx, `
					INSERT INTO mail_jobs (action, mailbox_id) VALUES ('delete', $1::uuid)
					ON CONFLICT DO NOTHING`, id)
			}
			return nil, cleanupRetryable(fmt.Sprintf(
				"删除前复检发现仍有 %d 个邮箱未完成删除确认（可能由后台自动开通新建）；已重新入队，请稍后重试清理", len(unresolved)))
		}
	}

	accountsDeleted := 0
	auditRowsRemoved := 0
	if len(accountIDs) > 0 {
		// Collect every target id tied to the run: accounts, ALL their mailboxes
		// (including soft-deleted history rows), tokens and attachments.
		targetIDs := make([]string, 0, len(accountIDs)+len(mailboxes)+16)
		targetIDs = append(targetIDs, accountIDs...)
		for _, box := range mailboxes {
			targetIDs = append(targetIDs, box.id)
		}
		tokRows, tokErr := tx.Query(ctx, `SELECT id::text FROM api_tokens WHERE account_id = ANY($1::uuid[])`, accountIDs)
		if tokErr != nil {
			return nil, databaseError(tokErr)
		}
		for tokRows.Next() {
			var id string
			if scanErr := tokRows.Scan(&id); scanErr != nil {
				tokRows.Close()
				return nil, databaseError(scanErr)
			}
			targetIDs = append(targetIDs, id)
		}
		tokRows.Close()
		if rowsErr := tokRows.Err(); rowsErr != nil {
			return nil, databaseError(rowsErr)
		}
		attRows, attErr := tx.Query(ctx, `
			SELECT id::text FROM agent_attachments
			WHERE agent_account_id = ANY($1::uuid[]) OR mentor_account_id = ANY($1::uuid[])`, accountIDs)
		if attErr != nil {
			return nil, databaseError(attErr)
		}
		for attRows.Next() {
			var id string
			if scanErr := attRows.Scan(&id); scanErr != nil {
				attRows.Close()
				return nil, databaseError(scanErr)
			}
			targetIDs = append(targetIDs, id)
		}
		attRows.Close()
		if rowsErr := attRows.Err(); rowsErr != nil {
			return nil, databaseError(rowsErr)
		}

		delAudit, execErr := tx.Exec(ctx, `
			DELETE FROM audit_events
			WHERE account_id = ANY($1::uuid[])
			   OR target_id = ANY($2::text[])`, accountIDs, targetIDs)
		if execErr != nil {
			return nil, databaseError(execErr)
		}
		auditRowsRemoved = int(delAudit.RowsAffected())

		delAccounts, execErr := tx.Exec(ctx, `DELETE FROM accounts WHERE id = ANY($1::uuid[])`, accountIDs)
		if execErr != nil {
			if isRestrictViolation(execErr) {
				return nil, apierr.New(http.StatusConflict, apierr.CodeConflict,
					"夹具账号仍被外部数据引用（如 orgs/pay），无法删除").
					WithHint("夹具不创建 orgs/pay；请先解除引用后重试清理").
					WithDetails(apierr.Detail{Message: truncateRunes(execErr.Error(), 300)}).
					WithDetailsObject(map[string]any{"terminal": true})
			}
			return nil, databaseError(execErr)
		}
		accountsDeleted = int(delAccounts.RowsAffected())
	}

	// One summary cleanup audit (no secrets).
	targetRun := runID
	if auditErr := audit.Insert(ctx, q, audit.Event{
		AccountID:  actor.AccountID,
		ActorName:  actorName(actor),
		EventType:  AuditRunCleanup,
		Summary:    audit.Summary(AuditRunCleanup, ""),
		Severity:   audit.SeverityInfo,
		IP:         actor.IP,
		UserAgent:  actor.UserAgent,
		TargetKind: "test_fixture",
		TargetID:   &targetRun,
		Meta: map[string]any{
			"runId":            runID,
			"fixtureRunId":     runID,
			"accountsDeleted":  accountsDeleted,
			"mailboxesDeleted": mailboxesDeleted,
			"auditRowsRemoved": auditRowsRemoved,
			"state":            StateCleaned,
		},
	}); auditErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "写入夹具清理审计失败，已回滚")
	}

	// Mark cleaned; keep the row for history and store final counts in meta.
	meta := parseRunMetaFromTx(ctx, tx, runID)
	meta.CleaningSince = nil
	meta.Retryable = false
	meta.Terminal = false
	meta.Cleanup = &runMetaClean{
		AccountsDeleted:  accountsDeleted,
		MailboxesDeleted: mailboxesDeleted,
		AuditRowsRemoved: auditRowsRemoved,
	}
	finalMeta, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		return nil, apierr.New(http.StatusInternalServerError, apierr.CodeInternal, "序列化夹具元数据失败")
	}
	if _, execErr := tx.Exec(ctx, `
		UPDATE test_fixture_runs SET state='cleaned', cleaned_at=$2, error='', meta=$3::jsonb WHERE id=$1::uuid`,
		runID, now, string(finalMeta)); execErr != nil {
		return nil, databaseError(execErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, databaseError(commitErr)
	}
	return &CleanupResult{
		RunID:            runID,
		State:            StateCleaned,
		AccountsDeleted:  accountsDeleted,
		MailboxesDeleted: mailboxesDeleted,
		AuditRowsRemoved: auditRowsRemoved,
	}, nil
}

// releaseNoEngineMailbox removes a soft-deleted mailbox row that has no engine
// account (no provider id and no mail service configured): releases its
// addresses and row directly so cleanup never waits on a job no reconciler
// will ever run.
func releaseNoEngineMailbox(ctx context.Context, pool *pgxpool.Pool, mailboxID string) *apierr.Error {
	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		return databaseError(beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if _, execErr := tx.Exec(ctx, `
		UPDATE mail_addresses SET status='deleted', updated_at=now()
		WHERE status='active' AND (
		  (owner_kind='mailbox' AND owner_id=$1::uuid)
		  OR (owner_kind='alias' AND owner_id IN (SELECT id FROM mail_aliases WHERE mailbox_id=$1::uuid))
		)`, mailboxID); execErr != nil {
		return databaseError(execErr)
	}
	if _, execErr := tx.Exec(ctx, `DELETE FROM mail_jobs WHERE mailbox_id=$1::uuid`, mailboxID); execErr != nil {
		return databaseError(execErr)
	}
	if _, execErr := tx.Exec(ctx, `DELETE FROM mailboxes WHERE id=$1::uuid`, mailboxID); execErr != nil {
		return databaseError(execErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return databaseError(commitErr)
	}
	return nil
}

// waitMailDeletesDrained drives ONLY this run's mailboxes through the targeted
// mail.Service.ProcessMailboxJobs (never the global ReconcileOnce, which would
// auto-provision unrelated accounts) until every mailbox in ids has its delete
// job 'done'. Failed delete jobs are requeued a bounded number of times so a
// transient engine error self-heals; if the bound expires a retryable error is
// returned and the run is left retryable (accounts are NOT deleted — no orphan
// engine accounts).
func waitMailDeletesDrained(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, ids []string, opts Options) *apierr.Error {
	timeout := opts.reconcileTimeout()
	poll := opts.reconcilePoll()
	deadline := time.Now().Add(timeout)
	for {
		if err := mailSvc.ProcessMailboxJobs(ctx, ids, true); err != nil && !errors.Is(err, mail.ErrDisabled) {
			return databaseError(err)
		}

		var pending, failed int
		if err := pool.QueryRow(ctx, `
			SELECT
			  count(*) FILTER (
			    WHERE m.id IS NOT NULL AND m.status = 'deleted'
			      AND NOT EXISTS (
			        SELECT 1 FROM mail_jobs j
			        WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'done'
			      )
			  ),
			  count(*) FILTER (
			    WHERE EXISTS (
			      SELECT 1 FROM mail_jobs j
			      WHERE j.mailbox_id = m.id AND j.action = 'delete' AND j.status = 'failed'
			    )
			  )
			FROM (SELECT unnest($1::uuid[]) AS id) req
			LEFT JOIN mailboxes m ON m.id = req.id`, ids).Scan(&pending, &failed); err != nil {
			return databaseError(err)
		}
		if pending == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			reason := fmt.Sprintf("等待邮件引擎销毁账号超时（仍有 %d 个邮箱的 delete 作业未完成）", pending)
			if failed > 0 {
				reason = fmt.Sprintf("邮件引擎删除作业失败（%d 个），未确认销毁前不删除账号", failed)
			}
			return cleanupRetryable(reason + "；run 进入 failed（可重试），请稍后重试清理")
		}
		if sleepErr := sleepCtx(ctx, poll); sleepErr != nil {
			return databaseError(sleepErr)
		}
	}
}

func cleanupRetryable(message string) *apierr.Error {
	if strings.TrimSpace(message) == "" {
		message = "清理尚未完成，请稍后重试"
	}
	return apierr.New(http.StatusConflict, apierr.CodeConflict, message).
		WithHint("run 进入 failed（可重试），未确认邮件引擎账号销毁前不会删除账号；稍后重试或等待 janitor 自动重试").
		WithDetailsObject(map[string]any{"retryable": true})
}

// markCleanupFailed records a cleanup failure on the run:
//   - retryable failures (mail not drained / mail service disabled / pre-delete
//     recheck) => state 'failed' + meta.retryable=true, retried by the TTL
//     janitor and explicit DELETE;
//   - other failures (e.g. FK RESTRICT) => state 'failed' + meta.terminal=true,
//     never auto-retried (only an explicit DELETE after the operator clears the
//     reference).
//
// At most ONE test_fixture.run.cleanup.fail audit fact is written per run
// (repeated janitor ticks never add more).
func markCleanupFailed(ctx context.Context, pool *pgxpool.Pool, actor Actor, runID string, failure *apierr.Error, now time.Time) {
	msg := truncateRunes(failure.Message, 500)
	retryable := false
	terminal := false
	if details, ok := failure.Details.(map[string]any); ok {
		if flag, ok := details["retryable"].(bool); ok {
			retryable = flag
		}
		if flag, ok := details["terminal"].(bool); ok {
			terminal = flag
		}
	}
	if !retryable && !terminal {
		terminal = true
	}
	if retryable {
		terminal = false
	}

	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: begin tx failed", "run_id", runID, "error", beginErr)
		return
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var metaRaw json.RawMessage
	if err := tx.QueryRow(ctx, `SELECT meta FROM test_fixture_runs WHERE id = $1::uuid FOR UPDATE`, runID).Scan(&metaRaw); err != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: load run meta failed", "run_id", runID, "error", err)
		return
	}
	meta := parseRunMeta(metaRaw)
	meta.Retryable = retryable
	meta.Terminal = terminal
	meta.LastAttemptAt = &now
	updatedMeta, marshalErr := json.Marshal(meta)
	if marshalErr != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: marshal meta failed", "run_id", runID, "error", marshalErr)
		return
	}
	if _, execErr := tx.Exec(ctx, `
		UPDATE test_fixture_runs SET state='failed', error=$2, meta=$3::jsonb WHERE id=$1::uuid`,
		runID, msg, string(updatedMeta)); execErr != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: update run failed", "run_id", runID, "error", execErr)
		return
	}
	// One cleanup.fail audit per run (never per tick). Check inside the tx so
	// concurrent cleaners cannot both write it.
	var audited int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM audit_events
		WHERE event_type = $1 AND target_id = $2`, AuditRunCleanupFail, runID).Scan(&audited); err != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: count fail audits failed", "run_id", runID, "error", err)
		return
	}
	if audited == 0 {
		if auditErr := audit.Insert(ctx, sqlcgen.New(tx), audit.Event{
			AccountID:  actor.AccountID,
			ActorName:  actorName(actor),
			EventType:  AuditRunCleanupFail,
			Summary:    audit.Summary(AuditRunCleanupFail, ""),
			Severity:   audit.SeverityWarning,
			IP:         actor.IP,
			UserAgent:  actor.UserAgent,
			TargetKind: "test_fixture",
			TargetID:   &runID,
			Result:     audit.ResultFailed,
			Meta: map[string]any{
				"runId": runID, "fixtureRunId": runID, "error": truncateRunes(failure.Message, 200),
				"reason": "cleanup_failed",
			},
		}); auditErr != nil {
			slog.Default().Warn("testfixture: mark cleanup failed: insert fail audit failed", "run_id", runID, "error", auditErr)
			_ = tx.Rollback(ctx)
			return
		}
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		slog.Default().Warn("testfixture: mark cleanup failed: commit failed", "run_id", runID, "error", commitErr)
	}
}

// CleanupExpired sweeps auto-cleanup runs that are due for cleanup:
//
//   - state 'active' and expired (expires_at < now);
//   - state 'failed' with meta.retryable=true (a retryable failure such as the
//     mail engine not drained yet) and expired;
//   - state 'cleaning' whose cleaningSince/created_at is older than
//     CleaningStaleAfter (stale claim recovery) and expired.
//
// Terminal failures (meta.terminal=true) are NEVER retried by the janitor: an
// operator must clear the cause and call DELETE explicitly. Real accounts are
// never touched. Candidate selection is an atomic UPDATE ... FOR UPDATE SKIP
// LOCKED claim (marking cleaningSince=now) so two concurrent sweepers cannot
// both pick the same run. Individual failures are collected and left retryable.
func CleanupExpired(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, opts Options) (*ExpiredResult, *apierr.Error) {
	if pool == nil {
		return nil, apierr.New(http.StatusServiceUnavailable, apierr.CodeUnavailable, "数据库未配置")
	}
	now := opts.now()
	limit := opts.sweepLimit()
	staleBefore := now.Add(-opts.cleaningStaleAfter())

	tx, beginErr := pool.Begin(ctx)
	if beginErr != nil {
		return nil, databaseError(beginErr)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	// Atomic claim: only one sweeper can pick each row (FOR UPDATE SKIP LOCKED
	// plus the state change to 'cleaning' with a fresh cleaningSince).
	claimRows, claimErr := tx.Query(ctx, `
		WITH candidates AS (
		  SELECT id
		  FROM test_fixture_runs
		  WHERE auto_cleanup = true
		    AND expires_at IS NOT NULL
		    AND expires_at < $1
		    AND (
		      state = 'active'
		      OR (state = 'failed' AND meta->>'retryable' = 'true')
		      OR (state = 'cleaning' AND COALESCE((meta->>'cleaningSince')::timestamptz, created_at) < $2)
		    )
		  ORDER BY expires_at
		  LIMIT $3
		  FOR UPDATE SKIP LOCKED
		)
		UPDATE test_fixture_runs r
		SET state = 'cleaning',
		    error = '',
		    meta = jsonb_set(COALESCE(r.meta, '{}'::jsonb), '{cleaningSince}', to_jsonb(to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"')))
		FROM candidates c
		WHERE r.id = c.id
		RETURNING r.id::text`, now, staleBefore, limit)
	if claimErr != nil {
		return nil, databaseError(claimErr)
	}
	ids := make([]string, 0, limit)
	for claimRows.Next() {
		var id string
		if scanErr := claimRows.Scan(&id); scanErr != nil {
			claimRows.Close()
			return nil, databaseError(scanErr)
		}
		ids = append(ids, id)
	}
	claimRows.Close()
	if rowsErr := claimRows.Err(); rowsErr != nil {
		return nil, databaseError(rowsErr)
	}
	if commitErr := tx.Commit(ctx); commitErr != nil {
		return nil, databaseError(commitErr)
	}

	result := &ExpiredResult{Scanned: len(ids)}
	for _, id := range ids {
		if _, cleanErr := Cleanup(ctx, pool, mailSvc, SystemActor(), id, opts); cleanErr != nil {
			result.Failed++
			result.Errors = append(result.Errors, id+": "+cleanErr.Message)
			continue
		}
		result.Cleaned++
	}
	return result, nil
}

// StartJanitor runs the TTL janitor loop until ctx is cancelled: every
// interval it calls CleanupExpired and logs the outcome (errors are logged and
// left for retry; a failing run never stops the loop). It is started by
// `hive serve` alongside the mail reconciler only when fixtures are enabled.
func StartJanitor(ctx context.Context, pool *pgxpool.Pool, mailSvc *mail.Service, interval time.Duration, opts Options, logf func(msg string, args ...any)) {
	if pool == nil {
		return
	}
	if interval <= 0 {
		interval = 60 * time.Second
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sweepCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
			result, apiErr := CleanupExpired(sweepCtx, pool, mailSvc, opts)
			cancel()
			if apiErr != nil {
				logf("test fixture janitor sweep failed", "error", apiErr.Message)
				continue
			}
			if result.Cleaned > 0 || result.Failed > 0 {
				logf("test fixture janitor completed", "scanned", result.Scanned, "cleaned", result.Cleaned, "failed", result.Failed)
			}
		}
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func uuidLike(raw string) bool {
	if len(raw) != 36 {
		return false
	}
	for i, r := range raw {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				return false
			}
		}
	}
	return true
}

func parseRunMeta(raw json.RawMessage) runMeta {
	var meta runMeta
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &meta)
	}
	return meta
}

func loadRunState(ctx context.Context, pool *pgxpool.Pool, runID string) (string, *time.Time, json.RawMessage, error) {
	var state string
	var cleanedAt *time.Time
	var meta json.RawMessage
	err := pool.QueryRow(ctx, `SELECT state, cleaned_at, meta FROM test_fixture_runs WHERE id = $1::uuid`, runID).
		Scan(&state, &cleanedAt, &meta)
	return state, cleanedAt, meta, err
}

func parseRunMetaFromTx(ctx context.Context, tx pgx.Tx, runID string) runMeta {
	var raw json.RawMessage
	if err := tx.QueryRow(ctx, `SELECT meta FROM test_fixture_runs WHERE id = $1::uuid`, runID).Scan(&raw); err != nil {
		return runMeta{}
	}
	return parseRunMeta(raw)
}
