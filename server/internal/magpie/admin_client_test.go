package magpie

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeAdminMagpie(t *testing.T) *httptest.Server {
	t.Helper()
	var keys []AdminKey
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			if r.URL.Query().Get("k") == "web-key" {
				http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
				w.WriteHeader(http.StatusOK)
				return
			}
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if cookie, err := r.Cookie("magpie"); err != nil || cookie.Value != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/caller-keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/caller-keys/"):
			action := strings.TrimPrefix(r.URL.Path, "/api/caller-keys/")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
				return
			}
			secret := ""
			switch action {
			case "add-key":
				secret = "sk-magpie-key-" + strings.Repeat("a", 20) + "123456"
				keys = append(keys, AdminKey{ID: "id-new", Name: body["name"].(string), Masked: "sk-magpie-key-…123456"})
			case "copy-key":
				for i := range keys {
					if keys[i].ID == body["key"] {
						secret = "sk-magpie-key-" + strings.Repeat("b", 20) + "654321"
					}
				}
			case "concurrency-key":
				for i := range keys {
					if keys[i].ID == body["key"] {
						keys[i].MaxConcurrency = int(body["maxConcurrency"].(float64))
					}
				}
			case "limit-key":
				lim, _ := body["limit"].(map[string]any)
				for i := range keys {
					if keys[i].ID == body["key"] {
						if lim == nil {
							keys[i].Limit = nil
						} else {
							keys[i].Limit = &AdminLimit{Period: lim["period"].(string), Cost: lim["cost"].(float64)}
						}
					}
				}
			case "quotas-key":
				enabled, _ := body["quotas"].(bool)
				for i := range keys {
					if keys[i].ID == body["key"] {
						keys[i].Quotas = enabled
					}
				}
			case "remove-key":
				for i := range keys {
					if keys[i].ID == body["key"] {
						keys = append(keys[:i], keys[i+1:]...)
						break
					}
				}
			default:
				http.Error(w, `{"error":"unknown action"}`, http.StatusBadRequest)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"keys": keys, "secret": secret})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAdminClientCallerKeyLifecycle(t *testing.T) {
	srv := fakeAdminMagpie(t)
	client := New(srv.URL, "web-key")
	ctx := context.Background()

	key, secret, err := client.AddCallerKey(ctx, "alice")
	if err != nil || key.ID != "id-new" || secret == "" {
		t.Fatalf("AddCallerKey = %+v %q %v", key, secret, err)
	}
	updated, err := client.SetConcurrency(ctx, "id-new", 6)
	if err != nil {
		t.Fatalf("SetConcurrency: %v", err)
	}
	if updated.ID != "id-new" || updated.MaxConcurrency != 6 {
		t.Fatalf("SetConcurrency returned key = %+v, want updated record", updated)
	}
	updated, err = client.SetTotalCostLimit(ctx, "id-new", 10)
	if err != nil {
		t.Fatalf("SetTotalCostLimit: %v", err)
	}
	if updated.ID != "id-new" || updated.Limit == nil || updated.Limit.Cost != 10 || updated.Limit.Period != "total" {
		t.Fatalf("SetTotalCostLimit returned key = %+v", updated)
	}
	updated, err = client.SetQuotas(ctx, "id-new", true)
	if err != nil {
		t.Fatalf("SetQuotas: %v", err)
	}
	if updated.ID != "id-new" || !updated.Quotas {
		t.Fatalf("SetQuotas returned key = %+v, want quotas=true", updated)
	}
	keys, err := client.CallerKeys(ctx)
	if err != nil {
		t.Fatalf("CallerKeys: %v", err)
	}
	if len(keys) != 1 || keys[0].MaxConcurrency != 6 || keys[0].Limit == nil || keys[0].Limit.Cost != 10 || keys[0].Limit.Period != "total" || !keys[0].Quotas {
		t.Fatalf("keys after updates = %+v", keys)
	}
	if _, err := client.SetTotalCostLimit(ctx, "id-new", 0); err == nil {
		t.Fatal("cost 0 limit must be refused locally")
	}
	if copied, err := client.CopyCallerKey(ctx, "id-new"); err != nil || copied == "" {
		t.Fatalf("CopyCallerKey = %q %v", copied, err)
	}
	if err := client.ClearLimit(ctx, "id-new"); err != nil {
		t.Fatalf("ClearLimit: %v", err)
	}
	keys, _ = client.CallerKeys(ctx)
	if keys[0].Limit != nil {
		t.Fatalf("limit not cleared: %+v", keys[0].Limit)
	}
	if err := client.RemoveCallerKey(ctx, "id-new"); err != nil {
		t.Fatalf("RemoveCallerKey: %v", err)
	}
	keys, _ = client.CallerKeys(ctx)
	if len(keys) != 0 {
		t.Fatalf("keys after remove = %+v", keys)
	}
}

