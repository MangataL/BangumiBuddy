package transfer_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	magnetrepo "github.com/MangataL/BangumiBuddy/internal/magnet/repository"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/hadrlink"
	transferrepo "github.com/MangataL/BangumiBuddy/internal/transfer/repository"
	_ "github.com/MangataL/BangumiBuddy/internal/transfer/softlink"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/bangumifile/anito"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
)

func setupRealEnv(t *testing.T, linkType string) (
	db *gorm.DB,
	torrents downloader.TorrentOperator,
	records transfer.TransferFilesRepo,
	tasks magnet.Interface,
	srcDir, libDir string,
) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "app.db")), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = sqlDB.Close() })
	torrents = downloader.NewTorrentOperator(db)
	records = transferrepo.NewTransferFilesRepo(db)
	tasks = magnet.New(magnet.Dependency{Repository: magnetrepo.New(db)})
	srcDir, libDir = t.TempDir(), t.TempDir()
	return db, torrents, records, tasks, srcDir, libDir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
	require.NoError(t, os.WriteFile(path, []byte(content), 0644))
}

func TestOwnershipLifecycle_SameOriginDifferentOriginAndOrphans(t *testing.T) {
	for _, kind := range []string{"hardlink", "softlink"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			_, torrents, records, magnetMgr, srcDir, libDir := setupRealEnv(t, kind)

			subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, Priority: 1}
			subB := subscriber.Bangumi{SubscriptionID: "sub-b", Name: "Frieren", Season: 1, Priority: 10}
			subMock := subscriber.NewMockInterface(ctrl)
			subMock.EXPECT().Get(gomock.Any(), "sub-a").DoAndReturn(func(context.Context, string) (subscriber.Bangumi, error) { return subA, nil }).AnyTimes()
			subMock.EXPECT().Get(gomock.Any(), "sub-b").DoAndReturn(func(context.Context, string) (subscriber.Bangumi, error) { return subB, nil }).AnyTimes()

			bus := &events.Bus{}
			var fileEvents []events.SubscriptionFileProcessed
			bus.SubscriptionFileProcessed.Subscribe(func(_ context.Context, e events.SubscriptionFileProcessed) error {
				fileEvents = append(fileEvents, e)
				return nil
			})

			tr := transfer.NewTransfer(transfer.Dependency{
				Config: transfer.Config{
					Interval:     60,
					TransferType: kind,
					TVPath:       libDir,
					TVFormat:     "{name}/Season {season}/{name} {season_episode}",
					MoviePath:    libDir,
					MovieFormat:  "{name}",
				},
				TorrentOperator:   torrents,
				Subscriber:        subMock,
				BangumiFileParser: anito.NewParser(),
				TransferFiles:     records,
				Events:            bus,
				MagnetManager:     magnetMgr,
			})

			// 1. 低优先级订阅 A 首次入库（含外挂字幕与大小写带语言标签的音轨 .jp.FLAC）
			aDir := filepath.Join(srcDir, "subA")
			writeFile(t, filepath.Join(aDir, "Frieren - 01.mkv"), "video-A")
			writeFile(t, filepath.Join(aDir, "Frieren - 01.sc.ass"), "sub-A")
			writeFile(t, filepath.Join(aDir, "Frieren - 01.jp.FLAC"), "audio-A")
			require.NoError(t, torrents.Save(ctx, downloader.Torrent{
				Hash: "hash-a", SubscriptionID: "sub-a", Path: aDir, Status: downloader.TorrentStatusDownloaded,
				FileNames: []string{"Frieren - 01.mkv", "Frieren - 01.sc.ass", "Frieren - 01.jp.FLAC"},
			}))
			require.NoError(t, tr.Transfer(ctx, "hash-a"))

			ep1Base := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01")
			assert.FileExists(t, ep1Base+".mkv")
			assert.FileExists(t, ep1Base+".sc.ass")
			assert.FileExists(t, ep1Base+".jp.FLAC")

			// 2. Emby 元数据 + 用户手放字幕进入同目录
			writeFile(t, ep1Base+".nfo", "nfo-content")
			writeFile(t, ep1Base+"-thumb.jpg", "thumb-content")
			writeFile(t, ep1Base+".custom.ass", "user-custom-sub")

			// 3. 同源原地重转 A：媒体库当前就是同一源文件，不清理非冲突字幕（用户手放字幕与元数据全部保留）
			require.NoError(t, tr.Transfer(ctx, "hash-a"))
			assert.FileExists(t, ep1Base+".custom.ass")
			assert.FileExists(t, ep1Base+".nfo")
			assert.FileExists(t, ep1Base+"-thumb.jpg")

			// 4. 高优先级订阅 B（不同源文件，.mp4，无外挂字幕）覆盖 A：
			//    清理 A 的旧视频、旧字幕、旧音轨，但保留 .nfo 和 -thumb.jpg。
			bDir := filepath.Join(srcDir, "subB")
			writeFile(t, filepath.Join(bDir, "Frieren - 01.mp4"), "video-B")
			require.NoError(t, torrents.Save(ctx, downloader.Torrent{
				Hash: "hash-b", SubscriptionID: "sub-b", Path: bDir, Status: downloader.TorrentStatusDownloaded,
				FileNames: []string{"Frieren - 01.mp4"},
			}))
			require.NoError(t, tr.Transfer(ctx, "hash-b"))

			bContent, err := os.ReadFile(ep1Base + ".mp4")
			require.NoError(t, err)
			assert.Equal(t, "video-B", string(bContent))
			assert.NoFileExists(t, ep1Base+".mkv")
			assert.NoFileExists(t, ep1Base+".sc.ass")
			assert.NoFileExists(t, ep1Base+".jp.FLAC")
			assert.FileExists(t, ep1Base+".nfo")
			assert.FileExists(t, ep1Base+"-thumb.jpg")

			// 5. 删除已被覆盖的旧订阅 A：不得误删 B 的视频和元数据。
			require.NoError(t, tr.DeleteByOriginFile(ctx, filepath.Join(aDir, "Frieren - 01.mkv")))
			assert.FileExists(t, ep1Base+".mp4")
			assert.FileExists(t, ep1Base+".nfo")
			assert.FileExists(t, ep1Base+"-thumb.jpg")

			// 6. 改偏移把 B 从 S01E01 迁到 S01E03：S01E01 下已无视频，自动清理孤儿元数据与孤儿字幕。
			writeFile(t, ep1Base+".orphan.ass", "orphan-sub")
			subB.EpisodeOffset = 2
			require.NoError(t, tr.Transfer(ctx, "hash-b"))
			ep3Base := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E03")
			assert.FileExists(t, ep3Base+".mp4")
			assert.NoFileExists(t, ep1Base+".mp4")
			assert.NoFileExists(t, ep1Base+".nfo")
			assert.NoFileExists(t, ep1Base+"-thumb.jpg")
			assert.NoFileExists(t, ep1Base+".orphan.ass")

			// 7. 彻底删除 B，同时同目录存在更长前缀的同名视频（Frieren S01E03.OVA.mkv）和 tvshow.nfo：
			//    清理 S01E03 的孤儿元数据/字幕，绝不误伤更长前缀视频及其字幕/nfo。
			writeFile(t, ep3Base+".nfo", "ep3-nfo")
			writeFile(t, ep3Base+"-thumb.jpg", "ep3-thumb")
			writeFile(t, ep3Base+".custom.ass", "ep3-sub")
			ovaBase := ep3Base + ".OVA"
			writeFile(t, ovaBase+".mkv", "ova-video")
			writeFile(t, ovaBase+".zh.ass", "ova-sub")
			writeFile(t, ovaBase+".nfo", "ova-nfo")
			writeFile(t, ovaBase+"-thumb.jpg", "ova-thumb")
			tvshowNFO := filepath.Join(libDir, "Frieren", "Season 1", "tvshow.nfo")
			writeFile(t, tvshowNFO, "tvshow")

			require.NoError(t, tr.DeleteByOriginFile(ctx, filepath.Join(bDir, "Frieren - 01.mp4")))
			assert.NoFileExists(t, ep3Base+".mp4")
			assert.NoFileExists(t, ep3Base+".nfo")
			assert.NoFileExists(t, ep3Base+"-thumb.jpg")
			assert.NoFileExists(t, ep3Base+".custom.ass")
			assert.FileExists(t, ovaBase+".mkv")
			assert.FileExists(t, ovaBase+".zh.ass")
			assert.FileExists(t, ovaBase+".nfo")
			assert.FileExists(t, ovaBase+"-thumb.jpg")
			assert.FileExists(t, tvshowNFO)
		})
	}
}

