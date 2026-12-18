package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/oauth2"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	subrepo "github.com/MangataL/BangumiBuddy/internal/subscriber/repository"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/web"
)

func newMediaToolHost(t *testing.T, deps Dependencies) *httptest.Server {
	t.Helper()
	server := mcp.NewServer(&mcp.Implementation{Name: "media-test", Version: "1"}, nil)
	c := &catalog{server: server, scopes: make(map[string]string)}
	registerMedia(c, deps)
	server.AddReceivingMiddleware(c.authorize)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{
		Stateless: true, JSONResponse: true,
	})
	host := httptest.NewServer(auth.RequireBearerToken(func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		return &auth.TokenInfo{Scopes: []string{token}, Expiration: time.Now().Add(time.Hour)}, nil
	}, nil)(handler))
	t.Cleanup(host.Close)
	return host
}

func connectMediaTool(t *testing.T, host *httptest.Server, scope string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "media-test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: host.URL,
		HTTPClient: &http.Client{Transport: &oauth2.Transport{
			Source: oauth2.StaticTokenSource(&oauth2.Token{AccessToken: scope}), Base: host.Client().Transport,
		}},
	}, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func TestMediaToolScopes(t *testing.T) {
	host := newMediaToolHost(t, Dependencies{})
	want := map[string][]string{
		mcpoauth.LibraryRead: {
			"list_recent_torrents", "list_torrent_files", "list_magnet_tasks", "get_magnet_task", "find_similar_task_files",
			"preview_wash", "preview_subtitle_matches", "list_scrape_tasks", "list_fonts", "get_font_index_stats", "check_subtitle_missing_fonts",
		},
		mcpoauth.LibraryWrite: {
			"transfer_torrent", "create_magnet_task", "initialize_magnet_task", "update_magnet_task",
			"delete_torrent", "delete_magnet_task", "apply_wash", "attach_subtitles", "upload_subtitles", "run_scrape_task", "run_all_scrape_tasks", "rebuild_font_index", "import_fonts",
		},
	}
	destructiveTools := []string{"delete_torrent", "delete_magnet_task", "apply_wash", "attach_subtitles", "upload_subtitles"}
	for scope, names := range want {
		t.Run(scope, func(t *testing.T) {
			session := connectMediaTool(t, host, scope)
			result, err := session.ListTools(t.Context(), nil)
			require.NoError(t, err)
			var listed []string
			for _, tool := range result.Tools {
				listed = append(listed, tool.Name)
				readOnly := scope == mcpoauth.LibraryRead
				destructive := slices.Contains(destructiveTools, tool.Name)
				require.Equal(t, readOnly, tool.Annotations.ReadOnlyHint, tool.Name)
				require.Equal(t, destructive, *tool.Annotations.DestructiveHint, tool.Name)
				require.NotNil(t, tool.InputSchema, tool.Name)
				require.NotNil(t, tool.OutputSchema, tool.Name)
			}
			require.ElementsMatch(t, names, listed)
		})
	}

	session := connectMediaTool(t, host, mcpoauth.LibraryRead)
	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: "delete_torrent", Arguments: map[string]any{"hash": "abc"},
	})
	require.ErrorContains(t, err, "未获授权")
}

type mediaWebStub struct {
	web.Interface
	recent         func(web.ListRecentUpdatedTorrentsReq) (web.ListRecentUpdatedTorrentsResp, error)
	getMagnet      func(string) (web.MagnetTask, error)
	deleteMagnet   func(string, bool) error
	deleteTorrent  func(web.DeleteTorrentReq) error
	transferMagnet func(string, transfer.MagnetTransferReq) (transfer.MagnetTransferResult, error)
}

func (w mediaWebStub) ListRecentUpdatedTorrents(_ context.Context, req web.ListRecentUpdatedTorrentsReq) (web.ListRecentUpdatedTorrentsResp, error) {
	return w.recent(req)
}

func (w mediaWebStub) GetMagnetTask(_ context.Context, id string) (web.MagnetTask, error) {
	return w.getMagnet(id)
}

func (w mediaWebStub) DeleteMagnetTask(_ context.Context, id string, deleteFiles bool) error {
	return w.deleteMagnet(id, deleteFiles)
}

func (w mediaWebStub) DeleteTorrent(_ context.Context, req web.DeleteTorrentReq) error {
	return w.deleteTorrent(req)
}

