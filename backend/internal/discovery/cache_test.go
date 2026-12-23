package discovery

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCacheCancelsOnlyWhenLastReaderLeaves(t *testing.T) {
	cache := NewCache[int](2, time.Minute)
	started := make(chan struct{})
	ready := make(chan struct{})
	var calls atomic.Int32
	load := func(ctx context.Context) (int, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-ready:
			return 42, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	first, cancel := context.WithCancel(t.Context())
	defer cancel()
	left := make(chan error, 1)
	go func() {
		_, err := cache.Load(first, "anime", false, load)
		left <- err
	}()
	<-started
	other := make(chan int, 1)
	go func() {
		value, _ := cache.Load(t.Context(), "anime", false, load)
		other <- value
	}()
	require.Eventually(t, func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return cache.pending["anime"].readers == 2
	}, time.Second, time.Millisecond)
	cancel()
	require.ErrorIs(t, <-left, context.Canceled)
	close(ready)
	require.Equal(t, 42, <-other)
	require.Equal(t, int32(1), calls.Load())

	last, cancelLast := context.WithCancel(t.Context())
	defer cancelLast()
	shared := make(chan context.Context, 1)
	go func() {
		_, err := cache.Load(last, "other", false, func(ctx context.Context) (int, error) {
			shared <- ctx
			<-ctx.Done()
			return 0, ctx.Err()
		})
		left <- err
	}()
	work := <-shared
	cancelLast()
	require.ErrorIs(t, <-left, context.Canceled)
	select {
	case <-work.Done():
	case <-time.After(time.Second):
		t.Fatal("abandoned upstream fetch still running")
	}
}

func TestCacheFailedRefreshKeepsPreviousValueAndPurgeIsolatesFlights(t *testing.T) {
	cache := NewCache[int](1, time.Minute)
	value, err := cache.Load(t.Context(), "key", false, func(context.Context) (int, error) { return 1, nil })
	require.NoError(t, err)
	require.Equal(t, 1, value)
	_, err = cache.Load(t.Context(), "key", true, func(context.Context) (int, error) { return 0, errors.New("unavailable") })
	require.Error(t, err)
	value, ok := cache.Get("key")
	require.True(t, ok)
	require.Equal(t, 1, value)
	gate, started, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = cache.Load(t.Context(), "key", true, func(context.Context) (int, error) {
			close(started)
			<-gate
			return 2, nil
		})
	}()
	<-started
	cache.Purge()
	close(gate)
	<-done
	_, ok = cache.Get("key")
	require.False(t, ok)
}
