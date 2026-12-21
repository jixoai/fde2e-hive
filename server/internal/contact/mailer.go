package contact

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/contact/export"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// Outbox policy: a form notification is retried with a widening backoff until
// it succeeds. A daily-send quota or a transient JMAP failure must not turn a
// stored lead into a permanently lost notification; the worker keeps the job
// pending and tries again after the quota window resets.
const (
	formJobBatch      = 10
	formJobStaleAfter = 10 * time.Minute
)

type formJob struct {
	ID           string
	SubmissionID string
	Attempts     int
}

// claimFormJobs marks up to formJobBatch due form jobs running and returns
// them. A single UPDATE ... RETURNING is atomic, so no explicit transaction is
// needed and a crash cannot leave a claimed-but-unchanged row.
func (s *Service) claimFormJobs(ctx context.Context) ([]formJob, error) {
	rows, err := s.pool.Query(ctx, `
WITH due AS (
  SELECT id FROM contact_mail_jobs
  WHERE status = 'pending' AND kind = 'form' AND next_attempt_at <= now()
  ORDER BY next_attempt_at
  LIMIT $1
  FOR UPDATE SKIP LOCKED
)
UPDATE contact_mail_jobs j
SET status = 'running', updated_at = now()
FROM due
WHERE j.id = due.id
RETURNING j.id::text, j.submission_id::text, j.attempts`, formJobBatch)
	if err != nil {
		return nil, fmt.Errorf("contact: claim form jobs: %w", err)
	}
	defer rows.Close()
	jobs := make([]formJob, 0, formJobBatch)
	for rows.Next() {
		var job formJob
		var submissionID *string
		if err := rows.Scan(&job.ID, &submissionID, &job.Attempts); err != nil {
			return nil, fmt.Errorf("contact: scan form job: %w", err)
		}
		if submissionID != nil {
			job.SubmissionID = *submissionID
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (s *Service) processFormJobs(ctx context.Context) {
	jobs, err := s.claimFormJobs(ctx)
	if err != nil {
		s.log.Error("contact: claim form jobs failed", "error", err)
		return
	}
	for _, job := range jobs {
		if err := s.processFormJob(ctx, job); err != nil {
			s.log.Warn("contact: form notification failed",
				"job", job.ID, "submission", job.SubmissionID, "attempt", job.Attempts+1, "error", err)
			if retryErr := s.retryFormJob(ctx, job, err); retryErr != nil {
				s.log.Error("contact: record form retry failed", "job", job.ID, "error", retryErr)
			}
			continue
		}
		if err := s.completeFormJob(ctx, job.ID); err != nil {
			s.log.Error("contact: complete form job failed", "job", job.ID, "error", err)
		}
	}
}

func (s *Service) processFormJob(ctx context.Context, job formJob) error {
	if job.SubmissionID == "" {
		return nil // nothing to render; completes as a no-op
	}
	item, err := s.loadSubmission(ctx, job.SubmissionID)
	if err != nil {
		return err
	}
	subscribers, err := s.ActiveSubscriberEmails(ctx)
	if err != nil {
		return err
	}
	if len(subscribers) == 0 {
		s.log.Info("contact: no active subscribers; notification skipped", "submission", item.ID)
		return nil
	}
	mb, err := s.ensureMailbox(ctx)
	if err != nil {
		return err
	}
	if mb.Status != "active" {
		return fmt.Errorf("contact: mailbox %s is %s", mb.Address, mb.Status)
	}
	subject, body := formNotification(item)
	result, err := s.webmail.Send(ctx, mb, webmail.SendRequest{
		RequestID: "contact-form-" + job.ID,
		Bcc:       subscriberInputs(subscribers),
		Subject:   subject,
		Text:      body,
		HTML:      formNotificationHTML(item),
	}, "contact-form-"+job.ID, mail.Actor{Name: workerActorName})
	if err != nil {
		return fmt.Errorf("contact: send form notification: %w", err)
	}
	if !result.Sent {
		// The submission was accepted but the Sent copy failed. Retrying the
		// same request id only repeats that final write (webmail replay), which
		// is exactly what a retry should do.
		return fmt.Errorf("contact: form notification sent but Sent copy failed: %s", result.SentError)
	}
	return nil
}

func (s *Service) loadSubmission(ctx context.Context, id string) (Submission, error) {
	item, err := scanSubmission(s.pool.QueryRow(ctx, submissionSelect+` WHERE id = $1::uuid`, id))
	if err != nil {
		return Submission{}, fmt.Errorf("contact: load submission: %w", err)
	}
	return item, nil
}

func (s *Service) completeFormJob(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `
UPDATE contact_mail_jobs SET status = 'done', last_error = NULL, updated_at = now()
WHERE id = $1::uuid`, id)
	if err != nil {
		return fmt.Errorf("contact: complete form job: %w", err)
	}
	return nil
}

func (s *Service) retryFormJob(ctx context.Context, job formJob, cause error) error {
	attempts := job.Attempts + 1
	status := "pending"
	next := s.now().Add(formBackoff(attempts))
	message := ""
	if cause != nil {
		message = clipRunes(cause.Error(), 500)
	}
	_, err := s.pool.Exec(ctx, `
UPDATE contact_mail_jobs
SET status = $2, attempts = $3, last_error = $4, next_attempt_at = $5, updated_at = now()
WHERE id = $1::uuid`, job.ID, status, attempts, message, next)
	if err != nil {
		return fmt.Errorf("contact: retry form job: %w", err)
	}
	return nil
}

// reapStaleFormJobs requeues rows left running by a crashed process.
func (s *Service) reapStaleFormJobs(ctx context.Context) {
	tag, err := s.pool.Exec(ctx, `
UPDATE contact_mail_jobs
SET status = 'pending',
    last_error = COALESCE(last_error || ' | ', '') || 'recovered stale running job',
    next_attempt_at = now(),
    updated_at = now()
WHERE status = 'running' AND updated_at < now() - make_interval(secs => $1)`,
		formJobStaleAfter.Seconds())
	if err != nil {
		s.log.Error("contact: reap stale form jobs failed", "error", err)
		return
	}
	if tag.RowsAffected() > 0 {
		s.log.Warn("contact: requeued stale form jobs", "count", tag.RowsAffected())
	}
}

// formBackoff mirrors the mail outbox ladder.
func formBackoff(attempts int) time.Duration {
	switch {
	case attempts <= 1:
		return time.Minute
	case attempts == 2:
		return 5 * time.Minute
	case attempts == 3:
		return 15 * time.Minute
	default:
		return time.Hour
	}
}

func subscriberInputs(emails []string) []webmail.AddressInput {
	out := make([]webmail.AddressInput, 0, len(emails))
	for _, email := range emails {
		out = append(out, webmail.AddressInput{Email: email})
	}
	return out
}

// formNotification renders the operator-facing mail. Subject/body are plain
// text; personal leads show the message + profile, company leads show the
// diagnosis summary + profile.
func formNotification(item Submission) (subject, body string) {
	fields := item.Fields()
	name := strings.TrimSpace(item.Company)
	if name == "" {
		name = strings.TrimSpace(item.ContactName)
	}
	if name == "" {
		name = "未留名"
	}
	kind := "企业"
	if item.Personal() {
		kind = "个人"
	}
	subject = clipRunes("[联系表单] "+kind+" · "+name, 900)

	var b strings.Builder
	fmt.Fprintf(&b, "新的%s联系提交\n", kind)
	b.WriteString(strings.Repeat("=", 24) + "\n")
	writeKV(&b, "提交号", item.ID)
	writeKV(&b, "提交时间", item.CreatedAt.UTC().Format(time.RFC3339))
	writeKV(&b, "公司/昵称", item.Company)
	writeKV(&b, "行业", item.Industry)
	writeKV(&b, "联系人", item.ContactName)
	writeKV(&b, "联系方式", item.Contact)
	writeKV(&b, "规模", fields.Scale)
	if len(fields.Topics) > 0 {
		writeKV(&b, "关注话题", strings.Join(fields.Topics, " / "))
	}
	if item.Personal() {
		b.WriteString("\n留言：\n")
	} else {
		b.WriteString("\n诊断摘要：\n")
	}
	if text := strings.TrimSpace(fields.OpenA); text != "" {
		b.WriteString(text + "\n")
	} else {
		b.WriteString("—\n")
	}
	writeKV(&b, "画像公司", fields.ProfileCompany)
	writeKV(&b, "画像职务", fields.ProfileRole)
	writeKV(&b, "画像行业", fields.ProfileIndustry)
	writeKV(&b, "页面来源", export.PageSourceLabel(fields.OpenB))
	return subject, b.String()
}

func writeKV(b *strings.Builder, label, value string) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = "—"
	}
	fmt.Fprintf(b, "%s：%s\n", label, value)
}

// formNotificationHTML renders the email-safe solid-glass HTML companion of
// formNotification. Both bodies are sent (multipart/alternative): the plain
// text keeps the legacy contract for text-only clients.
func formNotificationHTML(item Submission) string {
	lead := export.LeadFromSubmission(export.Submission{
		ID:          item.ID,
		Source:      item.Source,
		Company:     item.Company,
		Industry:    item.Industry,
		ContactName: item.ContactName,
		Contact:     item.Contact,
		Payload:     item.Payload,
		Status:      item.Status,
		CreatedAt:   item.CreatedAt,
	})
	return export.MailFormHTML(lead, item.CreatedAt)
}
