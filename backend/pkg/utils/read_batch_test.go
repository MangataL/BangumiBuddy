package utils

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadBatchStopsWhenCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls, completed atomic.Int32
	err := ReadBatch(ctx, 100, func(i int) {
		calls.Add(1)
		cancel()
		completed.Add(1)
	})
	require.ErrorIs(t, err, context.Canceled)
	require.Positive(t, calls.Load())
	require.LessOrEqual(t, calls.Load(), int32(4))
	require.Equal(t, calls.Load(), completed.Load())
	require.ErrorIs(t, ReadBatch(ctx, 100, func(int) { t.Error("取消后的批次不应再执行读取") }), context.Canceled)
}

func TestReadBatchReturnsEveryResult(t *testing.T) {
	results := make([]int, 109)
	require.NoError(t, ReadBatch(t.Context(), len(results), func(i int) { results[i] = i + 1 }))
	for i, n := range results {
		require.Equal(t, i+1, n)
	}
}
