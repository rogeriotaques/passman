// Command release generates the signing key and signs/verifies the release
// checksums. Used by .github/workflows/release.yml.
//
//	go run ./tools/release keygen <seed-file>   # writes the seed, prints the public key
//	go run ./tools/release sign <file>          # RELEASE_SIGNING_KEY env → <file>.sig
//	go run ./tools/release verify <file>        # checks <file>.sig with release.PublicKey
package main

import (
	"errors"
	"fmt"
	"os"

	"github.com/rogerio/passman/internal/release"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 2 {
		return errors.New("usage: release keygen|sign|verify <file>")
	}
	file := args[1]
	switch args[0] {
	case "keygen":
		pub, seed, err := release.GenerateKey()
		if err != nil {
			return err
		}
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return err
		}
		if _, err := f.WriteString(seed + "\n"); err != nil {
			f.Close()
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
		fmt.Println(pub)
		return nil
	case "sign":
		key := os.Getenv("RELEASE_SIGNING_KEY")
		if key == "" {
			return errors.New("RELEASE_SIGNING_KEY is not set")
		}
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sig, err := release.Sign(key, data)
		if err != nil {
			return err
		}
		return os.WriteFile(file+".sig", []byte(sig+"\n"), 0644)
	case "verify":
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		sig, err := os.ReadFile(file + ".sig")
		if err != nil {
			return err
		}
		if err := release.Verify(release.PublicKey, data, sig); err != nil {
			return fmt.Errorf("%s: %w", file, err)
		}
		fmt.Println("signature OK")
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}
