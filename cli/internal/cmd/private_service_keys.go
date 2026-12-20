package cmd

import (
	"bytes"
	"context"
	"crypto"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/output"
	"github.com/spf13/cobra"
)

const (
	androidKeystoreFile   = "android-signing.p12"
	androidPasswordFile   = "android-signing.password"
	applePKCS12File       = "apple-signing.p12"
	applePasswordFile     = "apple-signing.password"
	applePasswordEnv      = "HIVE_APPLE_SIGNING_PASSWORD"
	maxImportedKeystore   = int64(256 << 20)
	maxCustodyPKCS12Bytes = 512 << 10
)

var signingKeyIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
var androidPackageIDPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$`)
var signingFingerprintPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
var appleIdentityLinePattern = regexp.MustCompile(`^\s*[0-9]+\)\s+([0-9A-Fa-f]{40})\s+"([^"]+)"\s*$`)
var androidLineageDigestPattern = regexp.MustCompile(`Signer #[0-9]+ in lineage certificate SHA-256 digest: ([0-9a-fA-F]{64})`)

// A localSigningKey contains only provider-local references in addition to the
// public metadata mirrored by Hive. It is stored with mode 0600 under a 0700
// directory. None of its local fields are sent to the service API.
type localSigningKey struct {
	ID                     string                  `json:"id"`
	Name                   string                  `json:"name"`
	Group                  string                  `json:"group"`
	ProviderID             string                  `json:"providerId"`
	Kind                   string                  `json:"kind"`
	Fingerprint            string                  `json:"fingerprint"`
	FingerprintAlgorithm   string                  `json:"fingerprintAlgorithm"`
	ValidUntil             *time.Time              `json:"validUntil,omitempty"`
	NotarizationConfigured bool                    `json:"notarizationConfigured"`
	Origin                 string                  `json:"origin"`
	Android                *localAndroidSigningKey `json:"android,omitempty"`
	Apple                  *localAppleSigningKey   `json:"apple,omitempty"`
}

type localAndroidSigningKey struct {
	KeystoreFile string `json:"keystoreFile"`
	PasswordFile string `json:"passwordFile"`
	Alias        string `json:"alias"`
}

type localAppleSigningKey struct {
	Identity      string `json:"identity,omitempty"`
	NotaryProfile string `json:"notaryProfile,omitempty"`
	PKCS12File    string `json:"pkcs12File,omitempty"`
	PasswordFile  string `json:"passwordFile,omitempty"`
}

type signingKeyMetadata struct {
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	Group                  string     `json:"group"`
	ProviderID             string     `json:"providerId"`
	Kind                   string     `json:"kind"`
	Fingerprint            string     `json:"fingerprint"`
	FingerprintAlgorithm   string     `json:"fingerprintAlgorithm"`
	ValidUntil             *time.Time `json:"validUntil,omitempty"`
	NotarizationConfigured bool       `json:"notarizationConfigured"`
	CustodyMode            string     `json:"custodyMode,omitempty"`
	CustodyUpdatedAt       *time.Time `json:"custodyUpdatedAt,omitempty"`
	CreatedAt              *time.Time `json:"createdAt,omitempty"`
	RevokedAt              *time.Time `json:"revokedAt,omitempty"`
}

func newServiceKeyCommand(a *App) *cobra.Command {
	command := &cobra.Command{Use: "key", Short: "管理提供端签名密钥及其本地身份"}
	command.AddCommand(
		newServiceKeyListCommand(a),
		newServiceKeyInspectCommand(a),
		newServiceKeyGenerateCommand(a),
		newServiceKeyImportCommand(a),
		newServiceKeyUploadCommand(a),
		newServiceKeyPullCommand(a),
		newServiceKeyVerifyCommand(a),
		newServiceKeyRotateCommand(a),
		newServiceKeyRevokeCommand(a),
	)
	return command
}

func newServiceKeyListCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use: "list", Short: "列出本组签名密钥清单", Args: noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/service-keys", nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil || auth.Client.DryRun {
				return err
			}
			items, err := responseItems(value, "签名密钥清单")
			if err != nil {
				return err
			}
			for i, value := range items {
				item, ok := value.(map[string]any)
				if !ok {
					return newCLIError("签名密钥清单包含无效条目")
				}
				id := output.Field(item, "id")
				_, localErr := readLocalSigningKey(a, auth.Resolved.Profile, id)
				item["localAvailable"] = localErr == nil
				if output.Field(item, "custodyMode") == "" {
					item["custodyMode"] = "local_only"
				}
				items[i] = item
			}
			return a.writeList(auth.Resolved, items,
				[]string{"ID", "NAME", "KIND", "CUSTODY", "FINGERPRINT", "VALID UNTIL", "PROVIDER", "REVOKED", "LOCAL"},
				mapRows(items, "id", "name", "kind", "custodyMode", "fingerprint", "validUntil", "providerId", "revokedAt", "localAvailable"))
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "提供服务的本机设备 ID")
	return command
}

func newServiceKeyInspectCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use: "inspect <key-id>", Short: "查看签名密钥元数据与本机状态", Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("key id 必须是 UUID")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/service-keys/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			data, err := json.Marshal(objectOf(value))
			if err != nil {
				return newCLIError("解析签名密钥元数据失败")
			}
			var metadata signingKeyMetadata
			if err := json.Unmarshal(data, &metadata); err != nil || !strings.EqualFold(metadata.ID, id) {
				return newCLIError("解析签名密钥元数据失败")
			}
			result := map[string]any{"key": metadata, "localAvailable": false}
			local, localErr := readLocalSigningKey(a, auth.Resolved.Profile, id)
			if localErr == nil {
				result["localAvailable"] = true
				result["localProviderMatches"] = (local.ProviderID == metadata.ProviderID || metadata.CustodyMode == "hive_encrypted") && local.ProviderID == device.ID
				result["localFingerprintMatches"] = strings.EqualFold(local.Fingerprint, metadata.Fingerprint)
				result["localStatus"] = "available"
			} else if !errors.Is(localErr, os.ErrNotExist) {
				result["localStatus"] = "unavailable or unsafe"
			} else {
				result["localStatus"] = "not stored on this device"
			}
			return a.renderValue(auth.Resolved, result, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", metadata.ID}, {"NAME", metadata.Name}, {"KIND", metadata.Kind},
					{"GROUP", metadata.Group}, {"PROVIDER", metadata.ProviderID},
					{"FINGERPRINT", metadata.Fingerprint}, {"FINGERPRINT ALGORITHM", metadata.FingerprintAlgorithm},
					{"VALID UNTIL", formatOptionalTime(metadata.ValidUntil)},
					{"CUSTODY", signingKeyCustodyLabel(metadata.CustodyMode)},
					{"CUSTODY UPDATED", formatOptionalTime(metadata.CustodyUpdatedAt)},
					{"NOTARIZATION PROFILE", fmt.Sprint(metadata.NotarizationConfigured)},
					{"REVOKED", formatOptionalTime(metadata.RevokedAt)},
					{"LOCAL STATUS", result["localStatus"].(string)},
				})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "用于查询密钥清单的本机设备 ID")
	return command
}

func newServiceKeyGenerateCommand(a *App) *cobra.Command {
	var deviceID, alias string
	var localOnly bool
	command := &cobra.Command{
		Use: "generate <kind> <name>", Short: "在提供端生成并登记 Android 签名密钥", Args: exactArgs(2),
		Long: "当前仅支持 generate android。密钥库和随机解锁口令写入本机受限目录，并默认以 AES-256-GCM 绑定 AAD 加密托管至 Hive 以便同组设备灾备拉取；传入 --local-only 可仅留本机。",
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if kind != "android" {
				return newUsageError("generate 目前只支持 android；Apple 身份请用 service key import apple")
			}
			if !validServiceName(name) {
				return newUsageError("密钥名称格式无效")
			}
			if !signingAliasPattern.MatchString(strings.TrimSpace(alias)) {
				return newUsageError("Android 密钥生成需要有效的 --alias")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			keysDir, err := privateServiceDir(a, auth.Resolved.Profile, "keys")
			if err != nil {
				return err
			}
			stage, err := newSigningKeyStagingDirectory(keysDir)
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)
			bundle, err := createAndroidSigningBundle(cmd.Context(), stage, strings.TrimSpace(alias))
			if err != nil {
				return newCLIError("Android 签名密钥生成失败：" + err.Error())
			}
			cert, err := inspectAndroidSigningBundle(cmd.Context(), bundle)
			if err != nil {
				return newCLIError("无法从本地 Android 密钥库读取公用证书：" + err.Error())
			}
			return registerLocalSigningKey(cmd, a, auth, device, signingKeyMetadata{
				Name: name, Group: device.Group, ProviderID: device.ID, Kind: "android",
				Fingerprint: certificateSHA256(cert), FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter),
			}, stage, &localSigningKey{
				Name: name, Group: device.Group, ProviderID: device.ID, Kind: "android",
				Fingerprint: certificateSHA256(cert), FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), Origin: auth.Resolved.Origin,
				Android: &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: strings.TrimSpace(alias)},
			}, !localOnly)
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "登记密钥的本机设备 ID")
	command.Flags().StringVar(&alias, "alias", "release", "Android 密钥别名")
	command.Flags().BoolVar(&localOnly, "local-only", false, "仅保留密钥材料在本机，不上传加密托管到 Hive")
	return command
}

