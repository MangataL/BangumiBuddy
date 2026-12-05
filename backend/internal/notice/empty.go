package notice

import (
	"context"
	"errors"
)

var _ Notifier = (*Empty)(nil)

type Empty struct{}

var ErrNofierNotSet = errors.New("消息通知渠道未设置，如已设置请检查通知配置是否正确")

// NoticeDownloaded implements Notifier.
func (e *Empty) NoticeDownloaded(ctx context.Context, req NoticeDownloadedReq) error {
	return ErrNofierNotSet
}

// NoticeSubscriptionUpdated implements Notifier.
func (e *Empty) NoticeSubscriptionUpdated(ctx context.Context, req NoticeSubscriptionUpdatedReq) error {
	return ErrNofierNotSet
}

// NoticeSubscriptionTransferred implements Notifier.
func (e *Empty) NoticeSubscriptionTransferred(ctx context.Context, req NoticeSubscriptionTransferredReq) error {
	return ErrNofierNotSet
}

// NoticeTaskTransferred implements Notifier.
func (e *Empty) NoticeTaskTransferred(ctx context.Context, req NoticeTaskTransferredReq) error {
	return ErrNofierNotSet
}

func (e *Empty) NoticeWashed(ctx context.Context, req NoticeWashedReq) error {
	return ErrNofierNotSet
}

func (n *Empty) NoticeVersionUpdated(ctx context.Context, req VersionUpdate) error {
	return ErrNofierNotSet
}