func TestMagnetProtectsFromSubscriptionAndDeleteTaskUnbindsRecords(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	db, torrents, records, _, srcDir, libDir := setupRealEnv(t, "hardlink")
	taskRepo := magnetrepo.New(db)
	magnetMgr := magnet.New(magnet.Dependency{Repository: taskRepo})

	subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, Priority: 10}
	subMock := subscriber.NewMockInterface(ctrl)
	subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil).AnyTimes()

	tr := transfer.NewTransfer(transfer.Dependency{
		Config: transfer.Config{
			Interval: 60, TransferType: "hardlink",
			TVPath: libDir, TVFormat: "{name}/Season {season}/{name} {season_episode}",
		},
		TorrentOperator:   torrents,
		Subscriber:        subMock,
		BangumiFileParser: anito.NewParser(),
		TransferFiles:     records,
		Events:            &events.Bus{},
		MagnetManager:     magnetMgr,
	})

	// 1. 磁力任务入库 Frieren S01E01.mkv
	mDir := filepath.Join(srcDir, "magnet")
	writeFile(t, filepath.Join(mDir, "Frieren - 01.mkv"), "bd-video")
	require.NoError(t, taskRepo.SaveTask(ctx, magnet.Task{
		TaskID: "task-bd", Status: magnet.TaskStatusInitSuccess, DownloadType: downloader.DownloadTypeTV,
		Meta: magnet.Meta{ChineseName: "Frieren"},
		Torrent: magnet.Torrent{
			Hash:  "hash-bd",
			Files: []magnet.TorrentFile{{FileName: "Frieren - 01.mkv", Download: true, Media: true, Season: 1, Episode: 1}},
		},
	}))
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "hash-bd", TaskID: "task-bd", Path: mDir, Status: downloader.TorrentStatusDownloaded,
		FileNames: []string{"Frieren - 01.mkv"},
	}))
	require.NoError(t, tr.Transfer(ctx, "hash-bd"))

	dst := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01.mkv")
	assert.FileExists(t, dst)

	// 2. 订阅尝试写入同一目标，应拒绝自动覆盖磁力文件。
	sDir := filepath.Join(srcDir, "sub")
	writeFile(t, filepath.Join(sDir, "Frieren - 01.mkv"), "sub-video")
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "hash-sub", SubscriptionID: "sub-a", Path: sDir, Status: downloader.TorrentStatusDownloaded,
		FileNames: []string{"Frieren - 01.mkv"},
	}))
	err := tr.Transfer(ctx, "hash-sub")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "磁力任务占用")
	data, readErr := os.ReadFile(dst)
	require.NoError(t, readErr)
	assert.Equal(t, "bd-video", string(data))

	// 两个种子也可能共用下载源路径，订阅不能改写现存磁力任务的归属。
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "hash-same", SubscriptionID: "sub-a", Path: mDir, Status: downloader.TorrentStatusDownloaded, FileNames: []string{"Frieren - 01.mkv"},
	}))
	require.ErrorContains(t, tr.Transfer(ctx, "hash-same"), "磁力任务占用")
	ownerBefore, err := records.Get(ctx, transfer.GetFileTransferredReq{NewFile: dst})
	require.NoError(t, err)
	require.Empty(t, ownerBefore.SubscriptionID)

	cachedTorrent, err := torrents.Get(ctx, "hash-bd")
	require.NoError(t, err)
	require.NoError(t, torrents.Delete(ctx, "hash-bd"))
	require.ErrorContains(t, tr.Transfer(ctx, "hash-sub"), "磁力任务占用")
	require.NoError(t, torrents.Save(ctx, cachedTorrent))

	// 已有归属记录保留时，任务查询错误应保留现有媒体。
	require.NoError(t, db.Exec("ALTER TABLE magnet_tasks RENAME TO unavailable_tasks").Error)
	require.ErrorContains(t, tr.Transfer(ctx, "hash-sub"), "确认磁力任务归属失败")
	data, err = os.ReadFile(dst)
	require.NoError(t, err)
	require.Equal(t, "bd-video", string(data))
	require.NoError(t, db.Exec("ALTER TABLE unavailable_tasks RENAME TO magnet_tasks").Error)

	// 3. 删除磁力任务且 deleteFiles=false：保留媒体库文件，同时清除 file_transferred 记录不再留僵尸行。
	w := web.New(web.Dependency{Magnet: magnetMgr, TorrentOperator: torrents, Transfer: tr})
	require.NoError(t, w.DeleteMagnetTask(ctx, "task-bd", false))
	assert.FileExists(t, dst)
	_, err = records.Get(ctx, transfer.GetFileTransferredReq{OriginFile: filepath.Join(mDir, "Frieren - 01.mkv")})
	assert.ErrorIs(t, err, transfer.ErrFileTransferredNotFound)
	// 旧版删除可能留下占用行和种子缓存。仅剩缓存时，订阅可接管。
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{Hash: "hash-bd", TaskID: "task-bd", Path: mDir, FileNames: []string{"Frieren - 01.mkv"}}))
	require.NoError(t, records.Set(ctx, transfer.FileTransferred{OriginFile: filepath.Join(mDir, "Frieren - 01.mkv"), NewFile: dst}))
	require.NoError(t, tr.Transfer(ctx, "hash-sub"))
	data, err = os.ReadFile(dst)
	require.NoError(t, err)
	require.Equal(t, "sub-video", string(data))
	owner, err := records.Get(ctx, transfer.GetFileTransferredReq{NewFile: dst})
	require.NoError(t, err)
	require.Equal(t, subA.SubscriptionID, owner.SubscriptionID)
}

