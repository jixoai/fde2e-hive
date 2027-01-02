package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeState(t *testing.T) {
	cases := map[string]string{
		"Running":      StateRunning,
		"running":      StateRunning,
		"Stopped":      StateStopped,
		"Starting":     StateStarting,
		"Rebooting":    StateStarting,
		"Initializing": StateStarting,
		"Stopping":     StateStopping,
		"Install Fail": StateUnknown,
		"":             StateUnknown,
		"weird":        StateUnknown,
	}
	for raw, want := range cases {
		if got := NormalizeState(raw); got != want {
			t.Errorf("NormalizeState(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestDecodeFlexListArrayAndObjectShapes(t *testing.T) {
	type item struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	idOf := func(i item) string { return i.ID }

	cases := []struct {
		name string
		raw  string
		want []string
	}{
		{"array", `[{"id":"a","name":"A"},{"id":"b","name":"B"}]`, []string{"a", "b"}},
		{"single object", `{"id":"a","name":"A"}`, []string{"a"}},
		{"wrapped object", `{"ItemSet":[{"id":"a","name":"A"}]}`, []string{"a"}},
		{"null", `null`, nil},
		{"empty array", `[]`, []string{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			items, err := decodeFlexList[item](json.RawMessage(tc.raw), []string{"ItemSet", "Items"}, idOf)
			if err != nil {
				t.Fatalf("decodeFlexList error = %v", err)
			}
			got := make([]string, 0, len(items))
			for _, it := range items {
				got = append(got, it.ID)
			}
			if strings.Join(got, ",") != strings.Join(tc.want, ",") {
				t.Errorf("ids = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseULHostInstancesArrayAndObject(t *testing.T) {
	instance := `{
		"ULHostId": "ulhost-abc",
		"Name": "hk-01",
		"State": "Running",
		"Zone": "hk-02",
		"CPU": 2,
		"Memory": 4096,
		"CreateTime": 1700000000,
		"IPSet": [
			{"IP": "10.0.0.5", "Type": "Private"},
			{"IP": "203.0.113.9", "Type": "Bgp"}
		],
		"DiskSet": [
			{"DiskType": "CLOUD_RSSD", "Type": "Boot", "IsBoot": "True", "Size": 40},
			{"DiskType": "CLOUD_SSD", "Type": "Data", "IsBoot": "False", "Size": 100}
		]
	}`
	for name, body := range map[string]string{
		"array":  `{"RetCode":0,"TotalCount":1,"ULHostInstanceSets":[` + instance + `]}`,
		"object": `{"RetCode":0,"TotalCount":1,"ULHostInstanceSets":` + instance + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			items, total, err := parseUCloudULHostInstances(json.RawMessage(body))
			if err != nil {
				t.Fatalf("parse error = %v", err)
			}
			if total != 1 || len(items) != 1 {
				t.Fatalf("total=%d items=%d, want 1/1", total, len(items))
			}
			got := items[0].toInstance("hk")
			if got.ID != "ulhost-abc" || got.Name != "hk-01" || got.Kind != KindULightHost || got.Region != "hk" || got.Zone != "hk-02" {
				t.Errorf("instance = %+v", got)
			}
			if got.State != StateRunning {
				t.Errorf("state = %q, want running", got.State)
			}
			if len(got.PrivateIPs) != 1 || got.PrivateIPs[0] != "10.0.0.5" {
				t.Errorf("privateIps = %v", got.PrivateIPs)
			}
			if len(got.PublicIPs) != 1 || got.PublicIPs[0] != "203.0.113.9" {
				t.Errorf("publicIps = %v", got.PublicIPs)
			}
			if got.Specs.CPU != 2 || got.Specs.MemoryGb != 4 || got.Specs.DiskGb != 40 || got.Specs.DiskType != "CLOUD_RSSD" {
				t.Errorf("specs = %+v, want cpu2 mem4 disk40 CLOUD_RSSD", got.Specs)
			}
			if got.CreatedAt.Unix() != 1700000000 {
				t.Errorf("createdAt = %v", got.CreatedAt)
			}
		})
	}
}

func TestParseUHostInstancesArrayAndObject(t *testing.T) {
	instance := `{
		"UHostId": "uhost-xyz",
		"Name": "bj-01",
		"State": "Stopped",
		"Zone": "cn-bj2-02",
		"CPU": 4,
		"Memory": 8192,
		"IPSet": [{"IP": "10.1.0.7", "Type": "Private"}],
		"DiskSet": [{"DiskType": "CLOUD_SSD", "Type": "Boot", "Size": 60}]
	}`
	for name, body := range map[string]string{
		"array":  `{"RetCode":0,"TotalCount":1,"UHostSet":[` + instance + `]}`,
		"object": `{"RetCode":0,"TotalCount":1,"UHostSet":` + instance + `}`,
	} {
		t.Run(name, func(t *testing.T) {
			items, _, err := parseUCloudUHostInstances(json.RawMessage(body))
			if err != nil {
				t.Fatalf("parse error = %v", err)
			}
			if len(items) != 1 {
				t.Fatalf("items = %d, want 1", len(items))
			}
			got := items[0].toInstance("cn-bj2")
			if got.ID != "uhost-xyz" || got.Kind != KindUHost || got.State != StateStopped || got.Specs.CPU != 4 || got.Specs.MemoryGb != 8 || got.Specs.DiskGb != 60 || got.Specs.DiskType != "CLOUD_SSD" {
				t.Errorf("instance = %+v", got)
			}
			if len(got.PrivateIPs) != 1 || got.PrivateIPs[0] != "10.1.0.7" || len(got.PublicIPs) != 0 {
				t.Errorf("ips private=%v public=%v", got.PrivateIPs, got.PublicIPs)
			}
		})
	}
}

func TestParseRegionsDedupAndBothKeys(t *testing.T) {
	raw := json.RawMessage(`{"RetCode":0,"Action":"GetRegionResponse","Regions":[{"Region":"cn-bj2","RegionId":1},{"Region":"hk","RegionId":2},{"Region":"cn-bj2","RegionId":1},{"Region":"  hk  "}]}`)
	regions, err := parseUCloudRegions(raw)
	if err != nil {
		t.Fatalf("parseUCloudRegions error = %v", err)
	}
	if strings.Join(regions, ",") != "cn-bj2,hk" {
		t.Errorf("regions = %v, want [cn-bj2 hk]", regions)
	}
	legacy := json.RawMessage(`{"RetCode":0,"RegionSet":[{"Region":"cn-sh2"}]}`)
	regions, err = parseUCloudRegions(legacy)
	if err != nil || len(regions) != 1 || regions[0] != "cn-sh2" {
		t.Errorf("legacy regions = %v, err=%v", regions, err)
	}
}

func TestUCloudLifecycleActionMapping(t *testing.T) {
	cases := []struct {
		kind, action string
		wantAction   string
		wantParam    string
	}{
		{KindULightHost, ActionStart, "StartULHostInstance", "ULHostId"},
		{KindULightHost, ActionStop, "StopULHostInstance", "ULHostId"},
		{KindULightHost, ActionReboot, "RebootULHostInstance", "ULHostId"},
		{KindUHost, ActionStart, "StartUHostInstance", "UHostId"},
		{KindUHost, ActionStop, "StopUHostInstance", "UHostId"},
		{KindUHost, ActionReboot, "RebootUHostInstance", "UHostId"},
	}
	for _, tc := range cases {
		action, param, err := ucloudLifecycleAction(tc.kind, tc.action)
		if err != nil {
			t.Errorf("(%s,%s) error = %v", tc.kind, tc.action, err)
			continue
		}
		if action != tc.wantAction || param != tc.wantParam {
			t.Errorf("(%s,%s) = %s/%s, want %s/%s", tc.kind, tc.action, action, param, tc.wantAction, tc.wantParam)
		}
	}
	for _, tc := range []struct{ kind, action string }{
		{KindULightHost, "delete"},
		{KindUHost, "reinstall"},
		{"ephemeral", ActionStart},
	} {
		if _, _, err := ucloudLifecycleAction(tc.kind, tc.action); err == nil {
			t.Errorf("(%s,%s) must be refused", tc.kind, tc.action)
		}
	}
}

func TestUCloudProviderListAndAct(t *testing.T) {
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		action := r.PostForm.Get("Action")
		region := r.PostForm.Get("Region")
		calls = append(calls, action+"@"+region)
		if r.PostForm.Get("PublicKey") == "" || r.PostForm.Get("Signature") == "" {
			t.Errorf("unsigned request: %v", r.PostForm)
		}
		switch action {
		case "DescribeULHostInstance":
			_, _ = w.Write([]byte(`{"RetCode":0,"TotalCount":1,"ULHostInstanceSets":[{"ULHostId":"uh-1","Name":"hk-02","State":"Running","Zone":"hk-02","CPU":2,"Memory":4096,"IPSet":[{"IP":"10.0.0.8","Type":"Private"}],"DiskSet":[{"DiskType":"CLOUD_RSSD","Type":"Boot","Size":40}]}]}`))
		case "DescribeUHostInstance":
			_, _ = w.Write([]byte(`{"RetCode":0,"TotalCount":0,"UHostSet":[]}`))
		case "StartULHostInstance":
			_, _ = w.Write([]byte(`{"RetCode":0,"Action":"StartULHostInstanceResponse","ULHostId":"uh-1"}`))
		default:
			t.Errorf("unexpected action %s", action)
			_, _ = w.Write([]byte(`{"RetCode":140,"Message":"unsupported"}`))
		}
	}))
	defer srv.Close()

	p := NewUCloudProvider(UCloudConfig{AccessKeyID: "fake-ak", AccessKeySecret: "fake-sk", BaseURL: srv.URL})
	if !p.Configured() || p.ID() != ProviderUCloud || p.Name() != "UCloud" {
		t.Fatal("provider identity mismatch")
	}
	instances, err := p.ListInstances(context.Background(), "hk")
	if err != nil {
		t.Fatalf("ListInstances error = %v", err)
	}
	if len(instances) != 1 || instances[0].Provider != ProviderUCloud || instances[0].Region != "hk" || instances[0].Kind != KindULightHost {
		t.Errorf("instances = %+v", instances)
	}
	if instances[0].PrivateIPs == nil || instances[0].PublicIPs == nil {
		t.Error("ip slices must be non-nil")
	}

	if err := p.Act(context.Background(), ActInput{Kind: KindULightHost, Region: "hk", InstanceID: "uh-1", Action: ActionStart, Confirm: true}); err != nil {
		t.Fatalf("Act error = %v", err)
	}
	// Confirm is required at the provider too.
	err = p.Act(context.Background(), ActInput{Kind: KindULightHost, Region: "hk", InstanceID: "uh-1", Action: ActionStop})
	var cloudErr *Error
	if !errors.As(err, &cloudErr) || cloudErr.Code != "confirm_required" {
		t.Fatalf("Act without confirm = %v, want confirm_required", err)
	}
	// Destructive / unsupported actions never reach the network.
	for _, tc := range []ActInput{
		{Kind: KindUHost, Region: "hk", InstanceID: "u", Action: "delete", Confirm: true},
		{Kind: "other", Region: "hk", InstanceID: "u", Action: ActionStart, Confirm: true},
	} {
		if err := p.Act(context.Background(), tc); !errors.As(err, &cloudErr) {
			t.Errorf("Act(%+v) = %v, want provider error", tc, err)
		}
	}
	if len(calls) != 3 {
		t.Errorf("calls = %v, want 3 upstream requests (describe ulhost, describe uhost, start)", calls)
	}
}

func TestUCloudProviderNotConfigured(t *testing.T) {
	p := NewUCloudProvider(UCloudConfig{})
	if p.Configured() {
		t.Fatal("provider with no keys must not be configured")
	}
	if _, err := p.Regions(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Regions error = %v, want ErrNotConfigured", err)
	}
	if _, err := p.ListInstances(context.Background(), "hk"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("ListInstances error = %v, want ErrNotConfigured", err)
	}
	if err := p.Act(context.Background(), ActInput{Kind: KindUHost, Region: "hk", InstanceID: "x", Action: ActionStart, Confirm: true}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("Act error = %v, want ErrNotConfigured", err)
	}
}

func TestUCloudProviderRegionsDiscoveryAndCache(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.PostForm.Get("Action") != "GetRegion" {
			t.Errorf("unexpected action %s", r.PostForm.Get("Action"))
		}
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write([]byte(`{"RetCode":0,"Regions":[{"Region":"cn-bj2"},{"Region":"hk"},{"Region":"hk"}]}`))
	}))
	defer srv.Close()
	p := NewUCloudProvider(UCloudConfig{AccessKeyID: "fake-ak", AccessKeySecret: "fake-sk", BaseURL: srv.URL})
	regions, err := p.Regions(context.Background())
	if err != nil || strings.Join(regions, ",") != "cn-bj2,hk" {
		t.Fatalf("Regions = %v err=%v", regions, err)
	}
	if _, err := p.Regions(context.Background()); err != nil {
		t.Fatalf("cached Regions error = %v", err)
	}
	if hits != 1 {
		t.Errorf("GetRegion hits = %d, want 1 (cached)", hits)
	}
}