func TestAdminClientAddKeyMatchesByMaskNotName(t *testing.T) {
	var keys = []AdminKey{{ID: "id-old", Name: "alice", Masked: "sk-magpie-key-…oldold"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
			w.WriteHeader(http.StatusOK)
			return
		}
		if cookie, err := r.Cookie("magpie"); err != nil || cookie.Value != "ok" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/caller-keys":
			json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		case "/api/caller-keys/add-key":
			secret := "sk-magpie-key-" + strings.Repeat("c", 20) + "newnew"
			keys = append(keys, AdminKey{ID: "id-new", Name: "alice", Masked: "sk-magpie-key-…newnew"})
			json.NewEncoder(w).Encode(map[string]any{"keys": keys, "secret": secret})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := New(srv.URL, "web-key")
	key, secret, err := client.AddCallerKey(context.Background(), "alice")
	if err != nil {
		t.Fatalf("AddCallerKey: %v", err)
	}
	if key.ID != "id-new" || secret == "" {
		t.Fatalf("AddCallerKey picked %q (want id-new by mask, not id-old by duplicate name)", key.ID)
	}
}

func TestAdminClientRequiresWebKey(t *testing.T) {
	client := New("", "")
	if _, err := client.CallerKeys(context.Background()); err != ErrNotConfigured {
		t.Fatalf("CallerKeys err = %v, want ErrNotConfigured", err)
	}
	if _, err := client.SetConcurrency(context.Background(), "x", 1); err != ErrNotConfigured {
		t.Fatalf("SetConcurrency err = %v, want ErrNotConfigured", err)
	}
	if _, err := client.SetQuotas(context.Background(), "x", true); err != ErrNotConfigured {
		t.Fatalf("SetQuotas err = %v, want ErrNotConfigured", err)
	}
}

// TestAdminClientDecodesQuotasUsedAndSpend pins the AdminKey JSON surface Hive
// relies on: quotas bool survives decode, `used` is omitted for unlimited keys,
// spend carries today/month/total with cost in USD, and quotas-key only sends
// the {key, quotas} body.
func TestAdminClientDecodesQuotasUsedAndSpend(t *testing.T) {
	var lastBody map[string]any
	var keys = []AdminKey{
		{
			ID: "k-limited", Name: "limited", Masked: "sk-…1111", Quotas: true,
			Used:  &AdminStatus{Period: "total", Cost: 1.23, CostLimit: 5, CostLeft: 3.77},
			Spend: &AdminSpend{Today: AdminSpendWindow{Calls: 2, Tokens: 100, Cost: 0.10}, Total: AdminSpendWindow{Calls: 3, Tokens: 150, Cost: 1.23}},
		},
		{
			ID: "k-unlimited", Name: "unlimited", Masked: "sk-…2222", Quotas: false,
			Spend: &AdminSpend{Total: AdminSpendWindow{Calls: 1, Tokens: 50, Cost: 0.5}},
		},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.SetCookie(w, &http.Cookie{Name: "magpie", Value: "ok", Path: "/"})
			w.WriteHeader(http.StatusOK)
			return
		}
		switch r.URL.Path {
		case "/api/caller-keys":
			// Raw JSON so the omitted `used` on an unlimited key is exercised.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"keys":[
				{"id":"k-limited","name":"limited","masked":"sk-…1111","quotas":true,"used":{"period":"total","cost":1.23,"costLimit":5,"costLeft":3.77},"spend":{"today":{"calls":2,"tokens":100,"cost":0.1},"month":{"calls":2,"tokens":100,"cost":0.1},"total":{"calls":3,"tokens":150,"cost":1.23}}},
				{"id":"k-unlimited","name":"unlimited","masked":"sk-…2222","quotas":false,"spend":{"total":{"calls":1,"tokens":50,"cost":0.5}}}
			]}`))
		case "/api/caller-keys/quotas-key":
			_ = json.NewDecoder(r.Body).Decode(&lastBody)
			keys[1].Quotas = true
			json.NewEncoder(w).Encode(map[string]any{"keys": keys})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	client := New(srv.URL, "web-key")
	ctx := context.Background()

	decoded, err := client.CallerKeys(ctx)
	if err != nil {
		t.Fatalf("CallerKeys: %v", err)
	}
	if len(decoded) != 2 {
		t.Fatalf("CallerKeys len = %d, want 2", len(decoded))
	}
	limited := decoded[0]
	if !limited.Quotas || limited.Used == nil || limited.Used.Cost != 1.23 || limited.Used.CostLimit != 5 || limited.Used.CostLeft != 3.77 {
		t.Errorf("limited key = %+v", limited)
	}
	if limited.Spend == nil || limited.Spend.Today.Cost != 0.1 || limited.Spend.Total.Cost != 1.23 || limited.Spend.Total.Calls != 3 || limited.Spend.Total.Tokens != 150 {
		t.Errorf("limited spend = %+v", limited.Spend)
	}
	unlimited := decoded[1]
	if unlimited.Quotas || unlimited.Used != nil || unlimited.Spend == nil || unlimited.Spend.Total.Cost != 0.5 {
		t.Errorf("unlimited key = %+v", unlimited)
	}

	updated, err := client.SetQuotas(ctx, "k-unlimited", true)
	if err != nil {
		t.Fatalf("SetQuotas: %v", err)
	}
	if updated.ID != "k-unlimited" || !updated.Quotas {
		t.Errorf("SetQuotas returned = %+v, want quotas=true", updated)
	}
	if lastBody["key"] != "k-unlimited" || lastBody["quotas"] != true {
		t.Errorf("quotas-key body = %v, want {key:k-unlimited, quotas:true}", lastBody)
	}
	if _, hasName := lastBody["name"]; hasName {
		t.Errorf("quotas-key body must not include name: %v", lastBody)
	}
}