func TestSubsetGenerateNewFileFalseWritesLibraryWithoutTouchingDownloadDir(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	_, torrents, records, _, srcDir, libDir := setupRealEnv(t, "hardlink")

	const assContent = "[V4+ Styles]\nFormat: Name, Fontname, Bold, Italic\nStyle: Default,多言語テスト 標準,0,0\n[Events]\nFormat: Style, Text\nDialogue: Default,A"
	fonts := ass.NewFontMetaSet("../../pkg/subtitle/ass/testdata", ass.NewMemoryRepository())
	require.NoError(t, fonts.Init(ctx, false))

	subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, Priority: 1}
	subMock := subscriber.NewMockInterface(ctrl)
	subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil).AnyTimes()

	writeFile(t, filepath.Join(srcDir, "Frieren - 01.mkv"), "video")
	srcSub := filepath.Join(srcDir, "Frieren - 01.ass")
	writeFile(t, srcSub, assContent)
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "hash-sub", SubscriptionID: "sub-a", Path: srcDir, Status: downloader.TorrentStatusDownloaded,
		FileNames: []string{"Frieren - 01.mkv", "Frieren - 01.ass"},
	}))

	tr := transfer.NewTransfer(transfer.Dependency{
		Config: transfer.Config{
			Interval: 60, TransferType: "hardlink",
			TVPath: libDir, TVFormat: "{name}/Season {season}/{name} {season_episode}",
			EnableSubtitleSubset: true,
		},
		TorrentOperator:   torrents,
		Subscriber:        subMock,
		BangumiFileParser: anito.NewParser(),
		TransferFiles:     records,
		Events:            &events.Bus{},
		FontOperator:      ass.NewSubsetter(fonts, ass.FontSubsetterConfig{GenerateNewFile: false}),
	})

	require.NoError(t, tr.Transfer(ctx, "hash-sub"))

	// 媒体库里是子集化后的字幕（单份，含 [Fonts]），下载目录里的原字幕一字未动且没有多出 .subset 文件。
	libSub := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01.ass")
	libBytes, err := os.ReadFile(libSub)
	require.NoError(t, err)
	assert.Contains(t, string(libBytes), "[Fonts]")
	info, err := os.Stat(libSub)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0444), info.Mode().Perm()&0444, "媒体库用户必须能读取最终字幕")

	srcBytes, err := os.ReadFile(srcSub)
	require.NoError(t, err)
	assert.Equal(t, assContent, string(srcBytes))
	assert.NoFileExists(t, filepath.Join(srcDir, "Frieren - 01.subset.ass"))
}