// fakeProvider is a scripted Provider for aggregate tests.
type fakeProvider struct {
	id         string
	configured bool
	regions    []string
	regionErr  error
	list       map[string][]Instance
	listErr    map[string]error
	actErr     error
	actCalls   []ActInput
}

func (f *fakeProvider) ID() string       { return f.id }
func (f *fakeProvider) Name() string     { return f.id }
func (f *fakeProvider) Configured() bool { return f.configured }
func (f *fakeProvider) Regions(context.Context) ([]string, error) {
	if f.regionErr != nil {
		return nil, f.regionErr
	}
	return f.regions, nil
}
func (f *fakeProvider) ListInstances(_ context.Context, region string) ([]Instance, error) {
	if err := f.listErr[region]; err != nil {
		return nil, err
	}
	return f.list[region], nil
}
func (f *fakeProvider) Act(_ context.Context, in ActInput) error {
	f.actCalls = append(f.actCalls, in)
	return f.actErr
}

func TestAggregatePartialRegionFailure(t *testing.T) {
	fp := &fakeProvider{
		id: ProviderUCloud, configured: true,
		regions: []string{"cn-bj2", "hk", "cn-sh2", "gz"},
		list: map[string][]Instance{
			"hk":     {{ID: "ul-1", Kind: KindULightHost, State: StateRunning}},
			"cn-sh2": {{ID: "uh-2", Kind: KindUHost, State: StateStopped}},
		},
		listErr: map[string]error{
			"cn-bj2": &Error{Provider: ProviderUCloud, Code: "retcode_240", Message: "no permission"},
			"gz":     errors.New("raw upstream leak text"),
		},
	}
	inv, err := Aggregate(context.Background(), fp, AggregateOptions{Concurrency: 2})
	if err != nil {
		t.Fatalf("Aggregate error = %v", err)
	}
	if inv.ScannedRegions != 4 {
		t.Errorf("scannedRegions = %d, want 4", inv.ScannedRegions)
	}
	if len(inv.Items) != 2 {
		t.Fatalf("items = %d, want 2", len(inv.Items))
	}
	if inv.Items[0].ID != "uh-2" || inv.Items[0].Provider != ProviderUCloud || inv.Items[0].Region != "cn-sh2" || inv.Items[0].Kind != KindUHost {
		t.Errorf("first item = %+v", inv.Items[0])
	}
	if inv.Items[1].ID != "ul-1" || inv.Items[1].Region != "hk" || inv.Items[1].Provider != ProviderUCloud {
		t.Errorf("second item = %+v", inv.Items[1])
	}
	if inv.Items[1].PrivateIPs == nil || inv.Items[1].PublicIPs == nil {
		t.Error("aggregate must normalize nil ip slices to []")
	}
	if len(inv.Errors) != 2 {
		t.Fatalf("errors = %+v, want 2", inv.Errors)
	}
	if inv.Errors[0].Region != "cn-bj2" || inv.Errors[0].Code != "retcode_240" {
		t.Errorf("errors[0] = %+v, want cn-bj2/retcode_240", inv.Errors[0])
	}
	if inv.Errors[1].Region != "gz" || inv.Errors[1].Code != "provider_error" {
		t.Errorf("errors[1] = %+v, want gz/provider_error (raw text never propagated)", inv.Errors[1])
	}
	for _, e := range inv.Errors {
		if strings.Contains(e.Code, "raw upstream") {
			t.Errorf("errors leaked upstream text: %+v", inv.Errors)
		}
	}
}

