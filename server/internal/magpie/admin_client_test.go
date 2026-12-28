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
	if err := client.SetConcurrency(ctx, "id-new", 6); err != nil {
		t.Fatalf("SetConcurrency: %v", err)
	}
	if err := client.SetTotalCostLimit(ctx, "id-new", 10); err != nil {
		t.Fatalf("SetTotalCostLimit: %v", err)
	}
	keys, err := client.CallerKeys(ctx)
	if err != nil {
		t.Fatalf("CallerKeys: %v", err)
	}
	if len(keys) != 1 || keys[0].MaxConcurrency != 6 || keys[0].Limit == nil || keys[0].Limit.Cost != 10 || keys[0].Limit.Period != "total" {
		t.Fatalf("keys after updates = %+v", keys)
	}
	if err := client.SetTotalCostLimit(ctx, "id-new", 0); err == nil {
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
	if err := client.SetConcurrency(context.Background(), "x", 1); err != ErrNotConfigured {
		t.Fatalf("SetConcurrency err = %v, want ErrNotConfigured", err)
	}
}
