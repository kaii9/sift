//go:build !windows

package account

// DefaultProtector 在非 Windows 平台上暂不加密（macOS 由桌面端通过 PAN_ENGINE_KEY 传入基于钥匙串的 AES-256-GCM 密钥）。
func DefaultProtector() Protector { return plain{} }

type plain struct{}

func (plain) Protect(b []byte) ([]byte, error)   { return b, nil }
func (plain) Unprotect(b []byte) ([]byte, error) { return b, nil }
