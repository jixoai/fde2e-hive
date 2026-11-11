package apierr_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

func TestErrorCatalogIsUniqueAndNonEmpty(t *testing.T) {
	if len(apierr.AllCodes) == 0 {
		t.Fatal("AllCodes is empty")
	}
	seen := map[apierr.Code]bool{}
	for _, code := range apierr.AllCodes {
		if code == "" {
			t.Error("empty code in AllCodes")
		}
		if seen[code] {
			t.Errorf("duplicate code %q in AllCodes", code)
		}
		seen[code] = true
	}
}

// TestOpenAPIEnumMatchesConstants is the single-source guard: the published
// OpenAPI enum must be exactly the Go catalog, in order.
func TestOpenAPIEnumMatchesConstants(t *testing.T) {
	doc, err := httpapi.OpenAPIDocument()
	if err != nil {
		t.Fatalf("OpenAPIDocument: %v", err)
	}
	var parsed struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []string `json:"enum"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(doc, &parsed); err != nil {
		t.Fatalf("decode document: %v", err)
	}
	schema, ok := parsed.Components.Schemas["Error"]
	if !ok {
		t.Fatal("document has no Error schema")
	}
	enum := schema.Properties["code"].Enum
	if len(enum) != len(apierr.AllCodes) {
		t.Fatalf("OpenAPI enum has %d entries, Go catalog has %d (%v)", len(enum), len(apierr.AllCodes), enum)
	}
	for i, code := range apierr.AllCodes {
		if enum[i] != string(code) {
			t.Errorf("OpenAPI enum[%d] = %q, want %q", i, enum[i], code)
		}
	}
}

func TestWriteSetsStatusAndBody(t *testing.T) {
	rec := httptest.NewRecorder()
	apierr.Write(rec, apierr.New(http.StatusForbidden, apierr.CodeAccountBanned, "账号已被禁用，请联系管理员").
		WithHint("如属误封请联系管理员"))

	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	var body struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Hint    string `json:"hint"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body: %v", err)
	}
	if body.Code != "E_ACCOUNT_BANNED" || body.Message != "账号已被禁用，请联系管理员" || body.Hint == "" {
		t.Errorf("body = %+v", body)
	}
}

func TestStatusErrorInterface(t *testing.T) {
	err := apierr.New(http.StatusConflict, apierr.CodeConflict, "冲突")
	var statusErr interface {
		GetStatus() int
		Error() string
	} = err
	if statusErr.GetStatus() != http.StatusConflict || statusErr.Error() != "冲突" {
		t.Errorf("status error = %d %q", statusErr.GetStatus(), statusErr.Error())
	}
	var asErr error = err
	if !errors.Is(asErr, err) {
		t.Error("error identity lost")
	}
}
