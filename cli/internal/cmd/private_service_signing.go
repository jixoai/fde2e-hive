package cmd

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

const (
	androidSigningTimeout = 3 * time.Minute
	appleSigningTimeout   = 6 * time.Hour
	androidPasswordEnv    = "HIVE_ANDROID_SIGNING_PASSWORD"
)

var errAppleNotaryRejected = errors.New("Apple notarization was not accepted")

var signingAliasPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var apkSignerSHA256Pattern = regexp.MustCompile(`(?m)^(?:V[0-9]+(?:\.[0-9]+)* )?Signer(?: #[0-9]+|:?\s+\([^\n]+\)) certificate SHA-256 digest: ((?:[0-9a-fA-F]{2}:){31}[0-9a-fA-F]{2}|[0-9a-fA-F]{64})\s*$`)

func parseAPKSignerSHA256Fingerprints(output string) []string {
	matches := apkSignerSHA256Pattern.FindAllStringSubmatch(output, -1)
	fingerprints := make([]string, 0, len(matches))
	for _, match := range matches {
		fingerprints = append(fingerprints, strings.ToLower(strings.ReplaceAll(match[1], ":", "")))
	}
	return fingerprints
}

// androidSigningBundle points only to provider-local files. The password file
// is mode 0600, and the keystore itself is never sent to Hive or to a caller.
type androidSigningBundle struct {
	KeystorePath               string
	PasswordPath               string
	Alias                      string
	LineagePath                string
	ExpectedPackageID          string
	ExpectedFingerprint        string
	AllowedLineageFingerprints []string
	LineageSignerKeystorePath  string
	LineageSignerPasswordPath  string
	LineageSignerAlias         string
	// SmokeAPK asks for an apksim run before the signed artifact is published.
	SmokeAPK bool
}

// createAndroidSigningBundle creates a local PKCS#12 keystore on first use.
// keytool receives the random password through its env-reference option, never
// through argv. Both artifacts stay beneath a private 0700 directory.
func createAndroidSigningBundle(ctx context.Context, directory, alias string) (androidSigningBundle, error) {
	var bundle androidSigningBundle
	if !signingAliasPattern.MatchString(alias) {
		return bundle, fmt.Errorf("Android key alias is invalid")
	}
	dir, err := ensurePrivateSigningDirectory(directory)
	if err != nil {
		return bundle, err
	}
	keystorePath := filepath.Join(dir, "android-signing.p12")
	passwordPath := filepath.Join(dir, "android-signing.password")
	if err := requireSigningPathAbsent(keystorePath); err != nil {
		return bundle, err
	}
	if err := requireSigningPathAbsent(passwordPath); err != nil {
		return bundle, err
	}
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		return bundle, fmt.Errorf("Android signing needs keytool from a JDK")
	}

	randomPassword := make([]byte, 32)
	if _, err := rand.Read(randomPassword); err != nil {
		return bundle, fmt.Errorf("generate Android signing secret")
	}
	password := base64.RawURLEncoding.EncodeToString(randomPassword)
	for i := range randomPassword {
		randomPassword[i] = 0
	}

	workDir, err := os.MkdirTemp(dir, ".android-keystore-*")
	if err != nil {
		return bundle, fmt.Errorf("create private Android key workspace")
	}
	if err := os.Chmod(workDir, 0o700); err != nil {
		_ = os.RemoveAll(workDir)
		return bundle, fmt.Errorf("protect Android key workspace")
	}
	if _, err := ensurePrivateSigningDirectory(workDir); err != nil {
		_ = os.RemoveAll(workDir)
		return bundle, err
	}
	defer os.RemoveAll(workDir)
	tempKeystore := filepath.Join(workDir, "android-signing.p12")

	cmdCtx, cancel := context.WithTimeout(ctx, androidSigningTimeout)
	defer cancel()
	command := exec.CommandContext(cmdCtx, keytool,
		"-genkeypair",
		"-keystore", tempKeystore,
		"-storetype", "PKCS12",
		"-alias", alias,
		"-keyalg", "RSA",
		"-keysize", "3072",
		"-validity", "3650",
		"-dname", "CN=FDE2E Hive Local Signing",
		"-storepass:env", androidPasswordEnv,
		"-keypass:env", androidPasswordEnv,
		"-noprompt",
	)
	command.Env = signingCommandEnv(androidPasswordEnv, password)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
			return bundle, fmt.Errorf("keytool timed out while generating the Android keystore")
		}
		return bundle, fmt.Errorf("keytool failed to generate the Android keystore; verify that this JDK supports -storepass:env (%v)", err)
	}
	if err := chmodRegularFile(tempKeystore, 0o600); err != nil {
		return bundle, fmt.Errorf("protect generated Android keystore: %w", err)
	}
	if err := writeSigningSecretFile(passwordPath, password); err != nil {
		return bundle, fmt.Errorf("save Android signing password securely")
	}
	if err := os.Rename(tempKeystore, keystorePath); err != nil {
		_ = os.Remove(passwordPath)
		return bundle, fmt.Errorf("install generated Android keystore")
	}
	if err := chmodRegularFile(keystorePath, 0o600); err != nil {
		_ = os.Remove(keystorePath)
		_ = os.Remove(passwordPath)
		return bundle, fmt.Errorf("protect generated Android keystore")
	}
	return androidSigningBundle{KeystorePath: keystorePath, PasswordPath: passwordPath, Alias: alias}, nil
}

