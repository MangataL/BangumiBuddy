package mcp

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/MangataL/BangumiBuddy/internal/subscriber"
	"github.com/MangataL/BangumiBuddy/pkg/log"
)

type listInput struct {
	Name   string `json:"name,omitempty" jsonschema:"按番剧名称模糊搜索"`
	Active *bool  `json:"active,omitempty" jsonschema:"true 只看启用的订阅，false 只看已停止的订阅，省略则查看全部"`
}

type listOutput struct {
	Subscriptions []subscription `json:"subscriptions"`
}

type subscription struct {
	ID           string `json:"subscriptionID"`
	Name         string `json:"name"`
	Season       int    `json:"season"`
	Active       bool   `json:"active"`
	ReleaseGroup string `json:"releaseGroup"`
	Priority     int    `json:"priority"`
}

func registerSubscriptions(server *mcp.Server, subscriptions subscriber.Interface) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_subscriptions",
		Description: "列出 BangumiBuddy 的番剧订阅，可按番名和启用状态筛选。",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input listInput) (*mcp.CallToolResult, listOutput, error) {
		items, err := subscriptions.List(ctx, subscriber.ListBangumiReq{FuzzName: input.Name, Active: input.Active, SummaryOnly: true})
		if err != nil {
			log.Errorf(ctx, "MCP 读取订阅失败: %v", err)
			return nil, listOutput{}, errors.New("读取订阅失败")
		}
		out := listOutput{Subscriptions: make([]subscription, 0, len(items))}
		for _, item := range items {
			out.Subscriptions = append(out.Subscriptions, subscription{
				ID: item.SubscriptionID, Name: item.Name, Season: item.Season, Active: item.Active,
				ReleaseGroup: item.ReleaseGroup, Priority: item.Priority,
			})
		}
		return nil, out, nil
	})
}
