package qbittorrent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/autobrr/go-qbittorrent"
	"github.com/stretchr/testify/require"

	"github.com/MangataL/BangumiBuddy/internal/downloader"
)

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
	statuses := client.convertTorrentsToDownloadStatuses(context.Background(), []qbittorrent.Torrent{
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