// signAndroidArtifact signs a copy of a regular input APK and verifies the
// output before atomically installing it. apksigner receives the key password
// through env:<name>, not through argv or output.
func signAndroidArtifact(ctx context.Context, inputPath, outputPath string, bundle androidSigningBundle) error {
	if err := validateSigningInput(inputPath, outputPath); err != nil {
		return err
	}
	if !signingAliasPattern.MatchString(bundle.Alias) {
		return fmt.Errorf("Android key alias is invalid")
	}
	if err := requirePrivateRegularFile(bundle.KeystorePath); err != nil {
		return fmt.Errorf("Android keystore is unavailable or has unsafe permissions")
	}
	if bundle.LineagePath != "" {
		if err := requirePrivateRegularFile(bundle.LineagePath); err != nil {
			return fmt.Errorf("Android signing lineage is unavailable or has unsafe permissions")
		}
		if bundle.LineageSignerKeystorePath == "" || bundle.LineageSignerPasswordPath == "" || !signingAliasPattern.MatchString(bundle.LineageSignerAlias) {
			return fmt.Errorf("Android lineage root signer is unavailable")
		}
		if err := requirePrivateRegularFile(bundle.LineageSignerKeystorePath); err != nil {
			return fmt.Errorf("Android lineage root keystore is unavailable or has unsafe permissions")
		}
	}
	if bundle.ExpectedPackageID != "" {
		actualPackageID, err := inspectAndroidPackageID(ctx, inputPath)
		if err != nil || actualPackageID != bundle.ExpectedPackageID {
			return fmt.Errorf("APK application ID does not match the explicitly selected new package identity")
		}
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil {
		return fmt.Errorf("Android signing password is unavailable or has unsafe permissions")
	}
	defer zeroSigningSecret(password)
	var rootPassword []byte
	if bundle.LineagePath != "" {
		rootPassword, err = readPrivateSecretFile(bundle.LineageSignerPasswordPath)
		if err != nil {
			return fmt.Errorf("Android lineage root unlock file is unavailable or invalid")
		}
		defer zeroSigningSecret(rootPassword)
	}
	tool, err := exec.LookPath("apksigner")
	if err != nil {
		return fmt.Errorf("Android signing needs apksigner from the Android SDK build tools")
	}
	tempOutput, cleanup, err := newSigningTempOutput(outputPath)
	if err != nil {
		return err
	}
	defer cleanup()

	cmdCtx, cancel := context.WithTimeout(ctx, androidSigningTimeout)
	defer cancel()
	args := []string{"sign"}
	if bundle.LineagePath != "" {
		args = append(args, "--lineage", bundle.LineagePath)
	}
	environmentSecrets := map[string]string{androidPasswordEnv: string(password)}
	if bundle.LineagePath != "" {
		args = append(args,
			"--ks", bundle.LineageSignerKeystorePath,
			"--ks-key-alias", bundle.LineageSignerAlias,
			"--ks-pass", "env:HIVE_ANDROID_LINEAGE_PASSWORD",
			"--key-pass", "env:HIVE_ANDROID_LINEAGE_PASSWORD",
			"--next-signer",
		)
		environmentSecrets["HIVE_ANDROID_LINEAGE_PASSWORD"] = string(rootPassword)
	}
	args = append(args,
		"--ks", bundle.KeystorePath,
		"--ks-key-alias", bundle.Alias,
		"--ks-pass", "env:"+androidPasswordEnv,
		"--key-pass", "env:"+androidPasswordEnv,
	)
	args = append(args, "--out", tempOutput, inputPath)
	command := exec.CommandContext(cmdCtx, tool, args...)
	command.Env = signingCommandEnvWithSecrets(environmentSecrets)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if errors.Is(cmdCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("apksigner timed out")
		}
		return fmt.Errorf("apksigner failed to sign the APK (%v)", err)
	}
	if err := validateSigningOutput(tempOutput); err != nil {
		return fmt.Errorf("apksigner did not produce a regular output APK")
	}
	verifyCtx, verifyCancel := context.WithTimeout(ctx, androidSigningTimeout)
	defer verifyCancel()
	verifyArgs := []string{"verify", "--verbose", "--print-certs", tempOutput}
	verify := exec.CommandContext(verifyCtx, tool, verifyArgs...)
	verify.Env = signingCommandEnvWithSecrets(environmentSecrets)
	var verifyStdout, verifyStderr limitedBuffer
	verifyStdout.limit = 1 << 20
	verifyStderr.limit = 1 << 20
	verify.Stdout = &verifyStdout
	verify.Stderr = &verifyStderr
	if err := verify.Run(); err != nil {
		if errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("apksigner verification timed out")
		}
		return fmt.Errorf("apksigner verification failed; refusing to publish the APK")
	}
	verifyOutput := verifyStdout.String() + "\n" + verifyStderr.String()
	outputSigners := parseAPKSignerSHA256Fingerprints(verifyOutput)
	allowedFingerprints := map[string]struct{}{strings.ToLower(bundle.ExpectedFingerprint): {}}
	for _, fingerprint := range bundle.AllowedLineageFingerprints {
		allowedFingerprints[strings.ToLower(fingerprint)] = struct{}{}
	}
	activeSignerFound := false
	for _, fingerprint := range outputSigners {
		if fingerprint == strings.ToLower(bundle.ExpectedFingerprint) {
			activeSignerFound = true
		}
		if _, allowed := allowedFingerprints[fingerprint]; !allowed {
			return fmt.Errorf("apksigner output includes unregistered signer %s", fingerprint)
		}
	}
	if len(outputSigners) == 0 || !activeSignerFound || bundle.ExpectedFingerprint == "" {
		return fmt.Errorf("apksigner output does not include active Hive signing key %s", strings.ToLower(bundle.ExpectedFingerprint))
	}
	if bundle.LineagePath != "" {
		if err := verifyAndroidSigningLineage(ctx, bundle.LineagePath, tempOutput); err != nil {
			return fmt.Errorf("apksigner output did not preserve the registered signing lineage")
		}
	}
	// The optional apksim smoke run proves the signed artifact installs and
	// starts. It runs after signature verification and before the atomic
	// install, so a failed smoke run never publishes the artifact.
	if bundle.SmokeAPK {
		if err := runAndroidSmoke(ctx, tempOutput); err != nil {
			return err
		}
	}
	return installSigningOutput(tempOutput, outputPath)
}

