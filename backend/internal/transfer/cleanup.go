package transfer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/MangataL/BangumiBuddy/pkg/log"
	"github.com/MangataL/BangumiBuddy/pkg/utils"
)

var metadataImageExts = []string{".jpg", ".jpeg", ".png", ".webp"}
var metadataImageTags = []string{"-thumb", "-poster", "-fanart"}

var backupSeq atomic.Uint64

func isMetadataSidecar(entryName, baseName string) bool {
	if strings.EqualFold(entryName, baseName+".nfo") || strings.EqualFold(entryName, baseName+".bif") {
		return true
	}
	for _, tag := range metadataImageTags {
		prefix := baseName + tag
		for _, ext := range metadataImageExts {
			if strings.EqualFold(entryName, prefix+ext) {
				return true
			}
		}
	}
	return false
}

func remainingVideoBases(entries []os.DirEntry) map[string]struct{} {
	bases := make(map[string]struct{})
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if utils.IsMediaFile(entry.Name()) {
			bases[utils.GetFileBaseName(entry.Name())] = struct{}{}
		}
	}
	return bases
}

func matchesLongerVideoBase(entryName, baseName string, videoBases map[string]struct{}) bool {
	for other := range videoBases {
		if len(other) > len(baseName) && strings.HasPrefix(entryName, other+".") {
			return true
		}
	}
	return false
}

// cleanStaleCompanions 在不同源文件替换同一目标后，清理旧视频同 baseName 下
// 不在 keep 集合内的旧字幕与旧音轨，保留 .nfo/-thumb 等元数据以及更长视频前缀的文件。
func cleanStaleCompanions(ctx context.Context, mediaPath string, keep map[string]struct{}) {
	dir := filepath.Dir(mediaPath)
	baseName := utils.GetFileBaseName(filepath.Base(mediaPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warnf(ctx, "读取媒体库目录 %s 失败，跳过旧字幕音轨清理: %v", dir, err)
		}
		return
	}
	videoBases := remainingVideoBases(entries)
	var removed []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		full := filepath.Clean(filepath.Join(dir, name))
		if _, ok := keep[full]; ok {
			continue
		}
		if !strings.HasPrefix(name, baseName+".") {
			continue
		}
		if !utils.IsSubtitleFile(name) && !utils.IsAudioFile(name) {
			continue
		}
		if matchesLongerVideoBase(name, baseName, videoBases) {
			continue
		}
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf(ctx, "清理旧附属文件 %s 失败: %v", full, err)
			continue
		}
		removed = append(removed, full)
	}
	if len(removed) > 0 {
		log.Infof(ctx, "换源覆盖后清理旧附属文件: %v", removed)
	}
}

// cleanOrphansIfNoVideo 在主视频被删除或迁走后，仅当同目录下已无任何视频使用该 baseName 时，
// 清理该 baseName 对应的孤儿元数据（.nfo/-thumb 等）、孤儿字幕与孤儿音轨。
func cleanOrphansIfNoVideo(ctx context.Context, removedMediaPath string) {
	dir := filepath.Dir(removedMediaPath)
	baseName := utils.GetFileBaseName(filepath.Base(removedMediaPath))
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			log.Warnf(ctx, "读取媒体库目录 %s 失败，跳过孤儿文件清理: %v", dir, err)
		}
		return
	}
	videoBases := remainingVideoBases(entries)
	if _, stillHasVideo := videoBases[baseName]; stillHasVideo {
		return
	}

	var removed []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		isMeta := isMetadataSidecar(name, baseName)
		isCompanion := strings.HasPrefix(name, baseName+".") &&
			(utils.IsSubtitleFile(name) || utils.IsAudioFile(name)) &&
			!matchesLongerVideoBase(name, baseName, videoBases)
		if !isMeta && !isCompanion {
			continue
		}
		full := filepath.Join(dir, name)
		if err := os.Remove(full); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warnf(ctx, "清理孤儿文件 %s 失败: %v", full, err)
			continue
		}
		removed = append(removed, full)
	}
	if len(removed) > 0 {
		log.Infof(ctx, "清理孤儿媒体库文件: %v", removed)
	}
}

func sameFileOnDisk(transferType, src, dst string) bool {
	dstInfo, err := os.Lstat(dst)
	if err != nil || dstInfo.IsDir() {
		return false
	}
	switch transferType {
	case "softlink":
		if dstInfo.Mode()&os.ModeSymlink == 0 {
			return false
		}
		target, readErr := os.Readlink(dst)
		return readErr == nil && filepath.Clean(target) == filepath.Clean(src)
	case "hardlink":
		if dstInfo.Mode()&os.ModeSymlink != 0 {
			return false
		}
		srcInfo, err := os.Stat(src)
		return err == nil && os.SameFile(srcInfo, dstInfo)
	default:
		return false
	}
}

type stagedBackup struct {
	dst        string
	backupPath string
}

type stageTracker struct {
	entries []stagedBackup
	seen    map[string]struct{}
}

func newStageTracker() *stageTracker {
	return &stageTracker{seen: make(map[string]struct{})}
}

// prepareOverwrite 在覆写 dst 前保存已有文件/软链到同目录临时备份，失败时可完整回滚。
func (s *stageTracker) prepareOverwrite(dst string) error {
	cleanDst := filepath.Clean(dst)
	if _, already := s.seen[cleanDst]; already {
		return nil
	}
	info, err := os.Lstat(cleanDst)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			s.seen[cleanDst] = struct{}{}
			s.entries = append(s.entries, stagedBackup{dst: cleanDst})
			return nil
		}
		return err
	}
	if info.IsDir() {
		// 目录不备份，交由后续写入阶段正常报错。
		return nil
	}
	backup := filepath.Join(filepath.Dir(cleanDst), fmt.Sprintf(".%s.bbbak-%d-%s",
		filepath.Base(cleanDst), time.Now().UnixNano(), strconv.FormatUint(backupSeq.Add(1), 36)))
	if err := os.Rename(cleanDst, backup); err != nil {
		return err
	}
	s.seen[cleanDst] = struct{}{}
	s.entries = append(s.entries, stagedBackup{dst: cleanDst, backupPath: backup})
	return nil
}

func (s *stageTracker) rollback(ctx context.Context) {
	for i := len(s.entries) - 1; i >= 0; i-- {
		entry := s.entries[i]
		if entry.backupPath != "" {
			if err := os.Rename(entry.backupPath, entry.dst); err != nil {
				log.Warnf(ctx, "回滚恢复媒体库文件 %s 失败: %v", entry.dst, err)
			}
		} else {
			if err := os.Remove(entry.dst); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Warnf(ctx, "回滚清理新建媒体库文件 %s 失败: %v", entry.dst, err)
			}
		}
	}
}

func (s *stageTracker) commit(ctx context.Context) {
	for _, entry := range s.entries {
		if entry.backupPath != "" {
			if err := os.Remove(entry.backupPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				log.Warnf(ctx, "清理临时备份文件 %s 失败: %v", entry.backupPath, err)
			}
		}
	}
}