func TestAggregateDiscoveryFailureAndNotConfigured(t *testing.T) {
	fp := &fakeProvider{id: ProviderUCloud, configured: true, regionErr: &Error{Provider: ProviderUCloud, Code: "transport_error", Message: "no route"}}
	if _, err := Aggregate(context.Background(), fp, AggregateOptions{}); err == nil {
		t.Fatal("Aggregate must fail when region discovery fails")
	}
	fp = &fakeProvider{id: ProviderUCloud, configured: false}
	if _, err := Aggregate(context.Background(), fp, AggregateOptions{}); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("Aggregate not-configured error = %v", err)
	}
	// Explicit regions bypass discovery.
	fp = &fakeProvider{
		id: ProviderUCloud, configured: true,
		regionErr: errors.New("must not be called"),
		list:      map[string][]Instance{"cn-bj2": {{ID: "x"}}},
	}
	inv, err := Aggregate(context.Background(), fp, AggregateOptions{Regions: []string{"cn-bj2", "cn-bj2", " "}})
	if err != nil || inv.ScannedRegions != 1 || len(inv.Items) != 1 {
		t.Fatalf("explicit regions aggregate = %+v err=%v", inv, err)
	}
}

func TestAggregateBoundedConcurrency(t *testing.T) {
	var inFlight, peak int32
	p := &blockingProvider{delay: 30 * time.Millisecond}
	p.onStart = func() {
		cur := atomic.AddInt32(&inFlight, 1)
		for {
			old := atomic.LoadInt32(&peak)
			if cur <= old || atomic.CompareAndSwapInt32(&peak, old, cur) {
				break
			}
		}
	}
	p.onDone = func() { atomic.AddInt32(&inFlight, -1) }
	_, err := Aggregate(context.Background(), p, AggregateOptions{Concurrency: 4})
	if err != nil {
		t.Fatalf("Aggregate error = %v", err)
	}
	if peak > 4 {
		t.Errorf("peak concurrency = %d, want <= 4", peak)
	}
}