func TestDeleteKeepsSidecarsWhenAnotherVideoSharesBaseName(t *testing.T) {
	ctx := t.Context()
	_, torrents, records, _, srcDir, libDir := setupRealEnv(t, "hardlink")

	writeFile(t, filepath.Join(srcDir, "a.mkv"), "video-a")
	base := filepath.Join(libDir, "Show S01E01")
	require.NoError(t, os.Link(filepath.Join(srcDir, "a.mkv"), base+".mkv"))
	writeFile(t, base+".mp4", "other-video")
	writeFile(t, base+".nfo", "nfo")
	writeFile(t, base+"-thumb.jpg", "thumb")
	writeFile(t, base+".zh.ass", "sub")

	require.NoError(t, records.Set(ctx, transfer.FileTransferred{
		OriginFile:  filepath.Join(srcDir, "a.mkv"),
		NewFile:     base + ".mkv",
		BangumiName: "Show", Season: 1,
	}))

	tr := transfer.NewTransfer(transfer.Dependency{
		Config:          transfer.Config{Interval: 60, TransferType: "hardlink"},
		TorrentOperator: torrents,
		TransferFiles:   records,
		Events:          &events.Bus{},
	})

	require.NoError(t, tr.DeleteByOriginFile(ctx, filepath.Join(srcDir, "a.mkv")))
	assert.NoFileExists(t, base+".mkv")
	assert.FileExists(t, base+".mp4")
	assert.FileExists(t, base+".nfo")
	assert.FileExists(t, base+"-thumb.jpg")
	assert.FileExists(t, base+".zh.ass")
}

