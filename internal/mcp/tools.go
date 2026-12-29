package mcp

import (
	"context"
	"errors"
	"strings"

	"qingye/server/internal/models"
	"qingye/server/internal/services"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerReadTools 注册只读工具（始终可用）。
func (s *Server) registerReadTools() {
	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "plants_list",
		Description: "列出植物档案（名称、学名、房间、光照需求、备注等），可按房间筛选",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		RoomID *uint `json:"room_id,omitempty" jsonschema:"房间 ID，缺省返回全部"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		var roomID uint
		if in.RoomID != nil {
			roomID = *in.RoomID
		}
		items, err := s.plants.List(roomID)
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{"items": items, "total": len(items)}, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "plant_get",
		Description: "读取单株植物档案详情（含所属房间）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		ID uint `json:"id" jsonschema:"植物 ID"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		p, err := s.plants.Get(in.ID)
		if err != nil {
			return s.result(nil, errPlantNotFound)
		}
		return s.result(p, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tasks_today",
		Description: "列出今日到期的养护任务（休息日按设置不展示任务）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, Result, error) {
		items, err := s.tasks.Today()
		return s.result(items, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "tasks_upcoming",
		Description: "列出未来若干天内到期的养护任务（不含今天）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		Days int `json:"days,omitempty" jsonschema:"未来天数，默认 3"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		days := in.Days
		if days <= 0 {
			days = 3
		}
		items, err := s.tasks.Upcoming(days)
		return s.result(items, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "care_logs_list",
		Description: "查询养护时间线（浇水/施肥等完成记录与人工养护记录）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		PlantID *uint `json:"plant_id,omitempty" jsonschema:"按植物 ID 过滤；缺省返回全部"`
		Limit   int   `json:"limit,omitempty" jsonschema:"返回条数，默认 30，上限 200（按植物查询时忽略）"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		var (
			items any
			err   error
		)
		if in.PlantID != nil && *in.PlantID > 0 {
			items, err = s.careLogs.ListByPlant(*in.PlantID)
		} else {
			limit := in.Limit
			if limit <= 0 {
				limit = 30
			}
			if limit > 200 {
				limit = 200
			}
			items, err = s.careLogs.List(limit)
		}
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{"items": items}, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "diaries_list",
		Description: "分页查询照片日记（图片地址、配文、拍摄时间）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		PlantID  *uint `json:"plant_id,omitempty" jsonschema:"按植物 ID 过滤；缺省返回全部"`
		Page     int   `json:"page,omitempty" jsonschema:"页码，默认 1"`
		PageSize int   `json:"page_size,omitempty" jsonschema:"每页条数，默认 20，上限 100"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		var plantID uint
		if in.PlantID != nil {
			plantID = *in.PlantID
		}
		page := in.Page
		if page <= 0 {
			page = 1
		}
		pageSize := in.PageSize
		if pageSize <= 0 {
			pageSize = 20
		}
		if pageSize > 100 {
			pageSize = 100
		}
		list, total, err := s.diaries.Page(plantID, page, pageSize)
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{
			"list": list, "total": total, "page": page, "page_size": pageSize,
		}, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "library_search",
		Description: "在本地植物养护资料库里按关键词检索（名称/别名/学名），返回养护指南与链接",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		Keyword string `json:"keyword" jsonschema:"检索关键词，如植物名称或学名"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		items, err := s.library.Search(strings.TrimSpace(in.Keyword))
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{"items": items, "total": len(items)}, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "library_search_online",
		Description: "在线检索植物资料库候选（需配置 Plantbook 凭据；未配置时 enabled 为 false）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		Keyword string `json:"keyword" jsonschema:"检索关键词"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		items, err := s.library.SearchOnline(strings.TrimSpace(in.Keyword))
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{"enabled": s.library.OnlineEnabled(), "list": items}, nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "weather_current",
		Description: "当前天气快照（温度、天气现象）与天气策略配置；未配置或未启用时 current 为空",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, Result, error) {
		return s.result(s.weatherPayload(false), nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "weather_strategy",
		Description: "天气策略配置、当前天气与最近的策略调整日志（低温/高温/降雨如何调整浇水施肥频率与推迟室外浇水）",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, Result, error) {
		return s.result(s.weatherPayload(true), nil)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "stats_overview",
		Description: "养护概览：植物数、房间分布、活跃任务数、今日任务数、未来 7 天到期数、照片日记总数与近期养护记录",
		Annotations: &sdkmcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, _ struct{}) (*sdkmcp.CallToolResult, Result, error) {
		plants, err := s.plants.List(0)
		if err != nil {
			return s.result(nil, err)
		}
		rooms, err := s.rooms.ListWithStats()
		if err != nil {
			return s.result(nil, err)
		}
		active, err := s.tasks.List("", false, 0)
		if err != nil {
			return s.result(nil, err)
		}
		today, err := s.tasks.Today()
		if err != nil {
			return s.result(nil, err)
		}
		upcoming, err := s.tasks.Upcoming(7)
		if err != nil {
			return s.result(nil, err)
		}
		_, diaryTotal, err := s.diaries.Page(0, 1, 1)
		if err != nil {
			return s.result(nil, err)
		}
		recentLogs, err := s.careLogs.List(5)
		if err != nil {
			return s.result(nil, err)
		}
		return s.result(map[string]any{
			"plants":         len(plants),
			"rooms":          rooms,
			"activeTasks":    len(active),
			"todayTasks":     len(today),
			"upcoming7":      len(upcoming),
			"diaryEntries":   diaryTotal,
			"recentCareLogs": recentLogs,
		}, nil)
	})
}

// registerWriteTools 注册写工具（仅 QINGYE_MCP_WRITE 开启时）。
func (s *Server) registerWriteTools() {
	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "task_done",
		Description: "完成一个养护任务：写入完成时间、按周期推算下次到期，并记入养护时间线与任务日志",
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		ID   uint   `json:"id" jsonschema:"任务 ID"`
		Note string `json:"note,omitempty" jsonschema:"完成备注（可选）"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		t, err := s.tasks.Done(in.ID, in.Note)
		return s.result(t, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "task_postpone",
		Description: "推迟一个养护任务若干天（已过期任务从今天起算），并写入任务日志",
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		ID   uint   `json:"id" jsonschema:"任务 ID"`
		Days int    `json:"days" jsonschema:"推迟天数，须大于 0"`
		Note string `json:"note,omitempty" jsonschema:"推迟原因（可选）"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		if in.Days <= 0 {
			return s.result(nil, errors.New("推迟天数必须大于 0"))
		}
		t, err := s.tasks.Postpone(in.ID, in.Days, in.Note)
		return s.result(t, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "task_create",
		Description: "为植物新建养护任务：类型（water/fertilize/mist/repot/prune/clean/pesticide/other）、标题、间隔天数，可选下次到期日",
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		PlantID      uint   `json:"plant_id" jsonschema:"植物 ID"`
		Type         string `json:"type" jsonschema:"任务类型：water|fertilize|mist|repot|prune|clean|pesticide|other"`
		Title        string `json:"title,omitempty" jsonschema:"任务标题，缺省用类型中文名"`
		IntervalDays int    `json:"interval_days" jsonschema:"间隔天数，须大于 0"`
		NextDue      string `json:"next_due,omitempty" jsonschema:"下次到期日 YYYY-MM-DD；缺省从今天起按间隔推算"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		taskType := strings.TrimSpace(in.Type)
		if !careLogTypes[taskType] {
			return s.result(nil, errInvalidType(taskType))
		}
		t := &models.Task{
			PlantID:      in.PlantID,
			Type:         taskType,
			Title:        strings.TrimSpace(in.Title),
			IntervalDays: in.IntervalDays,
		}
		if v := strings.TrimSpace(in.NextDue); v != "" {
			t.NextDue = parseFlexTime(v)
			if t.NextDue.IsZero() {
				return s.result(nil, errBadDate(in.NextDue))
			}
		}
		created, err := s.tasks.Create(t)
		return s.result(created, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name:        "care_log_add",
		Description: "记录一次无任务来源的人工养护（浇水、施肥、换盆等），写入统一养护时间线",
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		PlantID uint   `json:"plant_id" jsonschema:"植物 ID"`
		Type    string `json:"type,omitempty" jsonschema:"养护类型：water|fertilize|mist|repot|prune|clean|pesticide|other，默认 other"`
		Title   string `json:"title,omitempty" jsonschema:"标题，缺省用类型中文名"`
		Note    string `json:"note,omitempty" jsonschema:"备注"`
		At      string `json:"at,omitempty" jsonschema:"发生时间 RFC3339 或 YYYY-MM-DD，缺省当前时间"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		careType := strings.TrimSpace(in.Type)
		if careType == "" {
			careType = services.TaskTypeOther
		}
		if !careLogTypes[careType] {
			return s.result(nil, errInvalidType(careType))
		}
		at := parseFlexTime(strings.TrimSpace(in.At))
		if strings.TrimSpace(in.At) != "" && at.IsZero() {
			return s.result(nil, errBadDate(in.At))
		}
		log, err := s.tasks.RecordManual(in.PlantID, careType, strings.TrimSpace(in.Title), in.Note, at)
		return s.result(log, err)
	})

	sdkmcp.AddTool(s.srv, &sdkmcp.Tool{
		Name: "diary_add",
		Description: "新增一条照片日记。image 需为已上传的 /uploads 路径或图片 URL（本工具不承载二进制上传）；" +
			"caption 为配文，taken_at 为拍摄时间",
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: boolPtr(false)},
	}, func(_ context.Context, _ *sdkmcp.CallToolRequest, in struct {
		PlantID uint   `json:"plant_id" jsonschema:"植物 ID"`
		Image   string `json:"image" jsonschema:"图片路径或 URL（如 /uploads/xxx.jpg）"`
		Caption string `json:"caption,omitempty" jsonschema:"配文"`
		TakenAt string `json:"taken_at,omitempty" jsonschema:"拍摄时间 RFC3339 或 YYYY-MM-DD，缺省当前时间"`
	}) (*sdkmcp.CallToolResult, Result, error) {
		taken := parseFlexTime(strings.TrimSpace(in.TakenAt))
		if strings.TrimSpace(in.TakenAt) != "" && taken.IsZero() {
			return s.result(nil, errBadDate(in.TakenAt))
		}
		d, err := s.diaries.Create(&models.PhotoDiary{
			PlantID: in.PlantID,
			Image:   strings.TrimSpace(in.Image),
			Caption: in.Caption,
			TakenAt: taken,
		})
		return s.result(d, err)
	})
}
