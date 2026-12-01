package types

// TorrentStatus 种子状态
type TorrentStatus string

const (
	// TorrentStatusDownloading 下载中
	TorrentStatusDownloading TorrentStatus = "downloading"
	// TorrentStatusDownloadPaused 下载暂停
	TorrentStatusDownloadPaused TorrentStatus = "downloadPaused"
	// TorrentStatusDownloadError 下载错误
	TorrentStatusDownloadError TorrentStatus = "downloadError"
	// TorrentStatusDownloaded 已下载
	TorrentStatusDownloaded TorrentStatus = "downloaded"
	// TorrentStatusTransferred 已转移
	TorrentStatusTransferred TorrentStatus = "transferred"
	// TorrentStatusTransferredError 转移错误
	TorrentStatusTransferredError TorrentStatus = "transferredError"
)

// IsDownloading 是否正在下载
func (t TorrentStatus) IsDownloading() bool {
	return t == TorrentStatusDownloading ||
		t == TorrentStatusDownloadPaused ||
		t == TorrentStatusDownloadError
}
