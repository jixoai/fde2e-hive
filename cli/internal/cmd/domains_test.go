package cmd

import (
	"net/http"
	"testing"
)

const domainChannelFixture = `{
  "channel": {
    "id": "dc-1",
    "name": "主域名通道",
    "provider": "aliyun",
    "ramAccountId": "r-1",
    "ramAccountName": "主账户",
    "ramAccountStatus": "active",
    "endpoint": "https://alidns.aliyuncs.com/",
    "status": "active",
    "priority": 100,
    "secretsConfigured": true,
    "accessKeyIdMask": "LTAI••••7890",
    "lastCheckedAt": "2026-01-01T00:00:00Z",
    "lastCheckOk": true,
    "createdAt": "2026-01-01T00:00:00Z",
    "updatedAt": "2026-01-01T00:00:00Z"
  }
}`

const dnsRecordFixture = `{
  "record": {
    "recordId": "rec-1",
    "domainName": "example.com",
    "rr": "www",
    "type": "A",
    "value": "1.2.3.4",
    "ttl": 600,
    "priority": 0,
    "line": "default",
    "status": "ENABLE"
  }
}`

func TestDomainChannelsListAndGet(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"items":[` + mustStripOuterGroup(domainChannelFixture) + `]}`
		})
		code, stdout, stderr := runCLI(t, app, "", "domains", "channels", "list")
		if code != 0 {
			t.Fatalf("domains channels list exit = %d\nstderr=%s", code, stderr)
		}
		calls := log.snapshot()
		if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/domains/channels" {
			t.Fatalf("calls = %#v", calls)
		}
		for _, header := range []string{"ID", "NAME", "PROVIDER", "RAM-ACCOUNT", "RAM-ACCOUNT-STATUS", "ENDPOINT", "STATUS", "PRIORITY", "MASK"} {
			mustContain(t, stdout, header, "channels list header")
		}
		mustContain(t, stdout, "主域名通道", "channel name")
		mustContain(t, stdout, "主账户", "ram account name")
		mustContain(t, stdout, "https://alidns.aliyuncs.com/", "channel endpoint")
		mustContain(t, stdout, "LTAI••••7890", "channel mask")
	})

	t.Run("get", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, domainChannelFixture
		})
		code, stdout, stderr := runCLI(t, app, "", "domains", "channels", "get", "dc-1")
		if code != 0 {
			t.Fatalf("domains channels get exit = %d\nstderr=%s", code, stderr)
		}
		calls := log.snapshot()
		if len(calls) != 1 || calls[0].Method != http.MethodGet || calls[0].Path != "/api/domains/channels/dc-1" {
			t.Fatalf("calls = %#v", calls)
		}
		mustContain(t, stdout, "LTAI••••7890", "get mask")
		mustContain(t, stdout, "https://alidns.aliyuncs.com/", "get endpoint")
		mustContain(t, stdout, "RAMACCOUNTNAME", "get ram account name row")
	})
}

func TestDomainChannelsCreateUpdateDelete(t *testing.T) {
	t.Run("create requires --yes and validates required flags", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, domainChannelFixture
		})
		code, _, stderr := runCLI(t, app, "", "domains", "channels", "create",
			"--name", "主域名通道", "--ram-account-id", "r-1")
		if code != 2 {
			t.Fatalf("create without --yes exit = %d, want 2\nstderr=%s", code, stderr)
		}
		if log.count() != 0 {
			t.Fatalf("requests before confirm = %d", log.count())
		}
		mustContain(t, stderr, "创建域名通道", "plan text")

		// Missing --name → usage error, no request.
		code, _, _ = runCLI(t, app, "", "domains", "channels", "create",
			"--ram-account-id", "r-1", "--yes")
		if code != 2 || log.count() != 0 {
			t.Fatalf("create missing --name exit = %d requests = %d, want 2/0", code, log.count())
		}
		// Missing --ram-account-id → usage error, no request.
		code, _, _ = runCLI(t, app, "", "domains", "channels", "create",
			"--name", "主域名通道", "--yes")
		if code != 2 || log.count() != 0 {
			t.Fatalf("create missing --ram-account-id exit = %d requests = %d, want 2/0", code, log.count())
		}

		code, stdout, stderr := runCLI(t, app, "", "domains", "channels", "create",
			"--name", "主域名通道", "--ram-account-id", "r-1",
			"--endpoint", "https://alidns.aliyuncs.com/", "--status", "active",
			"--priority", "120", "--yes")
		if code != 0 {
			t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPost || call.Path != "/api/domains/channels" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["name"] != "主域名通道" || body["ramAccountId"] != "r-1" {
			t.Fatalf("body = %#v", body)
		}
		if body["provider"] != "aliyun" || body["endpoint"] != "https://alidns.aliyuncs.com/" ||
			body["status"] != "active" || body["priority"] != float64(120) {
			t.Fatalf("body = %#v", body)
		}
		mustContain(t, stdout, "主域名通道", "create output")
	})

	t.Run("update is partial and requires --yes", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, domainChannelFixture
		})
		code, _, _ := runCLI(t, app, "", "domains", "channels", "update", "dc-1", "--status", "disabled")
		if code != 2 || log.count() != 0 {
			t.Fatalf("update without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		code, _, stderr := runCLI(t, app, "", "domains", "channels", "update", "dc-1",
			"--status", "disabled", "--yes")
		if code != 0 {
			t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPut || call.Path != "/api/domains/channels/dc-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["status"] != "disabled" {
			t.Fatalf("body = %#v", body)
		}
		for _, absent := range []string{"name", "ramAccountId", "endpoint", "priority", "provider"} {
			if _, ok := body[absent]; ok {
				t.Fatalf("partial update must not send %s: %#v", absent, body)
			}
		}

		// No fields → usage error, no request.
		app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, domainChannelFixture
		})
		code, _, _ = runCLI(t, app2, "", "domains", "channels", "update", "dc-1", "--yes")
		if code != 2 || log2.count() != 0 {
			t.Fatalf("empty update exit = %d requests = %d, want 2/0", code, log2.count())
		}
		// Invalid status → usage error, no request.
		code, _, _ = runCLI(t, app2, "", "domains", "channels", "update", "dc-1", "--status", "bogus", "--yes")
		if code != 2 || log2.count() != 0 {
			t.Fatalf("invalid status exit = %d requests = %d, want 2/0", code, log2.count())
		}

		// Multiple fields: endpoint + priority + ramAccountId.
		code, _, stderr = runCLI(t, app2, "", "domains", "channels", "update", "dc-1",
			"--ram-account-id", "r-2", "--endpoint", "https://dns.example.test/",
			"--priority", "50", "--yes")
		if code != 0 {
			t.Fatalf("multi-field update exit = %d\nstderr=%s", code, stderr)
		}
		body2 := decodeCallBody(t, log2.snapshot()[0].Body)
		if body2["ramAccountId"] != "r-2" || body2["endpoint"] != "https://dns.example.test/" ||
			body2["priority"] != float64(50) {
			t.Fatalf("body = %#v", body2)
		}
		if _, ok := body2["name"]; ok {
			t.Fatalf("multi-field update must not send name: %#v", body2)
		}
	})

	t.Run("delete requires --yes", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true}`
		})
		code, _, _ := runCLI(t, app, "", "domains", "channels", "delete", "dc-1")
		if code != 2 || log.count() != 0 {
			t.Fatalf("delete without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		code, stdout, stderr := runCLI(t, app, "", "domains", "channels", "delete", "dc-1", "--yes")
		if code != 0 {
			t.Fatalf("delete exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodDelete || call.Path != "/api/domains/channels/dc-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		mustContain(t, stdout, "true", "delete ok output")
	})

	t.Run("test needs no --yes", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true,"provider":"aliyun-dns","latencyMs":88,"checkedAt":"2026-01-01T00:00:00Z"}`
		})
		code, stdout, stderr := runCLI(t, app, "", "domains", "channels", "test", "dc-1")
		if code != 0 {
			t.Fatalf("test exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPost || call.Path != "/api/domains/channels/dc-1/test" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		mustContain(t, stdout, "OK", "test ok header")
		mustContain(t, stdout, "PROVIDER", "test provider header")
		mustContain(t, stdout, "LATENCYMS", "test latency header")
		mustContain(t, stdout, "aliyun-dns", "test provider")
		mustContain(t, stdout, "88", "test latency")
	})
}

func TestDomainRAMAccountsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[{"id":"r-1","name":"主账户","description":"通用凭据","accessKeyIdMask":"LTAI••••7890","status":"active"}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "domains", "ram-accounts", "list")
	if code != 0 {
		t.Fatalf("domains ram-accounts list exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodGet || call.Path != "/api/domains/ram-accounts" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	for _, header := range []string{"ID", "NAME", "ACCESSKEY", "STATUS"} {
		mustContain(t, stdout, header, "ram accounts header")
	}
	mustContain(t, stdout, "主账户", "name")
	mustContain(t, stdout, "LTAI••••7890", "mask")
	mustNotContain(t, stdout, "REGION", "must not show region column")
}

func TestDomainsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[{"domainName":"example.com","domainId":"d-1","channelId":"dc-1","channelName":"主域名通道"}],"total":1,"page":1,"pageSize":20}`
	})
	code, stdout, stderr := runCLI(t, app, "", "domains", "list",
		"--channel-id", "dc-1", "--keyword", "example", "--page", "2", "--page-size", "10")
	if code != 0 {
		t.Fatalf("domains list exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodGet || call.Path != "/api/domains" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	if call.Query.Get("channelId") != "dc-1" || call.Query.Get("keyword") != "example" ||
		call.Query.Get("page") != "2" || call.Query.Get("pageSize") != "10" {
		t.Fatalf("query = %s", call.Query.Encode())
	}
	for _, header := range []string{"DOMAIN", "DOMAIN-ID", "CHANNEL", "CHANNEL-ID"} {
		mustContain(t, stdout, header, "domains list header")
	}
	mustContain(t, stdout, "example.com", "domain name")
	mustContain(t, stdout, "主域名通道", "channel name")
	mustContain(t, stderr, "total=1", "total reported to stderr")

	// Invalid paging → usage error, no request.
	code, _, _ = runCLI(t, app, "", "domains", "list", "--page", "0")
	if code != 2 || log.count() != 1 {
		t.Fatalf("page=0 exit = %d requests = %d, want 2/1", code, log.count())
	}
}

func TestDomainRecordsList(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		return http.StatusOK, `{"items":[` + mustStripOuterGroup(dnsRecordFixture) + `],"total":1,"page":1,"pageSize":20}`
	})
	code, stdout, stderr := runCLI(t, app, "", "domains", "records", "list", "example.com",
		"--channel-id", "dc-1", "--rr-keyword", "www", "--type-keyword", "A",
		"--value-keyword", "1.2.3.4", "--page", "1", "--page-size", "10")
	if code != 0 {
		t.Fatalf("records list exit = %d\nstderr=%s", code, stderr)
	}
	call := log.snapshot()[0]
	if call.Method != http.MethodGet || call.Path != "/api/domains/example.com/records" {
		t.Fatalf("call = %s %s", call.Method, call.Path)
	}
	if call.Query.Get("channelId") != "dc-1" || call.Query.Get("rrKeyword") != "www" ||
		call.Query.Get("typeKeyword") != "A" || call.Query.Get("valueKeyword") != "1.2.3.4" ||
		call.Query.Get("page") != "1" || call.Query.Get("pageSize") != "10" {
		t.Fatalf("query = %s", call.Query.Encode())
	}
	for _, header := range []string{"RECORD-ID", "RR", "TYPE", "VALUE", "TTL", "PRIORITY", "LINE", "STATUS"} {
		mustContain(t, stdout, header, "records list header")
	}
	mustContain(t, stdout, "rec-1", "record id")
	mustContain(t, stdout, "www", "rr")
	mustContain(t, stdout, "1.2.3.4", "value")
}

