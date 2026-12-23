package discovery

import "context"

//go:generate mockgen -destination interface_mock.go -source $GOFILE -package $GOPACKAGE

// Catalog is the interactive discovery surface. Listing and previewing an
// anime never requires fetching each group's releases.
type Catalog interface {
	ListBangumis(ctx context.Context, req ListBangumiReq) ([]BangumiCandidate, error)
	Search(ctx context.Context, req SearchReq) (SearchResp, error)
	GetBangumiPreview(ctx context.Context, id string) (BangumiDetail, error)
	GetGroupResources(ctx context.Context, id, groupID string, take int) (GroupResources, error)
	BuildRSSLink(bangumiID, groupID string) (string, error)
}

// Interface retains the full Mikan detail and batch APIs used by MCP.
type Interface interface {
	Catalog
	BatchReleaseGroups(ctx context.Context, req BatchReleaseGroupsReq) (BatchReleaseGroupsResp, error)
	GetBangumiDetail(ctx context.Context, id string) (BangumiDetail, error)
	BuildCandidateRSS(req CandidateRSSReq) (string, error)
}
