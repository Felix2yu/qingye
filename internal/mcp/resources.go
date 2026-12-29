package mcp

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerResources 暴露只读资源：今日概览、当前天气与单株植物的养护指南。
func (s *Server) registerResources() {
	s.srv.AddResource(&sdkmcp.Resource{
		URI:         "qingye://today",
		Name:        "today",
		Title:       "今日养护概览",
		Description: "今日到期的养护任务、未来 3 天临近任务与当前天气/策略配置",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		out, err := s.todayPayload()
		if err != nil {
			return nil, err
		}
		return jsonResource(req.Params.URI, out)
	})

	s.srv.AddResource(&sdkmcp.Resource{
		URI:         "qingye://weather/current",
		Name:        "weather_current",
		Title:       "当前天气与策略",
		Description: "天气策略配置、最近一次天气快照与密钥可用状态",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		return jsonResource(req.Params.URI, s.weatherPayload(false))
	})

	s.srv.AddResourceTemplate(&sdkmcp.ResourceTemplate{
		URITemplate: "qingye://plant/{id}/care-guide",
		Name:        "plant_care_guide",
		Title:       "植物养护指南",
		Description: "指定植物（数字 ID）的档案与本地资料库匹配到的养护指南",
		MIMEType:    "application/json",
	}, func(_ context.Context, req *sdkmcp.ReadResourceRequest) (*sdkmcp.ReadResourceResult, error) {
		rest := strings.TrimPrefix(req.Params.URI, "qingye://plant/")
		rawID, _, _ := strings.Cut(rest, "/")
		id, err := strconv.ParseUint(rawID, 10, 64)
		if err != nil || id == 0 {
			return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
		}
		p, err := s.plants.Get(uint(id))
		if err != nil {
			return nil, sdkmcp.ResourceNotFoundError(req.Params.URI)
		}
		out := map[string]any{"plant": p, "guide": nil}
		if lib := s.library.MatchGuide(p.Name, p.Species); lib != nil {
			out["guide"] = map[string]any{
				"found":     true,
				"libraryId": lib.ID,
				"name":      lib.Name,
				"alias":     lib.Alias,
				"guide":     lib.Guide,
				"link":      lib.Link,
			}
		} else {
			out["guide"] = map[string]any{"found": false}
		}
		return jsonResource(req.Params.URI, out)
	})
}

func jsonResource(uri string, v any) (*sdkmcp.ReadResourceResult, error) {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return nil, err
	}
	return &sdkmcp.ReadResourceResult{
		Contents: []*sdkmcp.ResourceContents{{
			URI: uri, MIMEType: "application/json", Text: string(b),
		}},
	}, nil
}
