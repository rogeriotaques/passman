package sshagent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/rogerio/passman/internal/vault"
	"golang.org/x/crypto/ssh"
)

// Public key files hold one key each, in authorized_keys format, so ssh can
// use them as IdentityFile. The comment marks the file as written by passman
// and names the vault entry; files without the marker are never touched.
const publicKeyMarker = "passman:"

// PublicKeyFileName maps a vault entry to its public key file name: the
// "ssh/" prefix and a ".pem" extension are dropped, characters other than
// letters, digits, '.', '_' and '-' become '-'. It returns "" when nothing
// usable is left.
func PublicKeyFileName(entryName string) string {
	name := strings.TrimPrefix(entryName, "ssh/")
	name = strings.TrimSuffix(name, ".pem")
	name = strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			return r
		}
		return '-'
	}, name)
	name = strings.TrimLeft(name, ".-")
	if name == "" {
		return ""
	}
	return name + ".pub"
}

// PublicKeyFiles returns, for every private key in entries, the file
// WritePublicKeys gives it, keyed by entry name. When two entries map to the
// same file, the first by name wins and the other gets none.
func PublicKeyFiles(entries []vault.Entry) map[string]string {
	files, _ := publicKeyLines(entries)
	out := make(map[string]string, len(files))
	for file, k := range files {
		out[k.entry] = file
	}
	return out
}

type publicKeyLine struct {
	entry string
	line  []byte
}

func publicKeyLines(entries []vault.Entry) (map[string]publicKeyLine, []string) {
	sorted := append([]vault.Entry(nil), entries...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })

	files := make(map[string]publicKeyLine)
	var order []string
	for _, e := range sorted {
		signer, ok := ParseKey(e.Value)
		if !ok {
			continue
		}
		file := PublicKeyFileName(e.Name)
		if _, taken := files[file]; file == "" || taken {
			continue
		}
		line := bytes.TrimSuffix(ssh.MarshalAuthorizedKey(signer.PublicKey()), []byte("\n"))
		line = append(line, " "+publicKeyMarker+strings.Join(strings.Fields(e.Name), " ")+"\n"...)
		files[file] = publicKeyLine{entry: e.Name, line: line}
		order = append(order, file)
	}
	return files, order
}

// WritePublicKeys makes dir hold one public key file per private key in
// entries, and removes the files it wrote earlier for keys that are gone.
// Unchanged files are not rewritten.
func WritePublicKeys(dir string, entries []vault.Entry) error {
	files, order := publicKeyLines(entries)
	if len(files) == 0 {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}

	var firstErr error
	keep := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for _, file := range order {
		path := filepath.Join(dir, file)
		want := files[file].line
		if old, err := os.ReadFile(path); err == nil {
			if bytes.Equal(old, want) {
				continue
			}
			if !writtenByPassman(old) {
				continue // the user's own file: leave it alone
			}
		}
		keep(writeAtomic(path, want))
	}

	for _, path := range listPublicKeyFiles(dir) {
		if _, wanted := files[filepath.Base(path)]; wanted {
			continue
		}
		if data, err := os.ReadFile(path); err == nil && writtenByPassman(data) {
			keep(os.Remove(path))
		}
	}
	return firstErr
}

// ReadPublicKeys returns the keys of the files WritePublicKeys wrote in dir,
// named after their vault entries.
func ReadPublicKeys(dir string) []LockedKey {
	var out []LockedKey
	for _, path := range listPublicKeyFiles(dir) {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		pub, comment, _, _, err := ssh.ParseAuthorizedKey(data)
		if err != nil || !strings.HasPrefix(comment, publicKeyMarker) {
			continue
		}
		out = append(out, LockedKey{Name: strings.TrimPrefix(comment, publicKeyMarker), Key: pub})
	}
	return out
}

func writtenByPassman(data []byte) bool {
	_, comment, _, _, err := ssh.ParseAuthorizedKey(data)
	return err == nil && strings.HasPrefix(comment, publicKeyMarker)
}

func listPublicKeyFiles(dir string) []string {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.pub"))
	sort.Strings(paths)
	return paths
}

func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}
