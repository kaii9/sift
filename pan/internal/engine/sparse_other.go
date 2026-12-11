//go:build !windows

package engine

import "os"

// macOS（APFS）/ Linux 的文件系统截断后天然支持稀疏写入，不需要额外处理。
func setSparse(*os.File) error { return nil }
