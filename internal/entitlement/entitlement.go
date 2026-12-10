package entitlement

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

const (
	PolicyOpenBeta     = "open_beta"     // Launch validation: Pro features unlocked & badged "PRO · Free in Beta" unless activated
	PolicyFreemium     = "freemium"      // Single-Mac basic gauge free; Pro tiers gated behind 14d trial or Ed25519 lease
	PolicyDesktopTrial = "desktop_trial" // CLI free; desktop Pro capabilities require 14d trial or Ed25519 lease

	TierProSolo      = "pro_solo"
	TierProMultiHost = "pro_multihost"

	FeatureCacheDiagnostics = "cache_diagnostics"
	FeaturePaceAlerts       = "pace_alerts"
	FeatureSessionArchive   = "session_archive"
	FeatureMultiHostSync    = "multi_host_sync"

	// DefaultPublicKeyHex is the 32-byte Ed25519 public key used for <0.1ms offline lease verification.
	// The matching signing private key lives exclusively in Cloudflare Pages Function secrets.
	DefaultPublicKeyHex = "b8d2b3a965c2842927c57eba8d3bf49042e4cf1e9935f230dd1ec3e3492b0268"

	DefaultSiteOrigin = "https://vibefuel.pages.dev"
)

type Config struct {
	Policy        string
	LicenseKey    string
	ConfigDir     string
	DeviceID      string
	FirstRunUnix  int64
	UpgradeURL    string
	ActivationURL string
	PublicKeyHex  string
}

// OfflineLease is serialized as JSON, base64url-encoded, and signed as "VF1.<payloadB64>.<sigB64>".
type OfflineLease struct {
	Version    int    `json:"v"`
	Tier       string `json:"tier"`                  // "pro_solo" | "pro_multihost"
	DeviceID   string `json:"device_id"`             // "vfdev_<16hex>" or "*"
	InstanceID string `json:"instance_id,omitempty"` // Creem activation instance_id for self-service deactivate
	KeyHint    string `json:"key_hint,omitempty"`    // Masked license hint
	MaxDevices int    `json:"max_devices,omitempty"` // 3 (Solo) or 6 (Multi-Host)
	IssuedAt   int64  `json:"issued_at"`
	ExpiresAt  int64  `json:"expires_at,omitempty"` // 0 = lifetime license
}

type StoredLicense struct {
	LeaseToken  string `json:"lease_token"`
	RawKey      string `json:"raw_key,omitempty"`
	InstanceID  string `json:"instance_id,omitempty"`
	DeviceID    string `json:"device_id"`
	Tier        string `json:"tier"`
	KeyHint     string `json:"key_hint,omitempty"`
	MaxDevices  int    `json:"max_devices,omitempty"`
	ActivatedAt string `json:"activated_at"`
	Endpoint    string `json:"endpoint,omitempty"`
}

type Gate struct {
	cfg    Config
	pubKey ed25519.PublicKey
}

func NewGate(cfg Config) *Gate {
	p := strings.ToLower(strings.TrimSpace(cfg.Policy))
	switch p {
	case PolicyFreemium, PolicyDesktopTrial, PolicyOpenBeta:
	default:
		p = PolicyOpenBeta
	}
	cfg.Policy = p
	if strings.TrimSpace(cfg.UpgradeURL) == "" {
		cfg.UpgradeURL = DefaultSiteOrigin + "/#pricing"
	}
	if strings.TrimSpace(cfg.ActivationURL) == "" {
		cfg.ActivationURL = ResolveActivationEndpoint("")
	}
	if strings.TrimSpace(cfg.DeviceID) == "" {
		cfg.DeviceID = LocalDeviceID()
	}
	pubHex := strings.TrimSpace(cfg.PublicKeyHex)
	if pubHex == "" {
		pubHex = DefaultPublicKeyHex
	}
	pubBytes, err := hex.DecodeString(pubHex)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		pubBytes, _ = hex.DecodeString(DefaultPublicKeyHex)
	}
	return &Gate{
		cfg:    cfg,
		pubKey: ed25519.PublicKey(pubBytes),
	}
}