func TestDomainRecordsCreateUpdateDelete(t *testing.T) {
	t.Run("create requires --yes, required flags and builds path/body", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, dnsRecordFixture
		})
		code, _, _ := runCLI(t, app, "", "domains", "records", "create", "example.com",
			"--rr", "www", "--type", "A", "--value", "1.2.3.4")
		if code != 2 || log.count() != 0 {
			t.Fatalf("create without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		for _, missing := range [][]string{
			{"--type", "A", "--value", "1.2.3.4"},
			{"--rr", "www", "--value", "1.2.3.4"},
			{"--rr", "www", "--type", "A"},
		} {
			args := append([]string{"domains", "records", "create", "example.com"}, missing...)
			args = append(args, "--yes")
			code, _, _ = runCLI(t, app, "", args...)
			if code != 2 || log.count() != 0 {
				t.Fatalf("create missing flags %v exit = %d requests = %d, want 2/0", missing, code, log.count())
			}
		}

		code, stdout, stderr := runCLI(t, app, "", "domains", "records", "create", "example.com",
			"--rr", "www", "--type", "A", "--value", "1.2.3.4",
			"--ttl", "900", "--priority", "10", "--line", "telecom",
			"--channel-id", "dc-1", "--yes")
		if code != 0 {
			t.Fatalf("create exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPost || call.Path != "/api/domains/example.com/records" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["rr"] != "www" || body["type"] != "A" || body["value"] != "1.2.3.4" {
			t.Fatalf("body = %#v", body)
		}
		if body["ttl"] != float64(900) || body["priority"] != float64(10) ||
			body["line"] != "telecom" || body["channelId"] != "dc-1" {
			t.Fatalf("body = %#v", body)
		}
		mustContain(t, stdout, "rec-1", "create record output")

		// Defaults: ttl=600, priority=0, line=default; no channelId.
		app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, dnsRecordFixture
		})
		code, _, stderr = runCLI(t, app2, "", "domains", "records", "create", "example.com",
			"--rr", "www", "--type", "A", "--value", "1.2.3.4", "--yes")
		if code != 0 {
			t.Fatalf("create with defaults exit = %d\nstderr=%s", code, stderr)
		}
		body2 := decodeCallBody(t, log2.snapshot()[0].Body)
		if body2["ttl"] != float64(600) || body2["priority"] != float64(0) || body2["line"] != "default" {
			t.Fatalf("body = %#v", body2)
		}
		if _, ok := body2["channelId"]; ok {
			t.Fatalf("create without --channel-id must not send channelId: %#v", body2)
		}
	})

	t.Run("ttl flag must be 600–86400", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusCreated, dnsRecordFixture
		})
		for _, ttl := range []string{"599", "86401"} {
			code, _, stderr := runCLI(t, app, "", "domains", "records", "create", "example.com",
				"--rr", "www", "--type", "A", "--value", "1.2.3.4", "--ttl", ttl, "--yes")
			if code != 2 || log.count() != 0 {
				t.Fatalf("create --ttl %s exit = %d requests = %d, want 2/0\nstderr=%s", ttl, code, log.count(), stderr)
			}
			mustContain(t, stderr, "600–86400", "ttl range message")
			code, _, stderr = runCLI(t, app, "", "domains", "records", "update", "rec-1",
				"--rr", "www", "--type", "A", "--value", "1.2.3.4", "--ttl", ttl, "--yes")
			if code != 2 || log.count() != 0 {
				t.Fatalf("update --ttl %s exit = %d requests = %d, want 2/0\nstderr=%s", ttl, code, log.count(), stderr)
			}
			mustContain(t, stderr, "600–86400", "ttl range message")
		}
		// Boundaries accepted.
		for _, ttl := range []string{"600", "86400"} {
			code, _, stderr := runCLI(t, app, "", "domains", "records", "create", "example.com",
				"--rr", "www", "--type", "A", "--value", "1.2.3.4", "--ttl", ttl, "--yes")
			if code != 0 {
				t.Fatalf("create --ttl %s exit = %d\nstderr=%s", ttl, code, stderr)
			}
		}
		// Update without --ttl omits the field entirely.
		before := log.count()
		code, _, stderr := runCLI(t, app, "", "domains", "records", "update", "rec-1",
			"--rr", "www", "--type", "A", "--value", "1.2.3.4", "--yes")
		if code != 0 {
			t.Fatalf("update without --ttl exit = %d\nstderr=%s", code, stderr)
		}
		body := decodeCallBody(t, log.snapshot()[before].Body)
		if _, ok := body["ttl"]; ok {
			t.Fatalf("update without --ttl must omit ttl: %#v", body)
		}
	})

	t.Run("help mentions ttl range", func(t *testing.T) {
		app, _ := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, dnsRecordFixture
		})
		_, stdout, stderr := runCLI(t, app, "", "domains", "records", "create", "--help")
		mustContain(t, stdout+stderr, "TTL 秒（600–86400，默认 600）", "create help ttl range")
		_, stdout, stderr = runCLI(t, app, "", "domains", "records", "update", "--help")
		mustContain(t, stdout+stderr, "TTL 秒（显式提供须 600–86400；省略保持原记录值）", "update help ttl range")
	})

	t.Run("path segments are escaped", func(t *testing.T) {
		if got := domainsPath("records", "a/b", "c d"); got != "/api/domains/records/a%2Fb/c%20d" {
			t.Fatalf("domainsPath = %q", got)
		}
		if got := domainsPath("example.com", "records"); got != "/api/domains/example.com/records" {
			t.Fatalf("domainsPath = %q", got)
		}
	})

	t.Run("update requires --yes and sends PUT body", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, dnsRecordFixture
		})
		code, _, _ := runCLI(t, app, "", "domains", "records", "update", "rec-1",
			"--rr", "www", "--type", "A", "--value", "5.6.7.8")
		if code != 2 || log.count() != 0 {
			t.Fatalf("update without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		// Missing required flags → usage error.
		code, _, _ = runCLI(t, app, "", "domains", "records", "update", "rec-1",
			"--rr", "www", "--yes")
		if code != 2 || log.count() != 0 {
			t.Fatalf("update missing flags exit = %d requests = %d, want 2/0", code, log.count())
		}
		code, stdout, stderr := runCLI(t, app, "", "domains", "records", "update", "rec-1",
			"--rr", "www", "--type", "CNAME", "--value", "target.example.com",
			"--ttl", "1200", "--priority", "5", "--line", "unicom",
			"--channel-id", "dc-2", "--yes")
		if code != 0 {
			t.Fatalf("update exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodPut || call.Path != "/api/domains/records/rec-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		body := decodeCallBody(t, call.Body)
		if body["rr"] != "www" || body["type"] != "CNAME" || body["value"] != "target.example.com" {
			t.Fatalf("body = %#v", body)
		}
		if body["ttl"] != float64(1200) || body["priority"] != float64(5) ||
			body["line"] != "unicom" || body["channelId"] != "dc-2" {
			t.Fatalf("body = %#v", body)
		}
		mustContain(t, stdout, "rec-1", "update record output")
	})

	t.Run("delete requires --yes and carries channelId query", func(t *testing.T) {
		app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true}`
		})
		code, _, _ := runCLI(t, app, "", "domains", "records", "delete", "rec-1")
		if code != 2 || log.count() != 0 {
			t.Fatalf("delete without --yes exit = %d requests = %d, want 2/0", code, log.count())
		}
		code, stdout, stderr := runCLI(t, app, "", "domains", "records", "delete", "rec-1",
			"--channel-id", "dc-1", "--yes")
		if code != 0 {
			t.Fatalf("delete exit = %d\nstderr=%s", code, stderr)
		}
		call := log.snapshot()[0]
		if call.Method != http.MethodDelete || call.Path != "/api/domains/records/rec-1" {
			t.Fatalf("call = %s %s", call.Method, call.Path)
		}
		if call.Query.Get("channelId") != "dc-1" {
			t.Fatalf("query = %s", call.Query.Encode())
		}
		mustContain(t, stdout, "true", "delete ok output")

		// Without --channel-id: no channelId in query.
		app2, log2 := newCallLogApp(t, func(int, httpCall) (int, string) {
			return http.StatusOK, `{"ok":true}`
		})
		code, _, stderr = runCLI(t, app2, "", "domains", "records", "delete", "rec-1", "--yes")
		if code != 0 {
			t.Fatalf("delete without channel exit = %d\nstderr=%s", code, stderr)
		}
		if _, ok := log2.snapshot()[0].Query["channelId"]; ok {
			t.Fatalf("delete without --channel-id must not send channelId: %s", log2.snapshot()[0].Query.Encode())
		}
	})
}