// signAppleArtifact copies, signs, notarizes, staples, and validates a local
// macOS artifact. identity and notaryProfile are references into the user's
// keychain; this API never accepts a certificate, private key, password, or
// App Store Connect secret.
func signAppleArtifact(ctx context.Context, inputPath, outputPath, identity, notaryProfile string) error {
	statePath := outputPath + ".notary-state.json"
	if err := signAppleArtifactResumable(ctx, inputPath, outputPath, statePath, identity, notaryProfile); err != nil {
		return err
	}
	_ = os.Remove(statePath)
	_ = os.Remove(appleStagingArtifactPath(statePath, outputPath))
	return nil
}

// signAppleArtifactOnly signs and verifies an artifact with a local Keychain
// identity without submitting it to Apple notarization.
func signAppleArtifactOnly(ctx context.Context, inputPath, outputPath, identity string) error {
	if err := validateSigningInput(inputPath, outputPath); err != nil {
		return err
	}
	if strings.TrimSpace(identity) == "" || len(identity) > 256 || strings.ContainsAny(identity, "\x00\r\n") {
		return fmt.Errorf("Apple signing identity reference is invalid")
	}
	if runtimeGOOS() != "darwin" {
		return fmt.Errorf("Apple signing requires macOS")
	}
	tempOutput, cleanup, err := newSigningTempOutput(outputPath)
	if err != nil {
		return err
	}
	defer cleanup()
	ctx, cancel := context.WithTimeout(ctx, appleSigningTimeout)
	defer cancel()
	if strings.EqualFold(filepath.Ext(tempOutput), ".pkg") {
		productsign, err := exec.LookPath("productsign")
		if err != nil {
			return fmt.Errorf("productsign is unavailable for Apple installer packages")
		}
		if err := runSigningTool(ctx, "productsign", productsign, "--sign", identity, inputPath, tempOutput); err != nil {
			return fmt.Errorf("productsign failed")
		}
	} else {
		codesign, err := exec.LookPath("codesign")
		if err != nil {
			return fmt.Errorf("codesign is unavailable")
		}
		if err := copyRegularFile(inputPath, tempOutput); err != nil {
			return fmt.Errorf("prepare Apple signing input")
		}
		if err := runSigningTool(ctx, "codesign", codesign, "--force", "--timestamp", "--options", "runtime", "--sign", identity, tempOutput); err != nil {
			return fmt.Errorf("codesign failed")
		}
	}
	if err := verifyAppleSignature(ctx, tempOutput); err != nil {
		return err
	}
	return installSigningOutput(tempOutput, outputPath)
}

