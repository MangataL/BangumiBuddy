package utils

import (
	"context"

	"golang.org/x/sync/errgroup"
)

// ReadBatch 每批最多并行执行四次独立读取。调用方按下标写回结果，
// 自行处理单条失败。取消后停止派发，等待已开始的读取结束。
func ReadBatch(ctx context.Context, count int, read func(int)) error {
	if count == 0 {
		return ctx.Err()
	}
	var jobs errgroup.Group
	jobs.SetLimit(4)
	for i := range count {
		if ctx.Err() != nil {
			break
		}
		jobs.Go(func() error {
			if ctx.Err() == nil {
				read(i)
			}
			return ctx.Err()
		})
	}
	if err := jobs.Wait(); err != nil {
		return err
	}
	return ctx.Err()
}
