package transfer

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pkg/errors"
	"k8s.io/utils/ptr"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/pkg/errs"
)

type MagnetTransferReq struct {
	FileNames []string `json:"fileNames"`
}

type MagnetTransferFailure struct {
	FileName string `json:"fileName"`
	Message  string `json:"message"`
}

type MagnetTransferResult struct {
	Warning   string                  `json:"warning,omitempty"`
	Succeeded []string                `json:"succeeded"`
	Skipped   []string                `json:"skipped"`
	Failed    []MagnetTransferFailure `json:"failed"`
}

func (t *Transfer) TransferMagnetFiles(ctx context.Context, taskID string, req MagnetTransferReq) (MagnetTransferResult, error) {
	if len(req.FileNames) == 0 {
		return MagnetTransferResult{}, errs.NewBadRequest("请选择至少一个待入库文件")
	}
	task, err := t.magnetManager.GetTask(ctx, taskID)
	if err != nil {
		return MagnetTransferResult{}, err
	}
	hash := task.Torrent.Hash
	t.torrentLocks.LockKey(hash)
	defer t.torrentLocks.UnlockKey(hash)
	torrent, err := t.torrentOperator.Get(ctx, hash)
	if err != nil {
		return MagnetTransferResult{}, err
	}
	return t.transferMagnet(ctx, torrent, taskID, req.FileNames, false)
}

// 调用方持有种子锁。names 为 nil 表示整种，手选文件必须全部通过校验才开始转移。
func (t *Transfer) transferMagnet(ctx context.Context, torrent downloader.Torrent, taskID string, names []string, automatic bool) (MagnetTransferResult, error) {
	task, err := t.magnetManager.GetTask(ctx, taskID)
	if err != nil {
		return MagnetTransferResult{}, errors.WithMessage(err, "获取任务失败")
	}
	if task.TaskID != taskID {
		return MagnetTransferResult{}, errs.NewBadRequest("种子不属于此磁力任务")
	}
	available, err := task.TransferableFiles(torrent)
	if err != nil {
		return MagnetTransferResult{}, err
	}
	selected, err := selectMagnetFiles(available, names)
	if err != nil {
		return MagnetTransferResult{}, err
	}

	fonts, closeFonts := t.prepareTempFontSubsetter(ctx, torrent)
	defer closeFonts()
	event, files := t.transferTaskFiles(ctx, torrent, task, selected, fonts, automatic)
	files.Warning = event.Warning
	t.events.MagnetTaskTransferProcessed.Publish(ctx, event)
	if len(selected) == len(available) {
		if err := t.setTransferStatus(ctx, torrent, event.Warning, event.Err); err != nil {
			return files, err
		}
	}
	if names == nil {
		return files, event.Err
	}
	return files, nil
}

func selectMagnetFiles(available []magnet.TorrentFile, names []string) ([]magnet.TorrentFile, error) {
	if names == nil {
		return available, nil
	}
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	var selected []magnet.TorrentFile
	for _, file := range available {
		if wanted[file.FileName] {
			selected = append(selected, file)
			delete(wanted, file.FileName)
		}
	}
	for _, name := range names {
		if wanted[name] {
			return nil, errs.NewBadRequest(fmt.Sprintf("文件未选中下载或不属于此任务的待入库文件：%s", name))
		}
	}
	return selected, nil
}

// 历史磁力归属只有源路径。任务表保存相对路径，种子表保存下载根目录。
func (t *Transfer) hasMagnetOwner(ctx context.Context, occupant FileTransferred) (bool, error) {
	tasks, _, err := t.magnetManager.ListTasks(ctx, magnet.ListTasksReq{})
	if err != nil || len(tasks) == 0 {
		return false, err
	}
	torrents, _, err := t.torrentOperator.List(ctx, downloader.TorrentFilter{MagnetTask: ptr.To(true)})
	if err != nil {
		return false, err
	}
	byHash := make(map[string]downloader.Torrent, len(torrents))
	for _, torrent := range torrents {
		byHash[torrent.Hash] = torrent
	}
	origin := filepath.Clean(occupant.OriginFile)
	for _, task := range tasks {
		if task.Torrent.Hash != "" && strings.HasPrefix(occupant.NewFileID, task.Torrent.Hash+"-") {
			return true, nil
		}
		torrent := byHash[task.Torrent.Hash]
		if torrent.TaskID == task.TaskID && torrent.Path != "" {
			matchesOrigin := func(name string) bool {
				return filepath.Join(torrent.Path, filepath.FromSlash(name)) == origin
			}
			if slices.ContainsFunc(torrent.FileNames, matchesOrigin) || slices.ContainsFunc(task.Torrent.Files, func(f magnet.TorrentFile) bool {
				return matchesOrigin(f.FileName)
			}) {
				return true, nil
			}
			continue
		}
		// 种子缓存缺失或已换任务时，旧记录无法还原下载根目录，保留与现存任务匹配的文件。
		for _, f := range task.Torrent.Files {
			name := filepath.Clean(filepath.FromSlash(f.FileName))
			if origin == name || strings.HasSuffix(origin, string(filepath.Separator)+name) {
				return true, nil
			}
		}
	}
	return false, nil
}

// 持有目标锁后再次确认归属。缺失的目标可修复，其他任务或用户替换的视频不能覆盖。
func checkSupplementTarget(meta Meta, record FileTransferred, found bool, dst string) error {
	if found && (record.SubscriptionID != "" || filepath.Clean(record.NewFile) != dst) {
		return errors.Errorf("补下载时视频归属已变更: %s", dst)
	}
	if _, err := os.Lstat(dst); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if !sameFileOnDisk("hardlink", meta.FilePath, dst) && !sameFileOnDisk("softlink", meta.FilePath, dst) {
		return errors.Errorf("补下载目标已被其他文件占用: %s", dst)
	}
	return nil
}