func TestSubsetPreservesDownloadDirForSrtAndFontlessAss(t *testing.T) {
	for _, kind := range []string{"hardlink", "softlink"} {
		t.Run(kind, func(t *testing.T) {
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			db, torrents, records, _, srcDir, libDir := setupRealEnv(t, kind)
			taskRepo := magnetrepo.New(db)
			magnetMgr := magnet.New(magnet.Dependency{Repository: taskRepo})

			fonts := ass.NewFontMetaSet("../../pkg/subtitle/ass/testdata", ass.NewMemoryRepository())
			require.NoError(t, fonts.Init(ctx, false))

			subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, Priority: 1}
			subMock := subscriber.NewMockInterface(ctrl)
			subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil).AnyTimes()

			tr := transfer.NewTransfer(transfer.Dependency{
				Config: transfer.Config{
					Interval: 60, TransferType: kind,
					TVPath: libDir, TVFormat: "{name}/Season {season}/{name} {season_episode}",
					EnableSubtitleSubset: true,
				},
				TorrentOperator:   torrents,
				Subscriber:        subMock,
				BangumiFileParser: anito.NewParser(),
				TransferFiles:     records,
				Events:            &events.Bus{},
				MagnetManager:     magnetMgr,
				FontOperator:      ass.NewSubsetter(fonts, ass.FontSubsetterConfig{GenerateNewFile: false}),
			})

			// 1. 订阅路径：.srt 与无字体引用的 .ass 均不得从下载目录被移走，且正常链接入库。
			sDir := filepath.Join(srcDir, "sub")
			srcSubVideo := filepath.Join(sDir, "Frieren - 01.mkv")
			srcSubSrt := filepath.Join(sDir, "Frieren - 01.zh.srt")
			srcSubAss := filepath.Join(sDir, "Frieren - 01.en.ass")
			const srtBody = "1\n00:00:01,000 --> 00:00:02,000\nHello\n"
			const fontlessAss = "[Script Info]\nTitle: Empty\n[Events]\nFormat: Text\n"
			writeFile(t, srcSubVideo, "video-sub")
			writeFile(t, srcSubSrt, srtBody)
			writeFile(t, srcSubAss, fontlessAss)
			require.NoError(t, torrents.Save(ctx, downloader.Torrent{
				Hash: "hash-sub-srt", SubscriptionID: "sub-a", Path: sDir, Status: downloader.TorrentStatusDownloaded,
				FileNames: []string{"Frieren - 01.mkv", "Frieren - 01.zh.srt", "Frieren - 01.en.ass"},
			}))
			require.NoError(t, tr.Transfer(ctx, "hash-sub-srt"))

			assert.FileExists(t, srcSubSrt)
			assert.FileExists(t, srcSubAss)
			ep1Base := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01")
			assert.FileExists(t, ep1Base+".zh.srt")
			assert.FileExists(t, ep1Base+".en.ass")
			gotSrt, err := os.ReadFile(ep1Base + ".zh.srt")
			require.NoError(t, err)
			assert.Equal(t, srtBody, string(gotSrt))

			// 2. 磁力路径：.srt 与无字体引用的 .ass 走 prepareTaskSubtitles 同样保留下载目录原文件。
			mDir := filepath.Join(srcDir, "magnet")
			srcMagSrt := filepath.Join(mDir, "ep02.zh.srt")
			srcMagAss := filepath.Join(mDir, "ep02.en.ass")
			writeFile(t, filepath.Join(mDir, "ep02.mkv"), "video-mag")
			writeFile(t, srcMagSrt, srtBody)
			writeFile(t, srcMagAss, fontlessAss)
			require.NoError(t, taskRepo.SaveTask(ctx, magnet.Task{
				TaskID: "task-srt", Status: magnet.TaskStatusInitSuccess, DownloadType: downloader.DownloadTypeTV,
				Meta: magnet.Meta{ChineseName: "Frieren"},
				Torrent: magnet.Torrent{
					Hash:  "hash-mag-srt",
					Files: []magnet.TorrentFile{{FileName: "ep02.mkv", Download: true, Media: true, Season: 1, Episode: 2}},
				},
			}))
			require.NoError(t, torrents.Save(ctx, downloader.Torrent{
				Hash: "hash-mag-srt", TaskID: "task-srt", Path: mDir, Status: downloader.TorrentStatusDownloaded,
				FileNames: []string{"ep02.mkv", "ep02.zh.srt", "ep02.en.ass"},
			}))
			require.NoError(t, tr.Transfer(ctx, "hash-mag-srt"))

			assert.FileExists(t, srcMagSrt)
			assert.FileExists(t, srcMagAss)
			ep2Base := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E02")
			assert.FileExists(t, ep2Base+".zh.srt")
			assert.FileExists(t, ep2Base+".en.ass")
		})
	}
}

