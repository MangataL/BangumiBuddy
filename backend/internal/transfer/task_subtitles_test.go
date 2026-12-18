package transfer

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/events"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle/ass"
)

type taskManagerStub struct {
	task magnet.Task
}

func TestGenerateSubsetWhenCompanionExists(t *testing.T) {
	const original = "[V4+ Styles]\nFormat: Name, Fontname, Bold, Italic\nStyle: Default,多言語テスト 標準,0,0\n[Events]\nFormat: Style, Text\nDialogue: Default,A"
	const embedded = "\n[Fonts]\nfontname: existing.ttf\n!!!!\n"
	fonts := ass.NewFontMetaSet("../../pkg/subtitle/ass/testdata", ass.NewMemoryRepository())
	require.NoError(t, fonts.Init(t.Context(), false))
	for _, tc := range []struct {
		name, stem, suffix, subtitle, companion string
		cover                                   bool
	}{
		{"empty companion", "01", ".ass", original, "", false},
		{"regenerate embedded subtitle", "01", ".ass", original + embedded, strings.Replace(original, "Default,A", "Default,B", 1) + embedded, true},
		{"dotted video name", "show.01", ".ass", original, "old subset", false},
		{"language and track flags", "Series.Name.S01E01", ".zh-CN.forced.ass", original, "old subset", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			root, library := t.TempDir(), t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(root, tc.stem+tc.suffix), []byte(tc.subtitle), 0600))
			require.NoError(t, os.WriteFile(filepath.Join(root, tc.stem+".subset"+tc.suffix), []byte(tc.companion), 0600))
			subsetter := ass.NewSubsetter(fonts, ass.FontSubsetterConfig{GenerateNewFile: true, CoverExistSubFont: tc.cover})
			media := []taskMedia{{meta: Meta{FilePath: filepath.Join(root, tc.stem+".mkv")}}}
			require.Empty(t, prepareTaskSubtitles(ctx, root, media, subsetter))
			RegisterFileTransfer(t.Name(), taskTestLink{})
			tr := NewTransfer(Dependency{Config: Config{EnableSubtitleSubset: true, TransferType: t.Name()}, FontOperator: subsetter})
			stage := newStageTracker()
			_, err := tr.transferRelatedFiles(ctx, media[0].meta, filepath.Join(library, "S01E01"), stage)
			require.NoError(t, err)
			stage.commit(ctx)
			data, err := os.ReadFile(filepath.Join(library, "S01E01.subset"+tc.suffix))
			require.NoError(t, err)
			require.Contains(t, string(data), "Dialogue: Default,A")
			require.Contains(t, string(data), "[Fonts]")
			require.NotEqual(t, tc.companion, string(data))
		})
	}
}

func (m taskManagerStub) ListTasks(context.Context, magnet.ListTasksReq) ([]magnet.Task, int, error) {
	return []magnet.Task{m.task}, 1, nil
}

func (m taskManagerStub) GetTask(context.Context, string) (magnet.Task, error) { return m.task, nil }

type taskTestLink struct{}

func (taskTestLink) Transfer(_ context.Context, src, dst string) (string, error) {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return "", err
	}
	return src, os.Link(src, dst)
}