func (w mediaWebStub) TransferMagnetFiles(_ context.Context, taskID string, req transfer.MagnetTransferReq) (transfer.MagnetTransferResult, error) {
	return w.transferMagnet(taskID, req)
}

type mediaMagnetStub struct {
	magnet.Interface
	add     func(magnet.AddTaskReq) (magnet.Task, error)
	init    func(string, int) (magnet.Task, error)
	update  func(magnet.UpdateTaskReq) error
	similar func(string, string) ([]string, error)
	preview func(magnet.PreviewAddSubtitlesReq) (magnet.PreviewAddSubtitlesResp, error)
	attach  func(magnet.AddSubtitlesReq) magnet.AddSubtitlesResp
	upload  func(magnet.UploadSubtitlesReq) (magnet.AddSubtitlesResp, error)
}

func (m mediaMagnetStub) AddTask(_ context.Context, req magnet.AddTaskReq) (magnet.Task, error) {
	return m.add(req)
}

func (m mediaMagnetStub) InitTask(_ context.Context, taskID string, tmdbID int) (magnet.Task, error) {
	return m.init(taskID, tmdbID)
}

func (m mediaMagnetStub) UpdateTask(_ context.Context, req magnet.UpdateTaskReq) error {
	return m.update(req)
}

func (m mediaMagnetStub) FindTaskSimilarFiles(_ context.Context, taskID, path string) ([]string, error) {
	return m.similar(taskID, path)
}

func (m mediaMagnetStub) PreviewAddSubtitles(_ context.Context, req magnet.PreviewAddSubtitlesReq) (magnet.PreviewAddSubtitlesResp, error) {
	return m.preview(req)
}

func (m mediaMagnetStub) AddSubtitles(_ context.Context, req magnet.AddSubtitlesReq) magnet.AddSubtitlesResp {
	return m.attach(req)
}

func (m mediaMagnetStub) UploadSubtitles(_ context.Context, req magnet.UploadSubtitlesReq) (magnet.AddSubtitlesResp, error) {
	return m.upload(req)
}

func callMediaTool(t *testing.T, session *mcp.ClientSession, name string, args map[string]any, wantError bool) string {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	require.NoError(t, err)
	raw, err := json.Marshal(result)
	require.NoError(t, err)
	require.Equal(t, wantError, result.IsError, "%s: %s", name, raw)
	if wantError {
		return string(raw)
	}
	structured, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	require.NotEqual(t, "null", string(structured))
	return string(structured)
}

