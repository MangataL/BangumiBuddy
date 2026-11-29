package washer

import "context"

type Interface interface {
	AfterTorrentTransfer(ctx context.Context, torrentHash string, auto bool)
	RunManual(ctx context.Context, req RunReq) (RunResp, error)
	Reload(config interface{}) error
	Close()
}
