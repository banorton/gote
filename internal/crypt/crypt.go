// Package crypt seals note bodies with age. A sealed note keeps its plaintext
// frontmatter; its body is one ASCII-armored age block.
package crypt

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	"filippo.io/age/armor"

	"github.com/banorton/gote/internal/parse/frontmatter"
	"github.com/banorton/gote/internal/paths"
)

var (
	ErrPassphrase = errors.New("wrong passphrase")
	ErrNotSetUp   = errors.New("encryption is not set up: run `gote crypt init`")
)

// IdentityPath holds the private key, itself encrypted with the passphrase.
func IdentityPath() string { return filepath.Join(paths.ConfigDir(), "identity.age") }

// RecipientPath holds the public key.
func RecipientPath() string { return filepath.Join(paths.ConfigDir(), "identity.pub") }

// IsSealed reports whether a note's file content has an encrypted body. A
// damaged block still counts, so it is never indexed or edited as text.
func IsSealed(src []byte) bool {
	_, body, _, _ := frontmatter.Split(src)
	return SealedBody(body)
}

func SealedBody(body []byte) bool {
	return bytes.HasPrefix(bytes.TrimLeft(body, " \t\r\n\ufeff"), []byte(armor.Header))
}

func split(src []byte) (head, body []byte) {
	_, body, _, _ = frontmatter.Split(src)
	return src[:len(src)-len(body)], body
}

// Seal encrypts the body of src to rcpt, leaving frontmatter as is.
func Seal(src []byte, rcpt age.Recipient) ([]byte, error) {
	head, body := split(src)
	out := bytes.NewBuffer(bytes.Clone(head))
	if len(head) > 0 && head[len(head)-1] != '\n' {
		out.WriteByte('\n')
	}
	aw := armor.NewWriter(out)
	w, err := age.Encrypt(aw, rcpt)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	if _, err := w.Write(body); err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	if err := w.Close(); err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	if err := aw.Close(); err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}
	return out.Bytes(), nil
}

// Open is the inverse of Seal.
func Open(src []byte, id age.Identity) ([]byte, error) {
	head, body := split(src)
	body = bytes.TrimLeft(body, " \t\r\n\ufeff")
	r, err := age.Decrypt(armor.NewReader(bytes.NewReader(body)), id)
	if err != nil {
		var no *age.NoIdentityMatchError
		if errors.As(err, &no) {
			return nil, fmt.Errorf("the note was encrypted with a different key than %s", IdentityPath())
		}
		return nil, fmt.Errorf("encrypted block is damaged: %w", err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("encrypted block is damaged: %w", err)
	}
	// Without frontmatter of its own, a body that looks like frontmatter would
	// be taken for it and left in plaintext by the next Seal.
	if _, _, has, _ := frontmatter.Split(plain); has && len(head) == 0 {
		head = []byte("---\n---\n")
	}
	return append(bytes.Clone(head), plain...), nil
}

// Init creates the key pair, protecting the private key with passphrase.
func Init(passphrase string) error {
	if passphrase == "" {
		return errors.New("empty passphrase")
	}
	for _, p := range []string{IdentityPath(), RecipientPath()} {
		if _, err := os.Lstat(p); err == nil {
			return fmt.Errorf("%s already exists; notes may depend on it, so it is never replaced", p)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	id, err := age.GenerateHybridIdentity()
	if err != nil {
		return err
	}
	sr, err := age.NewScryptRecipient(passphrase)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	aw := armor.NewWriter(&buf)
	w, err := age.Encrypt(aw, sr)
	if err != nil {
		return err
	}
	if _, err := io.WriteString(w, id.String()+"\n"); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := aw.Close(); err != nil {
		return err
	}
	if err := writeNew(IdentityPath(), buf.Bytes(), 0o600); err != nil {
		return err
	}
	if err := writeNew(RecipientPath(), []byte(id.Recipient().String()+"\n"), 0o644); err != nil {
		os.Remove(IdentityPath())
		return err
	}
	return nil
}

func writeNew(p string, data []byte, perm os.FileMode) error {
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
	}
	return err
}

// Recipient loads the public key.
func Recipient() (*age.HybridRecipient, error) {
	b, err := os.ReadFile(RecipientPath())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, err
	}
	r, err := age.ParseHybridRecipient(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", RecipientPath(), err)
	}
	return r, nil
}

// Unlock decrypts the private key. It fails if the public key on disk does not
// belong to it: sealing to that key would lose the note.
func Unlock(passphrase string) (*age.HybridIdentity, error) {
	b, err := os.ReadFile(IdentityPath())
	if errors.Is(err, fs.ErrNotExist) {
		if _, perr := os.Lstat(RecipientPath()); perr == nil {
			return nil, fmt.Errorf("private key %s is missing: restore it from your backup", IdentityPath())
		}
		return nil, ErrNotSetUp
	}
	if err != nil {
		return nil, err
	}
	if passphrase == "" {
		return nil, ErrPassphrase
	}
	si, err := age.NewScryptIdentity(passphrase)
	if err != nil {
		return nil, err
	}
	r, err := age.Decrypt(armor.NewReader(bytes.NewReader(b)), si)
	if err != nil {
		var no *age.NoIdentityMatchError
		if errors.As(err, &no) {
			return nil, ErrPassphrase
		}
		return nil, fmt.Errorf("%s is damaged: %w", IdentityPath(), err)
	}
	key, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s is damaged: %w", IdentityPath(), err)
	}
	id, err := age.ParseHybridIdentity(strings.TrimSpace(string(key)))
	if err != nil {
		return nil, fmt.Errorf("%s is damaged: not a gote private key", IdentityPath())
	}
	rcpt, err := Recipient()
	if err != nil {
		if errors.Is(err, ErrNotSetUp) {
			return nil, fmt.Errorf("public key %s is missing: restore it from your backup", RecipientPath())
		}
		return nil, err
	}
	if rcpt.String() != id.Recipient().String() {
		return nil, fmt.Errorf("%s does not belong to %s: restore the matching pair", RecipientPath(), IdentityPath())
	}
	return id, nil
}