func newServiceKeyImportCommand(a *App) *cobra.Command {
	var deviceID, keystorePath, alias, passwordPath, p12Path, p12PasswordPath, identity, notaryProfile string
	var localOnly, importKeychain bool
	command := &cobra.Command{
		Use: "import <kind> <name>", Short: "导入 Android/Apple 签名密钥库或登记本机 Apple 钥匙串身份", Args: exactArgs(2),
		Long: "Android 导入使用 --keystore、--alias 和权限受限的 --password-file，文件复制到本机受限目录并默认加密托管至 Hive（--local-only 可关闭）。Apple 支持 --p12 与 --p12-password-file 导入并默认加密托管（可选 --import-keychain），也兼容 --identity 仅引用当前 macOS 用户钥匙串身份。",
		RunE: func(cmd *cobra.Command, args []string) error {
			kind, name := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if kind != "android" && kind != "apple" {
				return newUsageError("import 的 kind 必须是 android 或 apple")
			}
			if !validServiceName(name) {
				return newUsageError("密钥名称格式无效")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			if kind == "android" {
				if strings.TrimSpace(keystorePath) == "" || strings.TrimSpace(passwordPath) == "" || !signingAliasPattern.MatchString(strings.TrimSpace(alias)) {
					return newUsageError("Android 导入需要 --keystore、--alias 和 --password-file")
				}
				if identity != "" || notaryProfile != "" || strings.TrimSpace(p12Path) != "" || strings.TrimSpace(p12PasswordPath) != "" || importKeychain {
					return newUsageError("Android 导入不接受 Apple 身份参数")
				}
				keysDir, err := privateServiceDir(a, auth.Resolved.Profile, "keys")
				if err != nil {
					return err
				}
				stage, err := newSigningKeyStagingDirectory(keysDir)
				if err != nil {
					return err
				}
				defer os.RemoveAll(stage)
				password, err := readImportPassword(passwordPath)
				if err != nil {
					return newCLIError("读取本地 Android 密钥库口令文件失败：" + err.Error())
				}
				defer zeroSigningSecret(password)
				bundle, err := importAndroidSigningBundle(cmd.Context(), keystorePath, stage, strings.TrimSpace(alias), password)
				if err != nil {
					return newCLIError("Android 密钥库导入失败：" + err.Error())
				}
				cert, err := inspectAndroidSigningBundle(cmd.Context(), bundle)
				if err != nil {
					return newCLIError("无法从本地 Android 密钥库读取公用证书：" + err.Error())
				}
				fingerprint := certificateSHA256(cert)
				return registerLocalSigningKey(cmd, a, auth, device, signingKeyMetadata{
					Name: name, Group: device.Group, ProviderID: device.ID, Kind: "android", Fingerprint: fingerprint,
					FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter),
				}, stage, &localSigningKey{
					Name: name, Group: device.Group, ProviderID: device.ID, Kind: "android", Fingerprint: fingerprint,
					FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), Origin: auth.Resolved.Origin,
					Android: &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: strings.TrimSpace(alias)},
				}, !localOnly)
			}
			if strings.TrimSpace(keystorePath) != "" || strings.TrimSpace(passwordPath) != "" || alias != "" {
				return newUsageError("Apple 身份登记不接受 Android 参数")
			}
			p12Path = strings.TrimSpace(p12Path)
			p12PasswordPath = strings.TrimSpace(p12PasswordPath)
			identity = strings.TrimSpace(identity)
			notaryProfile = strings.TrimSpace(notaryProfile)
			if p12Path != "" || p12PasswordPath != "" {
				if identity != "" {
					return newUsageError("Apple 导入不能同时指定 --p12 与 --identity")
				}
				if p12Path == "" || p12PasswordPath == "" {
					return newUsageError("Apple PKCS#12 导入需要同时指定 --p12 和 --p12-password-file")
				}
				keysDir, err := privateServiceDir(a, auth.Resolved.Profile, "keys")
				if err != nil {
					return err
				}
				stage, err := newSigningKeyStagingDirectory(keysDir)
				if err != nil {
					return err
				}
				defer os.RemoveAll(stage)
				password, err := readImportPassword(p12PasswordPath)
				if err != nil {
					return newCLIError("读取 Apple PKCS#12 口令文件失败：" + err.Error())
				}
				defer zeroSigningSecret(password)
				stagedP12, stagedPass, err := importApplePKCS12Bundle(p12Path, stage, password)
				if err != nil {
					return newCLIError("Apple PKCS#12 导入失败：" + err.Error())
				}
				cert, err := inspectApplePKCS12Bundle(cmd.Context(), stagedP12, stagedPass, false)
				if err != nil {
					return newCLIError("无法验证 Apple PKCS#12 证书与私钥：" + err.Error())
				}
				configured := notaryProfile != ""
				if configured {
					if err := verifyAppleNotaryProfile(cmd.Context(), notaryProfile); err != nil {
						return newCLIError("本机 Apple 公证 profile 不可用或未配置：" + err.Error())
					}
				}
				resolvedIdentity := ""
				if importKeychain {
					if err := importApplePKCS12ToKeychain(cmd.Context(), stagedP12, stagedPass); err != nil {
						return newCLIError("导入 Apple PKCS#12 到本机钥匙串失败：" + err.Error())
					}
					sum := sha1.Sum(cert.Raw)
					resolvedIdentity = strings.ToUpper(hex.EncodeToString(sum[:]))
				}
				fingerprint := certificateSHA256(cert)
				return registerLocalSigningKey(cmd, a, auth, device, signingKeyMetadata{
					Name: name, Group: device.Group, ProviderID: device.ID, Kind: "apple", Fingerprint: fingerprint,
					FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), NotarizationConfigured: configured,
				}, stage, &localSigningKey{
					Name: name, Group: device.Group, ProviderID: device.ID, Kind: "apple", Fingerprint: fingerprint,
					FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), NotarizationConfigured: configured, Origin: auth.Resolved.Origin,
					Apple: &localAppleSigningKey{Identity: resolvedIdentity, NotaryProfile: notaryProfile, PKCS12File: applePKCS12File, PasswordFile: applePasswordFile},
				}, !localOnly)
			}
			if importKeychain {
				return newUsageError("--import-keychain 仅适用于 --p12 导入")
			}
			if identity == "" {
				return newUsageError("Apple 身份登记需要 --identity，或使用 --p12 与 --p12-password-file")
			}
			cert, resolvedIdentity, err := inspectAppleSigningIdentity(cmd.Context(), identity)
			if err != nil {
				return newCLIError("无法验证本机 Apple 钥匙串身份：" + err.Error())
			}
			configured := notaryProfile != ""
			if configured {
				if err := verifyAppleNotaryProfile(cmd.Context(), notaryProfile); err != nil {
					return newCLIError("本机 Apple 公证 profile 不可用或未配置：" + err.Error())
				}
			}
			fingerprint := certificateSHA256(cert)
			return registerLocalSigningKey(cmd, a, auth, device, signingKeyMetadata{
				Name: name, Group: device.Group, ProviderID: device.ID, Kind: "apple", Fingerprint: fingerprint,
				FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), NotarizationConfigured: configured,
			}, "", &localSigningKey{
				Name: name, Group: device.Group, ProviderID: device.ID, Kind: "apple", Fingerprint: fingerprint,
				FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), NotarizationConfigured: configured, Origin: auth.Resolved.Origin,
				Apple: &localAppleSigningKey{Identity: resolvedIdentity, NotaryProfile: notaryProfile},
			}, false)
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "登记密钥的本机设备 ID")
	command.Flags().StringVar(&keystorePath, "keystore", "", "Android 本地 PKCS#12 密钥库路径")
	command.Flags().StringVar(&alias, "alias", "", "Android 密钥别名")
	command.Flags().StringVar(&passwordPath, "password-file", "", "Android 密钥库口令文件路径，权限不得向组或其它用户开放")
	command.Flags().StringVar(&p12Path, "p12", "", "Apple 本地 PKCS#12 (.p12) 证书路径")
	command.Flags().StringVar(&p12PasswordPath, "p12-password-file", "", "Apple PKCS#12 口令文件路径，权限不得向组或其它用户开放")
	command.Flags().StringVar(&identity, "identity", "", "Apple 钥匙串中的代码签名身份名称或 SHA-1 指纹")
	command.Flags().StringVar(&notaryProfile, "notary-profile", "", "已保存到本机钥匙串的 notarytool profile 名称")
	command.Flags().BoolVar(&localOnly, "local-only", false, "仅保留密钥材料在本机，不上传加密托管到 Hive")
	command.Flags().BoolVar(&importKeychain, "import-keychain", false, "macOS 下同时将 --p12 导入当前用户钥匙串")
	return command
}

func newServiceKeyVerifyCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use: "verify <key-id>", Short: "比对 Hive 公共清单与本机密钥身份", Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("key id 必须是 UUID")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			metadata, err := verifyLocalSigningKey(cmd.Context(), a, auth, device, id)
			if err != nil {
				return newCLIError("签名密钥验证失败：" + err.Error())
			}
			result := map[string]any{"id": metadata.ID, "name": metadata.Name, "kind": metadata.Kind, "verified": true, "fingerprint": metadata.Fingerprint, "validUntil": metadata.ValidUntil}
			return a.renderValue(auth.Resolved, result, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"ID", metadata.ID}, {"NAME", metadata.Name}, {"KIND", metadata.Kind}, {"FINGERPRINT", metadata.Fingerprint}, {"VALID UNTIL", formatOptionalTime(metadata.ValidUntil)}, {"STATUS", "verified against Hive and local identity"}})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "验证密钥的本机设备 ID")
	return command
}