func TestMediaDownloadTools(t *testing.T) {
	const link = "magnet:?xt=urn:btih:abc&tr=https://tracker.example/passkey"
	createdAt, err := time.Parse(time.RFC3339, "2026-04-09T12:00:00Z")
	require.NoError(t, err)
	task := magnet.Task{
		TaskID: "task", MagnetLink: link, CreatedAt: createdAt,
		Torrent: magnet.Torrent{Hash: "abc", Files: []magnet.TorrentFile{{FileName: "episode.mkv", Media: true}}},
	}

	m := mediaMagnetStub{
		add: func(req magnet.AddTaskReq) (magnet.Task, error) {
			assert.Equal(t, link, req.MagnetLink)
			if req.Type == downloader.DownloadTypeMovie {
				return magnet.Task{}, errors.New(link)
			}
			assert.Equal(t, downloader.DownloadTypeTV, req.Type)
			return task, nil
		},
		init: func(id string, tmdbID int) (magnet.Task, error) {
			assert.Equal(t, "task", id)
			assert.Zero(t, tmdbID)
			return task, nil
		},
		update: func(req magnet.UpdateTaskReq) error {
			assert.Equal(t, magnet.UpdateTaskReq{TaskID: "task", TMDBID: 42, Torrent: task.Torrent}, req)
			return nil
		},
		similar: func(id, path string) ([]string, error) {
			assert.Equal(t, "task", id)
			assert.Equal(t, "episode.mkv", path)
			return nil, nil
		},
	}

	var magnetDeletes []bool
	var torrentDeletes []web.DeleteTorrentReq
	host := newMediaToolHost(t, Dependencies{
		Magnet: m,
		Web: mediaWebStub{
			recent: func(req web.ListRecentUpdatedTorrentsReq) (web.ListRecentUpdatedTorrentsResp, error) {
				assert.Equal(t, web.ListRecentUpdatedTorrentsReq{StartTime: createdAt, Page: 1, PageSize: 3}, req)
				return web.ListRecentUpdatedTorrentsResp{Total: 1, Torrents: []web.RecentUpdatedTorrent{{
					BangumiName: "番剧", CreatedAt: createdAt, RSSItem: link, StatusDetail: link,
				}}}, nil
			},
			getMagnet: func(id string) (web.MagnetTask, error) {
				assert.Equal(t, "task", id)
				return web.MagnetTask{Task: task, DownloadStatusDetail: link, Progress: 0.5}, nil
			},
			deleteMagnet: func(id string, files bool) error {
				assert.Equal(t, "task", id)
				magnetDeletes = append(magnetDeletes, files)
				return nil
			},
			deleteTorrent: func(req web.DeleteTorrentReq) error {
				torrentDeletes = append(torrentDeletes, req)
				return nil
			},
		},
	})
	read := connectMediaTool(t, host, mcpoauth.LibraryRead)
	result := callMediaTool(t, read, "list_recent_torrents", map[string]any{"startTime": createdAt, "pageSize": 3}, false)
	require.NotContains(t, result, "tracker.example")
	require.Contains(t, result, "番剧")
	result = callMediaTool(t, read, "get_magnet_task", map[string]any{"taskID": "task"}, false)
	require.NotContains(t, result, "tracker.example")
	require.Contains(t, result, "episode.mkv")
	require.Contains(t, result, `"progress":0.5`)
	require.JSONEq(t, `{"files":[]}`, callMediaTool(t, read, "find_similar_task_files",
		map[string]any{"taskID": "task", "similarFilePath": "episode.mkv"}, false))

	write := connectMediaTool(t, host, mcpoauth.LibraryWrite)
	created := callMediaTool(t, write, "create_magnet_task", map[string]any{"magnetLink": link, "type": "tv"}, false)
	require.NotContains(t, created, "tracker.example")
	require.Contains(t, created, `"taskID":"task"`)
	failed := callMediaTool(t, write, "create_magnet_task", map[string]any{"magnetLink": link, "type": "movie"}, true)
	require.NotContains(t, failed, "tracker.example")
	require.Contains(t, failed, "创建磁力任务失败")
	require.NotContains(t, callMediaTool(t, write, "initialize_magnet_task", map[string]any{"taskID": "task"}, false), "tracker.example")
	var payload struct {
		Torrent json.RawMessage `json:"torrent"`
	}
	require.NoError(t, json.Unmarshal([]byte(created), &payload))
	require.JSONEq(t, `{}`, callMediaTool(t, write, "update_magnet_task",
		map[string]any{"taskID": "task", "tmdbID": 42, "torrent": payload.Torrent}, false))

	callMediaTool(t, write, "delete_magnet_task", map[string]any{"taskID": "task"}, false)
	callMediaTool(t, write, "delete_magnet_task", map[string]any{"taskID": "task", "deleteFiles": true}, false)
	require.Equal(t, []bool{false, true}, magnetDeletes)
	callMediaTool(t, write, "delete_torrent", map[string]any{"hash": "abc"}, false)
	callMediaTool(t, write, "delete_torrent", map[string]any{"hash": "abc", "deleteOriginFiles": true}, false)
	require.Equal(t, []web.DeleteTorrentReq{{Hash: "abc"}, {Hash: "abc", DeleteOriginFiles: true}}, torrentDeletes)
}

