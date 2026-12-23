package network

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/MangataL/BangumiBuddy/pkg/errs"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

const (
	pageTimeout  = 75 * time.Second
	maxPageBytes = 16 << 20
)

var defaultClient = &http.Client{Timeout: pageTimeout}

// ReadPage keeps the body inside the error and timeout boundary. A parser
// can finish early when it has read the complete section it needs.
func ReadPage[T any](ctx context.Context, provider HTTPClientProvider, site, base, path string, query url.Values, parse func(io.Reader) (T, error)) (T, error) {
	var zero T
	target, err := url.Parse(base)
	if err != nil {
		return zero, errs.NewBadRequest("发现源地址无效")
	}
	target.Path, target.RawQuery = path, query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return zero, errs.NewBadRequest("发现源地址无效")
	}
	client := defaultClient
	if provider != nil {
		client = provider.HTTPClient(pageTimeout)
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusTooManyRequests {
			log.Warnf(ctx, "%s %s returned 429", site, path)
			return zero, &errs.Error{HTTPCode: http.StatusTooManyRequests, Message: site + "请求过于频繁，请稍后重试"}
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			err = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else {
			reader := &io.LimitedReader{R: resp.Body, N: maxPageBytes + 1}
			var value T
			value, err = parse(reader)
			if reader.N == 0 {
				err = errors.New("response too large")
			}
			if err == nil {
				return value, nil
			}
		}
	}
	if ctx.Err() != nil {
		return zero, ctx.Err()
	}
	// A url.Error may contain the search query. Log only the path and cause.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = urlErr.Err
	}
	log.Warnf(ctx, "%s %s failed after %s: %v", site, path, time.Since(start), err)
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout() {
		return zero, &errs.Error{HTTPCode: http.StatusGatewayTimeout, Message: site + "响应超时，请重试或切换来源"}
	}
	return zero, &errs.Error{HTTPCode: http.StatusBadGateway, Message: site + "暂时不可用，请重试或切换来源"}
}
