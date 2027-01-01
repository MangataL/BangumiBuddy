package qbittorrent

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/autobrr/go-qbittorrent"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
)

func TestAdoptCompletedTorrentInventory(t *testing.T) {
	const selected = `[{"name":"episode.mkv","priority":1,"progress":1},{"name":"episode.srt","priority":6,"progress":1},{"name":"skipped.mkv","priority":0,"progress":0}]`
	for _, tc := range []struct {
		name         string
		state        string
		previous     downloader.TorrentStatus
		saved        []string
		files        string
		wantStatus   downloader.TorrentStatus
		wantFiles    []string
		wantRequests int32
		wantErr      bool
	}{
		{name: "new", files: selected, wantStatus: downloader.TorrentStatusDownloaded, wantFiles: []string{"episode.mkv", "episode.srt"}, wantRequests: 1},
		{name: "empty saved inventory", previous: downloader.TorrentStatusDownloading, files: selected, wantStatus: downloader.TorrentStatusDownloaded, wantFiles: []string{"episode.mkv", "episode.srt"}, wantRequests: 1},
		{name: "saved inventory", previous: downloader.TorrentStatusDownloading, saved: []string{"saved.mkv"}, wantStatus: downloader.TorrentStatusDownloaded, wantFiles: []string{"saved.mkv"}},
		{name: "transferred", previous: downloader.TorrentStatusTransferred, saved: []string{"saved.mkv"}, wantStatus: downloader.TorrentStatusTransferred, wantFiles: []string{"saved.mkv"}},
		{name: "downloading", state: "downloading", wantStatus: downloader.TorrentStatusDownloading},
		{name: "finishes during move", state: "finishing", wantStatus: downloader.TorrentStatusDownloading},
		{name: "empty response", files: "[]", wantRequests: 1, wantErr: true},
		{name: "request error", wantRequests: 1, wantErr: true},
		{name: "existing row on request error", previous: downloader.TorrentStatusDownloading, wantStatus: downloader.TorrentStatusDownloading, wantRequests: 1, wantErr: true},
		{name: "all skipped", files: `[{"name":"skipped.mkv","priority":0,"progress":1}]`, wantRequests: 1, wantErr: true},
		{name: "selected file still downloading", files: `[{"name":"episode.mkv","priority":1,"progress":1},{"name":"other.mkv","priority":1,"progress":0.5}]`, wantRequests: 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "tasks.db")))
			require.NoError(t, err)
			sqlDB, err := db.DB()
			require.NoError(t, err)
			t.Cleanup(func() { _ = sqlDB.Close() })
			op := downloader.NewTorrentOperator(db)
			if tc.previous != "" {
				require.NoError(t, op.Save(ctx, downloader.Torrent{Hash: "h", Status: tc.previous, FileNames: tc.saved}))
			}
			var fileRequests, moves atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/torrents/tags":
					fmt.Fprint(w, `["BangumiBuddy"]`)
				case "/api/v2/torrents/setLocation":
					moves.Add(1)
					w.WriteHeader(http.StatusOK)
				case "/api/v2/torrents/addTags":
					w.WriteHeader(http.StatusOK)
				case "/api/v2/torrents/info":
					if tc.state == "downloading" || (tc.state == "finishing" && moves.Load() == 0) {
						fmt.Fprint(w, `[{"hash":"h","state":"downloading","amount_left":12}]`)
					} else {
						fmt.Fprint(w, `[{"hash":"h","state":"uploading","amount_left":0}]`)
					}
				case "/api/v2/torrents/files":
					fileRequests.Add(1)
					if tc.files == "" {
						http.Error(w, "files unavailable", http.StatusServiceUnavailable)
					} else {
						fmt.Fprint(w, tc.files)
					}
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			manager := downloader.NewManager(downloader.Dependency{Downloader: NewQBittorrent(Config{Host: server.URL}), TorrentOperator: op})
			err = manager.Download(ctx, downloader.DownloadReq{Hash: "h", TaskID: "adopt"})
			if tc.wantErr {
				require.Error(t, err)
				require.Zero(t, moves.Load())
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantRequests, fileRequests.Load())
			row, err := op.Get(ctx, "h")
			if tc.wantStatus == "" {
				require.ErrorIs(t, err, downloader.ErrTorrentNotFound)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.wantStatus, row.Status)
				require.Equal(t, tc.wantFiles, row.FileNames)
				if tc.wantErr {
					require.Empty(t, row.TaskID)
				} else {
					require.Equal(t, "adopt", row.TaskID)
				}
			}
		})
	}
}