func newServiceKeyRotateCommand(a *App) *cobra.Command {
	var deviceID, lineagePath, newPackageID string
	var yes bool
	command := &cobra.Command{
		Use: "rotate <service-id> <new-key-id>", Short: "显式切换签名服务使用的密钥版本", Args: exactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			serviceID, keyID := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if !signingKeyIDPattern.MatchString(serviceID) || !signingKeyIDPattern.MatchString(keyID) {
				return newUsageError("service id 和 key id 必须是 UUID")
			}
			if lineagePath != "" && newPackageID != "" {
				return newUsageError("Android 轮换只能选择 --lineage 或 --new-package-id 其中一个")
			}
			if newPackageID != "" && !androidPackageIDPattern.MatchString(strings.TrimSpace(newPackageID)) {
				return newUsageError("--new-package-id 不是有效的 Android 应用包名")
			}
			if err := a.confirmDestructive("将服务 "+serviceID+" 切换到签名密钥 "+keyID, yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			definition, err := readLocalServiceDefinitionAllowPending(a, auth, serviceID)
			if err != nil {
				return newCLIError("读取本机服务定义失败：" + err.Error())
			}
			if definition.Preset == "command" {
				return newUsageError("command 服务没有签名密钥")
			}
			if definition.SigningKeyID == "" {
				return newUsageError("旧版服务定义没有 key ID，请先为服务登记并绑定密钥")
			}
			servicePath, err := privateServiceFile(a, auth.Resolved.Profile, "services", serviceID)
			if err != nil {
				return err
			}
			rotationMode := ""
			if definition.SigningKeyRotationPending {
				remote, reconcileErr := readRemoteServiceBinding(cmd, auth.Client, device.Secret, serviceID)
				if reconcileErr != nil {
					return newCLIError("本地服务处于待核对轮换状态，且暂时无法核对 Hive 状态：" + reconcileErr.Error())
				}
				if serviceBindingMatches(remote, definition) {
					definition.SigningKeyRotationPending = false
					definition.PendingPreviousBinding = nil
					if saveErr := writePrivateJSON(servicePath, definition); saveErr != nil {
						return newCLIError("Hive 已切换到新密钥，但本地仍无法清除 pending 状态：" + saveErr.Error())
					}
					if strings.EqualFold(definition.SigningKeyID, keyID) &&
						(strings.TrimSpace(newPackageID) == "" || strings.EqualFold(definition.AndroidPackageID, strings.TrimSpace(newPackageID))) {
						if definition.Preset == "android-sign" {
							if definition.AndroidLineageRootID != "" {
								rotationMode = "lineage"
							} else if strings.TrimSpace(newPackageID) != "" {
								rotationMode = "new-package"
							}
						}
						a.warn("已从 Hive 核实此前中断的密钥轮换绑定并解除本地 pending 状态。")
						return a.renderValue(auth.Resolved, map[string]any{"serviceId": serviceID, "signingKeyId": definition.SigningKeyID, "rotationMode": rotationMode, "rotated": true}, "table", func() error {
							return writeDetailTable(a.Out, [][2]string{{"SERVICE", serviceID}, {"NEW KEY", definition.SigningKeyID}, {"ROTATION MODE", rotationMode}, {"STATUS", "rotated"}})
						})
					}
					a.warn("已先核实并解除此前中断的密钥轮换 pending 状态，继续切换到目标密钥。")
				} else if definition.PendingPreviousBinding != nil {
					restored := *definition
					restored.SigningKeyID = definition.PendingPreviousBinding.SigningKeyID
					restored.AndroidLineageFile = definition.PendingPreviousBinding.AndroidLineageFile
					restored.AndroidLineageRootID = definition.PendingPreviousBinding.AndroidLineageRootID
					restored.AndroidLineageKeyIDs = append([]string(nil), definition.PendingPreviousBinding.AndroidLineageKeyIDs...)
					restored.AndroidPackageID = definition.PendingPreviousBinding.AndroidPackageID
					restored.SigningKeyRotationPending = false
					restored.PendingPreviousBinding = nil
					if !serviceBindingMatches(remote, &restored) {
						return newCLIError("本地服务处于 pending 状态，且 Hive 绑定既不匹配待提交新密钥也不匹配轮换前旧密钥；请核对 Hive 服务状态")
					}
					if definition.AndroidLineageFile != "" && definition.AndroidLineageFile != restored.AndroidLineageFile {
						_ = os.Remove(filepath.Join(filepath.Dir(servicePath), serviceID, definition.AndroidLineageFile))
					}
					if saveErr := writePrivateJSON(servicePath, &restored); saveErr != nil {
						return newCLIError("已核实 Hive 保留旧密钥，但无法恢复本地服务定义：" + saveErr.Error())
					}
					a.warn("已从 Hive 核实前一次轮换未生效并恢复本地旧绑定，继续执行本次轮换。")
					definition = &restored
				} else {
					return newCLIError("本地服务处于 pending 状态，且 Hive 绑定与当前本地定义不一致；请核对 Hive 服务状态或重新登记服务")
				}
			}
			newKey, err := verifyLocalSigningKey(cmd.Context(), a, auth, device, keyID)
			if err != nil {
				return newCLIError("新签名密钥验证失败：" + err.Error())
			}
			if !signingKeyAvailableToDevice(newKey, device.ID) {
				return newUsageError("新密钥必须属于当前提供端设备，或是同组 Hive 加密托管密钥")
			}
			if definition.Preset == "android-sign" && newKey.Kind != "android" || definition.Preset != "android-sign" && newKey.Kind != "apple" {
				return newUsageError("新密钥类型与服务预设不匹配")
			}
			if definition.Preset == "apple-notarize" && !newKey.NotarizationConfigured {
				return newUsageError("新 Apple 密钥没有登记本机公证 profile")
			}
			oldDefinition := *definition
			oldDefinition.SigningKeyRotationPending = false
			oldDefinition.PendingPreviousBinding = nil
			oldDefinition.AndroidLineageKeyIDs = append([]string(nil), definition.AndroidLineageKeyIDs...)
			cleanupLineage := func() {}
			if definition.Preset == "android-sign" {
				switch {
				case strings.TrimSpace(lineagePath) != "":
					oldKey, verifyErr := verifyLocalSigningKeyWithExpiredHistory(cmd.Context(), a, auth, device, definition.SigningKeyID, true)
					if verifyErr != nil {
						return newCLIError("当前 Android 密钥验证失败：" + verifyErr.Error())
					}
					rootID := definition.AndroidLineageRootID
					if rootID == "" {
						rootID = definition.SigningKeyID
					}
					rootKey, verifyErr := verifyLocalSigningKeyWithExpiredHistory(cmd.Context(), a, auth, device, rootID, true)
					if verifyErr != nil {
						return newCLIError("Android lineage 根密钥验证失败：" + verifyErr.Error())
					}
					lineage, lineageKeyIDs, cleanup, copyErr := installAndroidSigningLineage(cmd.Context(), a, auth, device, serviceID, lineagePath, rootKey.Fingerprint, oldKey.Fingerprint, newKey.Fingerprint)
					if copyErr != nil {
						return newCLIError("本地 Android signing lineage 无效：" + copyErr.Error())
					}
					if len(lineageKeyIDs) == 0 || !strings.EqualFold(lineageKeyIDs[0], rootID) || !strings.EqualFold(lineageKeyIDs[len(lineageKeyIDs)-1], oldDefinition.SigningKeyID) {
						cleanup()
						return newCLIError("Android lineage 的 Hive key ID 历史与服务当前版本不匹配")
					}
					definition.AndroidLineageFile = lineage
					definition.AndroidLineageRootID = rootID
					definition.AndroidLineageKeyIDs = lineageKeyIDs
					definition.AndroidPackageID = oldDefinition.AndroidPackageID
					cleanupLineage = cleanup
					rotationMode = "lineage"
				case strings.TrimSpace(newPackageID) != "":
					if strings.TrimSpace(oldDefinition.AndroidPackageID) == "" {
						return newUsageError("--new-package-id 轮换要求服务已绑定当前 Android 应用包名")
					}
					if oldDefinition.AndroidPackageID != "" && strings.EqualFold(strings.TrimSpace(newPackageID), oldDefinition.AndroidPackageID) {
						return newUsageError("--new-package-id 必须与当前 Android 应用包名不同")
					}
					definition.AndroidLineageFile = ""
					definition.AndroidLineageRootID = ""
					definition.AndroidLineageKeyIDs = nil
					definition.AndroidPackageID = strings.TrimSpace(newPackageID)
					rotationMode = "new-package"
				default:
					return newUsageError("Android 密钥轮换必须提供 --lineage 或 --new-package-id")
				}
			} else if lineagePath != "" || newPackageID != "" {
				return newUsageError("Android 轮换参数只适用于 android-sign 服务")
			}
			definition.SigningKeyID = keyID
			definition.SigningKeyRotationPending = true
			definition.PendingPreviousBinding = &localServiceSigningBinding{
				SigningKeyID:         oldDefinition.SigningKeyID,
				AndroidLineageFile:   oldDefinition.AndroidLineageFile,
				AndroidLineageRootID: oldDefinition.AndroidLineageRootID,
				AndroidLineageKeyIDs: append([]string(nil), oldDefinition.AndroidLineageKeyIDs...),
				AndroidPackageID:     oldDefinition.AndroidPackageID,
			}
			if err := writePrivateJSON(servicePath, definition); err != nil {
				cleanupLineage()
				return newCLIError("无法安全写入待轮换服务定义：" + err.Error())
			}
			request := map[string]any{"signingKeyId": keyID}
			request["previousKeyId"] = oldDefinition.SigningKeyID
			if rotationMode != "" {
				request["androidRotationMode"] = rotationMode
			}
			if rotationMode == "new-package" {
				request["previousAndroidPackageId"] = oldDefinition.AndroidPackageID
				request["androidPackageId"] = definition.AndroidPackageID
			}
			if rotationMode == "lineage" {
				request["androidLineageKeyIds"] = definition.AndroidLineageKeyIDs
			}
			path := "/api/services/" + url.PathEscape(serviceID) + "/signing-key"
			_, err = callAPIWithHeaders(cmd, auth.Client, http.MethodPost, path, request, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				remote, reconcileErr := readRemoteServiceBinding(cmd, auth.Client, device.Secret, serviceID)
				if reconcileErr != nil {
					return newCLIError("轮换请求结果不确定；本地服务仍保持停用。请恢复网络后重试核对状态：" + reconcileErr.Error())
				}
				if serviceBindingMatches(remote, definition) {
					definition.SigningKeyRotationPending = false
					definition.PendingPreviousBinding = nil
					if saveErr := writePrivateJSON(servicePath, definition); saveErr != nil {
						return newCLIError("Hive 已切换到新密钥，但本地仍保持 pending；请修复本地存储后重新核对：" + saveErr.Error())
					}
					a.warn("轮换 API 响应异常，但已从 Hive 核实新密钥绑定并同步本地状态。")
				} else if serviceBindingMatches(remote, &oldDefinition) {
					if saveErr := writePrivateJSON(servicePath, &oldDefinition); saveErr != nil {
						return newCLIError("已核实 Hive 保留旧密钥，但本地 pending 状态无法恢复；服务保持停用：" + saveErr.Error())
					}
					cleanupLineage()
					return err
				} else {
					return newCLIError("轮换请求结果与本地新旧服务定义都不一致；本地保持 pending，需核对 Hive 服务状态")
				}
			}
			definition.SigningKeyRotationPending = false
			definition.PendingPreviousBinding = nil
			if err := writePrivateJSON(servicePath, definition); err != nil {
				return newCLIError("Hive 已切换密钥，但本地服务定义无法安全保存，pending 状态仍保留。修复本地存储后重新运行轮换以核对 Hive 状态：" + err.Error())
			}
			return a.renderValue(auth.Resolved, map[string]any{"serviceId": serviceID, "signingKeyId": keyID, "rotationMode": rotationMode, "rotated": true}, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"SERVICE", serviceID}, {"NEW KEY", keyID}, {"ROTATION MODE", rotationMode}, {"STATUS", "rotated"}})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "提供服务的本机设备 ID")
	command.Flags().StringVar(&lineagePath, "lineage", "", "本机 apksigner signing lineage 文件，不会上传 Hive")
	command.Flags().StringVar(&newPackageID, "new-package-id", "", "显式绑定到新的 Android 应用包名")
	addYesFlag(command, &yes)
	return command
}

func readRemoteServiceBinding(cmd *cobra.Command, client *apiclient.Client, deviceSecret, serviceID string) (map[string]any, error) {
	value, err := callAPIWithHeaders(cmd, client, http.MethodGet, "/api/services", nil, http.Header{"X-Hive-Device": []string{deviceSecret}})
	if err != nil {
		return nil, err
	}
	items, err := responseItems(value, "服务")
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		service := objectOf(item)
		if strings.EqualFold(output.Field(service, "id"), serviceID) {
			return service, nil
		}
	}
	return nil, fmt.Errorf("Hive 服务列表中找不到 service ID %s", serviceID)
}

func serviceBindingMatches(remote map[string]any, expected *localServiceDefinition) bool {
	if expected == nil || !strings.EqualFold(optionalServiceString(remote, "id"), expected.ID) ||
		!strings.EqualFold(optionalServiceString(remote, "signingKeyId"), expected.SigningKeyID) ||
		!strings.EqualFold(optionalServiceString(remote, "lineageRootId"), expected.AndroidLineageRootID) ||
		!strings.EqualFold(optionalServiceString(remote, "androidPackageId"), expected.AndroidPackageID) {
		return false
	}
	remoteLineage, ok := remote["lineageKeyIds"].([]any)
	if !ok {
		return len(expected.AndroidLineageKeyIDs) == 0
	}
	ids := make([]string, 0, len(remoteLineage))
	for _, value := range remoteLineage {
		id, ok := value.(string)
		if !ok {
			return false
		}
		ids = append(ids, id)
	}
	return equalCaseInsensitiveStrings(ids, expected.AndroidLineageKeyIDs)
}

func optionalServiceString(object map[string]any, field string) string {
	value, _ := object[field].(string)
	return value
}

func newServiceKeyRevokeCommand(a *App) *cobra.Command {
	var deviceID string
	var yes bool
	command := &cobra.Command{
		Use: "revoke <key-id>", Short: "撤销本机提供端签名密钥", Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("key id 必须是 UUID")
			}
			if err := a.confirmDestructive("撤销签名密钥 "+id+"；本机密钥材料将保留", yes); err != nil {
				return err
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			_, err = callAPIWithHeaders(cmd, auth.Client, http.MethodDelete, "/api/service-keys/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			a.info("已撤销 Hive 中的密钥 %s；本机密钥材料仍保留，请按组织流程另行清理。", id)
			return nil
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "撤销密钥的本机设备 ID")
	addYesFlag(command, &yes)
	return command
}

func privateSigningKeyDirectory(a *App, profile, id string) (string, error) {
	if !signingKeyIDPattern.MatchString(id) {
		return "", newUsageError("key id 必须是 UUID")
	}
	root, err := privateServiceDir(a, profile, "keys")
	if err != nil {
		return "", err
	}
	if err := requirePrivateKeyDirectory(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		return "", fmt.Errorf("本机密钥根目录不安全：%w", err)
	}
	directory := filepath.Join(root, strings.ToLower(id))
	if err := requirePrivateKeyDirectory(directory); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return directory, nil
		}
		return "", fmt.Errorf("本机签名密钥目录不安全：%w", err)
	}
	return directory, nil
}

