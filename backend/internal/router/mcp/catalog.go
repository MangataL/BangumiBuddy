package mcp

import (
	"context"
	"errors"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MangataL/BangumiBuddy/internal/discovery"
	"github.com/MangataL/BangumiBuddy/internal/downloader"
	"github.com/MangataL/BangumiBuddy/internal/magnet"
	"github.com/MangataL/BangumiBuddy/internal/mcpoauth"
	"github.com/MangataL/BangumiBuddy/internal/meta"
	"github.com/MangataL/BangumiBuddy/internal/repository/viper"
	"github.com/MangataL/BangumiBuddy/internal/scrape"
	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/internal/subscriber/washer"
	"github.com/MangataL/BangumiBuddy/internal/web"
	"github.com/MangataL/BangumiBuddy/pkg/subtitle"
)

type torrentGetter interface {
	Get(ctx context.Context, hash string) (downloader.Torrent, error)
}

type Dependencies struct {
	ConfigRepo       *viper.Repo
	Subscriber       subscriber.Interface
	Discovery        discovery.Interface
	Web              web.Interface
	Magnet           magnet.Interface
	Torrents         torrentGetter
	Parser           meta.Parser
	SubtitleOperator subtitle.Subsetter
	Scraper          scrape.Interface
	Washer           *washer.Service
}

type catalog struct {
	server *mcp.Server
	scopes map[string]string
}

type effect int

const (
	readOnly effect = iota
	write
	destructive
)

type empty struct{}

// toolError contains an adapter's user-facing message. SDK decoding and schema
// errors can contain complete input values, including connection credentials.
type toolError struct{ error }

func (c *catalog) requireScope(name, scope string) {
	if !slices.Contains(mcpoauth.SupportedScopes(), scope) {
		panic("unknown MCP scope: " + scope)
	}
	if _, exists := c.scopes[name]; exists {
		panic("duplicate MCP tool: " + name)
	}
	c.scopes[name] = scope
}

func addTool[In, Out any](c *catalog, scope, name, description string, mode effect, handler func(context.Context, In) (Out, error)) {
	c.requireScope(name, scope)
	mcp.AddTool(c.server, &mcp.Tool{
		Name: name, Description: description,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: mode == readOnly, DestructiveHint: new(mode == destructive)},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		out, err := handler(ctx, in)
		if err != nil {
			return nil, out, toolError{err}
		}
		return nil, out, nil
	})
}

func (c *catalog) authorize(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		allowed := func(name string) bool {
			scope, registered := c.scopes[name]
			extra := req.GetExtra()
			if !registered || extra == nil || extra.TokenInfo == nil {
				return false
			}
			return slices.Contains(extra.TokenInfo.Scopes, scope)
		}
		switch method {
		case "tools/call":
			params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok || params == nil || !allowed(params.Name) {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "工具不存在或未获授权"}
			}
			result, err := next(ctx, method, req)
			if err != nil {
				return nil, &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "工具响应生成失败"}
			}
			call := result.(*mcp.CallToolResult)
			if call.IsError {
				var public toolError
				if !errors.As(call.GetError(), &public) {
					clean := &mcp.CallToolResult{}
					clean.SetError(errors.New("工具参数无效，请检查必填字段和类型"))
					return clean, nil
				}
			}
			return call, nil
		case "tools/list":
			result, err := next(ctx, method, req)
			if err != nil {
				return nil, err
			}
			list := result.(*mcp.ListToolsResult)
			list.Tools = slices.DeleteFunc(slices.Clone(list.Tools), func(t *mcp.Tool) bool { return !allowed(t.Name) })
			return list, nil
		}
		return next(ctx, method, req)
	}
}
