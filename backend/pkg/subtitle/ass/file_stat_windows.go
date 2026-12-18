//go:build windows

package ass

import "io/fs"

func fileFingerprintFromInfo(info fs.FileInfo) FileFingerprint {
	return FileFingerprint{
		Size:    info.Size(),
		ModTime: info.ModTime().UnixNano(),
	}
}