func readLocalSigningKey(a *App, profile, id string) (*localSigningKey, error) {
	root, err := privateServiceDir(a, profile, "keys")
	if err != nil {
		return nil, err
	}
	if err := requirePrivateKeyDirectory(root); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		return nil, fmt.Errorf("本机密钥根目录不安全：%w", err)
	}
	keyDir, err := privateSigningKeyDirectory(a, profile, id)
	if err != nil {
		return nil, err
	}
	if err := requirePrivateKeyDirectory(keyDir); err != nil {
		return nil, fmt.Errorf("本机签名密钥目录不安全：%w", err)
	}
	path, err := privateServiceFile(a, profile, "keys", strings.ToLower(id))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("本地密钥记录不是权限为 0600 的普通文件")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var key localSigningKey
	if err := json.Unmarshal(data, &key); err != nil {
		return nil, err
	}
	if !strings.EqualFold(key.ID, id) || key.Name == "" || key.Group == "" || key.ProviderID == "" || key.Origin == "" {
		return nil, fmt.Errorf("本地密钥记录缺少必要字段")
	}
	return &key, nil
}

func fetchServiceSigningKeys(ctx context.Context, client *apiclient.Client, device *localServiceDevice) ([]signingKeyMetadata, error) {
	response, err := client.Do(ctx, apiclient.Request{Method: http.MethodGet, Path: "/api/service-keys", Headers: http.Header{"X-Hive-Device": []string{device.Secret}}})
	if err != nil {
		return nil, err
	}
	value, err := output.DecodeAny(response.Body)
	if err != nil {
		return nil, newCLIError("解析签名密钥清单响应失败：" + err.Error())
	}
	items, err := responseItems(value, "签名密钥清单")
	if err != nil {
		return nil, err
	}
	keys := make([]signingKeyMetadata, 0, len(items))
	for _, item := range items {
		data, marshalErr := json.Marshal(item)
		if marshalErr != nil {
			return nil, marshalErr
		}
		var metadata signingKeyMetadata
		if unmarshalErr := json.Unmarshal(data, &metadata); unmarshalErr != nil {
			return nil, unmarshalErr
		}
		keys = append(keys, metadata)
	}
	return keys, nil
}

func readLocalServiceSigningBundle(a *App, auth *authContext, definition *localServiceDefinition) (androidSigningBundle, *localSigningKey, error) {
	if definition.SigningKeyID == "" {
		return androidSigningBundle{}, nil, fmt.Errorf("服务定义没有 signingKeyId")
	}
	key, err := readLocalSigningKey(a, auth.Resolved.Profile, definition.SigningKeyID)
	if err != nil {
		return androidSigningBundle{}, nil, err
	}
	if strings.TrimRight(key.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") {
		return androidSigningBundle{}, nil, fmt.Errorf("本地签名密钥属于另一个 Hive origin")
	}
	if key.ProviderID != definition.DeviceID || key.Group != definition.Group {
		return androidSigningBundle{}, nil, fmt.Errorf("本地签名密钥的设备或分组与服务不一致")
	}
	switch definition.Preset {
	case "android-sign":
		keyDir, err := privateSigningKeyDirectory(a, auth.Resolved.Profile, key.ID)
		if err != nil {
			return androidSigningBundle{}, nil, err
		}
		if key.Kind != "android" || key.Android == nil || key.Android.Alias == "" || key.Android.KeystoreFile != androidKeystoreFile || key.Android.PasswordFile != androidPasswordFile {
			return androidSigningBundle{}, nil, fmt.Errorf("服务引用的本地 Android 密钥定义无效")
		}
		return androidSigningBundle{KeystorePath: filepath.Join(keyDir, key.Android.KeystoreFile), PasswordPath: filepath.Join(keyDir, key.Android.PasswordFile), Alias: key.Android.Alias}, key, nil
	case "apple-sign", "apple-notarize":
		if key.Kind != "apple" || key.Apple == nil {
			return androidSigningBundle{}, nil, fmt.Errorf("服务引用的本地 Apple 身份定义无效")
		}
		if !validAppleReference(key.Apple.Identity, 40) {
			if key.Apple.PKCS12File == applePKCS12File && key.Apple.PasswordFile == applePasswordFile {
				return androidSigningBundle{}, nil, fmt.Errorf("Apple PKCS#12 已恢复，但签名服务需要先在 macOS 执行 import apple --import-keychain 或 key pull --import-keychain")
			}
			return androidSigningBundle{}, nil, fmt.Errorf("服务引用的本地 Apple 身份定义无效")
		}
		if definition.Preset == "apple-notarize" && (!key.NotarizationConfigured || !validAppleReference(key.Apple.NotaryProfile, 128)) {
			return androidSigningBundle{}, nil, fmt.Errorf("Apple 密钥缺少本机公证 profile")
		}
		return androidSigningBundle{}, key, nil
	default:
		return androidSigningBundle{}, nil, fmt.Errorf("未知签名服务预设")
	}
}

// signingKeyAvailableToDevice reports whether a key may be used by the current
// provider. Locally-held keys must belong to the device; same-account/group
// hive_encrypted keys may have been pulled from another provider and are
// therefore valid for rotation regardless of their original provider ID.
func signingKeyAvailableToDevice(key signingKeyMetadata, deviceID string) bool {
	return strings.EqualFold(key.ProviderID, deviceID) || key.CustodyMode == "hive_encrypted"
}

func verifyLocalSigningKey(ctx context.Context, a *App, auth *authContext, device *localServiceDevice, id string) (signingKeyMetadata, error) {
	return verifyLocalSigningKeyWithExpiredHistory(ctx, a, auth, device, id, false)
}

func verifyLocalSigningKeyWithExpiredHistory(ctx context.Context, a *App, auth *authContext, device *localServiceDevice, id string, allowExpired bool) (signingKeyMetadata, error) {
	local, err := readLocalSigningKey(a, auth.Resolved.Profile, id)
	if err != nil {
		return signingKeyMetadata{}, fmt.Errorf("本机未保存可用密钥记录：%w", err)
	}
	if strings.TrimRight(local.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") || local.ProviderID != device.ID || local.Group != device.Group {
		return signingKeyMetadata{}, fmt.Errorf("密钥不属于当前 Hive、提供端或分组")
	}
	response, err := auth.Client.Do(ctx, apiclient.Request{Method: http.MethodGet, Path: "/api/service-keys/" + url.PathEscape(id), Headers: http.Header{"X-Hive-Device": []string{device.Secret}}})
	if err != nil {
		return signingKeyMetadata{}, fmt.Errorf("读取 Hive 密钥清单失败：%w", err)
	}
	value, err := output.DecodeAny(response.Body)
	if err != nil {
		return signingKeyMetadata{}, fmt.Errorf("解析 Hive 密钥详情失败：%w", err)
	}
	encoded, err := json.Marshal(objectOf(value))
	if err != nil {
		return signingKeyMetadata{}, fmt.Errorf("解析 Hive 密钥详情失败：%w", err)
	}
	var remote signingKeyMetadata
	if err := json.Unmarshal(encoded, &remote); err != nil || !strings.EqualFold(remote.ID, id) {
		return signingKeyMetadata{}, fmt.Errorf("Hive 密钥详情无效或不属于当前 ID")
	}
	if remote.RevokedAt != nil {
		return signingKeyMetadata{}, fmt.Errorf("密钥已撤销")
	}
	if !signingKeyAvailableToDevice(remote, device.ID) || remote.Group != device.Group || remote.Kind != local.Kind {
		return signingKeyMetadata{}, fmt.Errorf("Hive 中的密钥归属或类型与本机记录不一致")
	}
	if !strings.EqualFold(remote.Fingerprint, local.Fingerprint) || !strings.EqualFold(remote.FingerprintAlgorithm, local.FingerprintAlgorithm) {
		return signingKeyMetadata{}, fmt.Errorf("Hive 与本机登记的证书指纹不一致")
	}
	if remote.ValidUntil == nil || local.ValidUntil == nil {
		return signingKeyMetadata{}, fmt.Errorf("签名密钥清单缺少证书有效期")
	}
	if !sameOptionalTime(remote.ValidUntil, local.ValidUntil) {
		return signingKeyMetadata{}, fmt.Errorf("Hive 与本机登记的密钥有效期不一致")
	}
	if rejectExpiredSigningCertificate(*remote.ValidUntil, time.Now(), allowExpired) {
		return signingKeyMetadata{}, fmt.Errorf("签名证书已过期")
	}
	if local.NotarizationConfigured != remote.NotarizationConfigured {
		return signingKeyMetadata{}, fmt.Errorf("Hive 与本机的 Apple 公证配置状态不一致")
	}
	var cert *x509.Certificate
	switch local.Kind {
	case "android":
		if local.Android == nil || local.Android.KeystoreFile != androidKeystoreFile || local.Android.PasswordFile != androidPasswordFile || !signingAliasPattern.MatchString(local.Android.Alias) {
			return signingKeyMetadata{}, fmt.Errorf("本机 Android keystore 信息缺失或无效")
		}
		keyDir, dirErr := privateSigningKeyDirectory(a, auth.Resolved.Profile, local.ID)
		if dirErr != nil {
			return signingKeyMetadata{}, dirErr
		}
		bundle := androidSigningBundle{KeystorePath: filepath.Join(keyDir, local.Android.KeystoreFile), PasswordPath: filepath.Join(keyDir, local.Android.PasswordFile), Alias: local.Android.Alias}
		cert, err = inspectAndroidSigningBundleWithExpiredCertificate(ctx, bundle, allowExpired)
	case "apple":
		if local.Apple == nil {
			return signingKeyMetadata{}, fmt.Errorf("本机 Apple 身份信息缺失")
		}
		if local.Apple.Identity != "" {
			cert, _, err = inspectAppleSigningIdentity(ctx, local.Apple.Identity)
		} else if local.Apple.PKCS12File == applePKCS12File && local.Apple.PasswordFile == applePasswordFile {
			keyDir, dirErr := privateSigningKeyDirectory(a, auth.Resolved.Profile, local.ID)
			if dirErr != nil {
				return signingKeyMetadata{}, dirErr
			}
			cert, err = inspectApplePKCS12Bundle(ctx, filepath.Join(keyDir, local.Apple.PKCS12File), filepath.Join(keyDir, local.Apple.PasswordFile), allowExpired)
		} else {
			return signingKeyMetadata{}, fmt.Errorf("本机 Apple 身份或 PKCS#12 信息缺失")
		}
		if err == nil && local.NotarizationConfigured {
			err = verifyAppleNotaryProfile(ctx, local.Apple.NotaryProfile)
		}
	default:
		return signingKeyMetadata{}, fmt.Errorf("未知密钥类型")
	}
	if err != nil {
		return signingKeyMetadata{}, fmt.Errorf("本机身份不可用或无法读取：%w", err)
	}
	if cert == nil {
		return signingKeyMetadata{}, fmt.Errorf("本机身份没有可验证的证书")
	}
	if certificateSHA256(cert) != strings.ToLower(remote.Fingerprint) || cert.NotAfter.UTC().Format(time.RFC3339Nano) != remote.ValidUntil.UTC().Format(time.RFC3339Nano) {
		return signingKeyMetadata{}, fmt.Errorf("本机证书指纹或有效期与 Hive 清单不匹配")
	}
	if rejectExpiredSigningCertificate(cert.NotAfter, time.Now(), allowExpired) {
		return signingKeyMetadata{}, fmt.Errorf("本机签名证书已过期")
	}
	return remote, nil
}