func TestMediaWashTools(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "wash.db")))
	require.NoError(t, err)
	conn, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	service := washer.New(washer.Dependency{
		Subscriber: subrepo.New(db), TorrentOperator: downloader.NewTorrentOperator(db),
	})
	t.Cleanup(service.Close)
	host := newMediaToolHost(t, Dependencies{Washer: service})
	read := connectMediaTool(t, host, mcpoauth.LibraryRead)
	preview := callMediaTool(t, read, "preview_wash", map[string]any{"mode": "scheduled_group"}, false)
	require.JSONEq(t, `{"mode":"scheduled_group","dryRun":true,"subscriptionTargets":[],"torrentTargets":[],"deletedSubscriptions":0,"deletedTorrents":0,"skippedCount":0,"failures":[]}`, preview)
	callMediaTool(t, read, "preview_wash", map[string]any{"mode": "scheduled_group", "dryRun": false}, true)

	write := connectMediaTool(t, host, mcpoauth.LibraryWrite)
	callMediaTool(t, write, "apply_wash", map[string]any{"mode": "same_group_version"}, true)
	callMediaTool(t, write, "apply_wash", map[string]any{"mode": "scheduled_group", "targetHashes": []string{"abc"}}, true)
	result := callMediaTool(t, write, "apply_wash", map[string]any{
		"mode": "same_group_version", "targetHashes": []string{"abc"},
	}, false)
	require.JSONEq(t, `{"mode":"same_group_version","dryRun":false,"subscriptionTargets":[],"torrentTargets":[],"deletedSubscriptions":0,"deletedTorrents":0,"skippedCount":1,"failures":[]}`, result)
}

func TestMediaSubtitleTools(t *testing.T) {
	const secret = "https://tracker.example/passkey"
	src := filepath.Join(t.TempDir(), "1.ass")
	require.NoError(t, os.WriteFile(src, []byte("subtitle"), 0600))
	mapping := map[string]string{src: "/media/episode.ass"}
	m := mediaMagnetStub{
		preview: func(req magnet.PreviewAddSubtitlesReq) (magnet.PreviewAddSubtitlesResp, error) {
			assert.Equal(t, magnet.PreviewAddSubtitlesReq{
				TaskID: "task", SubtitlePath: "/source", DstPath: "episodes", EpisodeOffset: new(-1), ExtensionLevel: new(0),
			}, req)
			return magnet.PreviewAddSubtitlesResp{SubtileFiles: map[string]magnet.AddSubtitlesResult{
				src:             {SubtitleFile: src, TargetPath: "/media/episode.ass"},
				"/source/2.ass": {SubtitleFile: "/source/2.ass", Error: secret},
			}}, nil
		},
		attach: func(req magnet.AddSubtitlesReq) magnet.AddSubtitlesResp {
			assert.Equal(t, mapping, req.SubtitleFiles)
			if req.PreserveOriginal {
				return magnet.AddSubtitlesResp{SuccessCount: 1}
			}
			return magnet.AddSubtitlesResp{FailedDetails: map[string]string{src: secret}}
		},
	}

	host := newMediaToolHost(t, Dependencies{Magnet: m})
	read := connectMediaTool(t, host, mcpoauth.LibraryRead)
	preview := callMediaTool(t, read, "preview_subtitle_matches", map[string]any{
		"taskID": "task", "subtitlePath": "/source", "dstPath": "episodes", "episodeOffset": -1, "extensionLevel": 0,
	}, false)
	require.Contains(t, preview, "/media/episode.ass")
	require.NotContains(t, preview, secret)

	write := connectMediaTool(t, host, mcpoauth.LibraryWrite)
	args := map[string]any{"taskID": "task", "subtitlePath": "/source", "dstPath": "episodes", "episodeOffset": -1, "extensionLevel": 0, "subtitleFiles": mapping}
	result := callMediaTool(t, write, "attach_subtitles", args, false)
	require.JSONEq(t, `{"successCount":1,"failedDetails":{}}`, result)
	args["preserveOriginal"] = false
	result = callMediaTool(t, write, "attach_subtitles", args, false)
	require.Contains(t, result, "添加字幕失败")
	require.NotContains(t, result, secret)
	args["subtitleFiles"] = map[string]string{src: "/different/dest.ass"}
	callMediaTool(t, write, "attach_subtitles", args, true)
}