type appleNotaryState struct {
	SubmissionID string `json:"submissionId"`
	ArtifactSHA  string `json:"artifactSha256"`
	FinalSHA     string `json:"finalArtifactSha256,omitempty"`
}

// signAppleArtifactResumable persists Apple's submission ID before polling.
// The signed staging artifact and state contain no signing credentials and are
// kept locally with restrictive permissions so `service serve` can resume
// after a restart without submitting the same job again.
func signAppleArtifactResumable(ctx context.Context, inputPath, outputPath, statePath, identity, notaryProfile string) error {
	if inputPath == "" || outputPath == "" || statePath == "" || filepath.Clean(outputPath) == filepath.Clean(statePath) {
		return fmt.Errorf("Apple signing input, output, and state paths are invalid")
	}
	inputInfo, err := os.Lstat(inputPath)
	if err != nil || !inputInfo.Mode().IsRegular() || inputInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("Apple signing input must be a regular file")
	}
	if !validAppleReference(identity, 256) || !validAppleReference(notaryProfile, 128) {
		return fmt.Errorf("Apple signing identity or notary profile reference is invalid")
	}
	if runtimeGOOS() != "darwin" {
		return fmt.Errorf("Apple signing and notarization require macOS")
	}
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		return fmt.Errorf("xcrun is unavailable")
	}
	if err := ensurePrivateParent(filepath.Dir(outputPath)); err != nil {
		return err
	}
	if err := ensurePrivateParent(filepath.Dir(statePath)); err != nil {
		return err
	}
	artifactPath := appleStagingArtifactPath(statePath, outputPath)
	state, err := readAppleNotaryState(statePath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Apple notarization state is unsafe or invalid")
	}
	if info, statErr := os.Lstat(outputPath); statErr == nil {
		if state == nil || !privateFileIsProtected(info, outputPath) || info.Mode()&os.ModeSymlink != 0 || state.FinalSHA == "" {
			return fmt.Errorf("existing Apple output has no matching notarization state")
		}
		actual, hashErr := signingFileSHA256(outputPath)
		if hashErr != nil || actual != state.FinalSHA {
			return fmt.Errorf("existing Apple output does not match its saved digest")
		}
		return verifyAppleNotarizedArtifact(ctx, xcrun, outputPath)
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return fmt.Errorf("inspect Apple output")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, appleSigningTimeout)
	defer cancel()
	if errors.Is(err, os.ErrNotExist) {
		if existing, statErr := os.Lstat(artifactPath); statErr == nil {
			if !privateFileIsProtected(existing, artifactPath) || existing.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("orphaned Apple staging artifact is unsafe")
			}
			if err := os.Remove(artifactPath); err != nil {
				return fmt.Errorf("remove orphaned Apple staging artifact")
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("inspect Apple staging artifact")
		}
		if err := signAppleFile(cmdCtx, inputPath, artifactPath, identity); err != nil {
			return err
		}
		if err := verifyAppleSignature(cmdCtx, artifactPath); err != nil {
			return err
		}
		artifactHash, err := signingFileSHA256(artifactPath)
		if err != nil {
			return fmt.Errorf("hash signed Apple artifact")
		}
		var result struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		}
		if err := runSigningToolCapture(cmdCtx, "xcrun", xcrun,
			[]string{"notarytool", "submit", artifactPath, "--keychain-profile", notaryProfile, "--no-wait", "--output-format", "json"}, &result); err != nil {
			return fmt.Errorf("Apple notarization submission failed")
		}
		if strings.TrimSpace(result.ID) == "" {
			return fmt.Errorf("Apple notarization response omitted the submission ID")
		}
		state = &appleNotaryState{SubmissionID: result.ID, ArtifactSHA: artifactHash}
		if err := writePrivateJSON(statePath, state); err != nil {
			return fmt.Errorf("persist Apple notarization submission state")
		}
	} else {
		if state.FinalSHA != "" {
			if err := requirePrivateRegularFile(artifactPath); err != nil {
				return fmt.Errorf("resumable Apple artifact is missing or unsafe")
			}
			actual, err := signingFileSHA256(artifactPath)
			if err != nil || actual != state.FinalSHA {
				return fmt.Errorf("resumable stapled Apple artifact does not match its saved digest")
			}
			if err := verifyAppleNotarizedArtifact(cmdCtx, xcrun, artifactPath); err != nil {
				return err
			}
			return installSigningOutput(artifactPath, outputPath)
		}
		if err := requirePrivateRegularFile(artifactPath); err != nil {
			return fmt.Errorf("resumable Apple artifact is missing or unsafe")
		}
		actual, err := signingFileSHA256(artifactPath)
		if err != nil || actual != state.ArtifactSHA {
			return fmt.Errorf("resumable Apple artifact does not match its saved digest")
		}
	}
	if !safeNotarySubmissionID(state.SubmissionID) || len(state.ArtifactSHA) != 64 {
		return fmt.Errorf("Apple notarization state is invalid")
	}
	status, err := waitForAppleNotary(cmdCtx, xcrun, notaryProfile, state.SubmissionID)
	if err != nil {
		return err
	}
	if !strings.EqualFold(status, "Accepted") {
		_ = os.Remove(artifactPath)
		_ = os.Remove(statePath)
		return errAppleNotaryRejected
	}
	if err := runSigningTool(cmdCtx, "xcrun", xcrun, "stapler", "staple", artifactPath); err != nil {
		return fmt.Errorf("Apple notarization ticket could not be stapled")
	}
	if err := runSigningTool(cmdCtx, "xcrun", xcrun, "stapler", "validate", artifactPath); err != nil {
		return fmt.Errorf("Apple notarization ticket validation failed")
	}
	state.FinalSHA, err = signingFileSHA256(artifactPath)
	if err != nil {
		return fmt.Errorf("hash stapled Apple artifact")
	}
	if err := writePrivateJSON(statePath, state); err != nil {
		return fmt.Errorf("persist stapled Apple artifact state")
	}
	if err := installSigningOutput(artifactPath, outputPath); err != nil {
		return err
	}
	return nil
}

