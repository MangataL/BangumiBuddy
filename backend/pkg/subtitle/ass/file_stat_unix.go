//go:build !windows

package ass

import (
	"io/fs"
	"syscall"
)

func fileFingerprintFromInfo(info fs.FileInfo) FileFingerprint {
	fp := FileFingerprint{
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
	}
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st != nil {
		fp.Dev = uint64(st.Dev)
		fp.Ino = uint64(st.Ino)
	}
	return fp
}