func TestSwitchTransferTypeRewritesLinks(t *testing.T) {
	ctx := t.Context()
	ctrl := gomock.NewController(t)
	_, torrents, records, _, srcDir, libDir := setupRealEnv(t, "hardlink")

	subA := subscriber.Bangumi{SubscriptionID: "sub-a", Name: "Frieren", Season: 1, Priority: 1}
	subMock := subscriber.NewMockInterface(ctrl)
	subMock.EXPECT().Get(gomock.Any(), "sub-a").Return(subA, nil).AnyTimes()

	srcVideo := filepath.Join(srcDir, "Frieren - 01.mkv")
	srcSub := filepath.Join(srcDir, "Frieren - 01.zh.ass")
	writeFile(t, srcVideo, "video")
	writeFile(t, srcSub, "subtitle")
	require.NoError(t, torrents.Save(ctx, downloader.Torrent{
		Hash: "hash-switch", SubscriptionID: "sub-a", Path: srcDir, Status: downloader.TorrentStatusDownloaded,
		FileNames: []string{"Frieren - 01.mkv", "Frieren - 01.zh.ass"},
	}))

	cfg := transfer.Config{
		Interval: 60, TransferType: "hardlink",
		TVPath: libDir, TVFormat: "{name}/Season {season}/{name} {season_episode}",
	}
	tr := transfer.NewTransfer(transfer.Dependency{
		Config:            cfg,
		TorrentOperator:   torrents,
		Subscriber:        subMock,
		BangumiFileParser: anito.NewParser(),
		TransferFiles:     records,
		Events:            &events.Bus{},
	})

	dstVideo := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01.mkv")
	dstSub := filepath.Join(libDir, "Frieren", "Season 1", "Frieren S01E01.zh.ass")

	// 1. 初始 hardlink 入库。
	require.NoError(t, tr.Transfer(ctx, "hash-switch"))
	for _, pair := range [][2]string{{srcVideo, dstVideo}, {srcSub, dstSub}} {
		info, err := os.Lstat(pair[1])
		require.NoError(t, err)
		assert.Zero(t, info.Mode()&os.ModeSymlink)
		srcInfo, err := os.Stat(pair[0])
		require.NoError(t, err)
		assert.True(t, os.SameFile(srcInfo, info))
	}

	// 2. 切换配置为 softlink 后手动重转：视频与字幕都应改写为软链。
	cfg.TransferType = "softlink"
	require.NoError(t, tr.Reload(&cfg))
	require.NoError(t, tr.Transfer(ctx, "hash-switch"))
	for _, pair := range [][2]string{{srcVideo, dstVideo}, {srcSub, dstSub}} {
		info, err := os.Lstat(pair[1])
		require.NoError(t, err)
		assert.NotZero(t, info.Mode()&os.ModeSymlink)
		target, err := os.Readlink(pair[1])
		require.NoError(t, err)
		assert.Equal(t, pair[0], target)
	}

	// 3. 切回 hardlink 后手动重转：视频与字幕都应改写回硬链。
	cfg.TransferType = "hardlink"
	require.NoError(t, tr.Reload(&cfg))
	require.NoError(t, tr.Transfer(ctx, "hash-switch"))
	for _, pair := range [][2]string{{srcVideo, dstVideo}, {srcSub, dstSub}} {
		info, err := os.Lstat(pair[1])
		require.NoError(t, err)
		assert.Zero(t, info.Mode()&os.ModeSymlink)
		srcInfo, err := os.Stat(pair[0])
		require.NoError(t, err)
		assert.True(t, os.SameFile(srcInfo, info))
	}
}

