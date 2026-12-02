package webmail

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// Upload streams one attachment blob to the engine. The body is never buffered
// in memory; size is enforced while streaming.
func (s *Service) Upload(ctx context.Context, mb *mail.Mailbox, body io.Reader, contentType, name string, size int64) (*UploadResult, error) {
	if body == nil {
		return nil, Invalidf("body", "附件内容为空")
	}
	if size > MaxUploadBytes {
		return nil, fmt.Errorf("%w: 附件超过 50 MB", ErrTooLarge)
	}
	if strings.TrimSpace(name) == "" {
		name = "attachment"
	}
	name = sanitizeFilename(name)
	contentType = normalizeContentType(contentType)

	select {
	case s.uploadSem <- struct{}{}:
		defer func() { <-s.uploadSem }()
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: %v", ErrUpstream, ctx.Err())
	}

	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	reader := &boundedReader{r: body, remaining: MaxUploadBytes}
	blob, err := s.client.Upload(ctx, mb.Address, account.AccountID, contentType, name, reader, size)
	if err != nil {
		if errors.Is(err, ErrTooLarge) || reader.over {
			return nil, fmt.Errorf("%w: 附件超过 50 MB", ErrTooLarge)
		}
		return nil, err
	}
	if err := ValidateID("blobId", blob.BlobID); err != nil {
		return nil, fmt.Errorf("%w: engine returned an invalid blob id", ErrUpstream)
	}
	return &UploadResult{BlobID: blob.BlobID, Name: name, Type: blob.Type, Size: blob.Size}, nil
}

// OpenAttachment opens an engine blob download. The caller owns and must close
// the returned body.
func (s *Service) OpenAttachment(ctx context.Context, mb *mail.Mailbox, blobID, name, accept string) (*http.Response, error) {
	if err := ValidateID("blobId", blobID); err != nil {
		return nil, err
	}
	account, err := s.account(ctx, mb)
	if err != nil {
		return nil, err
	}
	if accept == "" {
		accept = "application/octet-stream"
	}
	return s.client.Download(ctx, mb.Address, account.AccountID, blobID, name, accept)
}

type boundedReader struct {
	r         io.Reader
	remaining int64
	over      bool
}

func (b *boundedReader) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		var probe [1]byte
		n, err := b.r.Read(probe[:])
		if n > 0 {
			b.over = true
			return 0, ErrTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.r.Read(p)
	b.remaining -= int64(n)
	return n, err
}

func normalizeContentType(contentType string) string {
	contentType = strings.TrimSpace(contentType)
	if contentType == "" || strings.ContainsAny(contentType, "\r\n\x00") {
		return "application/octet-stream"
	}
	mediaType, _, err := mime.ParseMediaType(contentType)
	if err != nil || mediaType == "" {
		return "application/octet-stream"
	}
	return contentType
}