func rejectExpiredSigningCertificate(notAfter, now time.Time, allowExpired bool) bool {
	return !allowExpired && !notAfter.After(now)
}

func registerLocalSigningKey(cmd *cobra.Command, a *App, auth *authContext, device *localServiceDevice, metadata signingKeyMetadata, stagingDir string, local *localSigningKey, uploadCustody bool) error {
	if uploadCustody {
		if err := preflightSigningKeyCustodySize(stagingDir, local); err != nil {
			return err
		}
	}
	body := map[string]any{
		"name": metadata.Name, "kind": metadata.Kind, "fingerprint": metadata.Fingerprint,
		"fingerprintAlgorithm": metadata.FingerprintAlgorithm, "validUntil": metadata.ValidUntil,
		"notarizationConfigured": metadata.NotarizationConfigured,
	}
	value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/service-keys", body, http.Header{"X-Hive-Device": []string{device.Secret}})
	if err != nil {
		return err
	}
	response := objectOf(value)
	id := output.Field(response, "id")
	if !signingKeyIDPattern.MatchString(id) {
		return newCLIError("Hive 登记密钥响应缺少有效 UUID；请在 Hive 清单中核对是否已创建记录。")
	}
	metadata.ID = strings.ToLower(id)
	local.ID, local.Name, local.Group, local.ProviderID = metadata.ID, metadata.Name, metadata.Group, metadata.ProviderID
	local.Kind, local.Fingerprint, local.FingerprintAlgorithm = metadata.Kind, metadata.Fingerprint, metadata.FingerprintAlgorithm
	local.ValidUntil, local.NotarizationConfigured, local.Origin = metadata.ValidUntil, metadata.NotarizationConfigured, auth.Resolved.Origin
	localPath, err := privateServiceFile(a, auth.Resolved.Profile, "keys", metadata.ID)
	if err != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
	}
	keysRoot, err := privateServiceDir(a, auth.Resolved.Profile, "keys")
	if err != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
	}
	if err := os.MkdirAll(keysRoot, 0o700); err != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
	}
	rootInfo, err := os.Lstat(keysRoot)
	if err != nil || !rootInfo.IsDir() || rootInfo.Mode()&os.ModeSymlink != 0 {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, fmt.Errorf("本机密钥根路径必须是真实目录"))
	}
	if err := os.Chmod(keysRoot, 0o700); err != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
	}
	if err := protectPrivateDirectoryACL(keysRoot); err != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
	}
	finalDir, dirErr := privateSigningKeyDirectory(a, auth.Resolved.Profile, metadata.ID)
	if dirErr != nil {
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, dirErr)
	}
	if stagingDir != "" {
		if err := os.Rename(stagingDir, finalDir); err != nil {
			return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, stagingDir, err)
		}
	} else {
		if err := os.Mkdir(finalDir, 0o700); err != nil {
			return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, "", err)
		}
		if err := os.Chmod(finalDir, 0o700); err != nil {
			_ = os.RemoveAll(finalDir)
			return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, "", err)
		}
		if err := protectPrivateDirectoryACL(finalDir); err != nil {
			_ = os.RemoveAll(finalDir)
			return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, "", err)
		}
	}
	if local.Android != nil {
		local.Android.KeystoreFile = androidKeystoreFile
		local.Android.PasswordFile = androidPasswordFile
	}
	if err := writePrivateJSON(localPath, local); err != nil {
		if finalDir, dirErr := privateSigningKeyDirectory(a, auth.Resolved.Profile, metadata.ID); dirErr == nil {
			_ = os.RemoveAll(finalDir)
		}
		return revokeOrphanedSigningKey(cmd, auth, device, metadata.ID, "", err)
	}
	custodyMode := "local_only"
	if uploadCustody {
		uploaded, uploadErr := uploadLocalSigningKeyCustody(cmd, auth, device, finalDir, local)
		if uploadErr != nil {
			return newCLIError(fmt.Sprintf("密钥 %s 已在 Hive 登记并保存在本机，但上传加密托管失败：%v", metadata.ID, uploadErr)).withHint("可稍后重试：hive service key upload " + metadata.ID)
		}
		custodyMode = uploaded
	}
	view := map[string]any{"id": metadata.ID, "name": metadata.Name, "kind": metadata.Kind, "custodyMode": custodyMode, "fingerprint": metadata.Fingerprint, "validUntil": metadata.ValidUntil, "registered": true, "localMaterialStored": true}
	return a.renderValue(auth.Resolved, view, "table", func() error {
		return writeDetailTable(a.Out, [][2]string{{"ID", metadata.ID}, {"NAME", metadata.Name}, {"KIND", metadata.Kind}, {"CUSTODY", custodyMode}, {"FINGERPRINT", metadata.Fingerprint}, {"VALID UNTIL", formatOptionalTime(metadata.ValidUntil)}, {"LOCAL MATERIAL", "stored on provider"}})
	})
}

func revokeOrphanedSigningKey(cmd *cobra.Command, auth *authContext, device *localServiceDevice, id, stagingDir string, cause error) error {
	if stagingDir != "" {
		_ = os.RemoveAll(stagingDir)
	}
	_, rollbackErr := callAPIWithHeaders(cmd, auth.Client, http.MethodDelete, "/api/service-keys/"+url.PathEscape(id), nil, http.Header{"X-Hive-Device": []string{device.Secret}})
	if rollbackErr != nil {
		return newCLIError("本地密钥保存失败，且 Hive 元数据撤销未确认；请检查密钥清单并撤销孤立记录。原因：" + cause.Error())
	}
	return newCLIError("本地密钥保存失败，已尝试撤销 Hive 元数据：" + cause.Error())
}

func newSigningKeyStagingDirectory(root string) (string, error) {
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("创建本地密钥目录失败")
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("本机密钥根路径必须是真实目录")
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return "", fmt.Errorf("保护本地密钥目录失败")
	}
	if err := protectPrivateDirectoryACL(root); err != nil {
		return "", fmt.Errorf("保护本地密钥目录 ACL 失败：%w", err)
	}
	dir, err := os.MkdirTemp(root, ".key-stage-*")
	if err != nil {
		return "", fmt.Errorf("创建本地密钥暂存目录失败")
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("保护本地密钥暂存目录失败")
	}
	if err := protectPrivateDirectoryACL(dir); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("保护本地密钥暂存 ACL 失败：%w", err)
	}
	return dir, nil
}

func requirePrivateKeyDirectory(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !privateDirectoryIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("目录必须是权限为 0700 的真实目录")
	}
	return nil
}

func importAndroidSigningBundle(ctx context.Context, source, stagingDir, alias string, password []byte) (androidSigningBundle, error) {
	var bundle androidSigningBundle
	if !signingAliasPattern.MatchString(alias) || len(password) == 0 || bytes.IndexByte(password, 0) >= 0 {
		return bundle, fmt.Errorf("密钥别名或口令格式无效")
	}
	if err := copyImportedKeystore(source, filepath.Join(stagingDir, androidKeystoreFile)); err != nil {
		return bundle, err
	}
	passwordPath := filepath.Join(stagingDir, androidPasswordFile)
	if err := writeSigningSecretFile(passwordPath, string(password)); err != nil {
		return bundle, fmt.Errorf("无法保护本地 Android 密钥库口令")
	}
	return androidSigningBundle{KeystorePath: filepath.Join(stagingDir, androidKeystoreFile), PasswordPath: passwordPath, Alias: alias}, nil
}

func copyImportedKeystore(source, destination string) error {
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > maxImportedKeystore {
		return fmt.Errorf("导入密钥库必须是大小不超过 256 MiB 的普通文件")
	}
	input, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("打开导入密钥库失败")
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return fmt.Errorf("导入密钥库在读取期间发生变化")
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("在私有目录创建密钥库失败")
	}
	_, copyErr := io.Copy(output, io.LimitReader(input, maxImportedKeystore+1))
	syncErr := output.Sync()
	closeErr := output.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return fmt.Errorf("复制导入密钥库失败")
	}
	result, err := os.Stat(destination)
	if err != nil || result.Size() != info.Size() || result.Size() > maxImportedKeystore {
		_ = os.Remove(destination)
		return fmt.Errorf("导入密钥库长度不一致")
	}
	return chmodRegularFile(destination, 0o600)
}

