package events

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublishContinuesAfterHandlerFailure(t *testing.T) {
	var topic Topic[SubscriptionTorrentTransferred]
	var calls []string
	topic.Subscribe(func(_ context.Context, e SubscriptionTorrentTransferred) error {
		calls = append(calls, "first:"+e.Hash)
		return errors.New("unavailable")
	})
	topic.Subscribe(func(_ context.Context, e SubscriptionTorrentTransferred) error {
		calls = append(calls, "second:"+e.Hash)
		return nil
	})
	topic.Publish(t.Context(), SubscriptionTorrentTransferred{Hash: "hash"})
	require.Equal(t, []string{"first:hash", "second:hash"}, calls)
}
