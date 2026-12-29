package sms

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestStoreSubmitValidationBeforeDB(t *testing.T) {
	// Validation errors must be returned before any transaction touches the
	// pool, so a nil pool store is safe here.
	s := &Store{}
	actor := Actor{Name: "test"}

	if _, err := s.MarkSignatureSubmitted(context.Background(), "id", SignatureSubmission{
		SignSource: 1, QualificationID: 1, Remark: strings.Repeat("长", 201),
	}, actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("long remark err = %v, want ErrInvalid", err)
	}
	if _, err := s.MarkSignatureSubmitted(context.Background(), "id", SignatureSubmission{
		SignSource: 6, QualificationID: 1,
	}, actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad signSource err = %v, want ErrInvalid", err)
	}
	if _, err := s.MarkSignatureSubmitted(context.Background(), "id", SignatureSubmission{
		SignSource: 0, QualificationID: 0,
	}, actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("bad qualificationId err = %v, want ErrInvalid", err)
	}
	if _, err := s.MarkTemplateSubmitted(context.Background(), "id", "  ", "", actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty templateCode err = %v, want ErrInvalid", err)
	}
	if _, err := s.MarkTemplateSubmitted(context.Background(), "id", strings.Repeat("x", 129), "", actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("long templateCode err = %v, want ErrInvalid", err)
	}
	if _, _, err := s.ApplySignatureSyncStatus(context.Background(), "id", "bogus", actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("bogus signature status err = %v, want ErrInvalid", err)
	}
	if _, _, err := s.ApplyTemplateSyncStatus(context.Background(), "id", "bogus", actor); !errors.Is(err, ErrInvalid) {
		t.Errorf("bogus template status err = %v, want ErrInvalid", err)
	}
}

func TestValidTemplateStatus(t *testing.T) {
	for _, status := range []string{"draft", "submitted", "approved", "rejected", "disabled"} {
		if !validTemplateStatus(status) {
			t.Errorf("validTemplateStatus(%q) = false", status)
		}
	}
	for _, status := range []string{"", "pending", "APPROVED", "published"} {
		if validTemplateStatus(status) {
			t.Errorf("validTemplateStatus(%q) = true", status)
		}
	}
}

func TestWrapStoreError(t *testing.T) {
	sentinels := []error{ErrNotFound, ErrConflict, ErrInvalid, ErrUnsupportedProvider, ErrNotConfigured}
	for _, sentinel := range sentinels {
		err := wrapStoreError("op", fmt.Errorf("%w: detail", sentinel))
		if !errors.Is(err, sentinel) {
			t.Errorf("wrapStoreError lost sentinel %v: %v", sentinel, err)
		}
		if err.Error() != sentinel.Error()+": detail" {
			t.Errorf("wrapStoreError rewrapped known error: %v", err)
		}
	}
	other := errors.New("boom")
	err := wrapStoreError("op", other)
	if err.Error() != "sms: op: boom" {
		t.Errorf("wrapStoreError unknown = %q", err.Error())
	}
	if !errors.Is(err, other) {
		t.Errorf("wrapStoreError did not wrap unknown error")
	}
}
