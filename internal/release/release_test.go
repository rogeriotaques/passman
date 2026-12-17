package release

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestSignVerify_RoundTrip(t *testing.T) {
	pub, seed, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	data := []byte("abc  passman_1.0.0_linux_amd64\n")
	sig, err := Sign(seed, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(pub, data, []byte(sig+"\n")); err != nil {
		t.Fatalf("expected valid signature, got %v", err)
	}
}

func TestVerify_RejectsTamperedData(t *testing.T) {
	pub, seed, _ := GenerateKey()
	sig, _ := Sign(seed, []byte("original"))
	if err := Verify(pub, []byte("tampered"), []byte(sig)); err == nil {
		t.Fatal("expected tampered data to fail verification")
	}
}

func TestVerify_RejectsOtherKey(t *testing.T) {
	_, seed, _ := GenerateKey()
	otherPub, _, _ := GenerateKey()
	sig, _ := Sign(seed, []byte("data"))
	if err := Verify(otherPub, []byte("data"), []byte(sig)); err == nil {
		t.Fatal("expected signature from another key to fail")
	}
}

func TestVerify_RejectsMalformedInput(t *testing.T) {
	pub, _, _ := GenerateKey()
	if err := Verify(pub, []byte("data"), []byte("not base64!")); err == nil {
		t.Error("expected malformed signature to fail")
	}
	short := base64.StdEncoding.EncodeToString([]byte("short"))
	if err := Verify(pub, []byte("data"), []byte(short)); err == nil {
		t.Error("expected short signature to fail")
	}
	if err := Verify("bad", []byte("data"), []byte(short)); err == nil {
		t.Error("expected invalid public key to fail")
	}
}

func TestSign_RejectsInvalidSeed(t *testing.T) {
	if _, err := Sign("bad", []byte("data")); err == nil {
		t.Fatal("expected invalid seed to fail")
	}
}

func TestPublicKey_IsValid(t *testing.T) {
	raw, err := base64.StdEncoding.DecodeString(PublicKey)
	if err != nil || len(raw) != 32 {
		t.Fatalf("PublicKey must be a base64 Ed25519 public key, got %q", PublicKey)
	}
}

func TestParseChecksums(t *testing.T) {
	a := strings.Repeat("a", 64)
	b := strings.Repeat("B", 64)
	got, err := ParseChecksums([]byte(a + "  passman_1.0.0_linux_amd64\n" + b + " *passman_1.0.0_darwin_arm64\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["passman_1.0.0_linux_amd64"] != a {
		t.Errorf("unexpected linux sum: %q", got["passman_1.0.0_linux_amd64"])
	}
	if got["passman_1.0.0_darwin_arm64"] != strings.ToLower(b) {
		t.Errorf("unexpected darwin sum: %q", got["passman_1.0.0_darwin_arm64"])
	}
}

func TestParseChecksums_Invalid(t *testing.T) {
	sum := strings.Repeat("a", 64)
	cases := map[string]string{
		"empty":     "",
		"short sum": "abcd  passman\n",
		"not hex":   strings.Repeat("z", 64) + "  passman\n",
		"no name":   sum + "\n",
		"duplicate": sum + "  passman\n" + sum + "  passman\n",
	}
	for name, input := range cases {
		if _, err := ParseChecksums([]byte(input)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestAssetName(t *testing.T) {
	if got := AssetName("1.2.3", "darwin", "arm64"); got != "passman_1.2.3_darwin_arm64" {
		t.Errorf("unexpected asset name %q", got)
	}
}