func verifyAppleNotarizedArtifact(ctx context.Context, xcrun, path string) error {
	if err := verifyAppleSignature(ctx, path); err != nil {
		return fmt.Errorf("resumed Apple signature verification failed")
	}
	if err := runSigningTool(ctx, "xcrun", xcrun, "stapler", "validate", path); err != nil {
		return fmt.Errorf("resumed Apple ticket validation failed")
	}
	return nil
}

func appleStagingArtifactPath(statePath, inputPath string) string {
	return statePath + ".artifact" + strings.ToLower(filepath.Ext(inputPath))
}

func signAppleFile(ctx context.Context, inputPath, outputPath, identity string) error {
	if strings.EqualFold(filepath.Ext(outputPath), ".pkg") {
		productsign, err := exec.LookPath("productsign")
		if err != nil {
			return fmt.Errorf("productsign is unavailable for Apple installer packages")
		}
		if err := runSigningTool(ctx, "productsign", productsign, "--sign", identity, inputPath, outputPath); err != nil {
			return fmt.Errorf("productsign failed")
		}
		return validateSigningOutput(outputPath)
	}
	codesign, err := exec.LookPath("codesign")
	if err != nil {
		return fmt.Errorf("codesign is unavailable")
	}
	if err := copyRegularFile(inputPath, outputPath); err != nil {
		return fmt.Errorf("prepare Apple signing input")
	}
	if err := runSigningTool(ctx, "codesign", codesign, "--force", "--timestamp", "--sign", identity, outputPath); err != nil {
		return fmt.Errorf("codesign failed")
	}
	return validateSigningOutput(outputPath)
}

