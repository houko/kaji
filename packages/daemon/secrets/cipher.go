//go:build !js

// Package secrets keeps the daemon's write-only secrets: values sealed with XChaCha20-Poly1305 in the SQLite store under a host key that never leaves <kaji home>/secrets.key, layered per workspace for injection as environment variables, and masked as [REDACTED:NAME] by a Redactor.
package secrets

import (
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"unsafe"

	"golang.org/x/crypto/chacha20poly1305"
)

var openScratchPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, 256)
		return &b
	},
}

// KeyFileName is the host key's file in the Kaji home. It is never sent to a client, and diagnostics and session moves leave it out.
const KeyFileName = "secrets.key"

// ErrUnreadable is returned when a sealed value does not open under the host key: the key changed or the row was tampered with. Nothing is returned in its place.
var ErrUnreadable = errors.New("secret cannot be decrypted with this host's key")

// loadOrCreateKey reads the 32-byte host key at path, creating it with mode 0600 on first use.
func loadOrCreateKey(path string) ([]byte, error) {
	key, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return createKey(path)
	}
	if err != nil {
		return nil, fmt.Errorf("read secrets key: %w", err)
	}
	if len(key) == 0 {
		return nil, fmt.Errorf("read secrets key: %s is empty; put back a copy of it, or remove it to make a new one and enter every secret again", path)
	}
	if len(key) != chacha20poly1305.KeySize {
		return nil, fmt.Errorf("secrets key %s has %d bytes, want %d", path, len(key), chacha20poly1305.KeySize)
	}
	return key, nil
}

// createKey writes a new key beside path and gives it that name only once it is on disk, so neither another reader nor a power loss finds a file without a key.
func createKey(path string) ([]byte, error) {
	key := make([]byte, chacha20poly1305.KeySize)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".tmp-*") // with mode 0600
	if err != nil {
		return nil, fmt.Errorf("create secrets key: %w", err)
	}
	defer os.Remove(f.Name())
	_, err = f.Write(key)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return nil, fmt.Errorf("write secrets key: %w", err)
	}
	// Unlike a rename, a link never replaces a key that is there.
	err = os.Link(f.Name(), path)
	if errors.Is(err, fs.ErrExist) {
		// Another process created it first; use that key.
		return loadOrCreateKey(path)
	}
	if err != nil {
		// Some file systems have no links.
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		return nil, fmt.Errorf("create secrets key: %w", err)
	}
	return key, nil
}

// sealer seals and opens values with XChaCha20-Poly1305. The additional data binds each ciphertext to its scope and name, so a sealed value copied onto another row does not open.
type sealer struct{ aead cipher.AEAD }

func newSealer(key []byte) (sealer, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return sealer{}, err
	}
	return sealer{aead: aead}, nil
}

func (s sealer) seal(value string, ad []byte) (nonce, ciphertext []byte, err error) {
	ns := s.aead.NonceSize()
	plain := unsafe.Slice(unsafe.StringData(value), len(value))
	buf := make([]byte, ns, ns+len(plain)+s.aead.Overhead())
	nonce = buf[:ns:ns]
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	ciphertext = s.aead.Seal(buf[ns:ns], nonce, plain, ad)
	return nonce, ciphertext, nil
}

func (s sealer) openBuf(dst, nonce, ciphertext, ad []byte) ([]byte, error) {
	if len(nonce) != s.aead.NonceSize() {
		return nil, ErrUnreadable
	}
	plain, err := s.aead.Open(dst, nonce, ciphertext, ad)
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}

func (s sealer) open(nonce, ciphertext, ad []byte) (string, error) {
	bp := openScratchPool.Get().(*[]byte)
	plain, err := s.openBuf((*bp)[:0], nonce, ciphertext, ad)
	if err != nil {
		if cap(plain) <= 16*1024 {
			*bp = plain[:0]
			openScratchPool.Put(bp)
		}
		return "", err
	}
	out := string(plain)
	if cap(plain) <= 16*1024 {
		clear(plain)
		*bp = plain[:0]
		openScratchPool.Put(bp)
	}
	return out, nil
}

// appendAdditionalData appends the scope and name binding for a sealed value into dst without allocating when dst has capacity.
func appendAdditionalData(dst []byte, scope, scopeID, name string) []byte {
	dst = append(dst, scope...)
	dst = append(dst, 0)
	dst = append(dst, scopeID...)
	dst = append(dst, 0)
	return append(dst, name...)
}
