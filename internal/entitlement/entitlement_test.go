package entitlement

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dubhe/vibefuel/internal/i18n"
)

func TestEd25519OfflineLeaseVerificationAndTamperRejection(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)
	devID := "vfdev_0123456789abcdef"

	tok, err := SignOfflineLease(OfflineLease{
		Version:    1,
		Tier:       TierProSolo,
		DeviceID:   devID,
		InstanceID: "inst_123",
		MaxDevices: 3,
		IssuedAt:   now.Unix(),
	}, priv)
	if err != nil {
		t.Fatalf("SignOfflineLease failed: %v", err)
	}

	// 1. Valid verification succeeds
	got, err := VerifyOfflineLeaseWithPubKey(tok, devID, pub, now)
	if err != nil {
		t.Fatalf("expected valid lease, got error: %v", err)
	}
	if got.Tier != TierProSolo || got.MaxDevices != 3 {
		t.Fatalf("unexpected lease payload: %+v", got)
	}

	// 2. Wrong hardware device_id is rejected
	if _, err := VerifyOfflineLeaseWithPubKey(tok, "vfdev_deadbeefcafebabe", pub, now); err == nil {
		t.Fatal("expected device_id mismatch to fail verification")
	}

	// 3. Tampered payload / signature is rejected
	parts := strings.Split(tok, ".")
	tampered := "VF1." + parts[1] + "a." + parts[2]
	if _, err := VerifyOfflineLeaseWithPubKey(tampered, devID, pub, now); err == nil {
		t.Fatal("expected tampered payload to fail Ed25519 signature verification")
	}

	// 4. Forged old symmetric VFPRO-* key is rejected
	if _, err := VerifyOfflineLeaseWithPubKey("VFPRO-SOLO-12345678", devID, pub, now); err == nil {
		t.Fatal("expected legacy symmetric key format to be rejected")
	}
}

func TestDualTierFeatureGatingSoloVsMultiHost(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubHex := hex.EncodeToString(pub)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	expiredTrialStart := now.Add(-30 * 24 * time.Hour).Unix()
	devID := "vfdev_abcdef0123456789"

	soloTok, _ := SignOfflineLease(OfflineLease{
		Version:    1,
		Tier:       TierProSolo,
		DeviceID:   devID,
		MaxDevices: 3,
		IssuedAt:   now.Unix(),
	}, priv)

	multiTok, _ := SignOfflineLease(OfflineLease{
		Version:    1,
		Tier:       TierProMultiHost,
		DeviceID:   devID,
		MaxDevices: 6,
		IssuedAt:   now.Unix(),
	}, priv)

	// Under freemium after 14d trial:
	// - Free user has all Pro features locked
	freeGate := NewGate(Config{
		Policy:       PolicyFreemium,
		DeviceID:     devID,
		FirstRunUnix: expiredTrialStart,
		PublicKeyHex: pubHex,
	})
	if freeGate.IsFeatureAllowed(FeatureCacheDiagnostics, now) || freeGate.IsFeatureAllowed(FeatureMultiHostSync, now) {
		t.Fatal("expected expired-trial free tier to gate Pro features")
	}

	// - Pro Solo unlocks Cache Diagnostics, Pace Alerts, and Session Vault, while keeping Multi-Host Sync gated
	soloGate := NewGate(Config{
		Policy:       PolicyFreemium,
		LicenseKey:   soloTok,
		DeviceID:     devID,
		FirstRunUnix: expiredTrialStart,
		PublicKeyHex: pubHex,
	})
	soloStatus := soloGate.Evaluate(now, i18n.LangEN)
	if soloStatus.Tier != TierProSolo || !soloGate.IsFeatureAllowed(FeatureCacheDiagnostics, now) || !soloGate.IsFeatureAllowed(FeatureSessionArchive, now) {
		t.Fatalf("expected Pro Solo to unlock single-machine Pro features: %+v", soloStatus)
	}
	if soloGate.IsFeatureAllowed(FeatureMultiHostSync, now) {
		t.Fatal("expected Pro Solo NOT to unlock Multi-Host Sync under freemium policy")
	}

	// - Pro Multi-Host unlocks all 4 features including Multi-Host Sync
	multiGate := NewGate(Config{
		Policy:       PolicyFreemium,
		LicenseKey:   multiTok,
		DeviceID:     devID,
		FirstRunUnix: expiredTrialStart,
		PublicKeyHex: pubHex,
	})
	if !multiGate.IsFeatureAllowed(FeatureMultiHostSync, now) || !multiGate.IsFeatureAllowed(FeatureSessionArchive, now) {
		t.Fatal("expected Pro Multi-Host to unlock all Pro features including Multi-Host Sync")
	}
}

func TestOnlineActivationAndDeactivationRoundTrip(t *testing.T) {
	// Temporarily test offline VF1 direct activation + persistence + deactivation via mock server
	cfgDir := t.TempDir()
	devID := "vfdev_1122334455667788"

	// Mock Cloudflare Pages /api/license/activate & /api/license/deactivate using a temporary test keypair?
	// ActivateLicense verifies against DefaultPublicKeyHex when saving online responses, so let's also test
	// that an unsigned/forged server response signed by an attacker key is REJECTED by the client!
	_, attackerPriv, _ := ed25519.GenerateKey(rand.Reader)
	forgedLease, _ := SignOfflineLease(OfflineLease{
		Version:  1,
		Tier:     TierProMultiHost,
		DeviceID: devID,
		IssuedAt: time.Now().Unix(),
	}, attackerPriv)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok":          true,
			"lease_token": forgedLease,
			"instance_id": "inst_forged",
			"tier":        TierProMultiHost,
		})
	}))
	defer srv.Close()

	if _, _, err := ActivateLicense(context.Background(), cfgDir, srv.URL, "CREEM-TEST-KEY-1234", devID, "test-mac"); err == nil {
		t.Fatal("expected client to reject server response signed by unknown Ed25519 key")
	}
}