func TestMagnetTaskMissingFonts(t *testing.T) {
	const header = "[V4+ Styles]\nFormat: Name, Fontname, Bold, Italic\nStyle: Default,Missing A,0,0\n[Events]\nFormat: Style, Text\nDialogue: Default,"
	for _, mode := range []string{"strict", "ignore", "disabled", "partial"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			ctrl := gomock.NewController(t)
			root, library := t.TempDir(), t.TempDir()
			write := func(name, content string) {
				require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(content), 0600))
			}
			for _, name := range []string{"01.mkv", "02.mkv", "03.mkv", "skip.mkv"} {
				write(name, "video")
			}
			write("01.sc.ass", header+`A{\fnMissing B\i1}B`)
			write("01.tc.ssa", header+`A{\b1}B{\i1}C{\b650}D{\i0\b600}E`)
			write("02.ass", header+"A")
			write("01.subset.sc.ass", "stale subset")
			const supplied = "[Fonts]\nfontname: supplied.ttf\n"
			write("02.subset.ass", supplied)
			write("skip.ass", strings.Replace(header, "Missing A", "Unselected", 1)+"A")
			write("03.ass", strings.Replace(header, "Missing A", "多言語テスト 標準", 1)+"A")
			fontDir := t.TempDir()
			font, err := os.ReadFile("../../pkg/subtitle/ass/testdata/multilingual.ttf")
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(fontDir, "font.ttf"), font, 0600))
			global := ass.NewFontMetaSet(fontDir, ass.NewMemoryRepository())
			require.NoError(t, global.Init(ctx, false))
			torrent := downloader.Torrent{Path: root, Hash: "task", TaskID: "task", Status: downloader.TorrentStatusDownloaded, FileNames: []string{"03.mkv", "01.mkv", "02.mkv", "skip.mkv"}}
			task := magnet.Task{TaskID: "task", Status: magnet.TaskStatusInitSuccess, Torrent: magnet.Torrent{Hash: torrent.Hash}, DownloadType: downloader.DownloadTypeTV}
			for i, n := range torrent.FileNames {
				task.Torrent.Files = append(task.Torrent.Files, magnet.TorrentFile{FileName: n, Episode: i + 1, Media: true, Download: n != "skip.mkv"})
			}
			task.Torrent.Files[2].Meta = &magnet.TorrentFileMeta{MediaType: downloader.DownloadTypeMovie}
			torrent.FileNames = append(torrent.FileNames, "02.subset.ass")
			task.Torrent.Files = append(task.Torrent.Files, magnet.TorrentFile{FileName: "02.subset.ass", Download: true})
			registry := NewMockTransferFilesRepo(ctrl)
			wantStatus := downloader.TorrentStatusTransferredError
			if mode != "strict" {
				wantStatus = downloader.TorrentStatusTransferred
				successes := 3
				if mode == "partial" {
					successes = 2
					wantStatus = downloader.TorrentStatusTransferredError
					require.NoError(t, os.Remove(filepath.Join(root, "02.mkv")))
				}
				registry.EXPECT().Get(gomock.Any(), gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()
				registry.EXPECT().Set(gomock.Any(), gomock.Any()).Return(nil).Times(successes)
			}
			var detail string
			operator := downloader.NewMockTorrentOperator(ctrl)
			operator.EXPECT().SetTorrentStatus(ctx, torrent.Hash, wantStatus, gomock.Any(), gomock.Any()).Do(
				func(_ context.Context, _ string, _ downloader.TorrentStatus, s string, _ *downloader.SetTorrentStatusOptions) {
					detail = s
				},
			).Return(nil)
			bus := &events.Bus{}
			var results []events.MagnetTaskTransferProcessed
			bus.MagnetTaskTransferProcessed.Subscribe(func(_ context.Context, e events.MagnetTaskTransferProcessed) error {
				results = append(results, e)
				return nil
			})
			RegisterFileTransfer(t.Name(), taskTestLink{})
			tr := NewTransfer(Dependency{
				Config:          Config{EnableSubtitleSubset: mode != "disabled", IgnoreSubsetError: mode == "ignore" || mode == "partial", TransferType: t.Name(), TVPath: library, MoviePath: library, TVFormat: "{origin_name}", MovieFormat: "{origin_name}"},
				FontOperator:    ass.NewSubsetter(global, ass.FontSubsetterConfig{GenerateNewFile: true}),
				MagnetManager:   taskManagerStub{task: task},
				Events:          bus,
				TransferFiles:   registry,
				TorrentOperator: operator,
			})
			err = tr.transferTorrent(ctx, torrent, true)
			require.Len(t, results, 1)
			contents, readErr := os.ReadDir(library)
			require.NoError(t, readErr)
			if mode == "partial" {
				require.ErrorContains(t, err, "02.mkv")
				require.EqualError(t, results[0].Err, err.Error())
				require.NotEmpty(t, results[0].Warning)
				require.Equal(t, err.Error()+"\n"+results[0].Warning, detail)
				require.Equal(t, map[string]string{
					filepath.Join(root, "01.mkv"): filepath.Join(library, "01.mkv"),
					filepath.Join(root, "03.mkv"): filepath.Join(library, "03.mkv"),
				}, results[0].Transferred)
			} else if mode == "strict" {
				require.ErrorIs(t, err, subtitle.ErrFontNotFound)
				require.EqualError(t, results[0].Err, detail)
				require.Empty(t, results[0].Transferred)
				require.Empty(t, contents)
				require.NoFileExists(t, filepath.Join(root, "03.subset.ass"))
			} else {
				require.NoError(t, err)
				require.Len(t, results[0].Transferred, 3)
				require.NoError(t, results[0].Err)
				require.Equal(t, detail, results[0].Warning)
				data, err := os.ReadFile(filepath.Join(library, "01.sc.ass"))
				require.NoError(t, err)
				require.Equal(t, header+`A{\fnMissing B\i1}B`, string(data))
				subset, err := os.ReadFile(filepath.Join(library, "02.subset.ass"))
				require.NoError(t, err)
				require.Equal(t, supplied, string(subset))
				require.NoFileExists(t, filepath.Join(library, "skip.mkv"))
				if mode == "disabled" {
					require.Empty(t, detail)
					require.NoFileExists(t, filepath.Join(library, "03.subset.ass"))
					return
				}
				existing, err := os.ReadFile(filepath.Join(library, "01.subset.sc.ass"))
				require.NoError(t, err)
				require.Equal(t, "stale subset", string(existing))
				out, err := os.ReadFile(filepath.Join(library, "03.subset.ass"))
				require.NoError(t, err)
				require.Contains(t, string(out), "[Fonts]")
			}
			require.Contains(t, detail, "缺少 6 款字体")
			require.Contains(t, detail, "Missing A：01.sc.ass、01.tc.ssa、02.ass")
			require.Contains(t, detail, "Missing A（粗体）：01.tc.ssa")
			require.Contains(t, detail, "Missing A（粗斜体）：01.tc.ssa")
			require.Contains(t, detail, "Missing A（半粗体）：01.tc.ssa")
			require.Contains(t, detail, "Missing A（字重 650，斜体）：01.tc.ssa")
			require.Contains(t, detail, "Missing B（斜体）：01.sc.ass")
			require.NotContains(t, detail, "Unselected")
		})
	}
}

