package events

import (
	"context"

	"github.com/MangataL/BangumiBuddy/pkg/log"
)

// Topic 在启动时注册处理函数。发布时按注册顺序同步执行，多个发布者可以并发发布。
type Topic[T interface{ EventKey() string }] struct {
	handlers []func(context.Context, T) error
}

func (t *Topic[T]) Subscribe(handler func(context.Context, T) error) {
	t.handlers = append(t.handlers, handler)
}

func (t *Topic[T]) Publish(ctx context.Context, event T) {
	for _, handle := range t.handlers {
		if err := handle(ctx, event); err != nil {
			log.Warnf(ctx, "处理事件 %T (%s) 失败: %v", event, event.EventKey(), err)
		}
	}
}

type Bus struct {
	SubscriptionFileProcessed      Topic[SubscriptionFileProcessed]
	SubscriptionTorrentTransferred Topic[SubscriptionTorrentTransferred]
	MagnetTaskTransferProcessed    Topic[MagnetTaskTransferProcessed]
	RSSDownloadSubmissionFinished  Topic[RSSDownloadSubmissionFinished]
	TorrentDownloadStatusChanged   Topic[TorrentDownloadStatusChanged]
	WashRunFinished                Topic[WashRunFinished]
}
