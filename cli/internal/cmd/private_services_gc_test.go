package cmd

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceArtifactCleanerRemovesOnlyOldRecognizedFilesInBoundedBatches(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	cleaner, err := newServiceArtifactCleaner(app, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer cleaner.close()
	if err := ensurePrivateDirectory(cleaner.workDir); err != nil {
		t.Fatal(err)
	}

	oldTime := time.Now().Add(-serviceLocalArtifactRetention - time.Hour)
	oldFiles := make([]string, serviceLocalGCBatchSize+6)
	for i := range oldFiles {
		name := serviceArtifactTestID(i) + ".output"
		oldFiles[i] = name
		path := filepath.Join(cleaner.workDir, name)
		if err := os.WriteFile(path, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	recentPath := filepath.Join(cleaner.workDir, serviceDeviceFixture+".output")
	if err := os.WriteFile(recentPath, []byte("recent"), 0o600); err != nil {
		t.Fatal(err)
	}
	strangePath := filepath.Join(cleaner.workDir, "notes.txt")
	if err := os.WriteFile(strangePath, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}

	var totalRemoved int
	for cleaner.dir == nil || totalRemoved < len(oldFiles) {
		removed, err := cleaner.cleanBatch(time.Now(), serviceLocalGCBatchSize)
		if err != nil {
			t.Fatal(err)
		}
		if removed > serviceLocalGCBatchSize {
			t.Fatalf("GC batch removed %d files, exceeding limit", removed)
		}
		totalRemoved += removed
		if cleaner.dir == nil {
			break
		}
	}
	if totalRemoved != len(oldFiles) {
		t.Fatalf("GC removed %d old artifacts, want %d", totalRemoved, len(oldFiles))
	}
	for _, path := range []string{recentPath, strangePath} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("unexpired or unrelated file %q was removed: %v", path, err)
		}
	}
	if isPrivateServiceJobArtifactName("../"+serviceIDFixture+".output") || isPrivateServiceJobArtifactName("not-a-uuid.output") || isPrivateServiceJobArtifactName(serviceIDFixture+".private") {
		t.Fatal("artifact filename validator accepted a path or unknown suffix")
	}
}

func TestServiceArtifactCleanerRemovesSymlinkWithoutFollowingIt(t *testing.T) {
	if runtimeGOOS() == "windows" {
		t.Skip("symlink creation requires platform-specific privileges on Windows")
	}
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	cleaner, err := newServiceArtifactCleaner(app, "default")
	if err != nil {
		t.Fatal(err)
	}
	defer cleaner.close()
	if err := ensurePrivateDirectory(cleaner.workDir); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cleaner.workDir, serviceIDFixture+".output")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	removed, err := cleaner.cleanBatch(time.Now(), serviceLocalGCBatchSize)
	if err != nil || removed != 1 {
		t.Fatalf("symlink cleanup removed=%d error=%v", removed, err)
	}
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("artifact symlink still exists, stat error=%v", err)
	}
	if data, err := os.ReadFile(outside); err != nil || string(data) != "keep" {
		t.Fatalf("symlink target changed: %q, %v", data, err)
	}
}

func serviceArtifactTestID(index int) string {
	return fmt.Sprintf("%08x-0000-0000-0000-%012x", index+1, index+1)
}

func TestServiceWorkingDirectoryRejectsSymlinkAndNonDirectory(t *testing.T) {
	root := t.TempDir()
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	real = filepath.Join(real, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := validateServiceWorkingDirectoryPath(real); err != nil {
		t.Fatalf("canonical working directory rejected: %v", err)
	}
	link := filepath.Join(root, "link")
	if runtimeGOOS() != "windows" {
		if err := os.Symlink(real, link); err != nil {
			t.Fatal(err)
		}
		if err := validateServiceWorkingDirectoryPath(link); err == nil {
			t.Fatal("working directory accepted a symlink path")
		}
	}
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateServiceWorkingDirectoryPath(file); err == nil {
		t.Fatal("working directory accepted a regular file")
	}
}

func TestPrivateServiceTaskIDsAreValidatedBeforePathConstruction(t *testing.T) {
	for _, id := range []string{"../escape", "not-a-uuid", "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee/child"} {
		err := processPrivateServiceJob(context.Background(), nil, nil, serviceEventMessage{
			Type: "job", JobID: id, ServiceID: serviceIDFixture, LeaseToken: "lease",
		}, nil)
		if err == nil {
			t.Errorf("processPrivateServiceJob accepted job ID %q", id)
		}
	}
}

func TestCommandPresetAcceptsTypedTarInputAndUseParserKeepsIdempotencyKey(t *testing.T) {
	format, err := localInputFormat("./release.tar", "command")
	if err != nil || format != "tar" {
		t.Fatalf("command tar input format=%q error=%v", format, err)
	}
	if !servicePresetAcceptsFormat("command", "tar") || servicePresetAcceptsFormat("android-sign", "tar") || servicePresetAcceptsFormat("apple-sign", "tar") {
		t.Fatal("typed tar format does not match the command-only service contract")
	}
	const key = "service-use-idem-0123456789"
	name, input, device, idempotencyKey, args, err := parsePrivateServiceUseArgsWithKey(nil, []string{
		"build", "--input", "./release.tar", "--device", serviceDeviceFixture,
		"--idempotency-key", key, "--", "--label", "nightly",
	})
	if err != nil {
		t.Fatal(err)
	}
	if name != "build" || input != "./release.tar" || device != serviceDeviceFixture || idempotencyKey != key || strings.Join(args, "|") != "--label|nightly" {
		t.Fatalf("parsed use request = %q %q %q %q %#v", name, input, device, idempotencyKey, args)
	}
}

func TestPrivateServiceCommandRunsFromRecordedWorkingDirectory(t *testing.T) {
	if runtimeGOOS() == "windows" {
		t.Skip("uses the POSIX pwd utility")
	}
	const jobID = "dddddddd-eeee-ffff-0000-111111111111"
	var reportActions []string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+jobID+"/report" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		reportActions = append(reportActions, body["action"].(string))
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	workingDirectory := filepath.Join(t.TempDir(), "provider-work")
	if err := os.Mkdir(workingDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	workingDirectory, err := filepath.EvalSymlinks(workingDirectory)
	if err != nil {
		t.Fatal(err)
	}
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "provider-secret", Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "pwd", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{"/bin/pwd"}, WorkingDirectory: workingDirectory, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	const lease = "provider-job-lease-token"
	event := serviceEventMessage{
		Type: "job", JobID: jobID, ServiceID: serviceIDFixture,
		Preset: "command", LeaseToken: lease, InputFormat: "bin", InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]),
	}
	if err := processPrivateServiceJob(context.Background(), auth, device, event, app); err != nil {
		t.Fatalf("process command job: %v", err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	outputBytes, err := os.ReadFile(filepath.Join(workDir, event.JobID+".output"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(outputBytes)) != workingDirectory {
		t.Fatalf("command ran from %q, want recorded directory %q", strings.TrimSpace(string(outputBytes)), workingDirectory)
	}
	if strings.Join(reportActions, ",") != "accepted,succeeded" {
		t.Fatalf("job reports = %#v", reportActions)
	}
}