func TestSingleMagnetFileReturnsMissingFontWarning(t *testing.T) {
	ctx := t.Context()
	root, library := t.TempDir(), t.TempDir()
	const assText = "[V4+ Styles]\nFormat: Name, Fontname, Bold, Italic\nStyle: Default,Missing Face,0,0\n[Events]\nFormat: Style, Text\nDialogue: Default,A"
	for _, name := range []string{"01.mkv", "02.mkv"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte(name), 0600))
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, "01.ass"), []byte(assText), 0600))
	global := ass.NewFontMetaSet("../../pkg/subtitle/ass/testdata", ass.NewMemoryRepository())
	require.NoError(t, global.Init(ctx, false))
	task := magnet.Task{TaskID: "task", Status: magnet.TaskStatusInitSuccess, DownloadType: downloader.DownloadTypeTV,
		Torrent: magnet.Torrent{Hash: "hash", Files: []magnet.TorrentFile{
			{FileName: "01.mkv", Download: true, Media: true}, {FileName: "02.mkv", Download: true, Media: true},
		}},
	}
	ctrl := gomock.NewController(t)
	torrents := downloader.NewMockTorrentOperator(ctrl)
	torrents.EXPECT().Get(ctx, "hash").Return(downloader.Torrent{Hash: "hash", TaskID: "task", Status: downloader.TorrentStatusDownloaded, Path: root, FileNames: []string{"01.mkv", "02.mkv"}}, nil)
	records := NewMockTransferFilesRepo(ctrl)
	records.EXPECT().Get(ctx, gomock.Any()).Return(FileTransferred{}, ErrFileTransferredNotFound).AnyTimes()
	records.EXPECT().Set(ctx, gomock.Any()).Return(nil)
	RegisterFileTransfer(t.Name(), taskTestLink{})
	tr := NewTransfer(Dependency{Config: Config{EnableSubtitleSubset: true, IgnoreSubsetError: true, TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"}, MagnetManager: taskManagerStub{task}, TorrentOperator: torrents, TransferFiles: records, Events: &events.Bus{}, FontOperator: ass.NewSubsetter(global, ass.FontSubsetterConfig{})})
	files, err := tr.TransferMagnetFiles(ctx, "task", MagnetTransferReq{FileNames: []string{"01.mkv"}})
	require.NoError(t, err)
	require.Contains(t, files.Warning, "Missing Face")
	require.Equal(t, []string{"01.mkv"}, files.Succeeded)
	require.Empty(t, files.Failed)
	require.FileExists(t, filepath.Join(library, "01.ass"))
	require.NoFileExists(t, filepath.Join(library, "02.mkv"))
}

func TestAutomaticMagnetRetrySkipsCurrentFilesAndRestoresMissingTarget(t *testing.T) {
	ctx := t.Context()
	source, library := t.TempDir(), t.TempDir()
	name := "video.mkv"
	origin, dest := filepath.Join(source, name), filepath.Join(library, name)
	require.NoError(t, os.WriteFile(origin, []byte("video"), 0644))
	torrent := downloader.Torrent{Hash: "hash", TaskID: "task", Status: downloader.TorrentStatusTransferredError,
		Path: source, FileNames: []string{name, name, "extra.webm"}}
	task := magnet.Task{TaskID: "task", Status: magnet.TaskStatusInitSuccess, DownloadType: downloader.DownloadTypeTV,
		Torrent: magnet.Torrent{Hash: "hash", Files: []magnet.TorrentFile{{FileName: name, Media: true, Download: true}, {FileName: "extra.webm", Media: true, Download: true}}}}
	ctrl := gomock.NewController(t)
	torrents := downloader.NewMockTorrentOperator(ctrl)
	torrents.EXPECT().List(ctx, gomock.Any()).Return([]downloader.Torrent{torrent}, 1, nil).Times(2)
	torrents.EXPECT().Get(ctx, "hash").Return(torrent, nil).Times(2)
	torrents.EXPECT().SetTorrentStatus(ctx, "hash", downloader.TorrentStatusTransferred, "", gomock.Any()).Return(nil).Times(2)
	records := NewMockTransferFilesRepo(ctrl)
	record := FileTransferred{OriginFile: origin, NewFile: dest}
	records.EXPECT().Get(ctx, GetFileTransferredReq{OriginFile: origin}).Return(record, nil).AnyTimes()
	records.EXPECT().Get(ctx, GetFileTransferredReq{NewFile: dest}).Return(record, nil).AnyTimes()
	records.EXPECT().Set(ctx, gomock.Any()).Return(nil).Times(1)
	RegisterFileTransfer(t.Name(), taskTestLink{})
	bus := &events.Bus{}
	var processed []events.MagnetTaskTransferProcessed
	bus.MagnetTaskTransferProcessed.Subscribe(func(_ context.Context, event events.MagnetTaskTransferProcessed) error {
		processed = append(processed, event)
		return nil
	})
	tr := NewTransfer(Dependency{Config: Config{TransferType: t.Name(), TVPath: library, TVFormat: "{origin_name}"}, MagnetManager: taskManagerStub{task}, TorrentOperator: torrents, TransferFiles: records, Events: bus})

	require.NoError(t, os.Link(origin, dest))
	tr.transferDownloaded(ctx)
	require.Len(t, processed, 1)
	require.NoError(t, processed[0].Err)
	require.Empty(t, processed[0].Transferred)
	require.NoError(t, os.Remove(dest))
	tr.transferDownloaded(ctx)
	require.Len(t, processed, 2)
	require.NoError(t, processed[1].Err)
	require.Equal(t, map[string]string{origin: dest}, processed[1].Transferred)
	got, err := os.ReadFile(dest)
	require.NoError(t, err)
	require.Equal(t, "video", string(got))
}

func TestAutoReconcilesCompanionsOfLinkedVideo(t *testing.T) {
	ctx := t.Context()
	root, library := t.TempDir(), t.TempDir()
	src, dst := filepath.Join(root, "01"), filepath.Join(library, "S01E01")
	require.NoError(t, os.WriteFile(src+".mkv", []byte("video"), 0600))
	require.NoError(t, os.Link(src+".mkv", dst+".mkv"))
	for _, ext := range []string{".sc.srt", ".flac"} {
		require.NoError(t, os.WriteFile(src+ext, []byte(ext), 0600))
	}
	ctrl := gomock.NewController(t)
	records := NewMockTransferFilesRepo(ctrl)
	records.EXPECT().Get(ctx, GetFileTransferredReq{OriginFile: src + ".mkv"}).Return(FileTransferred{OriginFile: src + ".mkv", NewFile: dst + ".mkv"}, nil).AnyTimes()
	// 模拟此前忽略缺字体仅入库了原字幕，补字体后应生成子集副本。
	const script = "[V4+ Styles]\nFormat: Name, Fontname, Bold, Italic\nStyle: Default,多言語テスト 標準,0,0\n[Events]\nFormat: Style, Text\nDialogue: Default,A"
	require.NoError(t, os.WriteFile(src+".ass", []byte(script), 0600))
	require.NoError(t, os.Link(src+".ass", dst+".ass"))
	fonts := ass.NewFontMetaSet("../../pkg/subtitle/ass/testdata", ass.NewMemoryRepository())
	require.NoError(t, fonts.Init(ctx, false))
	subsetter := ass.NewSubsetter(fonts, ass.FontSubsetterConfig{GenerateNewFile: true})
	tr := NewTransfer(Dependency{Config: Config{TransferType: "hardlink", EnableSubtitleSubset: true}, FontOperator: subsetter, TransferFiles: records})
	meta := Meta{FileName: "01.mkv", FilePath: src + ".mkv"}
	// 修改集号后补下载，也只同步到原视频路径。
	other := filepath.Join(library, "S01E02")
	require.NoError(t, os.WriteFile(other+".mkv", []byte("another episode"), 0600))
	for _, want := range []reconcileOutcome{reconcileTransferred, reconcileAlreadyUpToDate} {
		_, _, got, err := tr.reconcileOneMedia(ctx, meta, other, "", 0, true)
		require.NoError(t, err)
		require.Equal(t, want, got)
		data, err := os.ReadFile(dst + ".subset.ass")
		require.NoError(t, err)
		require.Contains(t, string(data), "[Fonts]")
		for _, ext := range []string{".mkv", ".ass", ".sc.srt", ".flac"} {
			require.True(t, sameFileOnDisk("hardlink", src+ext, dst+ext), ext)
		}
	}
	data, err := os.ReadFile(other + ".mkv")
	require.NoError(t, err)
	require.Equal(t, "another episode", string(data))
	require.NoFileExists(t, other+".sc.srt")
	require.NoError(t, os.Remove(dst+".mkv"))
	require.NoError(t, os.Link(other+".mkv", dst+".mkv"))
	_, _, _, err = tr.reconcileOneMedia(ctx, meta, dst, "", 0, true)
	require.ErrorContains(t, err, "占用")
	require.True(t, sameFileOnDisk("hardlink", other+".mkv", dst+".mkv"))
}
