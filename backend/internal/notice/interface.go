package notice

import "context"

type VersionUpdate struct {
	Title string
	Body  string
}

type Notifier interface {
	NoticeVersionUpdated(context.Context, VersionUpdate) error
	NoticeSubscriptionUpdated(ctx context.Context, req NoticeSubscriptionUpdatedReq) error
	NoticeDownloaded(ctx context.Context, req NoticeDownloadedReq) error
	NoticeSubscriptionTransferred(ctx context.Context, req NoticeSubscriptionTransferredReq) error
	NoticeTaskTransferred(ctx context.Context, req NoticeTaskTransferredReq) error
	NoticeWashed(ctx context.Context, req NoticeWashedReq) error
}
