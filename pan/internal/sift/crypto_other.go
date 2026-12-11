//go:build !windows

package sift

import "errors"

func winProtect(_ []byte) ([]byte, error)   { return nil, errors.New("DPAPI only on Windows") }
func winUnprotect(_ []byte) ([]byte, error) { return nil, errors.New("DPAPI only on Windows") }