func readImportPassword(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil || !privateFileIsProtected(info, path) || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > 4096 {
		return nil, fmt.Errorf("口令文件必须是权限受限的普通文件且不超过 4 KiB")
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开口令文件失败")
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, fmt.Errorf("口令文件在读取期间发生变化")
	}
	data, err := io.ReadAll(io.LimitReader(file, 4097))
	if err != nil || len(data) > 4096 {
		return nil, fmt.Errorf("读取口令文件失败")
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	data = bytes.TrimSuffix(data, []byte("\r"))
	if len(data) == 0 || bytes.IndexByte(data, 0) >= 0 {
		return nil, fmt.Errorf("口令文件内容无效")
	}
	return data, nil
}

func inspectAndroidSigningBundle(ctx context.Context, bundle androidSigningBundle) (*x509.Certificate, error) {
	return inspectAndroidSigningBundleWithExpiredCertificate(ctx, bundle, false)
}

func inspectAndroidSigningBundleWithExpiredCertificate(ctx context.Context, bundle androidSigningBundle, allowExpired bool) (*x509.Certificate, error) {
	if !signingAliasPattern.MatchString(bundle.Alias) {
		return nil, fmt.Errorf("Android key alias is invalid")
	}
	if err := requirePrivateRegularFile(bundle.KeystorePath); err != nil {
		return nil, fmt.Errorf("keystore is unavailable or has unsafe permissions")
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil {
		return nil, fmt.Errorf("keystore unlock file is unavailable or has unsafe permissions")
	}
	defer zeroSigningSecret(password)
	tool, err := exec.LookPath("keytool")
	if err != nil {
		return nil, fmt.Errorf("keytool from a JDK is unavailable")
	}
	commandCtx, cancel := context.WithTimeout(ctx, androidSigningTimeout)
	defer cancel()
	entryCheck := exec.CommandContext(commandCtx, tool, "-J-Duser.language=en", "-J-Duser.country=US", "-list", "-v", "-keystore", bundle.KeystorePath, "-storetype", "PKCS12", "-alias", bundle.Alias, "-storepass:env", androidPasswordEnv)
	entryCheck.Env = signingCommandEnv(androidPasswordEnv, string(password))
	entryCheck.Stderr = io.Discard
	entryDetails, err := entryCheck.Output()
	if err != nil || !bytes.Contains(entryDetails, []byte("Entry type: PrivateKeyEntry")) {
		return nil, fmt.Errorf("configured Android entry does not contain a usable private signing key")
	}
	command := exec.CommandContext(commandCtx, tool, "-exportcert", "-rfc", "-keystore", bundle.KeystorePath, "-storetype", "PKCS12", "-alias", bundle.Alias, "-storepass:env", androidPasswordEnv)
	command.Env = signingCommandEnv(androidPasswordEnv, string(password))
	command.Stderr = io.Discard
	output, err := command.Output()
	if err != nil {
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return nil, fmt.Errorf("keytool certificate export timed out")
		}
		return nil, fmt.Errorf("keytool could not read the configured key alias")
	}
	block, _ := pem.Decode(output)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("keytool returned no X.509 certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("keytool certificate is invalid")
	}
	if rejectExpiredSigningCertificate(cert.NotAfter, time.Now(), allowExpired) {
		return nil, fmt.Errorf("certificate is expired")
	}
	if cert.NotBefore.After(time.Now()) {
		return nil, fmt.Errorf("certificate is not yet valid")
	}
	return cert, nil
}

func inspectAppleSigningIdentity(ctx context.Context, requested string) (*x509.Certificate, string, error) {
	if runtimeGOOS() != "darwin" {
		return nil, "", fmt.Errorf("Apple Keychain inspection requires macOS")
	}
	if strings.TrimSpace(requested) == "" || len(requested) > 256 || strings.ContainsAny(requested, "\x00\r\n") {
		return nil, "", fmt.Errorf("identity reference is invalid")
	}
	security, err := exec.LookPath("security")
	if err != nil {
		return nil, "", fmt.Errorf("macOS security tool is unavailable")
	}
	identityCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	identityCommand := exec.CommandContext(identityCtx, security, "find-identity", "-v", "-p", "codesigning")
	identityCommand.Env = signingCommandEnv(androidPasswordEnv, "")
	identityCommand.Stderr = io.Discard
	identityOutput, err := identityCommand.Output()
	if err != nil {
		return nil, "", fmt.Errorf("could not list valid code-signing identities")
	}
	var matchedFingerprint string
	for _, line := range strings.Split(string(identityOutput), "\n") {
		match := appleIdentityLinePattern.FindStringSubmatch(line)
		if len(match) != 3 {
			continue
		}
		fingerprint, name := strings.ToUpper(match[1]), strings.TrimSpace(match[2])
		if strings.EqualFold(requested, fingerprint) || strings.EqualFold(requested, name) {
			if matchedFingerprint != "" && matchedFingerprint != fingerprint {
				return nil, "", fmt.Errorf("identity name matches multiple certificates; specify its SHA-1 fingerprint")
			}
			matchedFingerprint = fingerprint
		}
	}
	if matchedFingerprint == "" {
		return nil, "", fmt.Errorf("identity is not a valid code-signing identity in the current user's Keychain")
	}

	certCtx, certCancel := context.WithTimeout(ctx, 30*time.Second)
	defer certCancel()
	certCommand := exec.CommandContext(certCtx, security, "find-certificate", "-a", "-p")
	certCommand.Env = signingCommandEnv(androidPasswordEnv, "")
	certCommand.Stderr = io.Discard
	var certOutput limitedBuffer
	certOutput.limit = 32 << 20
	certCommand.Stdout = &certOutput
	if err := certCommand.Run(); err != nil {
		return nil, "", fmt.Errorf("could not export public certificates from the user Keychain")
	}
	remaining := certOutput.Bytes()
	for len(remaining) > 0 {
		block, rest := pem.Decode(remaining)
		if block == nil {
			break
		}
		remaining = rest
		if block.Type != "CERTIFICATE" {
			continue
		}
		cert, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			continue
		}
		fingerprint := sha1.Sum(cert.Raw)
		if strings.EqualFold(hex.EncodeToString(fingerprint[:]), matchedFingerprint) {
			if !cert.NotAfter.After(time.Now()) || cert.NotBefore.After(time.Now()) {
				return nil, "", fmt.Errorf("Apple signing certificate is expired or not yet valid")
			}
			return cert, matchedFingerprint, nil
		}
	}
	return nil, "", fmt.Errorf("matching public certificate was not found in the current user's Keychain")
}

func verifyAppleNotaryProfile(ctx context.Context, profile string) error {
	if runtimeGOOS() != "darwin" {
		return fmt.Errorf("Apple notarization profiles require macOS")
	}
	if !validAppleReference(profile, 128) {
		return fmt.Errorf("profile reference is invalid")
	}
	xcrun, err := exec.LookPath("xcrun")
	if err != nil {
		return fmt.Errorf("xcrun is unavailable")
	}
	verifyCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	command := exec.CommandContext(verifyCtx, xcrun, "notarytool", "history", "--keychain-profile", profile, "--output-format", "json")
	command.Env = signingCommandEnv(androidPasswordEnv, "")
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Run(); err != nil {
		if errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("notarytool profile check timed out")
		}
		return fmt.Errorf("notarytool could not use the local Keychain profile")
	}
	return nil
}

func installAndroidSigningLineage(ctx context.Context, a *App, auth *authContext, device *localServiceDevice, serviceID, source, rootFingerprint, previousFingerprint, newFingerprint string) (string, []string, func(), error) {
	if len(newFingerprint) < 12 {
		return "", nil, func() {}, fmt.Errorf("new Android certificate fingerprint is invalid")
	}
	info, err := os.Lstat(source)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() <= 0 || info.Size() > 16<<20 {
		return "", nil, func() {}, fmt.Errorf("lineage must be a regular file no larger than 16 MiB")
	}
	servicePath, err := privateServiceFile(a, auth.Resolved.Profile, "services", serviceID)
	if err != nil {
		return "", nil, func() {}, err
	}
	serviceDir := filepath.Join(filepath.Dir(servicePath), serviceID)
	if _, err := ensurePrivateSigningDirectory(serviceDir); err != nil {
		return "", nil, func() {}, err
	}
	lineageFile := "android-lineage-" + strings.ToLower(newFingerprint[:12]) + ".bin"
	destination := filepath.Join(serviceDir, lineageFile)
	if err := requireSigningPathAbsent(destination); err != nil {
		return "", nil, func() {}, fmt.Errorf("a signing lineage is already saved for this service")
	}
	if err := copyImportedKeystore(source, destination); err != nil {
		return "", nil, func() {}, err
	}
	chain, err := readAndroidSigningLineage(ctx, destination)
	if err != nil {
		_ = os.Remove(destination)
		return "", nil, func() {}, err
	}
	if len(chain) < 2 || len(chain) > 33 || !strings.EqualFold(chain[0], rootFingerprint) || !strings.EqualFold(chain[len(chain)-2], previousFingerprint) || !strings.EqualFold(chain[len(chain)-1], newFingerprint) {
		_ = os.Remove(destination)
		return "", nil, func() {}, fmt.Errorf("lineage 必须从已绑定根证书延伸，并以当前证书和新证书作为最后两项")
	}
	registeredKeys, err := fetchServiceSigningKeys(ctx, auth.Client, device)
	if err != nil {
		_ = os.Remove(destination)
		return "", nil, func() {}, fmt.Errorf("读取 Hive 历史密钥失败：%w", err)
	}
	lineageKeyIDs := make([]string, 0, len(chain)-1)
	for _, fingerprint := range chain[:len(chain)-1] {
		var match *signingKeyMetadata
		for i := range registeredKeys {
			candidate := &registeredKeys[i]
			if candidate.Kind != "android" || !strings.EqualFold(candidate.Fingerprint, fingerprint) || !signingKeyAvailableToDevice(*candidate, device.ID) || candidate.Group != device.Group {
				continue
			}
			// Historical lineage certificates may already be expired; only the
			// active target key is required to be currently valid.
			if candidate.RevokedAt != nil || candidate.ValidUntil == nil || match != nil {
				_ = os.Remove(destination)
				return "", nil, func() {}, fmt.Errorf("lineage 中的签名证书未在 Hive 中唯一登记或已撤销")
			}
			match = candidate
		}
		if match == nil {
			_ = os.Remove(destination)
			return "", nil, func() {}, fmt.Errorf("lineage 中的历史证书缺少可用的 Hive key ID")
		}
		if _, err := verifyLocalSigningKeyWithExpiredHistory(ctx, a, auth, device, match.ID, true); err != nil {
			_ = os.Remove(destination)
			return "", nil, func() {}, fmt.Errorf("验证 lineage 历史签名密钥失败：%w", err)
		}
		lineageKeyIDs = append(lineageKeyIDs, match.ID)
	}
	cleanup := func() { _ = os.Remove(destination) }
	return lineageFile, lineageKeyIDs, cleanup, nil
}

func readAndroidSigningLineage(parent context.Context, path string) ([]string, error) {
	tool, err := exec.LookPath("apksigner")
	if err != nil {
		return nil, fmt.Errorf("Android SDK apksigner is unavailable")
	}
	ctx, cancel := context.WithTimeout(parent, androidSigningTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, tool, "lineage", "--in", path, "--print-certs")
	command.Env = signingCommandEnv(androidPasswordEnv, "")
	command.Stderr = io.Discard
	var output limitedBuffer
	output.limit = 1 << 20
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("apksigner rejected the Android signing lineage")
	}
	var fingerprints []string
	for _, match := range androidLineageDigestPattern.FindAllStringSubmatch(output.String(), -1) {
		fingerprints = append(fingerprints, strings.ToLower(match[1]))
	}
	if len(fingerprints) < 2 {
		return nil, fmt.Errorf("Android signing lineage contains fewer than two signing certificates")
	}
	return fingerprints, nil
}

func verifyAndroidSigningLineage(ctx context.Context, expectedPath, signedAPKPath string) error {
	expected, err := readAndroidSigningLineage(ctx, expectedPath)
	if err != nil {
		return err
	}
	actual, err := readAndroidSigningLineage(ctx, signedAPKPath)
	if err != nil {
		return err
	}
	if len(expected) != len(actual) {
		return fmt.Errorf("signed APK lineage length differs from the selected lineage")
	}
	for i := range expected {
		if !strings.EqualFold(expected[i], actual[i]) {
			return fmt.Errorf("signed APK lineage differs from the selected lineage")
		}
	}
	return nil
}

func certificateSHA256(cert *x509.Certificate) string {
	digest := sha256.Sum256(cert.Raw)
	return hex.EncodeToString(digest[:])
}

func timePointer(value time.Time) *time.Time { value = value.UTC(); return &value }

func sameOptionalTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return left.UTC().Format(time.RFC3339Nano) == right.UTC().Format(time.RFC3339Nano)
}

func formatOptionalTime(value *time.Time) string {
	if value == nil {
		return ""
	}
	return value.UTC().Format(time.RFC3339)
}

type limitedBuffer struct {
	bytes.Buffer
	limit int64
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	if int64(b.Len()+len(data)) > b.limit {
		return 0, fmt.Errorf("tool output exceeded limit")
	}
	return b.Buffer.Write(data)
}

func inspectAndroidPackageID(ctx context.Context, apkPath string) (string, error) {
	tool, err := exec.LookPath("apkanalyzer")
	if err != nil {
		return "", fmt.Errorf("apkanalyzer from Android SDK command-line tools is unavailable")
	}
	commandCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, tool, "manifest", "application-id", apkPath)
	command.Env = signingCommandEnv(androidPasswordEnv, "")
	command.Stderr = io.Discard
	var result limitedBuffer
	result.limit = 1024
	command.Stdout = &result
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("could not read APK application ID")
	}
	packageID := strings.TrimSpace(result.String())
	if !androidPackageIDPattern.MatchString(packageID) {
		return "", fmt.Errorf("APK application ID is invalid")
	}
	return packageID, nil
}

func signingKeyCustodyLabel(mode string) string {
	if strings.TrimSpace(mode) == "" {
		return "local_only"
	}
	return mode
}

