package discovery

// Search pages share a single upstream snapshot, including the total count.
func (resp SearchResp) Paginated(req SearchReq) SearchResp {
	page, size := max(req.Page, 1), min(req.PageSize, 100)
	if size < 1 {
		size = 20
	}
	resp.BangumiTotal = len(resp.Bangumis)
	resp.ResourceTotal = len(resp.Resources)
	resp.ResourcePage = page
	resp.ResourcePageSize = size
	resp.Resources = paginate(resp.Resources, page, size)
	return resp
}

func paginate[T any](items []T, page, pageSize int) []T {
	if len(items) == 0 {
		return []T{}
	}
	maxPage := (len(items)-1)/pageSize + 1
	if page > maxPage {
		return []T{}
	}
	start := (page - 1) * pageSize
	end := start + pageSize
	if end > len(items) {
		end = len(items)
	}
	return items[start:end]
}
