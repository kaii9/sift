package sift

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"pandl/internal/account"
	"pandl/internal/fsutil"
)

var (
	vdsMagic      = []byte("VDS1")
	vdsMagicPlain = []byte("VDS0")
)

// SecretStore encrypts and decrypts Sift cookies/tokens (compatible with VDS1 format)
// and provides an in-process account.Protector for pan-engine (AES-256-GCM on macOS, DPAPI on Windows).
type SecretStore struct {
	dataDir string
	mu      sync.Mutex
	key     []byte
}

func NewSecretStore(dataDir string) *SecretStore {
	return &SecretStore{dataDir: dataDir}
}

func (s *SecretStore) masterKey() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.key) == 32 {
		return s.key, nil
	}
	if err := os.MkdirAll(s.dataDir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(s.dataDir, ".master.key")
	if raw, err := os.ReadFile(p); err == nil {
		if k, derr := hex.DecodeString(strings.TrimSpace(string(raw))); derr == nil && len(k) == 32 {
			_ = os.Chmod(p, 0o600)
			s.key = k
			return k, nil
		}
	}
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		return nil, err
	}
	if err := fsutil.WriteFileAtomicMode(p, []byte(hex.EncodeToString(k)+"\n"), 0o600); err != nil {
		return nil, err
	}
	s.key = k
	return k, nil
}

// PanProtector returns the protector passed to pan/internal/core.
// On Windows returns nil (uses built-in Windows DPAPI). On macOS/Linux derives a 32-byte AES-256-GCM key.
func (s *SecretStore) PanProtector() (account.Protector, error) {
	if runtime.GOOS == "windows" {
		return nil, nil
	}
	mk, err := s.masterKey()
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	h.Write([]byte("LinkDownloader:pan-engine:v1:"))
	h.Write(mk)
	derived := h.Sum(nil)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &gcmProtector{aead: aead}, nil
}

type gcmProtector struct{ aead cipher.AEAD }

func (p *gcmProtector) Protect(plain []byte) ([]byte, error) {
	nonce := make([]byte, p.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return p.aead.Seal(nonce, nonce, plain, nil), nil
}

func (p *gcmProtector) Unprotect(data []byte) ([]byte, error) {
	n := p.aead.NonceSize()
	if len(data) < n {
		return nil, errors.New("加密数据不完整")
	}
	return p.aead.Open(nil, data[:n], data[n:], nil)
}

// WriteFile encrypts plain into path using VDS1 format (0600 permissions).
// Uses nonce(12) + tag(16) + ciphertext on macOS/Linux (matching legacy Python format) or DPAPI on Windows.
func (s *SecretStore) WriteFile(path string, plain []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		blob, err := winProtect(plain)
		if err != nil {
			return err
		}
		return fsutil.WriteFileAtomicMode(path, append(append([]byte{}, vdsMagic...), blob...), 0o600)
	}
	mk, err := s.masterKey()
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(mk)
	if err != nil {
		return err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return err
	}
	nonce := make([]byte, 12)
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	// Go Seal returns ct || tag(16); pack as VDS1 || nonce(12) || tag(16) || ct for Python compatibility.
	sealed := aead.Seal(nil, nonce, plain, nil)
	ctLen := len(sealed) - 16
	ct, tag := sealed[:ctLen], sealed[ctLen:]
	out := make([]byte, 0, 4+12+16+len(ct))
	out = append(out, vdsMagic...)
	out = append(out, nonce...)
	out = append(out, tag...)
	out = append(out, ct...)
	return fsutil.WriteFileAtomicMode(path, out, 0o600)
}

// ReadFile reads and decrypts a VDS1 (or VDS0) file. Returns os.ErrNotExist if absent.
func (s *SecretStore) ReadFile(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 4 {
		return nil, errors.New("加密文件已损坏")
	}
	if bytes.Equal(raw[:4], vdsMagicPlain) {
		return raw[4:], nil
	}
	if !bytes.Equal(raw[:4], vdsMagic) {
		return nil, errors.New("未知加密格式")
	}
	body := raw[4:]
	if runtime.GOOS == "windows" {
		return winUnprotect(body)
	}
	if len(body) < 28 {
		return nil, errors.New("加密数据不完整")
	}
	mk, err := s.masterKey()
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(mk)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := body[:12]
	tag := body[12:28]
	ct := body[28:]
	combined := make([]byte, 0, len(ct)+16)
	combined = append(combined, ct...)
	combined = append(combined, tag...)
	plain, err := aead.Open(nil, nonce, combined, nil)
	if err != nil {
		return nil, fmt.Errorf("凭据解密失败：%w", err)
	}
	return plain, nil
}

func (s *SecretStore) WriteJSON(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return s.WriteFile(path, b)
}

func (s *SecretStore) ReadJSON(path string, dst any) error {
	b, err := s.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, dst)
}

func (s *SecretStore) Remove(path string) {
	_ = os.Remove(path)
}