func newServiceKeyUploadCommand(a *App) *cobra.Command {
	var deviceID string
	command := &cobra.Command{
		Use: "upload <key-id>", Short: "将本机已登记的签名密钥加密托管到 Hive", Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.ToLower(strings.TrimSpace(args[0]))
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("key id 必须是 UUID")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			local, err := readLocalSigningKey(a, auth.Resolved.Profile, id)
			if err != nil {
				return newCLIError("读取本机签名密钥失败：" + err.Error())
			}
			if strings.TrimRight(local.Origin, "/") != strings.TrimRight(auth.Resolved.Origin, "/") || local.ProviderID != device.ID {
				return newCLIError("只有登记该密钥的当前提供端设备可以上传加密托管")
			}
			keyDir, err := privateSigningKeyDirectory(a, auth.Resolved.Profile, id)
			if err != nil {
				return err
			}
			custodyMode, err := uploadLocalSigningKeyCustody(cmd, auth, device, keyDir, local)
			if err != nil {
				return newCLIError("上传加密托管失败：" + err.Error())
			}
			view := map[string]any{"keyId": id, "kind": local.Kind, "custodyMode": custodyMode}
			return a.renderValue(auth.Resolved, view, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{{"KEY ID", id}, {"KIND", local.Kind}, {"CUSTODY", custodyMode}})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "上传密钥的本机设备 ID")
	return command
}

func newServiceKeyPullCommand(a *App) *cobra.Command {
	var deviceID string
	var force, importKeychain bool
	command := &cobra.Command{
		Use: "pull <key-id>", Short: "从 Hive 拉取加密托管的签名密钥并校验落盘", Args: exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := strings.ToLower(strings.TrimSpace(args[0]))
			if !signingKeyIDPattern.MatchString(id) {
				return newUsageError("key id 必须是 UUID")
			}
			auth, err := a.requireAuth()
			if err != nil {
				return err
			}
			device, _, err := a.selectServiceDevice(auth, deviceID)
			if err != nil {
				return err
			}
			if auth.Client.DryRun {
				return nil
			}
			localPath, err := privateServiceFile(a, auth.Resolved.Profile, "keys", id)
			if err != nil {
				return err
			}
			finalDirCheck, _ := privateSigningKeyDirectory(a, auth.Resolved.Profile, id)
			if !force {
				if _, statErr := os.Lstat(localPath); statErr == nil {
					return newUsageError("本机已存在该密钥记录；如需覆盖请传入 --force")
				}
				if finalDirCheck != "" {
					if _, statErr := os.Lstat(finalDirCheck); statErr == nil {
						return newUsageError("本机已存在该密钥目录；如需覆盖请传入 --force")
					}
				}
			}
			value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodGet, "/api/service-keys/"+url.PathEscape(id)+"/custody", nil, http.Header{"X-Hive-Device": []string{device.Secret}})
			if err != nil {
				return err
			}
			encoded, err := json.Marshal(objectOf(value))
			if err != nil {
				return newCLIError("解析托管密钥响应失败")
			}
			var payload struct {
				Key           signingKeyMetadata `json:"key"`
				PKCS12Base64  string             `json:"pkcs12Base64"`
				Password      string             `json:"password"`
				Alias         string             `json:"alias"`
				Identity      string             `json:"identity"`
				NotaryProfile string             `json:"notaryProfile"`
				CustodySHA256 string             `json:"custodySha256"`
			}
			if err := json.Unmarshal(encoded, &payload); err != nil || !strings.EqualFold(payload.Key.ID, id) {
				return newCLIError("解析托管密钥响应失败：缺少有效密钥元数据")
			}
			if payload.Key.Group != device.Group {
				return newCLIError("托管密钥所属分组与当前设备不一致")
			}
			if payload.Key.RevokedAt != nil || payload.Key.CustodyMode != "hive_encrypted" ||
				payload.Key.FingerprintAlgorithm != "sha256" || payload.Key.ValidUntil == nil ||
				!signingFingerprintPattern.MatchString(strings.ToLower(payload.Key.Fingerprint)) {
				return newCLIError("托管密钥元数据缺少有效指纹或有效期")
			}
			rawP12, err := base64.StdEncoding.DecodeString(strings.TrimSpace(payload.PKCS12Base64))
			if err != nil || len(rawP12) == 0 || len(rawP12) > maxCustodyPKCS12Bytes {
				return newCLIError("托管 PKCS#12 载荷解码失败或超过大小上限")
			}
			sum := sha256.Sum256(rawP12)
			if !strings.EqualFold(hex.EncodeToString(sum[:]), strings.TrimSpace(payload.CustodySHA256)) {
				return newCLIError("托管 PKCS#12 载荷 SHA-256 校验失败，已拒绝落盘")
			}
			if payload.Password == "" || strings.ContainsAny(payload.Password, "\x00\r\n") {
				return newCLIError("托管密钥缺少有效解锁口令")
			}
			keysRoot, err := privateServiceDir(a, auth.Resolved.Profile, "keys")
			if err != nil {
				return err
			}
			stage, err := newSigningKeyStagingDirectory(keysRoot)
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)

			local := &localSigningKey{
				ID:                     id,
				Name:                   payload.Key.Name,
				Group:                  payload.Key.Group,
				ProviderID:             device.ID,
				Kind:                   payload.Key.Kind,
				Fingerprint:            strings.ToLower(payload.Key.Fingerprint),
				FingerprintAlgorithm:   strings.ToLower(payload.Key.FingerprintAlgorithm),
				ValidUntil:             payload.Key.ValidUntil,
				NotarizationConfigured: payload.Key.NotarizationConfigured,
				Origin:                 auth.Resolved.Origin,
			}
			var cert *x509.Certificate
			switch payload.Key.Kind {
			case "android":
				if importKeychain {
					return newUsageError("--import-keychain 仅适用于 Apple 密钥")
				}
				alias := strings.TrimSpace(payload.Alias)
				if !signingAliasPattern.MatchString(alias) {
					return newCLIError("托管 Android 密钥缺少有效 alias")
				}
				ksPath := filepath.Join(stage, androidKeystoreFile)
				pwPath := filepath.Join(stage, androidPasswordFile)
				if err := writePrivateBinaryFile(ksPath, rawP12); err != nil {
					return newCLIError("写入暂存 Android 密钥库失败：" + err.Error())
				}
				if err := writeSigningSecretFile(pwPath, payload.Password); err != nil {
					return newCLIError("写入暂存 Android 密钥口令失败：" + err.Error())
				}
				cert, err = inspectAndroidSigningBundle(cmd.Context(), androidSigningBundle{KeystorePath: ksPath, PasswordPath: pwPath, Alias: alias})
				if err != nil {
					return newCLIError("校验拉取的 Android 密钥库失败，已拒绝落盘：" + err.Error())
				}
				local.Android = &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: alias}
			case "apple":
				p12File := filepath.Join(stage, applePKCS12File)
				pwPath := filepath.Join(stage, applePasswordFile)
				if err := writePrivateBinaryFile(p12File, rawP12); err != nil {
					return newCLIError("写入暂存 Apple PKCS#12 失败：" + err.Error())
				}
				if err := writeSigningSecretFile(pwPath, payload.Password); err != nil {
					return newCLIError("写入暂存 Apple 口令失败：" + err.Error())
				}
				cert, err = inspectApplePKCS12Bundle(cmd.Context(), p12File, pwPath, false)
				if err != nil {
					return newCLIError("校验拉取的 Apple PKCS#12 失败，已拒绝落盘：" + err.Error())
				}
				local.Apple = &localAppleSigningKey{
					NotaryProfile: strings.TrimSpace(payload.NotaryProfile),
					PKCS12File:    applePKCS12File,
					PasswordFile:  applePasswordFile,
				}
			default:
				return newCLIError("不支持的签名密钥类型：" + payload.Key.Kind)
			}
			if !strings.EqualFold(certificateSHA256(cert), payload.Key.Fingerprint) {
				return newCLIError("拉取证书的 SHA-256 指纹与 Hive 清单不匹配，已拒绝落盘")
			}
			if cert.NotAfter.UTC().Format(time.RFC3339Nano) != payload.Key.ValidUntil.UTC().Format(time.RFC3339Nano) {
				return newCLIError("拉取证书的有效期与 Hive 清单不匹配，已拒绝落盘")
			}
			if payload.Key.Kind == "apple" && importKeychain {
				if err := importApplePKCS12ToKeychain(cmd.Context(), filepath.Join(stage, applePKCS12File), filepath.Join(stage, applePasswordFile)); err != nil {
					return newCLIError("导入 Apple PKCS#12 到本机钥匙串失败：" + err.Error())
				}
				sha1Sum := sha1.Sum(cert.Raw)
				local.Apple.Identity = strings.ToUpper(hex.EncodeToString(sha1Sum[:]))
			}
			finalDir, err := privateSigningKeyDirectory(a, auth.Resolved.Profile, id)
			if err != nil {
				return err
			}
			backupDir := ""
			if force {
				if _, statErr := os.Lstat(finalDir); statErr == nil {
					backupDir = finalDir + ".bak-" + strconv.FormatInt(time.Now().UnixNano(), 10)
					if err := os.Rename(finalDir, backupDir); err != nil {
						return newCLIError("备份旧本机密钥目录失败：" + err.Error())
					}
				}
			}
			if err := os.Rename(stage, finalDir); err != nil {
				if backupDir != "" {
					_ = os.Rename(backupDir, finalDir)
				}
				return newCLIError("安装本机密钥目录失败：" + err.Error())
			}
			if err := writePrivateJSON(localPath, local); err != nil {
				_ = os.RemoveAll(finalDir)
				if backupDir != "" {
					_ = os.Rename(backupDir, finalDir)
				}
				return newCLIError("写入本机密钥元数据失败：" + err.Error())
			}
			if backupDir != "" {
				_ = os.RemoveAll(backupDir)
			}
			view := map[string]any{
				"id": id, "name": payload.Key.Name, "kind": payload.Key.Kind,
				"fingerprint": local.Fingerprint, "validUntil": local.ValidUntil,
				"custodyMode": "hive_encrypted", "pulled": true,
			}
			return a.renderValue(auth.Resolved, view, "table", func() error {
				return writeDetailTable(a.Out, [][2]string{
					{"ID", id}, {"NAME", payload.Key.Name}, {"KIND", payload.Key.Kind},
					{"FINGERPRINT", local.Fingerprint}, {"VALID UNTIL", formatOptionalTime(local.ValidUntil)},
					{"STATUS", "pulled and verified"},
				})
			})
		},
	}
	command.Flags().StringVar(&deviceID, "device", "", "接收密钥的本机设备 ID")
	command.Flags().BoolVar(&force, "force", false, "覆盖本机已存在的同 ID 密钥目录")
	command.Flags().BoolVar(&importKeychain, "import-keychain", false, "macOS 下同时将拉取的 Apple PKCS#12 导入当前用户钥匙串")
	return command
}