func ResolveActivationEndpoint(explicit string) string {
	if s := strings.TrimSpace(explicit); s != "" {
		return strings.TrimRight(s, "/")
	}
	if env := strings.TrimSpace(os.Getenv("VIBEFUEL_LICENSE_API")); env != "" {
		return strings.TrimRight(env, "/")
	}
	return DefaultSiteOrigin
}

// LocalDeviceID derives a privacy-preserving, one-way truncated hardware fingerprint ("vfdev_<16hex>").
// Raw hostnames, usernames, and OS serials never leave the machine in plaintext.
func LocalDeviceID() string {
	if override := strings.TrimSpace(os.Getenv("VIBEFUEL_DEVICE_ID")); strings.HasPrefix(override, "vfdev_") && len(override) >= 14 {
		return override
	}
	var seedParts []string
	seedParts = append(seedParts, "vibefuel-device-v1", runtime.GOOS, runtime.GOARCH)

	for _, idFile := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(idFile); err == nil && len(bytes.TrimSpace(b)) > 0 {
			seedParts = append(seedParts, string(bytes.TrimSpace(b)))
			break
		}
	}
	if host, err := os.Hostname(); err == nil && strings.TrimSpace(host) != "" {
		seedParts = append(seedParts, strings.ToLower(strings.TrimSpace(host)))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		seedParts = append(seedParts, filepath.Clean(home))
	}
	sum := sha256.Sum256([]byte(strings.Join(seedParts, "|")))
	return "vfdev_" + hex.EncodeToString(sum[:8])
}

// SignOfflineLease signs an OfflineLease using an Ed25519 private key (used by tests & offline key tooling).
func SignOfflineLease(lease OfflineLease, priv ed25519.PrivateKey) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid ed25519 private key length")
	}
	if lease.Version == 0 {
		lease.Version = 1
	}
	rawJSON, err := json.Marshal(lease)
	if err != nil {
		return "", err
	}
	payloadB64 := base64.RawURLEncoding.EncodeToString(rawJSON)
	signingInput := "VF1." + payloadB64
	sig := ed25519.Sign(priv, []byte(signingInput))
	sigB64 := base64.RawURLEncoding.EncodeToString(sig)
	return signingInput + "." + sigB64, nil
}

// VerifyOfflineLease validates a "VF1.<payload>.<sig>" token against DefaultPublicKeyHex.
func VerifyOfflineLease(token, expectedDeviceID string, now time.Time) (*OfflineLease, error) {
	pubBytes, err := hex.DecodeString(DefaultPublicKeyHex)
	if err != nil || len(pubBytes) != ed25519.PublicKeySize {
		return nil, errors.New("builtin ed25519 public key invalid")
	}
	return VerifyOfflineLeaseWithPubKey(token, expectedDeviceID, ed25519.PublicKey(pubBytes), now)
}

// VerifyOfflineLeaseWithPubKey verifies the Ed25519 signature BEFORE decoding JSON to prevent untrusted parsing.
func VerifyOfflineLeaseWithPubKey(token, expectedDeviceID string, pub ed25519.PublicKey, now time.Time) (*OfflineLease, error) {
	tok := strings.TrimSpace(token)
	if !strings.HasPrefix(tok, "VF1.") {
		return nil, errors.New("unsupported license lease prefix (expected VF1.)")
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 || parts[0] != "VF1" || parts[1] == "" || parts[2] == "" {
		return nil, errors.New("malformed VF1 lease token")
	}
	if len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid ed25519 public key")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != ed25519.SignatureSize {
		return nil, errors.New("invalid ed25519 signature encoding")
	}
	signingInput := []byte("VF1." + parts[1])
	if !ed25519.Verify(pub, signingInput, sig) {
		return nil, errors.New("ed25519 signature verification failed")
	}

	payloadJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid lease payload encoding")
	}
	var lease OfflineLease
	if err := json.Unmarshal(payloadJSON, &lease); err != nil {
		return nil, errors.New("invalid lease JSON payload")
	}
	if lease.Version != 1 {
		return nil, fmt.Errorf("unsupported lease version %d", lease.Version)
	}
	switch lease.Tier {
	case TierProSolo, TierProMultiHost:
	default:
		return nil, fmt.Errorf("unknown license tier %q", lease.Tier)
	}
	if lease.DeviceID == "" {
		return nil, errors.New("lease missing device_id binding")
	}
	if expectedDeviceID != "" && lease.DeviceID != "*" && lease.DeviceID != expectedDeviceID {
		return nil, fmt.Errorf("lease bound to %s, current device is %s", lease.DeviceID, expectedDeviceID)
	}
	if lease.ExpiresAt > 0 && now.Unix() > lease.ExpiresAt {
		return nil, errors.New("license lease has expired")
	}
	return &lease, nil
}