func verifyAppleSignature(ctx context.Context, path string) error {
	if strings.EqualFold(filepath.Ext(path), ".pkg") {
		pkgutil, err := exec.LookPath("pkgutil")
		if err != nil {
			return fmt.Errorf("pkgutil is unavailable for Apple installer package verification")
		}
		if err := runSigningTool(ctx, "pkgutil", pkgutil, "--check-signature", path); err != nil {
			return fmt.Errorf("Apple installer package signature verification failed")
		}
		return nil
	}
	codesign, err := exec.LookPath("codesign")
	if err != nil {
		return fmt.Errorf("codesign is unavailable")
	}
	if err := runSigningTool(ctx, "codesign", codesign, "--verify", "--deep", "--strict", "--verbose=2", path); err != nil {
		return fmt.Errorf("codesign verification failed")
	}
	return nil
}

func waitForAppleNotary(ctx context.Context, xcrun, profile, submissionID string) (string, error) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		var result struct {
			Status string `json:"status"`
		}
		if err := runSigningToolCapture(ctx, "xcrun", xcrun,
			[]string{"notarytool", "info", submissionID, "--keychain-profile", profile, "--output-format", "json"}, &result); err != nil {
			return "", fmt.Errorf("Apple notarization status query failed")
		}
		status := strings.TrimSpace(result.Status)
		switch strings.ToLower(status) {
		case "accepted", "invalid", "rejected":
			return status, nil
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return "", fmt.Errorf("Apple notarization status wait timed out; local submission state is retained")
			}
			return "", ctx.Err()
		case <-ticker.C:
		}
	}
}