func TestInitLogsInOnlyOnce(t *testing.T) {
	var loginCount atomic.Int32

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			if loginCount.Add(1) == 1 {
				http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-session"})
			}
			w.WriteHeader(http.StatusNoContent)
		case "/api/v2/torrents/tags":
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`["BangumiBuddy"]`))
			require.NoError(t, err)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client := NewQBittorrent(Config{
		Host:     server.URL,
		Username: "user",
		Password: "password",
	})

	require.NoError(t, client.init())
	require.NoError(t, client.init())
	require.Equal(t, int32(1), loginCount.Load())
}

func TestConvertTorrentsToDownloadStatusesPopulatesSavePath(t *testing.T) {
	client := NewQBittorrent(Config{Host: "http://localhost"})
	statuses, err := client.convertTorrentsToDownloadStatuses(context.Background(), []qbittorrent.Torrent{
		{
			Hash:       "abc123",
			Name:       "Show - 01.mkv",
			SavePath:   "/downloads/moved/Show",
			State:      qbittorrent.TorrentStateDownloading,
			AmountLeft: 100,
		},
		{
			Hash:     "paused1",
			Name:     "Show - 02.mkv",
			SavePath: "/downloads",
			State:    qbittorrent.TorrentStateStoppedDl,
		},
		{
			Hash:         "done1",
			Name:         "Show - 03.mkv",
			SavePath:     "/downloads",
			State:        qbittorrent.TorrentStateUploading,
			AmountLeft:   0,
			AddedOn:      10,
			CompletionOn: 25,
		},
	})
	require.NoError(t, err)
	require.Len(t, statuses, 3)
	require.Equal(t, "/downloads/moved/Show", statuses[0].SavePath)
	require.Equal(t, downloader.TorrentStatusDownloading, statuses[0].Status)
	require.Equal(t, downloader.TorrentStatusDownloadPaused, statuses[1].Status)
	require.Equal(t, downloader.TorrentStatusDownloaded, statuses[2].Status)
}

func TestGetDownloadStatusesPopulatesPathsFromAPIJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "test-session"})
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("Ok."))
		case "/api/v2/torrents/tags":
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`["BangumiBuddy"]`))
			require.NoError(t, err)
		case "/api/v2/torrents/info":
			w.Header().Set("Content-Type", "application/json")
			_, err := w.Write([]byte(`[{
				"hash": "pack123",
				"name": "Pack",
				"save_path": "/final",
				"state": "downloading",
				"amount_left": 1024,
				"progress": 0.5
			}]`))
			require.NoError(t, err)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)

	client := NewQBittorrent(Config{
		Host:     server.URL,
		Username: "user",
		Password: "password",
	})

	statuses, err := client.GetDownloadStatuses(context.Background(), []string{"pack123"})
	require.NoError(t, err)
	require.Len(t, statuses, 1)
	require.Equal(t, "/final", statuses[0].SavePath)
}

func TestSupplementTorrent(t *testing.T) {
	for _, tc := range []struct {
		name, files         string
		size                int64
		fail, change, ready bool
	}{
		{name: "only enable missing file", files: `[{"index":1,"name":"01.mkv","size":100,"priority":7,"progress":1},{"index":5,"name":"01.ass","size":100,"priority":0},{"index":6,"name":"02.mkv","size":500,"priority":0}]`, size: 200, change: true},
		{name: "completed in qB", files: `[{"name":"01.mkv","size":4294967296,"priority":1,"progress":1},{"name":"01.ass","size":100,"priority":1,"progress":1},{"name":"skip","size":20,"priority":0}]`, size: 4294967396, ready: true},
		{name: "completed but skipped", files: `[{"index":5,"name":"01.ass","size":20,"priority":0,"progress":1},{"name":"extra.mkv","size":300,"priority":1,"progress":0.3}]`, size: 320, ready: true, change: true},
		{name: "missing torrent", files: "[]", fail: true},
		{name: "renamed file", files: `[{"name":"02.ass"}]`, fail: true},
		{name: "offline", fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var changed, resumed atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v2/torrents/tags":
					fmt.Fprint(w, `["BangumiBuddy"]`)
				case "/api/v2/torrents/files":
					if tc.files == "" {
						http.Error(w, "offline", 503)
						return
					}
					fmt.Fprint(w, tc.files)
				case "/api/v2/torrents/filePrio":
					if r.FormValue("id") != "5" || r.FormValue("priority") != "1" {
						t.Errorf("unexpected selection: %v", r.Form)
					}
					changed.Add(1)
				case "/api/v2/torrents/resume", "/api/v2/torrents/start":
					resumed.Add(1)
				case "/api/v2/app/webapiVersion":
					fmt.Fprint(w, "2.11.0")
				case "/api/v2/app/version":
					fmt.Fprint(w, "v5.0.5")
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			result, err := NewQBittorrent(Config{Host: server.URL}).SupplementTorrent(t.Context(), "hash", []string{"01.ass"})
			require.Equal(t, tc.fail, err != nil, "%v", err)
			require.Equal(t, tc.ready, result.Ready)
			require.Equal(t, tc.size, result.SelectedSize)
			require.Equal(t, tc.change, changed.Load() == 1)
			require.Equal(t, tc.change && !tc.ready, resumed.Load() == 1)
		})
	}
}

