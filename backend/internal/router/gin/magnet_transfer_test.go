package gin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	magnetrepo "github.com/MangataL/BangumiBuddy/internal/magnet/repository"
	"github.com/MangataL/BangumiBuddy/internal/notice"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/hadrlink"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/softlink"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

type magnetTransferNotices struct {
	notice.Empty
	tasks []notice.NoticeTaskTransferredReq
}

func (n *magnetTransferNotices) NoticeTaskTransferred(_ context.Context, req notice.NoticeTaskTransferredReq) error {
	n.tasks = append(n.tasks, req)
	return nil
}

func TestMagnetPartialTransfer(t *testing.T) {
	for _, kind := range []string{"hardlink", "softlink"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "tasks.db")))
			require.NoError(t, err)
			conn, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })
			tasks := magnetrepo.New(db)
			torrents := downloader.NewTorrentOperator(db)
			records := transferrepo.NewTransferFilesRepo(db)
			source, library := t.TempDir(), t.TempDir()
			const first = "Season/first.mkv"
			const second = "Season/second.mkv"
			const missing = "missing.mp4"
			task := magnet.Task{
				TaskID: "task", Status: magnet.TaskStatusInitSuccess,
				DownloadType: downloader.DownloadTypeTV, Meta: magnet.Meta{ChineseName: "节目"},
				Torrent: magnet.Torrent{
					Hash: "hash",
					Files: []magnet.TorrentFile{
						{FileName: first, Download: true, Media: true, Season: 1, Episode: 1},
						{FileName: second, Download: true, Media: true, Season: 1, Episode: 2},
						{FileName: missing, Download: true, Media: true, Meta: &magnet.TorrentFileMeta{MediaType: downloader.DownloadTypeMovie, ChineseName: "电影"}},
						{FileName: "not-downloaded.mkv", Media: true},
						{FileName: "not-media.mkv", Download: true},
						{FileName: "subtitle.srt", Download: true, Media: true, Episode: 4},
						{FileName: "other.mkv", Download: true, Media: true},
						{FileName: "extra.webm", Download: true, Media: true},
						{FileName: "extra.m2ts", Download: true, Media: true},
					},
				},
			}
			require.NoError(t, tasks.SaveTask(ctx, task))
			names := []string{first, second, missing, "not-downloaded.mkv", "not-media.mkv", "subtitle.srt", "extra.webm", "extra.m2ts"}
			torrent := downloader.Torrent{Hash: task.Torrent.Hash, TaskID: task.TaskID, Status: downloader.TorrentStatusDownloading, Path: source}
			require.NoError(t, torrents.Save(ctx, torrent))
			manager := magnet.New(magnet.Dependency{Repository: tasks, TorrentOp: torrents})
			notices := &magnetTransferNotices{}
			bus := &events.Bus{}
			notice.Subscribe(bus, notices)
			tr := transfer.NewTransfer(transfer.Dependency{
				Config: transfer.Config{
					Interval: 60, TransferType: kind,
					TVPath: library, TVFormat: "{name}-{episode}",
					MoviePath: library, MovieFormat: "{name}",
				},
				TorrentOperator: torrents, TransferFiles: records,
				MagnetManager: manager,
				Events:        bus,
			})
			router := New(Dependency{Web: web.New(web.Dependency{Transfer: tr})})
			api := gin.New()
			api.POST("/magnets/:id/transfer", router.TransferMagnetFiles)
			api.POST("/torrents/:hash/transfer", router.Transfer)
			post := func(names []string, status int) transfer.MagnetTransferResult {
				t.Helper()
				body, err := json.Marshal(map[string][]string{"fileNames": names})
				require.NoError(t, err)
				w := httptest.NewRecorder()
				api.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/magnets/task/transfer", bytes.NewReader(body)))
				require.Equal(t, status, w.Code, w.Body.String())
				var result transfer.MagnetTransferResult
				if status == http.StatusOK {
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
				}
				return result
			}
			checkStatus := func(status downloader.TorrentStatus) {
				t.Helper()
				saved, err := torrents.Get(ctx, "hash")
				require.NoError(t, err)
				require.Equal(t, status, saved.Status)
			}
			writeSource := func(name string) {
				t.Helper()
				p := filepath.Join(source, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(p), 0755))
				require.NoError(t, os.WriteFile(p, []byte(name), 0644))
			}
			checkTarget := func(name, src string) {
				t.Helper()
				b, err := os.ReadFile(filepath.Join(library, name))
				require.NoError(t, err)
				require.Equal(t, src, string(b))
			}
			for _, name := range []string{first, second, "subtitle.srt", "Season/first.zh.srt", "Season/first.mka", "Season/second.zh.srt"} {
				writeSource(name)
			}
			firstDst := filepath.Join(library, "节目-1.mkv")
			secondDst := filepath.Join(library, "节目-2.mkv")
			w := httptest.NewRecorder()
			api.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/torrents/hash/transfer", nil))
			require.Equal(t, http.StatusBadRequest, w.Code)
			checkStatus(downloader.TorrentStatusDownloading)
			require.Empty(t, notices.tasks)
			post([]string{first}, 400)
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusDownloaded, "", nil))
			require.Error(t, tr.Transfer(ctx, "hash"))
			post([]string{first}, 400)
			checkStatus(downloader.TorrentStatusDownloaded)
			torrent.Status, torrent.FileNames = downloader.TorrentStatusDownloaded, names
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", torrent.Status, "", &downloader.SetTorrentStatusOptions{FileNames: names}))
			// 混入无效路径时，合法的首项也不能落盘。
			post(nil, 400)
			for _, bad := range []string{"../bad.mkv", "/bad.mkv", "not-downloaded.mkv", "not-media.mkv", "other.mkv", "subtitle.srt", "extra.webm", "extra.m2ts"} {
				post([]string{first, bad}, 400)
			}
			require.NoFileExists(t, firstDst)
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusDownloading, "", nil))
			post([]string{first}, 400)
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusDownloaded, "", nil))
			torrent.TaskID = "someone-else"
			require.NoError(t, torrents.Save(ctx, torrent))
			post([]string{first}, 400)
			torrent.TaskID = task.TaskID
			require.NoError(t, torrents.Save(ctx, torrent))
			result := post([]string{first, first}, 200)
			require.Equal(t, []string{first}, result.Succeeded)
			checkStatus(downloader.TorrentStatusDownloaded)
			checkTarget("节目-1.mkv", first)
			checkTarget("节目-1.zh.srt", "Season/first.zh.srt")
			checkTarget("节目-1.mka", "Season/first.mka")
			require.NoFileExists(t, secondDst)
			require.NoFileExists(t, filepath.Join(library, "节目-2.zh.srt"))
			require.Equal(t, []string{first}, post([]string{first}, 200).Succeeded)
			require.NoFileExists(t, filepath.Join(library, "节目-4.srt"))
			result = post([]string{first, missing}, 200)
			require.Equal(t, []string{first}, result.Succeeded)
			require.Len(t, result.Failed, 1)
			require.Equal(t, missing, result.Failed[0].FileName)
			checkStatus(downloader.TorrentStatusDownloaded)
			require.Len(t, notices.tasks, 3)
			require.Error(t, notices.tasks[2].Error)
			require.Equal(t, map[string]string{filepath.Join(source, first): firstDst}, notices.tasks[2].MediaFilePaths)

			// 旧记录的目标丢失后可补齐，已存在的配套链接继续有效。
			require.NoError(t, os.Remove(firstDst))
			// 两个并发的手动重转都应成功，并保留可用的媒体和字幕。
			type reply struct {
				result transfer.MagnetTransferResult
				err    error
			}
			responses := make(chan reply, 2)
			for range 2 {
				go func() {
					r, err := tr.TransferMagnetFiles(ctx, task.TaskID, transfer.MagnetTransferReq{FileNames: []string{first}})
					responses <- reply{r, err}
				}()
			}
			for range 2 {
				response := <-responses
				require.NoError(t, response.err)
				require.Empty(t, response.result.Failed)
				require.Equal(t, []string{first}, response.result.Succeeded)
			}
			checkTarget("节目-1.mkv", first)
			checkTarget("节目-1.zh.srt", "Season/first.zh.srt")
			require.NoError(t, os.WriteFile(secondDst, []byte("旧媒体"), 0644))
			require.NoError(t, os.WriteFile(filepath.Join(library, "节目-2.zh.srt"), []byte("旧字幕"), 0644))
			// 悬空软链接应被原子覆盖，不再阻塞转移。
			movieDst := filepath.Join(library, "电影.mp4")
			writeSource(missing)
			require.NoError(t, os.Symlink("absent", movieDst))
			require.Equal(t, []string{missing}, post([]string{missing}, 200).Succeeded)
			checkTarget("电影.mp4", missing)
			require.NoError(t, os.Remove(movieDst))
			require.NoError(t, records.Del(ctx, transfer.DeleteFileTransferredReq{OriginFile: filepath.Join(source, missing)}))

			// 同名目录阻塞目标路径，制造真实的单文件转移失败以验证部分失败状态与重试。
			require.NoError(t, os.Mkdir(movieDst, 0755))
			notices.tasks = nil
			all := []string{missing, second, first}
			result = post(all, 200)
			require.Equal(t, []string{first, second}, result.Succeeded)
			require.Len(t, result.Failed, 1)
			require.Equal(t, missing, result.Failed[0].FileName)
			checkStatus(downloader.TorrentStatusTransferredError)
			require.Len(t, notices.tasks, 1)
			require.Error(t, notices.tasks[0].Error)
			require.Len(t, post(all, 200).Failed, 1)
			require.Len(t, notices.tasks, 1)
			before, err := torrents.Get(ctx, torrent.Hash)
			require.NoError(t, err)
			require.Equal(t, []string{second}, post([]string{second}, 200).Succeeded)
			after, err := torrents.Get(ctx, torrent.Hash)
			require.NoError(t, err)
			require.Equal(t, before.Status, after.Status)
			require.Equal(t, before.StatusDetail, after.StatusDetail)
			checkTarget("节目-2.mkv", second)
			checkTarget("节目-2.zh.srt", "Season/second.zh.srt")
			require.NoError(t, os.Remove(movieDst))
			require.NoError(t, os.Remove(filepath.Join(library, "节目-1.zh.srt")))
			notices.tasks = nil
			require.NoError(t, tr.Transfer(ctx, "hash"))
			checkTarget("节目-1.zh.srt", "Season/first.zh.srt")
			checkTarget("电影.mp4", missing)
			checkStatus(downloader.TorrentStatusTransferred)
			require.Len(t, notices.tasks, 1)
			require.NoError(t, notices.tasks[0].Error)

			// 重转第一集沿用原命名和目标替换行为，第二集的媒体和字幕保持原样。
			task.Torrent.Files[0].Episode = 3
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.NoError(t, os.WriteFile(filepath.Join(library, "节目-3.zh.srt"), []byte("旧字幕"), 0644))
			require.Equal(t, []string{first}, post([]string{first}, 200).Succeeded)
			checkTarget("节目-3.mkv", first)
			checkTarget("节目-3.zh.srt", "Season/first.zh.srt")
			checkTarget("节目-2.zh.srt", "Season/second.zh.srt")
			require.NoFileExists(t, firstDst)
			checkTarget("节目-2.mkv", second)
			checkStatus(downloader.TorrentStatusTransferred)

			require.NoError(t, os.Remove(filepath.Join(source, first)))
			require.Equal(t, []string{second}, post([]string{second}, 200).Succeeded)
			checkTarget("节目-2.mkv", second)
			checkStatus(downloader.TorrentStatusTransferred)
			details := web.New(web.Dependency{Magnet: manager, TorrentOperator: torrents, Transfer: tr})
			loaded, err := details.GetMagnetTask(ctx, task.TaskID)
			require.NoError(t, err)
			require.Equal(t, filepath.Join(library, "节目-3.mkv"), loaded.Torrent.Files[0].LinkFile)
			result = post([]string{first}, 200)
			require.Len(t, result.Failed, 1)
			require.Equal(t, first, result.Failed[0].FileName)
			require.NotEmpty(t, result.Failed[0].Message)
			checkStatus(downloader.TorrentStatusTransferred)
			require.Len(t, notices.tasks, 4)
			require.Error(t, notices.tasks[3].Error)
			require.FileExists(t, filepath.Join(library, "节目-3.zh.srt"))
			if kind == "hardlink" {
				checkTarget("节目-3.mkv", first)
			} else {
				target, err := os.Readlink(filepath.Join(library, "节目-3.mkv"))
				require.NoError(t, err)
				require.Equal(t, filepath.Join(source, first), target)
			}

			// 两个文件写入同一目标时，以种子清单中最后转移的文件为准。
			notices.tasks = nil
			writeSource(first)
			writeSource("Season/second.mka")
			task.Torrent.Files = []magnet.TorrentFile{
				{FileName: second, Download: true, Media: true, Episode: 1},
				{FileName: first, Download: true, Media: true, Episode: 1},
			}
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusDownloaded, "", nil))
			require.NoError(t, tr.Transfer(ctx, "hash"))
			checkTarget("节目-1.mkv", second)
			checkStatus(downloader.TorrentStatusTransferred)
			require.Len(t, notices.tasks, 1)

			// 只纠正第一个源文件的集数，共用过的旧路径仍归第二个源文件使用。
			task.Torrent.Files[1].Episode = 3
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.Equal(t, []string{first}, post([]string{first}, 200).Succeeded)
			checkTarget("节目-1.mkv", second)
			checkTarget("节目-1.zh.srt", "Season/second.zh.srt")
			checkTarget("节目-1.mka", "Season/second.mka")
			checkTarget("节目-3.mkv", first)
			checkTarget("节目-3.zh.srt", "Season/first.zh.srt")
			for src, dest := range map[string]string{first: "节目-3.mkv", second: "节目-1.mkv"} {
				record, err := records.Get(ctx, transfer.GetFileTransferredReq{OriginFile: filepath.Join(source, src)})
				require.NoError(t, err)
				require.Equal(t, filepath.Join(library, dest), record.NewFile)
			}

			// 整种转移没有待入库文件时也应成功。
			notices.tasks = nil
			task.Torrent.Files = []magnet.TorrentFile{{FileName: "Season/first.zh.srt", Download: true}}
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusDownloaded, "", &downloader.SetTorrentStatusOptions{
				FileNames: []string{"Season/first.zh.srt"},
			}))
			require.NoError(t, tr.Transfer(ctx, "hash"))
			checkStatus(downloader.TorrentStatusTransferred)
			require.Len(t, notices.tasks, 1)
			require.NoError(t, notices.tasks[0].Error)
			require.Empty(t, notices.tasks[0].MediaFilePaths)

			// 旧版存储可带有过期的 media=true 标记，详情和两种转移均按当前规则处理。
			formats := []string{"Season/extra.webm", "Season/disc.m2ts", "Season/../local.mkv", "Season/new.AVI"}
			task.Torrent.Files = nil
			for i, name := range formats {
				writeSource(name)
				task.Torrent.Files = append(task.Torrent.Files, magnet.TorrentFile{
					FileName: name, Download: true, Media: true, Episode: i + 1,
				})
			}
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.NoError(t, torrents.SetTorrentStatus(ctx, "hash", downloader.TorrentStatusTransferred, "", &downloader.SetTorrentStatusOptions{FileNames: formats}))
			loaded, err = details.GetMagnetTask(ctx, task.TaskID)
			require.NoError(t, err)
			require.Equal(t, formats[3:], loaded.MediaCandidates)
			require.Equal(t, formats[3:], loaded.TransferableFiles)
			for _, f := range loaded.Torrent.Files[:3] {
				require.False(t, f.Media)
			}
			for _, name := range formats[:3] {
				post([]string{name}, 400)
			}

			task.Status = magnet.TaskStatusWaitingForConfirmation
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.Error(t, tr.Transfer(ctx, "hash"))
			post(formats[3:], 400)
			require.NoFileExists(t, filepath.Join(library, "节目-4.AVI"))
			task.Status = magnet.TaskStatusInitSuccess
			task.Torrent.Hash = "different-hash"
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.Error(t, tr.Transfer(ctx, "hash"))
			require.NoFileExists(t, filepath.Join(library, "节目-4.AVI"))
			task.Torrent.Hash = "hash"
			require.NoError(t, tasks.SaveTask(ctx, task))
			require.NoError(t, tr.Transfer(ctx, "hash"))
			require.NoFileExists(t, filepath.Join(library, "节目-1.webm"))
			require.NoFileExists(t, filepath.Join(library, "节目-2.m2ts"))
			checkTarget("节目-4.AVI", formats[3])
			// 保存旧客户端提交的 media=true，重新读取数据库中的实际 JSON。
			require.NoError(t, manager.UpdateTask(ctx, magnet.UpdateTaskReq{TaskID: task.TaskID, Torrent: task.Torrent}))
			var savedJSON string
			require.NoError(t, db.Raw("SELECT torrent_files FROM magnet_tasks WHERE task_id = ?", task.TaskID).Scan(&savedJSON).Error)
			var savedFiles []magnet.TorrentFile
			require.NoError(t, json.Unmarshal([]byte(savedJSON), &savedFiles))
			require.Len(t, savedFiles, len(formats))
			for _, f := range savedFiles[:3] {
				require.False(t, f.Media)
				require.True(t, f.Download)
			}
			require.True(t, savedFiles[3].Media)
			_, err = records.Get(ctx, transfer.GetFileTransferredReq{OriginFile: filepath.Join(source, "local.mkv")})
			require.ErrorIs(t, err, transfer.ErrFileTransferredNotFound)
			checkStatus(downloader.TorrentStatusTransferred)
		})
	}
}
