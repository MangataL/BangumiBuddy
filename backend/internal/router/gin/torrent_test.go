package gin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MangataL/BangumiBuddy/internal/transfer"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type transferProbe struct {
	transfer.Interface
	hash string
}

func (p *transferProbe) Transfer(ctx context.Context, hash string) error {
	p.hash = hash
	return ctx.Err()
}

func TestTransferSurvivesRequestCancellation(t *testing.T) {
	probe := &transferProbe{}
	r := New(Dependency{Web: web.New(web.Dependency{Transfer: probe})})
	engine := gin.New()
	engine.POST("/torrents/:hash/transfer", r.Transfer)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/torrents/test-hash/transfer", nil)
	out := httptest.NewRecorder()
	engine.ServeHTTP(out, req)
	require.Equal(t, "test-hash", probe.hash)
	require.Equal(t, http.StatusOK, out.Code, out.Body.String())
}
