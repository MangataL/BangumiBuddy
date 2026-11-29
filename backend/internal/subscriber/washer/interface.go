package washer

import "context"

type Interface interface {
	RunManual(ctx context.Context, req RunReq) (RunResp, error)
	Reload(config interface{}) error
	Close()
}