type pauseTransferRecord struct {
	transfer.TransferFilesRepo
	started chan struct{}
	resume  chan struct{}
}

func (r pauseTransferRecord) Set(ctx context.Context, f transfer.FileTransferred) error {
	if f.SubscriptionID == "A" {
		close(r.started)
		<-r.resume
	}
	return r.TransferFilesRepo.Set(ctx, f)
}

func TestConcurrentSubscriptionPrioritiesAcrossReleaseGroups(t *testing.T) {
	ctx := t.Context()
	_, torrents, records, _, src, lib := setupRealEnv(t, "hardlink")
	gated := pauseTransferRecord{records, make(chan struct{}), make(chan struct{})}
	subs := subscriber.NewMockInterface(gomock.NewController(t))
	for group, priority := range map[string]int{"A": 1, "B": 10} {
		name := "Frieren - 01.mkv"
		dir := filepath.Join(src, group)
		writeFile(t, filepath.Join(dir, name), group)
		writeFile(t, filepath.Join(dir, "Frieren - 01.ass"), group)
		subs.EXPECT().Get(gomock.Any(), group).Return(subscriber.Bangumi{SubscriptionID: group, Name: "Frieren", Season: 1, ReleaseGroup: group, Priority: priority}, nil).AnyTimes()
		require.NoError(t, torrents.Save(ctx, downloader.Torrent{Hash: group, SubscriptionID: group, Path: dir, Status: downloader.TorrentStatusDownloaded, FileNames: []string{name}}))
	}
	tr := transfer.NewTransfer(transfer.Dependency{
		Config:     transfer.Config{TransferType: "hardlink", TVPath: lib, TVFormat: "{release_group}/{season_episode}"},
		Subscriber: subs, BangumiFileParser: anito.NewParser(), Events: &events.Bus{}, TorrentOperator: torrents, TransferFiles: gated,
	})
	low, high := make(chan error, 1), make(chan error, 1)
	go func() { low <- tr.Transfer(ctx, "A") }()
	<-gated.started
	go func() { high <- tr.Transfer(ctx, "B") }()
	select {
	case err := <-high:
		close(gated.resume)
		require.NoError(t, err)
	case <-time.After(150 * time.Millisecond):
		close(gated.resume)
		require.NoError(t, <-high)
	}
	require.NoError(t, <-low)
	owner, err := records.Get(ctx, transfer.GetFileTransferredReq{NewFileID: "Frieren/1/1"})
	require.NoError(t, err)
	require.Equal(t, "B", owner.SubscriptionID)
	for _, ext := range []string{".mkv", ".ass"} {
		data, err := os.ReadFile(filepath.Join(lib, "B", "S01E01"+ext))
		require.NoError(t, err)
		require.Equal(t, "B", string(data))
		require.NoFileExists(t, filepath.Join(lib, "A", "S01E01"+ext))
	}
}
