// Package mcp 把「青野」的植物档案、养护任务、养护日志、照片日记、
// 资料库与天气策略暴露为 MCP 服务，供 AI 客户端做日常养护问答与记录。
//
// 约定：
//   - 复用 services 领域层，不直接写 SQL；
//   - 默认只读，QINGYE_MCP_WRITE=1 时才注册写工具（完成/推迟/新建任务、
//     记录养护与照片日记）；
//   - 鉴权由 router 的令牌中间件统一把关（QINGYE_TOKEN，Bearer）；
//   - 照片日记只接受已有 /uploads 路径或 URL，不承载二进制上传。
package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"qingye/server/internal/config"
	"qingye/server/internal/services"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Deps 是 MCP 工具所需的依赖。
type Deps struct {
	Config       *config.Config
	EnableWrites bool
}

// Result 是工具的文本输出。
type Result struct {
	Text string `json:"text"`
}

// Server 持有各领域服务与 MCP 服务器实例。
type Server struct {
	cfg      *config.Config
	plants   *services.PlantService
	rooms    *services.RoomService
	tasks    *services.TaskService
	careLogs *services.CareLogService
	diaries  *services.DiaryService
	library  *services.LibraryService
	weather  *services.WeatherService
	srv      *sdkmcp.Server
}

// New 构造 MCP 服务器并注册工具、资源与提示词。
func New(deps *Deps) *Server {
	s := &Server{
		cfg:      deps.Config,
		plants:   services.NewPlantService(),
		rooms:    services.NewRoomService(),
		tasks:    services.NewTaskService(),
		careLogs: services.NewCareLogService(),
		diaries:  services.NewDiaryService(),
		library:  services.NewLibraryService(deps.Config),
		weather:  services.NewWeatherService(),
		srv: sdkmcp.NewServer(&sdkmcp.Implementation{
			Name: "qingye", Version: "1.0.0",
		}, nil),
	}
	s.registerReadTools()
	if deps.EnableWrites {
		s.registerWriteTools()
	}
	s.registerResources()
	s.registerPrompts()
	return s
}

// HTTPHandler 返回以 Streamable HTTP 暴露的处理器（无状态 + JSON 响应）。
func HTTPHandler(deps *Deps) http.Handler {
	s := New(deps)
	return sdkmcp.NewStreamableHTTPHandler(
		func(*http.Request) *sdkmcp.Server { return s.srv },
		&sdkmcp.StreamableHTTPOptions{
			Stateless:                  true,
			JSONResponse:               true,
			DisableLocalhostProtection: true,
		},
	)
}

func (s *Server) result(v any, err error) (*sdkmcp.CallToolResult, Result, error) {
	if err != nil {
		msg := err.Error()
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "操作失败: " + msg}},
			IsError: true,
		}, Result{Text: msg}, nil
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		msg := "序列化结果失败: " + err.Error()
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: msg}},
			IsError: true,
		}, Result{Text: msg}, nil
	}
	text := string(b)
	return &sdkmcp.CallToolResult{
		Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: text}},
	}, Result{Text: text}, nil
}

func boolPtr(v bool) *bool { return &v }

// weatherPayload 组装当前天气与策略配置，供工具与资源共用。
func (s *Server) weatherPayload(includeLogs bool) map[string]any {
	cfg := s.weather.LoadConfig()
	now := s.weather.Current()
	if now == nil {
		now = services.LastWeather()
	}
	var cur map[string]any
	if now != nil {
		cur = map[string]any{
			"temp":       now.Temp,
			"condition":  now.Condition,
			"icon":       now.Icon,
			"observedAt": now.ObsTime.Format(time.RFC3339),
		}
	}
	out := map[string]any{
		"config":    cfg,
		"current":   cur,
		"available": services.QWeatherKeyAvailable(),
	}
	if includeLogs {
		logs, err := s.weather.Logs(10)
		if err == nil {
			out["logs"] = logs
		}
	}
	return out
}

// todayPayload 组装今日任务、临近任务与天气，供资源 qingye://today 使用。
func (s *Server) todayPayload() (map[string]any, error) {
	today, err := s.tasks.Today()
	if err != nil {
		return nil, err
	}
	upcoming, err := s.tasks.Upcoming(3)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"date":     time.Now().Format("2006-01-02"),
		"tasks":    today,
		"upcoming": upcoming,
		"weather":  s.weatherPayload(false),
	}, nil
}

// careLogTypes 是任务/养护类型白名单。
var careLogTypes = map[string]bool{
	services.TaskTypeWater: true, services.TaskTypeFertilize: true,
	services.TaskTypeMist: true, services.TaskTypeRepot: true,
	services.TaskTypePrune: true, services.TaskTypeClean: true,
	services.TaskTypePesticide: true, services.TaskTypeOther: true,
}

// parseFlexTime 解析 RFC3339、2006-01-02 15:04:05 或 2006-01-02；为空返回零值。
func parseFlexTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

var errPlantNotFound = errors.New("植物不存在")

func errInvalidType(t string) error {
	return fmt.Errorf("不支持的养护类型: %s", t)
}

func errBadDate(v string) error {
	return fmt.Errorf("时间格式无效: %s（应为 RFC3339 或 YYYY-MM-DD）", v)
}