func TestMediaAttachSubtitleFiles(t *testing.T) {
	root := t.TempDir()
	src, dst := filepath.Join(root, "source.ass"), filepath.Join(root, "media", "episode.ass")
	subtitle := []byte("subtitle contents")
	require.NoError(t, os.WriteFile(src, subtitle, 0600))

	manager := magnet.New(magnet.Dependency{})
	target := dst
	host := newMediaToolHost(t, Dependencies{Magnet: mediaMagnetStub{
		preview: func(magnet.PreviewAddSubtitlesReq) (magnet.PreviewAddSubtitlesResp, error) {
			return magnet.PreviewAddSubtitlesResp{SubtileFiles: map[string]magnet.AddSubtitlesResult{src: {TargetPath: target}}}, nil
		}, attach: func(req magnet.AddSubtitlesReq) magnet.AddSubtitlesResp {
			return manager.AddSubtitles(t.Context(), req)
		},
	}})
	session := connectMediaTool(t, host, mcpoauth.LibraryWrite)
	mapping := map[string]string{src: dst}
	args := map[string]any{"taskID": "task", "subtitlePath": src, "subtitleFiles": mapping}
	result := callMediaTool(t, session, "attach_subtitles", args, false)
	require.JSONEq(t, `{"successCount":1,"failedDetails":{}}`, result)
	for _, path := range []string{src, dst} {
		contents, err := os.ReadFile(path)
		require.NoError(t, err)
		require.Equal(t, subtitle, contents)
	}

	alias := filepath.Join(root, "alias.ass")
	require.NoError(t, os.Symlink(src, alias))
	target = alias
	args["subtitleFiles"] = map[string]string{src: alias}
	callMediaTool(t, session, "attach_subtitles", args, true)
	contents, err := os.ReadFile(src)
	require.NoError(t, err)
	require.Equal(t, subtitle, contents)

	target = dst
	args["preserveOriginal"] = false
	args["subtitleFiles"] = mapping
	result = callMediaTool(t, session, "attach_subtitles", args, false)
	require.JSONEq(t, `{"successCount":1,"failedDetails":{}}`, result)
	require.NoFileExists(t, src)
	contents, err = os.ReadFile(dst)
	require.NoError(t, err)
	require.Equal(t, subtitle, contents)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMediaUploadSubtitles(t *testing.T) {
	var uploaded map[string]string
	var uploadCalls int
	var syncedFiles []string
	downloadStatus := downloader.TorrentStatusDownloaded
	transferable := []string{"Season 1/Show - 01.mkv", "Season 1/Show - 02.mkv"}

	m := mediaMagnetStub{
		preview: func(req magnet.PreviewAddSubtitlesReq) (magnet.PreviewAddSubtitlesResp, error) {
			out := make(map[string]magnet.AddSubtitlesResult, len(req.SubtitleFileNames))
			for _, name := range req.SubtitleFileNames {
				switch name {
				case "ep01.sc.ass", "dup01.sc.ass":
					out[name] = magnet.AddSubtitlesResult{
						SubtitleFile:  name,
						NewFileName:   "Show - 01.sc.ass",
						TargetPath:    "/downloads/Season 1/Show - 01.sc.ass",
						TargetRelPath: "Season 1/Show - 01.sc.ass",
						MediaFileName: "Show - 01.mkv",
						MediaFilePath: "Season 1/Show - 01.mkv",
						TargetExists:  name == "ep01.sc.ass",
					}
				case "ep02.tc.srt":
					out[name] = magnet.AddSubtitlesResult{
						SubtitleFile:  name,
						NewFileName:   "Show - 02.tc.srt",
						TargetPath:    "/downloads/Season 1/Show - 02.tc.srt",
						TargetRelPath: "Season 1/Show - 02.tc.srt",
						MediaFileName: "Show - 02.mkv",
						MediaFilePath: "Season 1/Show - 02.mkv",
					}
				default:
					out[name] = magnet.AddSubtitlesResult{SubtitleFile: name, Error: "未匹配"}
				}
			}
			return magnet.PreviewAddSubtitlesResp{SubtileFiles: out}, nil
		},
		upload: func(req magnet.UploadSubtitlesReq) (magnet.AddSubtitlesResp, error) {
			uploadCalls++
			uploaded = make(map[string]string, len(req.Subtitles))
			succeeded := make([]string, 0, len(req.Subtitles))
			for _, sub := range req.Subtitles {
				data, err := io.ReadAll(sub.Content)
				if err != nil {
					return magnet.AddSubtitlesResp{}, err
				}
				uploaded[sub.TargetRelPath] = string(data)
				succeeded = append(succeeded, sub.SourceName)
			}
			return magnet.AddSubtitlesResp{
				SuccessCount:     len(succeeded),
				SucceededSources: succeeded,
				FailedDetails:    map[string]string{},
			}, nil
		},
	}
	taskFiles := []magnet.TorrentFile{
		{FileName: "Season 1/Show - 01.mkv", Media: true, Download: true},
		{FileName: "Season 1/Show - 02.mkv", Media: true, Download: true},
	}
	w := mediaWebStub{
		getMagnet: func(id string) (web.MagnetTask, error) {
			return web.MagnetTask{
				DownloadStatus:    downloadStatus,
				TransferableFiles: transferable,
				Task:              magnet.Task{Torrent: magnet.Torrent{Files: taskFiles}},
			}, nil
		},
		transferMagnet: func(id string, req transfer.MagnetTransferReq) (transfer.MagnetTransferResult, error) {
			syncedFiles = req.FileNames
			return transfer.MagnetTransferResult{Succeeded: req.FileNames}, nil
		},
	}

	remoteStatus := http.StatusOK
	remoteBody := "remote-sub-body"
	origClient := subtitleURLClient
	subtitleURLClient = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: remoteStatus,
				Body:       io.NopCloser(strings.NewReader(remoteBody)),
				Header:     make(http.Header),
			}, nil
		}),
	}
	t.Cleanup(func() { subtitleURLClient = origClient })

	host := newMediaToolHost(t, Dependencies{Magnet: m, Web: w})
	read := connectMediaTool(t, host, mcpoauth.LibraryRead)
	write := connectMediaTool(t, host, mcpoauth.LibraryWrite)

	// 1. 预览支持 subtitleFileNames
	preview := callMediaTool(t, read, "preview_subtitle_matches", map[string]any{
		"taskID": "task-1", "subtitleFileNames": []string{"ep01.sc.ass"}, "dstPath": "Season 1",
	}, false)
	require.Contains(t, preview, `"targetRelPath":"Season 1/Show - 01.sc.ass"`)
	require.Contains(t, preview, `"targetExists":true`)

	// 2. 内联 UTF-8 + Base64 上传并一步同步媒体库
	res := callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID":  "task-1",
		"dstPath": "Season 1",
		"subtitles": []map[string]any{
			{"fileName": "ep01.sc.ass", "content": "[Script Info]\nTitle: 01"},
			{"fileName": "ep02.tc.srt", "contentBase64": base64.StdEncoding.EncodeToString([]byte("1\n00:00:01,000 --> 00:00:02,000\nhi"))},
		},
	}, false)
	require.Contains(t, res, `"successCount":2`)
	require.Contains(t, res, `"status":"synced"`)
	require.Equal(t, "[Script Info]\nTitle: 01", uploaded["Season 1/Show - 01.sc.ass"])
	require.Equal(t, "1\n00:00:01,000 --> 00:00:02,000\nhi", uploaded["Season 1/Show - 02.tc.srt"])
	require.Equal(t, []string{"Season 1/Show - 01.mkv", "Season 1/Show - 02.mkv"}, syncedFiles)

	// 3. 公网 HTTPS 直链下载 + 下载中（已选下载）跳过同步，准确提示等待下载完成
	downloadStatus = downloader.TorrentStatusDownloading
	transferable = nil
	syncedFiles = nil
	res = callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID": "task-1",
		"subtitles": []map[string]any{
			{"fileName": "ep01.sc.ass", "url": "https://subs.example.com/ep01.sc.ass"},
		},
	}, false)
	require.Contains(t, res, `"status":"skipped"`)
	require.Contains(t, res, "正在下载中（完成后将随任务自动入库）")
	require.Contains(t, res, "Season 1/Show - 01.mkv")
	require.Equal(t, "remote-sub-body", uploaded["Season 1/Show - 01.sc.ass"])
	require.Empty(t, syncedFiles)

	// 3a. 下载中任务但匹配到未勾选下载的视频，不得承诺自动入库；任务暂停时亦不得称正在下载
	taskFiles[1].Download = false
	res = callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID":    "task-1",
		"subtitles": []map[string]any{{"fileName": "ep02.tc.srt", "content": "sub2"}},
	}, false)
	require.Contains(t, res, `"status":"skipped"`)
	require.Contains(t, res, "未选中下载（不会自动入库）")
	require.NotContains(t, res, "正在下载中")

	downloadStatus = downloader.TorrentStatusDownloadPaused
	res = callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID":    "task-1",
		"subtitles": []map[string]any{{"fileName": "ep01.sc.ass", "content": "sub1"}},
	}, false)
	require.Contains(t, res, `"status":"skipped"`)
	require.Contains(t, res, "任务暂不可入库")
	require.NotContains(t, res, "正在下载中")

	// 3b. 任务已完成但混合批次含未选下载视频：同步可转移项并在 skipped 中披露差集
	downloadStatus = downloader.TorrentStatusDownloaded
	transferable = []string{"Season 1/Show - 01.mkv"}
	syncedFiles = nil
	res = callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID": "task-1",
		"subtitles": []map[string]any{
			{"fileName": "ep01.sc.ass", "content": "sub1"},
			{"fileName": "ep02.tc.srt", "content": "sub2"},
		},
	}, false)
	require.Contains(t, res, `"status":"synced"`)
	require.Equal(t, []string{"Season 1/Show - 01.mkv"}, syncedFiles)
	require.Contains(t, res, `"skipped":["Season 1/Show - 02.mkv"]`)
	require.Contains(t, res, "未选中下载（不会自动入库）")
	taskFiles[1].Download = true

	// 3c. 直链返回 204 / 206 / 空 200 均拒绝写入
	callsBeforeEmpty := uploadCalls
	for _, tc := range []struct {
		status int
		body   string
	}{
		{http.StatusNoContent, ""},
		{http.StatusPartialContent, "partial"},
		{http.StatusOK, ""},
	} {
		remoteStatus, remoteBody = tc.status, tc.body
		callMediaTool(t, write, "upload_subtitles", map[string]any{
			"taskID":    "task-1",
			"subtitles": []map[string]any{{"fileName": "ep01.sc.ass", "url": "https://subs.example.com/ep01.sc.ass"}},
		}, true)
	}
	require.Equal(t, callsBeforeEmpty, uploadCalls)
	remoteStatus, remoteBody = http.StatusOK, "remote-sub-body"

	// 4. 目标冲突拦截（确认零写入）& SSRF / 非 HTTPS 拦截
	callsBeforeConflict := uploadCalls
	callMediaTool(t, write, "upload_subtitles", map[string]any{
		"taskID": "task-1",
		"subtitles": []map[string]any{
			{"fileName": "ep01.sc.ass", "content": "a"},
			{"fileName": "dup01.sc.ass", "content": "b"},
		},
	}, true)
	require.Equal(t, callsBeforeConflict, uploadCalls)
	for _, badURL := range []string{
		"http://subs.example.com/ep01.ass",
		"https://127.0.0.1/ep01.ass",
		"https://192.168.1.10/ep01.ass",
		"https://169.254.169.254/latest/meta-data",
		"https://localhost/ep01.ass",
	} {
		callMediaTool(t, write, "upload_subtitles", map[string]any{
			"taskID":    "task-1",
			"subtitles": []map[string]any{{"fileName": "ep01.sc.ass", "url": badURL}},
		}, true)
	}

	// 5. 生产 newSafeSubtitleHTTPClient 实际拨号拦截与重定向策略测试
	safeClient := newSafeSubtitleHTTPClient()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	transport := safeClient.Transport.(*http.Transport)
	_, err = transport.DialContext(t.Context(), "tcp", ln.Addr().String())
	require.ErrorContains(t, err, "不允许访问非公网 IP")

	reqOK, _ := http.NewRequest(http.MethodGet, "https://subs.example.com/hop", nil)
	reqHTTP, _ := http.NewRequest(http.MethodGet, "http://subs.example.com/hop", nil)
	reqPriv, _ := http.NewRequest(http.MethodGet, "https://127.0.0.1/hop", nil)
	require.NoError(t, safeClient.CheckRedirect(reqOK, make([]*http.Request, 1)))
	require.Error(t, safeClient.CheckRedirect(reqOK, make([]*http.Request, 5)))
	require.Error(t, safeClient.CheckRedirect(reqHTTP, make([]*http.Request, 1)))
	require.Error(t, safeClient.CheckRedirect(reqPriv, make([]*http.Request, 1)))

	// 6. 公网 IP 判断边界测试
	require.True(t, isPublicSubtitleAddr(netip.MustParseAddr("1.1.1.1")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("127.0.0.1")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("10.0.0.1")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("100.64.0.1")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("169.254.169.254")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("::1")))
	require.False(t, isPublicSubtitleAddr(netip.MustParseAddr("fc00::1")))
}
