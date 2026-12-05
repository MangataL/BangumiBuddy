package softlink

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/MangataL/BangumiBuddy/internal/transfer"
)

func init() {
	transfer.RegisterFileTransfer("softlink", &softLink{})
}

type softLink struct{}

var tempSeq atomic.Uint64

func (h *softLink) Transfer(ctx context.Context, src string, dst string) (originFile string, err error) {
	if _, err := os.Stat(src); err != nil {
		return "", fmt.Errorf("检查源文件失败: %w", err)
	}
	targetDir := filepath.Dir(dst)
	if err := os.MkdirAll(targetDir, 0777); err != nil {
		return "", fmt.Errorf("创建目标目录失败: %w", err)
	}
	if dstInfo, err := os.Lstat(dst); err == nil {
		if dstInfo.Mode()&os.ModeSymlink != 0 {
			if target, readErr := os.Readlink(dst); readErr == nil && target == src {
				return src, nil
			}
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查目标文件失败: %w", err)
	}

	tmpPath := filepath.Join(targetDir, fmt.Sprintf(".%s.bbtmp-%d-%s",
		filepath.Base(dst), time.Now().UnixNano(), strconv.FormatUint(tempSeq.Add(1), 36)))
	if err := os.Symlink(src, tmpPath); err != nil {
		return "", fmt.Errorf("创建软链接失败: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("替换目标文件失败: %w", err)
	}
	return src, nil
}