func LicenseFilePath(configDir string) string {
	return filepath.Join(configDir, "license.json")
}

func LoadStoredLicense(configDir string) (*StoredLicense, error) {
	if strings.TrimSpace(configDir) == "" {
		return nil, os.ErrNotExist
	}
	raw, err := os.ReadFile(LicenseFilePath(configDir))
	if err != nil {
		return nil, err
	}
	var st StoredLicense
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func SaveStoredLicense(configDir string, lic StoredLicense) error {
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(lic, "", "  ")
	if err != nil {
		return err
	}
	fp := LicenseFilePath(configDir)
	tmp := fp + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, fp)
}

func RemoveStoredLicense(configDir string) error {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	err := os.Remove(LicenseFilePath(configDir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func MaskKey(key string) string {
	k := strings.TrimSpace(key)
	if len(k) <= 10 {
		return ""
	}
	return k[:6] + "••••" + k[len(k)-4:]
}

// ActivateLicense exchanges a Creem license key via the Cloudflare Pages serverless proxy for an
// Ed25519-signed hardware-bound OfflineLease (or accepts an already-signed VF1.* offline lease token directly).
func ActivateLicense(ctx context.Context, configDir, endpoint, keyOrToken, deviceID, instanceName string) (StoredLicense, *OfflineLease, error) {
	trimmed := strings.TrimSpace(keyOrToken)
	if trimmed == "" {
		return StoredLicense{}, nil, errors.New("license key cannot be empty")
	}
	if deviceID == "" {
		deviceID = LocalDeviceID()
	}

	// Direct offline VF1.<payload>.<sig> lease support (air-gapped Macs / SSH servers)
	if strings.HasPrefix(trimmed, "VF1.") {
		lease, err := VerifyOfflineLease(trimmed, deviceID, time.Now())
		if err != nil {
			return StoredLicense{}, nil, err
		}
		hint := lease.KeyHint
		if hint == "" {
			hint = MaskKey(trimmed)
		}
		stored := StoredLicense{
			LeaseToken:  trimmed,
			InstanceID:  lease.InstanceID,
			DeviceID:    deviceID,
			Tier:        lease.Tier,
			KeyHint:     hint,
			MaxDevices:  lease.MaxDevices,
			ActivatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if configDir != "" {
			if err := SaveStoredLicense(configDir, stored); err != nil {
				return StoredLicense{}, nil, err
			}
		}
		return stored, lease, nil
	}

	apiBase := ResolveActivationEndpoint(endpoint)
	if strings.TrimSpace(instanceName) == "" {
		instanceName = deviceID
	}
	reqBody, _ := json.Marshal(map[string]string{
		"license_key":   trimmed,
		"device_id":     deviceID,
		"instance_name": instanceName,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/api/license/activate", bytes.NewReader(reqBody))
	if err != nil {
		return StoredLicense{}, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return StoredLicense{}, nil, fmt.Errorf("activation server unreachable (%s): %w", apiBase, err)
	}
	defer resp.Body.Close()

	rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	var parsed struct {
		OK         bool   `json:"ok"`
		LeaseToken string `json:"lease_token"`
		InstanceID string `json:"instance_id"`
		Tier       string `json:"tier"`
		MaxDevices int    `json:"max_devices"`
		Error      string `json:"error"`
	}
	_ = json.Unmarshal(rawResp, &parsed)
	if resp.StatusCode != http.StatusOK || !parsed.OK || strings.TrimSpace(parsed.LeaseToken) == "" {
		msg := strings.TrimSpace(parsed.Error)
		if msg == "" {
			msg = fmt.Sprintf("activation rejected (HTTP %d)", resp.StatusCode)
		}
		return StoredLicense{}, nil, errors.New(msg)
	}

	// Cryptographically verify returned lease locally using builtin Ed25519 public key
	lease, err := VerifyOfflineLease(parsed.LeaseToken, deviceID, time.Now())
	if err != nil {
		return StoredLicense{}, nil, fmt.Errorf("server returned invalid Ed25519 lease: %w", err)
	}

	instID := parsed.InstanceID
	if instID == "" {
		instID = lease.InstanceID
	}
	maxDev := parsed.MaxDevices
	if maxDev <= 0 {
		maxDev = lease.MaxDevices
	}
	stored := StoredLicense{
		LeaseToken:  parsed.LeaseToken,
		RawKey:      trimmed,
		InstanceID:  instID,
		DeviceID:    deviceID,
		Tier:        lease.Tier,
		KeyHint:     MaskKey(trimmed),
		MaxDevices:  maxDev,
		ActivatedAt: time.Now().UTC().Format(time.RFC3339),
		Endpoint:    apiBase,
	}
	if configDir != "" {
		if err := SaveStoredLicense(configDir, stored); err != nil {
			return StoredLicense{}, nil, err
		}
	}
	return stored, lease, nil
}

// DeactivateLicense releases the device slot on Creem (when activated online) and deletes local license.json.
func DeactivateLicense(ctx context.Context, configDir, explicitEndpoint string) error {
	st, err := LoadStoredLicense(configDir)
	if err != nil {
		if os.IsNotExist(err) {
			return errors.New("no active license.json found on this machine")
		}
		return err
	}
	if st.RawKey != "" && st.InstanceID != "" {
		apiBase := ResolveActivationEndpoint(explicitEndpoint)
		if explicitEndpoint == "" && st.Endpoint != "" {
			apiBase = strings.TrimRight(st.Endpoint, "/")
		}
		reqBody, _ := json.Marshal(map[string]string{
			"license_key": st.RawKey,
			"instance_id": st.InstanceID,
			"device_id":   st.DeviceID,
		})
		req, rerr := http.NewRequestWithContext(ctx, http.MethodPost, apiBase+"/api/license/deactivate", bytes.NewReader(reqBody))
		if rerr == nil {
			req.Header.Set("Content-Type", "application/json")
			client := &http.Client{Timeout: 15 * time.Second}
			resp, derr := client.Do(req)
			if derr != nil {
				return fmt.Errorf("failed to contact deactivation endpoint (%s): %w", apiBase, derr)
			}
			rawResp, _ := io.ReadAll(io.LimitReader(resp.Body, 32*1024))
			resp.Body.Close()
			if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
				var parsed struct {
					Error string `json:"error"`
				}
				_ = json.Unmarshal(rawResp, &parsed)
				if parsed.Error != "" {
					return fmt.Errorf("remote slot release failed: %s", parsed.Error)
				}
				return fmt.Errorf("remote slot release failed (HTTP %d)", resp.StatusCode)
			}
		}
	}
	return RemoveStoredLicense(configDir)
}

func (g *Gate) resolveVerifiedLease(now time.Time) (*OfflineLease, string) {
	if tok := strings.TrimSpace(g.cfg.LicenseKey); strings.HasPrefix(tok, "VF1.") {
		if lease, err := VerifyOfflineLeaseWithPubKey(tok, g.cfg.DeviceID, g.pubKey, now); err == nil {
			hint := lease.KeyHint
			if hint == "" {
				hint = MaskKey(tok)
			}
			return lease, hint
		}
	}
	if st, err := LoadStoredLicense(g.cfg.ConfigDir); err == nil && st != nil && strings.HasPrefix(st.LeaseToken, "VF1.") {
		if lease, err := VerifyOfflineLeaseWithPubKey(st.LeaseToken, g.cfg.DeviceID, g.pubKey, now); err == nil {
			hint := st.KeyHint
			if hint == "" {
				hint = lease.KeyHint
			}
			if hint == "" {
				hint = MaskKey(st.LeaseToken)
			}
			return lease, hint
		}
	}
	return nil, ""
}

func (g *Gate) IsFeatureAllowed(featureID string, now time.Time) bool {
	st := g.Evaluate(now, i18n.LangEN)
	for _, f := range st.Features {
		if f.ID == featureID {
			return f.Allowed
		}
	}
	return false
}

func (g *Gate) Evaluate(now time.Time, lang i18n.Lang) model.EntitlementStatus {
	lease, maskedHint := g.resolveVerifiedLease(now)
	trialDaysLeft := 0
	if g.cfg.FirstRunUnix > 0 {
		elapsedDays := int(now.Sub(time.Unix(g.cfg.FirstRunUnix, 0)).Hours() / 24)
		if rem := 14 - elapsedDays; rem > 0 {
			trialDaysLeft = rem
		}
	} else {
		trialDaysLeft = 14
	}

	var tier, badge string
	var maxDevices int
	soloAllowed := false
	multiHostAllowed := false
	soloBeta := false
	multiHostBeta := false

	switch g.cfg.Policy {
	case PolicyOpenBeta:
		if lease != nil {
			tier = lease.Tier
			maxDevices = lease.MaxDevices
			soloAllowed = true
			if lease.Tier == TierProMultiHost {
				badge = "PRO · Multi-Host"
				multiHostAllowed = true
				if maxDevices <= 0 {
					maxDevices = 6
				}
			} else {
				badge = "PRO · Solo"
				multiHostAllowed = true
				multiHostBeta = true
				if maxDevices <= 0 {
					maxDevices = 3
				}
			}
		} else {
			tier = "beta_pro"
			badge = i18n.T(lang, "PRO · Free in Beta", "PRO · 公测限时全免")
			soloAllowed = true
			multiHostAllowed = true
			soloBeta = true
			multiHostBeta = true
		}

	case PolicyFreemium, PolicyDesktopTrial:
		if lease != nil {
			tier = lease.Tier
			maxDevices = lease.MaxDevices
			soloAllowed = true
			if lease.Tier == TierProMultiHost {
				badge = "PRO · Multi-Host"
				multiHostAllowed = true
				if maxDevices <= 0 {
					maxDevices = 6
				}
			} else {
				badge = "PRO · Solo"
				multiHostAllowed = false
				if maxDevices <= 0 {
					maxDevices = 3
				}
			}
		} else if trialDaysLeft > 0 {
			tier = "trial"
			badge = i18n.T(lang, fmt.Sprintf("PRO Trial (%dd)", trialDaysLeft), fmt.Sprintf("PRO 试用 (%d天)", trialDaysLeft))
			soloAllowed = true
			multiHostAllowed = true
		} else {
			tier = "free"
			badge = i18n.T(lang, "Core (MIT Free)", "开源核心版")
			soloAllowed = false
			multiHostAllowed = false
		}
	}

	features := []model.EntitlementFeature{
		{
			ID:          FeatureCacheDiagnostics,
			Title:       i18n.T(lang, "Cache-Drain Anomaly Inspector (<55% Hit)", "低缓存烧钱会话诊断 (<55% 命中)"),
			Allowed:     soloAllowed,
			ProTier:     true,
			BetaPreview: soloBeta,
		},
		{
			ID:          FeaturePaceAlerts,
			Title:       i18n.T(lang, "Pace-vs-Time Overburn & Surplus Alerts", "消耗超速与周额度富余提醒"),
			Allowed:     soloAllowed,
			ProTier:     true,
			BetaPreview: soloBeta,
		},
		{
			ID:          FeatureSessionArchive,
			Title:       i18n.T(lang, "Unified Session Vault & Cursor SQLite Unpacker", "全终端与 Cursor 会话永久归集库"),
			Allowed:     soloAllowed,
			ProTier:     true,
			BetaPreview: soloBeta,
		},
		{
			ID:          FeatureMultiHostSync,
			Title:       i18n.T(lang, "Multi-Mac & Linux SSH DevBox Sync (peers/*.json)", "多台 Mac 与远端 SSH 主机汇总"),
			Allowed:     multiHostAllowed,
			ProTier:     true,
			BetaPreview: multiHostBeta,
		},
	}

	return model.EntitlementStatus{
		Policy:        g.cfg.Policy,
		Tier:          tier,
		BadgeText:     badge,
		DeviceID:      g.cfg.DeviceID,
		MaxDevices:    maxDevices,
		TrialDaysLeft: trialDaysLeft,
		LicenseMasked: maskedHint,
		UpgradeURL:    g.cfg.UpgradeURL,
		Features:      features,
	}
}