func readAppleNotaryState(path string) (*appleNotaryState, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("notary state is not a private regular file")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var state appleNotaryState
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

func safeNotarySubmissionID(value string) bool {
	if len(value) < 8 || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

func validAppleReference(value string, max int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}

func ensurePrivateParent(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("signing parent directory must be a real directory")
	}
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Errorf("protect signing parent directory")
	}
	return nil
}

func signingFileSHA256(path string) (string, error) {
	if err := requirePrivateRegularFile(path); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, digest, err := hashReader(f)
	return digest, err
}

func ensurePrivateSigningDirectory(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("signing directory is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve signing directory")
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return "", fmt.Errorf("create private signing directory")
	}
	info, err := os.Lstat(abs)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("signing directory must be a real directory")
	}
	if err := os.Chmod(abs, 0o700); err != nil {
		return "", fmt.Errorf("protect private signing directory")
	}
	if err := protectPrivateDirectoryACL(abs); err != nil {
		return "", fmt.Errorf("protect private signing directory ACL: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve private signing directory")
	}
	return resolved, nil
}

func requireSigningPathAbsent(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return fmt.Errorf("signing output already exists")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect signing output")
	}
	return nil
}

func chmodRegularFile(path string, mode os.FileMode) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("path is not a regular file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("path is not a regular file")
	}
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	if mode.Perm()&0o077 == 0 {
		return protectPrivateFileACL(path)
	}
	return nil
}

func requirePrivateRegularFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("file is not a private regular file")
	}
	return nil
}

func readPrivateSecretFile(path string) ([]byte, error) {
	if err := requirePrivateRegularFile(path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 {
		return nil, fmt.Errorf("secret file is invalid")
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	data = bytes.TrimSuffix(data, []byte("\r"))
	if len(data) == 0 || bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("secret file is invalid")
	}
	return data, nil
}

func writeSigningSecretFile(path, secret string) error {
	if err := requireSigningPathAbsent(path); err != nil {
		return err
	}
	directory := filepath.Dir(path)
	temp, err := os.CreateTemp(directory, ".signing-secret-*")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if err := protectPrivateFileACL(tempPath); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := io.WriteString(temp, secret+"\n"); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tempPath, path); err != nil {
		return err
	}
	if err := protectPrivateFileACL(path); err != nil {
		return err
	}
	return requirePrivateRegularFile(path)
}

func signingCommandEnv(name, value string) []string {
	return signingCommandEnvWithSecrets(map[string]string{name: value})
}

func signingCommandEnvWithSecrets(secrets map[string]string) []string {
	allowed := map[string]bool{
		"PATH": true, "HOME": true, "USER": true, "LOGNAME": true, "TMPDIR": true, "TMP": true, "TEMP": true,
		"LANG": true, "LC_ALL": true, "JAVA_HOME": true, "ANDROID_HOME": true, "ANDROID_SDK_ROOT": true, "ANDROID_USER_HOME": true,
		"DEVELOPER_DIR": true, "SDKROOT": true, "HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
		"http_proxy": true, "https_proxy": true, "no_proxy": true,
		"SystemRoot": true, "WINDIR": true, "ComSpec": true, "PATHEXT": true,
	}
	const prefix = "LC_"
	env := make([]string, 0, len(allowed)+1)
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if allowed[key] || strings.HasPrefix(key, prefix) {
			if _, isSecret := secrets[key]; !isSecret {
				env = append(env, item)
			}
		}
	}
	for name, value := range secrets {
		if name == "" || strings.ContainsAny(name, "=\x00") || strings.ContainsRune(value, 0) {
			continue
		}
		env = append(env, name+"="+value)
	}
	return env
}

