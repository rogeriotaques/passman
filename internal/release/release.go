// Package release signs and verifies the checksums published with each
// GitHub release, so `passman upgrade` only installs binaries built by CI.
package release

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
)

// PublicKey verifies checksums.txt.sig. The matching private key (seed) is the
// RELEASE_SIGNING_KEY secret of the GitHub repository.
const PublicKey = "Y8IuHtT7tB6eHzyWbB3Mftw+I5Edvn/R/MXeX8l671c="

const (
	ChecksumsFile = "checksums.txt"
	SignatureFile = "checksums.txt.sig"
)

// AssetName is the release asset holding the binary for one platform. The
// version is part of the name so a signed checksums file from an older
// release can never vouch for a newer one.
func AssetName(version, goos, goarch string) string {
	return fmt.Sprintf("passman_%s_%s_%s", version, goos, goarch)
}

// GenerateKey returns a new key pair as base64: the public key and the
// 32-byte private seed.
func GenerateKey() (pub, seed string, err error) {
	p, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	enc := base64.StdEncoding
	return enc.EncodeToString(p), enc.EncodeToString(priv.Seed()), nil
}

// Sign returns the base64 Ed25519 signature of data made with the base64 seed.
func Sign(seedB64 string, data []byte) (string, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seedB64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", errors.New("signing key must be a base64 Ed25519 seed (32 bytes)")
	}
	sig := ed25519.Sign(ed25519.NewKeyFromSeed(seed), data)
	return base64.StdEncoding.EncodeToString(sig), nil
}

// Verify checks a base64 signature of data against the base64 public key.
func Verify(pubB64 string, data, sigB64 []byte) error {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(pubB64))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		return errors.New("invalid release public key")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sigB64)))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("invalid signature format")
	}
	if !ed25519.Verify(ed25519.PublicKey(pub), data, sig) {
		return errors.New("signature does not match")
	}
	return nil
}

// ParseChecksums reads `sha256sum` output ("<hex>  <name>", optionally
// "<hex> *<name>") into a map of file name to lowercase hex digest.
func ParseChecksums(data []byte) (map[string]string, error) {
	sums := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimLeft(name, " "), "*")
		raw, err := hex.DecodeString(sum)
		if !ok || name == "" || err != nil || len(raw) != 32 {
			return nil, fmt.Errorf("invalid checksum line %d", n)
		}
		if _, dup := sums[name]; dup {
			return nil, fmt.Errorf("duplicate checksum for %s", name)
		}
		sums[name] = strings.ToLower(sum)
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(sums) == 0 {
		return nil, errors.New("no checksums found")
	}
	return sums, nil
}