type blockingProvider struct {
	delay   time.Duration
	onStart func()
	onDone  func()
}

func (b *blockingProvider) ID() string       { return ProviderUCloud }
func (b *blockingProvider) Name() string     { return ProviderUCloud }
func (b *blockingProvider) Configured() bool { return true }
func (b *blockingProvider) Regions(context.Context) ([]string, error) {
	return []string{"r1", "r2", "r3", "r4", "r5", "r6"}, nil
}
func (b *blockingProvider) ListInstances(context.Context, string) ([]Instance, error) {
	b.onStart()
	time.Sleep(b.delay)
	b.onDone()
	return nil, nil
}
func (b *blockingProvider) Act(context.Context, ActInput) error { return nil }

func TestUCloudProviderPaginatesOver100(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.PostForm.Get("Action") {
		case "DescribeUHostInstance":
			_, _ = w.Write([]byte(`{"RetCode":0,"TotalCount":0,"UHostSet":[]}`))
			return
		case "DescribeULHostInstance":
		default:
			t.Errorf("unexpected action %s", r.PostForm.Get("Action"))
		}
		offset, _, _ := strings.Cut(r.PostForm.Get("Offset"), ".")
		if offset == "0" {
			items := make([]string, 100)
			for i := range items {
				items[i] = `{"ULHostId":"uh-p1-` + fmt.Sprint(i) + `","Name":"p1-` + fmt.Sprint(i) + `","State":"Running","Zone":"hk-02","CPU":2,"Memory":2048}`
			}
			atomic.AddInt32(&calls, 1)
			_, _ = w.Write([]byte(`{"RetCode":0,"TotalCount":101,"ULHostInstanceSets":[` + strings.Join(items, ",") + `]}`))
			return
		}
		atomic.AddInt32(&calls, 1)
		_, _ = w.Write([]byte(`{"RetCode":0,"TotalCount":101,"ULHostInstanceSets":[{"ULHostId":"uh-p2-0","Name":"p2-0","State":"Stopped","Zone":"hk-02","CPU":2,"Memory":2048}]}`))
	}))
	defer srv.Close()
	p := NewUCloudProvider(UCloudConfig{AccessKeyID: "fake-ak", AccessKeySecret: "fake-sk", BaseURL: srv.URL})
	instances, err := p.ListInstances(context.Background(), "hk")
	if err != nil {
		t.Fatalf("ListInstances error = %v", err)
	}
	if len(instances) != 101 {
		t.Fatalf("len(instances) = %d, want 101 (100 + 1 across 2 pages)", len(instances))
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Errorf("Describe calls = %d, want 2 pages", calls)
	}
}