func validateSigningInput(inputPath, outputPath string) error {
	if inputPath == "" || outputPath == "" {
		return fmt.Errorf("signing input and output paths are required")
	}
	input, err := os.Lstat(inputPath)
	if err != nil || !input.Mode().IsRegular() || input.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("signing input must be a regular file")
	}
	inputAbs, err := filepath.Abs(inputPath)
	if err != nil {
		return fmt.Errorf("resolve signing input")
	}
	outputAbs, err := filepath.Abs(outputPath)
	if err != nil || inputAbs == outputAbs {
		return fmt.Errorf("signing output must be a distinct path")
	}
	parentInfo, err := os.Lstat(filepath.Dir(outputAbs))
	if err != nil || !parentInfo.IsDir() || parentInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("signing output parent must be a real directory")
	}
	if err := requireSigningPathAbsent(outputAbs); err != nil {
		return err
	}
	return nil
}

func newSigningTempOutput(outputPath string) (string, func(), error) {
	parent := filepath.Dir(outputPath)
	extension := filepath.Ext(outputPath)
	pattern := ".signed-artifact-*" + extension
	file, err := os.CreateTemp(parent, pattern)
	if err != nil {
		return "", func() {}, fmt.Errorf("create private signing output")
	}
	path := file.Name()
	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", func() {}, fmt.Errorf("protect signing output")
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", func() {}, fmt.Errorf("prepare signing output")
	}
	if err := os.Remove(path); err != nil {
		return "", func() {}, fmt.Errorf("prepare empty signing output path")
	}
	return path, func() { _ = os.Remove(path) }, nil
}

func validateSigningOutput(path string) error {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("signing tool output is not a regular file")
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return err
	}
	return protectPrivateFileACL(path)
}

func installSigningOutput(tempPath, outputPath string) error {
	if err := validateSigningOutput(tempPath); err != nil {
		return err
	}
	if err := syncPrivateFile(tempPath); err != nil {
		return fmt.Errorf("sync signed output before installation")
	}
	if err := requireSigningPathAbsent(outputPath); err != nil {
		return fmt.Errorf("refusing to overwrite existing signing output")
	}
	if err := os.Rename(tempPath, outputPath); err != nil {
		return fmt.Errorf("install signed output")
	}
	if err := validateSigningOutput(outputPath); err != nil {
		return err
	}
	return syncPrivateDirectory(filepath.Dir(outputPath))
}

func copyRegularFile(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("source must be a regular file")
	}
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := out.Chmod(0o600); err != nil {
		_ = out.Close()
		_ = os.Remove(destination)
		return err
	}
	if err := protectPrivateFileACL(destination); err != nil {
		_ = out.Close()
		_ = os.Remove(destination)
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func runSigningTool(ctx context.Context, label, tool string, args ...string) error {
	command := exec.CommandContext(ctx, tool, args...)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s command timed out", label)
		}
		return fmt.Errorf("%s command failed", label)
	}
	return nil
}

func runSigningToolCapture(ctx context.Context, label, tool string, args []string, value any) error {
	command := exec.CommandContext(ctx, tool, args...)
	command.Stderr = io.Discard
	stdout := &limitedSigningBuffer{limit: 1 << 20}
	command.Stdout = stdout
	err := command.Run()
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s command timed out", label)
		}
		return fmt.Errorf("%s command failed", label)
	}
	if stdout.exceeded {
		return fmt.Errorf("%s response exceeded the size limit", label)
	}
	if err := json.Unmarshal(stdout.Bytes(), value); err != nil {
		return fmt.Errorf("%s response was invalid", label)
	}
	return nil
}

type limitedSigningBuffer struct {
	bytes.Buffer
	limit    int
	exceeded bool
}

func (b *limitedSigningBuffer) Write(data []byte) (int, error) {
	remaining := b.limit - b.Len()
	if remaining <= 0 {
		b.exceeded = true
		return len(data), nil
	}
	if len(data) > remaining {
		b.exceeded = true
		_, _ = b.Buffer.Write(data[:remaining])
		return len(data), nil
	}
	return b.Buffer.Write(data)
}

func zeroSigningSecret(secret []byte) {
	for i := range secret {
		secret[i] = 0
	}
}

// runtimeGOOS is split out for isolated tests; production still checks the
// operating system before attempting any Apple tool invocation.
var runtimeGOOS = func() string { return runtime.GOOS }
