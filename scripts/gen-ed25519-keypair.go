//go:build ignore

// Run with: go run ./scripts/gen-ed25519-keypair.go
// Generates a fresh Ed25519 keypair for Cloudflare Pages (ED25519_PRIVATE_KEY_HEX)
// and internal/entitlement/entitlement.go (DefaultPublicKeyHex).
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

func main() {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Fprintf(os.Stderr, "ed25519 keygen failed: %v\n", err)
		os.Exit(1)
	}
	doc := map[string]string{
		"public_key_hex":  hex.EncodeToString(pub),
		"seed_hex":        hex.EncodeToString(priv.Seed()),
		"usage_public":    "Embed public_key_hex as DefaultPublicKeyHex in internal/entitlement/entitlement.go",
		"usage_cloudflare": "Store seed_hex as secret ED25519_PRIVATE_KEY_HEX in Cloudflare Pages Settings -> Environment Variables",
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(doc)
}