func uploadLocalSigningKeyCustody(cmd *cobra.Command, auth *authContext, device *localServiceDevice, keyDir string, local *localSigningKey) (string, error) {
	var p12Path, passPath, alias, identity, notaryProfile string
	switch local.Kind {
	case "android":
		if local.Android == nil || local.Android.KeystoreFile != androidKeystoreFile || local.Android.PasswordFile != androidPasswordFile || !signingAliasPattern.MatchString(local.Android.Alias) {
			return "", fmt.Errorf("本机 Android 密钥材料不完整")
		}
		p12Path = filepath.Join(keyDir, local.Android.KeystoreFile)
		passPath = filepath.Join(keyDir, local.Android.PasswordFile)
		alias = local.Android.Alias
	case "apple":
		if local.Apple == nil || local.Apple.PKCS12File != applePKCS12File || local.Apple.PasswordFile != applePasswordFile {
			return "", fmt.Errorf("该 Apple 密钥仅引用本机钥匙串身份，不包含可托管的 .p12 文件；请使用 import apple --p12 导入")
		}
		p12Path = filepath.Join(keyDir, local.Apple.PKCS12File)
		passPath = filepath.Join(keyDir, local.Apple.PasswordFile)
		identity = local.Apple.Identity
		notaryProfile = local.Apple.NotaryProfile
	default:
		return "", fmt.Errorf("不支持的密钥类型：%s", local.Kind)
	}
	if err := requirePrivateRegularFile(p12Path); err != nil {
		return "", fmt.Errorf("密钥库文件不可用或权限不安全")
	}
	rawP12, err := os.ReadFile(p12Path)
	if err != nil || len(rawP12) == 0 || len(rawP12) > maxCustodyPKCS12Bytes {
		return "", fmt.Errorf("密钥库文件无法读取或超过 512 KiB 托管上限")
	}
	password, err := readPrivateSecretFile(passPath)
	if err != nil {
		return "", fmt.Errorf("密钥库口令文件不可用或权限不安全")
	}
	defer zeroSigningSecret(password)
	var cert *x509.Certificate
	switch local.Kind {
	case "android":
		cert, err = inspectAndroidSigningBundle(cmd.Context(), androidSigningBundle{KeystorePath: p12Path, PasswordPath: passPath, Alias: alias})
	case "apple":
		cert, err = inspectApplePKCS12Bundle(cmd.Context(), p12Path, passPath, false)
	}
	if err != nil || cert == nil || local.ValidUntil == nil ||
		!strings.EqualFold(certificateSHA256(cert), local.Fingerprint) ||
		cert.NotAfter.UTC().Format(time.RFC3339Nano) != local.ValidUntil.UTC().Format(time.RFC3339Nano) {
		return "", fmt.Errorf("本机密钥材料与登记的 SHA-256 指纹或有效期不一致")
	}
	body := map[string]any{
		"pkcs12Base64": base64.StdEncoding.EncodeToString(rawP12),
		"password":     string(password),
	}
	if alias != "" {
		body["alias"] = alias
	}
	if identity != "" {
		body["identity"] = identity
	}
	if notaryProfile != "" {
		body["notaryProfile"] = notaryProfile
	}
	value, err := callAPIWithHeaders(cmd, auth.Client, http.MethodPost, "/api/service-keys/"+url.PathEscape(local.ID)+"/custody", body, http.Header{"X-Hive-Device": []string{device.Secret}})
	if err != nil {
		return "", err
	}
	response := objectOf(value)
	mode := output.Field(response, "custodyMode")
	digest := sha256.Sum256(rawP12)
	if output.Field(response, "keyId") != local.ID || mode != "hive_encrypted" ||
		!strings.EqualFold(output.Field(response, "custodySha256"), hex.EncodeToString(digest[:])) {
		return "", fmt.Errorf("Hive 未确认已托管与本机文件摘要匹配的密钥材料")
	}
	return mode, nil
}

func preflightSigningKeyCustodySize(stagingDir string, local *localSigningKey) error {
	if stagingDir == "" || local == nil {
		return newUsageError("加密托管需要可读取的本地 PKCS#12 密钥库")
	}
	var fileName, passwordFileName string
	switch local.Kind {
	case "android":
		if local.Android == nil || local.Android.KeystoreFile != androidKeystoreFile || local.Android.PasswordFile != androidPasswordFile {
			return newUsageError("Android 托管密钥库信息无效")
		}
		fileName = local.Android.KeystoreFile
		passwordFileName = local.Android.PasswordFile
	case "apple":
		if local.Apple == nil || local.Apple.PKCS12File != applePKCS12File || local.Apple.PasswordFile != applePasswordFile {
			return newUsageError("Apple 托管密钥库信息无效")
		}
		fileName = local.Apple.PKCS12File
		passwordFileName = local.Apple.PasswordFile
	default:
		return newUsageError("不支持该类型的签名密钥托管")
	}
	path := filepath.Join(stagingDir, fileName)
	if err := requirePrivateRegularFile(path); err != nil {
		return newCLIError("本地 PKCS#12 文件不可用或权限不安全")
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() <= 0 || info.Size() > maxCustodyPKCS12Bytes {
		return newUsageError("加密托管要求 PKCS#12 文件大小不超过 512 KiB，可使用 --local-only 仅保存在本机")
	}
	password, err := readPrivateSecretFile(filepath.Join(stagingDir, passwordFileName))
	if err != nil {
		return newCLIError("密钥口令文件不可用或权限不安全")
	}
	defer zeroSigningSecret(password)
	if len(password) == 0 || !utf8.Valid(password) || strings.ContainsAny(string(password), "\x00\r\n") {
		return newUsageError("密钥口令必须是有效 UTF-8 且不能包含控制字符")
	}
	return nil
}

func importApplePKCS12Bundle(source, stagingDir string, password []byte) (string, string, error) {
	if len(password) == 0 || bytes.IndexAny(password, "\x00\r\n") >= 0 {
		return "", "", fmt.Errorf("Apple PKCS#12 口令格式无效")
	}
	p12Dest := filepath.Join(stagingDir, applePKCS12File)
	if err := copyImportedKeystore(source, p12Dest); err != nil {
		return "", "", err
	}
	passDest := filepath.Join(stagingDir, applePasswordFile)
	if err := writeSigningSecretFile(passDest, string(password)); err != nil {
		return "", "", fmt.Errorf("无法保护本地 Apple PKCS#12 口令")
	}
	return p12Dest, passDest, nil
}

func writePrivateBinaryFile(destination string, data []byte) error {
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	syncErr := file.Sync()
	closeErr := file.Close()
	if writeErr != nil || syncErr != nil || closeErr != nil {
		_ = os.Remove(destination)
		return fmt.Errorf("写入私钥库文件失败")
	}
	return chmodRegularFile(destination, 0o600)
}

func inspectApplePKCS12Bundle(ctx context.Context, p12Path, passwordPath string, allowExpired bool) (*x509.Certificate, error) {
	if err := requirePrivateRegularFile(p12Path); err != nil {
		return nil, fmt.Errorf("Apple PKCS#12 文件不可用或权限不安全")
	}
	password, err := readPrivateSecretFile(passwordPath)
	if err != nil {
		return nil, fmt.Errorf("Apple PKCS#12 口令文件不可用或权限不安全")
	}
	defer zeroSigningSecret(password)
	tool, err := exec.LookPath("openssl")
	if err != nil {
		return nil, fmt.Errorf("openssl is unavailable for Apple PKCS#12 inspection")
	}
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	runOpenSSL := func(extraArgs ...string) ([]byte, error) {
		baseArgs := append([]string{"pkcs12", "-in", p12Path, "-passin", "env:" + applePasswordEnv}, extraArgs...)
		cmd := exec.CommandContext(cmdCtx, tool, baseArgs...)
		cmd.Env = signingCommandEnv(applePasswordEnv, string(password))
		cmd.Stderr = io.Discard
		out, runErr := cmd.Output()
		if runErr == nil {
			return out, nil
		}
		// Retry with -legacy for older Apple-exported PKCS#12 bundles on OpenSSL 3+.
		legacyArgs := append([]string{"pkcs12", "-legacy", "-in", p12Path, "-passin", "env:" + applePasswordEnv}, extraArgs...)
		legacyCmd := exec.CommandContext(cmdCtx, tool, legacyArgs...)
		legacyCmd.Env = signingCommandEnv(applePasswordEnv, string(password))
		legacyCmd.Stderr = io.Discard
		return legacyCmd.Output()
	}
	keyOut, err := runOpenSSL("-nocerts", "-nodes")
	if err != nil {
		return nil, fmt.Errorf("PKCS#12 文件不包含可用的私钥或口令错误")
	}
	defer zeroSigningSecret(keyOut)
	keyBlock, _ := pem.Decode(keyOut)
	if keyBlock == nil || !strings.Contains(keyBlock.Type, "PRIVATE KEY") {
		return nil, fmt.Errorf("PKCS#12 文件不包含可用的私钥或口令错误")
	}
	privateKey, err := parseApplePKCS12PrivateKey(keyBlock)
	if err != nil {
		return nil, fmt.Errorf("PKCS#12 私钥无效")
	}
	certOut, err := runOpenSSL("-clcerts", "-nokeys")
	if err != nil {
		return nil, fmt.Errorf("无法从 PKCS#12 读取签名证书")
	}
	var block *pem.Block
	rest := certOut
	for {
		block, rest = pem.Decode(rest)
		if block == nil || block.Type == "CERTIFICATE" {
			break
		}
	}
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, fmt.Errorf("PKCS#12 文件未包含 X.509 证书")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("PKCS#12 证书解析失败")
	}
	privatePublicKey, err := x509.MarshalPKIXPublicKey(privateKey.Public())
	if err != nil {
		return nil, fmt.Errorf("PKCS#12 私钥公钥无法编码")
	}
	certificatePublicKey, err := x509.MarshalPKIXPublicKey(cert.PublicKey)
	if err != nil || !bytes.Equal(privatePublicKey, certificatePublicKey) {
		return nil, fmt.Errorf("PKCS#12 私钥与代码签名证书不匹配")
	}
	if rejectExpiredSigningCertificate(cert.NotAfter, time.Now(), allowExpired) {
		return nil, fmt.Errorf("certificate is expired")
	}
	if cert.NotBefore.After(time.Now()) {
		return nil, fmt.Errorf("certificate is not yet valid")
	}
	return cert, nil
}

func parseApplePKCS12PrivateKey(block *pem.Block) (crypto.Signer, error) {
	if block == nil {
		return nil, fmt.Errorf("missing private key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if signer, ok := key.(crypto.Signer); ok {
			return signer, nil
		}
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if key, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	return nil, fmt.Errorf("unsupported private key")
}

func importApplePKCS12ToKeychain(ctx context.Context, p12Path, passwordPath string) error {
	if runtimeGOOS() != "darwin" {
		return fmt.Errorf("--import-keychain requires macOS")
	}
	if strings.ContainsAny(p12Path, "\x00\r\n") {
		return fmt.Errorf("Apple PKCS#12 路径包含非法控制字符")
	}
	security, err := exec.LookPath("security")
	if err != nil {
		return fmt.Errorf("macOS security tool is unavailable")
	}
	password, err := readPrivateSecretFile(passwordPath)
	if err != nil {
		return fmt.Errorf("Apple PKCS#12 口令文件不可用")
	}
	defer zeroSigningSecret(password)
	// Use `security -i` so the PKCS#12 password is supplied over stdin instead of process argv.
	cmdCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	line := fmt.Sprintf("import %s -f pkcs12 -P %s -T /usr/bin/codesign -T /usr/bin/productsign -T /usr/bin/security\n",
		quoteSecurityInteractiveArg(p12Path), quoteSecurityInteractiveArg(string(password)))
	cmd := exec.CommandContext(cmdCtx, security, "-i")
	cmd.Env = signingCommandEnv(applePasswordEnv, "")
	cmd.Stdin = strings.NewReader(line)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("security import failed")
	}
	return nil
}

func quoteSecurityInteractiveArg(value string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '\\' || c == '"' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	b.WriteByte('"')
	return b.String()
}