func TestDownloadStatusesBoundsQueryLengthAndKeepsAllResults(t *testing.T) {
	var hashes []string
	for i := 0; i < 350; i++ {
		hashes = append(hashes, fmt.Sprintf("%040x", i))
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/torrents/tags":
			fmt.Fprint(w, `["BangumiBuddy"]`)
		case "/api/v2/torrents/info":
			if len(r.RequestURI) > 8192 {
				http.Error(w, "query too long", http.StatusRequestURITooLong)
				return
			}
			var rows []map[string]string
			for _, hash := range strings.Split(r.URL.Query().Get("hashes"), "|") {
				rows = append(rows, map[string]string{"hash": hash})
			}
			_ = json.NewEncoder(w).Encode(rows)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client := NewQBittorrent(Config{Host: server.URL})
	statuses, err := client.GetDownloadStatuses(t.Context(), hashes)
	require.NoError(t, err)
	var got []string
	for _, s := range statuses {
		got = append(got, s.Hash)
	}
	require.ElementsMatch(t, hashes, got)
}

func TestDownloadErrorsReadDetailsInOrder(t *testing.T) {
	var torrents []qbittorrent.Torrent
	for i := range 12 {
		torrents = append(torrents, qbittorrent.Torrent{Hash: fmt.Sprint(i), State: qbittorrent.TorrentStateError})
	}
	torrents[1].State = qbittorrent.TorrentStateMissingFiles
	torrents[4].State = qbittorrent.TorrentStateStoppedDl
	var active, peak, calls atomic.Int32
	overlap := make(chan struct{})
	var once sync.Once
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/torrents/tags":
			fmt.Fprint(w, `["BangumiBuddy"]`)
			return
		case "/api/v2/torrents/info":
			_ = json.NewEncoder(w).Encode(torrents)
			return
		case "/api/v2/torrents/properties":
		default:
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for old := peak.Load(); n > old && !peak.CompareAndSwap(old, n); old = peak.Load() {
		}
		if n >= 2 {
			once.Do(func() { close(overlap) })
		}
		select {
		case <-overlap:
		case <-time.After(2 * time.Second):
			once.Do(func() { close(overlap) })
		}
		hash := r.URL.Query().Get("hash")
		if hash == "3" { // 单条属性缺失仍然返回下载状态。
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"comment": "error " + hash})
	}))
	t.Cleanup(server.Close)
	client := NewQBittorrent(Config{Host: server.URL})
	got, err := client.GetDownloadStatuses(t.Context(), nil)
	require.NoError(t, err)
	require.Len(t, got, len(torrents))
	require.EqualValues(t, 11, calls.Load())
	require.Greater(t, peak.Load(), int32(1))
	require.LessOrEqual(t, peak.Load(), int32(4))
	for i, status := range got {
		require.Equal(t, torrents[i].Hash, status.Hash)
		if i == 4 {
			require.Equal(t, downloader.TorrentStatusDownloadPaused, status.Status)
			continue
		}
		require.Equal(t, downloader.TorrentStatusDownloadError, status.Status)
		if i == 3 {
			require.Empty(t, status.Error)
			continue
		}
		require.Equal(t, "error "+status.Hash, status.Error)
	}
}

func TestFileManifestForMixedCaseLocalHash(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/torrents/tags":
			fmt.Fprint(w, `["BangumiBuddy"]`)
		case "/api/v2/torrents/files":
			if r.URL.Query().Get("hash") != "abc" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, `[{"name":"episode.mkv","priority":1,"progress":1}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	client := NewQBittorrent(Config{Host: server.URL})
	files, err := client.GetCompletedTorrentFileNames(t.Context(), "ABc")
	require.NoError(t, err)
	require.Equal(t, []string{"episode.mkv"}, files)
}
