package webmail

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestBoundedReaderRejectsOverflow(t *testing.T) {
	reader := &boundedReader{r: strings.NewReader(strings.Repeat("x", 10)), remaining: 5}
	_, err := io.ReadAll(reader)
	if !errors.Is(err, ErrTooLarge) && !reader.over {
		t.Fatalf("boundedReader error = %v, over=%v, want ErrTooLarge", err, reader.over)
	}
}

func TestBoundedReaderAllowsExactLimit(t *testing.T) {
	reader := &boundedReader{r: strings.NewReader("12345"), remaining: 5}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("boundedReader exact limit: %v", err)
	}
	if string(data) != "12345" || reader.over {
		t.Errorf("boundedReader data = %q, over=%v", data, reader.over)
	}
}

func TestUploadRejectsOversizeBeforeEngine(t *testing.T) {
	service := &Service{uploadSem: make(chan struct{}, 1)}
	_, err := service.Upload(context.Background(), nil, strings.NewReader("x"), "text/plain", "x.bin", MaxUploadBytes+1)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("Upload oversize error = %v, want ErrTooLarge", err)
	}
}
