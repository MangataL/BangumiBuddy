package hardlink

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
	transfer.RegisterFileTransfer("hardlink", &hardLink{})
}

type hardLink struct{}

var tempSeq atomic.Uint64

func (h *hardLink) Transfer(ctx context.Context, src string, dst string) (originFile string, err error) {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return "", fmt.Errorf("检查源文件失败: %w", err)
	}
	targetDir := filepath.Dir(dst)
	if err := os.MkdirAll(targetDir, 0777); err != nil {
		return "", fmt.Errorf("创建目标目录失败: %w", err)
	}
	if dstInfo, err := os.Lstat(dst); err == nil {
		if !dstInfo.IsDir() && dstInfo.Mode()&os.ModeSymlink == 0 && os.SameFile(srcInfo, dstInfo) {
			return src, nil
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("检查目标文件失败: %w", err)
	}

	tmpPath := filepath.Join(targetDir, fmt.Sprintf(".%s.bbtmp-%d-%s",
		filepath.Base(dst), time.Now().UnixNano(), strconv.FormatUint(tempSeq.Add(1), 36)))
	if err := os.Link(src, tmpPath); err != nil {
		return "", fmt.Errorf("创建硬链接失败: %w", err)
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("替换目标文件失败: %w", err)
	}
	return src, nil
}
