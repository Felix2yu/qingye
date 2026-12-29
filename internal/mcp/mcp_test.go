package mcp

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qingye/server/internal/config"
	"qingye/server/internal/models"
	"qingye/server/internal/repositories"
	"qingye/server/internal/services"

	"github.com/glebarez/sqlite"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// 本文件走真实 MCP 协议栈（内存传输 + initialize / tools/list / tools/call /
// resources / prompts），锁住工具清单、只读默认与写开关、返回语义与资源/提示词行为。

var wantReadTools = []string{
	"plants_list", "plant_get", "tasks_today", "tasks_upcoming",
	"care_logs_list", "diaries_list", "library_search", "library_search_online",
	"weather_current", "weather_strategy", "stats_overview",
}

var wantWriteTools = []string{"task_done", "task_postpone", "task_create", "care_log_add", "diary_add"}

func newTestDeps(t *testing.T, writes bool) *Deps {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("打开测试库失败: %v", err)
	}
	if err := db.AutoMigrate(
		&models.Plant{}, &models.Room{}, &models.Task{}, &models.TaskLog{}, &models.CareLog{},
		&models.PhotoDiary{}, &models.PlantLibrary{}, &models.UserSetting{}, &models.WeatherLog{},
	); err != nil {
		t.Fatalf("迁移失败: %v", err)
	}
	repositories.SetDB(db)
	return &Deps{
		Config:       &config.Config{DBPath: filepath.Join(t.TempDir(), "qingye.db")},
		EnableWrites: writes,
	}
}

// seedPlant 建一个房间与一株植物，并写入一条资料库条目。
func seedPlant(t *testing.T) uint {
	t.Helper()
	room, err := services.NewRoomService().Create(&models.Room{Name: "客厅", Sort: 1})
	if err != nil {
		t.Fatalf("建房间失败: %v", err)
	}
	p, err := services.NewPlantService().Create(&models.Plant{
		Name: "龟背竹", Species: "Monstera deliciosa", RoomID: room.ID, LightReq: "散射光",
	})
	if err != nil {
		t.Fatalf("建植物失败: %v", err)
	}
	if err := repositories.DB.Create(&models.PlantLibrary{
		PID: "monstera-deliciosa", Name: "龟背竹", Alias: "蓬莱蕉",
		Guide: "保持盆土微湿，散射光，冬季控水。",
	}).Error; err != nil {
		t.Fatalf("建资料库失败: %v", err)
	}
	return p.ID
}

func connect(t *testing.T, d *Deps) *sdkmcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	clientT, serverT := sdkmcp.NewInMemoryTransports()
	ss, err := New(d).srv.Connect(ctx, serverT, nil)
	if err != nil {
		t.Fatalf("服务端连接失败: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	c := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "qingye-test", Version: "0.0.1"}, nil)
	cs, err := c.Connect(ctx, clientT, nil)
	if err != nil {
		t.Fatalf("客户端连接失败: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func callTool(t *testing.T, cs *sdkmcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &sdkmcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("调用 %s 失败: %v", name, err)
	}
	text := ""
	if len(res.Content) > 0 {
		if tc, ok := res.Content[0].(*sdkmcp.TextContent); ok {
			text = tc.Text
		}
	}
	return text, res.IsError
}

func TestToolList_ReadOnlyDefault(t *testing.T) {
	cs := connect(t, newTestDeps(t, false))
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list 失败: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	if len(got) != len(wantReadTools) {
		t.Errorf("只读工具数量 = %d，期望 %d", len(got), len(wantReadTools))
	}
	for _, name := range wantReadTools {
		if !got[name] {
			t.Errorf("缺少只读工具 %s", name)
		}
	}
	for _, name := range wantWriteTools {
		if got[name] {
			t.Errorf("未开启 QINGYE_MCP_WRITE 时不应暴露写工具 %s", name)
		}
	}
}

func TestToolList_WritesWhenEnabled(t *testing.T) {
	cs := connect(t, newTestDeps(t, true))
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list 失败: %v", err)
	}
	got := map[string]bool{}
	for _, tool := range res.Tools {
		got[tool.Name] = true
	}
	if len(got) != len(wantReadTools)+len(wantWriteTools) {
		t.Errorf("工具总数 = %d，期望 %d", len(got), len(wantReadTools)+len(wantWriteTools))
	}
	for _, name := range append(append([]string{}, wantReadTools...), wantWriteTools...) {
		if !got[name] {
			t.Errorf("缺少工具 %s", name)
		}
	}
}

func TestPlantReadsAndErrors(t *testing.T) {
	d := newTestDeps(t, false)
	plantID := seedPlant(t)
	cs := connect(t, d)

	text, isErr := callTool(t, cs, "plants_list", nil)
	if isErr {
		t.Fatalf("plants_list 报错: %s", text)
	}
	var listOut struct {
		Total int `json:"total"`
	}
	if err := json.Unmarshal([]byte(text), &listOut); err != nil {
		t.Fatalf("解析 plants_list 失败: %v\n%s", err, text)
	}
	if listOut.Total != 1 {
		t.Errorf("plants_list total = %d，期望 1", listOut.Total)
	}

	text, isErr = callTool(t, cs, "plant_get", map[string]any{"id": plantID})
	if isErr || !strings.Contains(text, "龟背竹") {
		t.Errorf("plant_get 结果异常: isErr=%v text=%s", isErr, text)
	}

	if _, isErr = callTool(t, cs, "plant_get", map[string]any{"id": 99999}); !isErr {
		t.Error("不存在的植物应返回 isError")
	}
}

func TestTaskAndCareWrites(t *testing.T) {
	d := newTestDeps(t, true)
	plantID := seedPlant(t)
	cs := connect(t, d)

	today := time.Now().Format("2006-01-02")
	text, isErr := callTool(t, cs, "task_create", map[string]any{
		"plant_id": plantID, "type": "water", "title": "浇水", "interval_days": 7, "next_due": today,
	})
	if isErr {
		t.Fatalf("task_create 失败: %s", text)
	}
	var task struct {
		ID      uint   `json:"id"`
		NextDue string `json:"nextDue"`
	}
	if err := json.Unmarshal([]byte(text), &task); err != nil {
		t.Fatalf("解析 task_create 结果失败: %v\n%s", err, text)
	}
	if task.ID == 0 {
		t.Fatalf("task_create 未返回任务 ID: %s", text)
	}

	text, isErr = callTool(t, cs, "tasks_today", nil)
	if isErr || !strings.Contains(text, "浇水") {
		t.Errorf("tasks_today 应包含刚建的任务: isErr=%v text=%s", isErr, text)
	}

	// 非法类型应报错
	if _, isErr = callTool(t, cs, "task_create", map[string]any{
		"plant_id": plantID, "type": "dance", "interval_days": 7,
	}); !isErr {
		t.Error("非法任务类型应返回 isError")
	}

	// 完成 → 记入时间线
	text, isErr = callTool(t, cs, "task_done", map[string]any{"id": task.ID, "note": "浇透"})
	if isErr {
		t.Fatalf("task_done 失败: %s", text)
	}
	// 推迟
	text, isErr = callTool(t, cs, "task_postpone", map[string]any{"id": task.ID, "days": 2, "note": "下雨"})
	if isErr {
		t.Fatalf("task_postpone 失败: %s", text)
	}
	// 推迟非法天数
	if _, isErr = callTool(t, cs, "task_postpone", map[string]any{"id": task.ID, "days": 0}); !isErr {
		t.Error("days=0 应返回 isError")
	}

	// 人工养护
	text, isErr = callTool(t, cs, "care_log_add", map[string]any{
		"plant_id": plantID, "type": "water", "note": "叶面喷水",
	})
	if isErr {
		t.Fatalf("care_log_add 失败: %s", text)
	}
	if _, isErr = callTool(t, cs, "care_log_add", map[string]any{"plant_id": plantID, "type": "bogus"}); !isErr {
		t.Error("非法养护类型应返回 isError")
	}

	text, isErr = callTool(t, cs, "care_logs_list", map[string]any{"plant_id": plantID})
	if isErr || !strings.Contains(text, "叶面喷水") {
		t.Errorf("care_logs_list 应包含人工养护记录: isErr=%v text=%s", isErr, text)
	}

	// 照片日记
	text, isErr = callTool(t, cs, "diary_add", map[string]any{
		"plant_id": plantID, "image": "/uploads/test.jpg", "caption": "新叶",
	})
	if isErr {
		t.Fatalf("diary_add 失败: %s", text)
	}
	text, isErr = callTool(t, cs, "diaries_list", map[string]any{"plant_id": plantID})
	if isErr || !strings.Contains(text, "新叶") {
		t.Errorf("diaries_list 应包含刚写入的日记: isErr=%v text=%s", isErr, text)
	}

	// 概览与天气
	text, isErr = callTool(t, cs, "stats_overview", nil)
	if isErr || !strings.Contains(text, "龟背竹") && !strings.Contains(text, `"plants"`) {
		t.Errorf("stats_overview 结果异常: isErr=%v text=%s", isErr, text)
	}
	if _, isErr = callTool(t, cs, "weather_current", nil); isErr {
		t.Error("weather_current 不应报错")
	}
	if _, isErr = callTool(t, cs, "weather_strategy", nil); isErr {
		t.Error("weather_strategy 不应报错")
	}

	// 资料库检索
	text, isErr = callTool(t, cs, "library_search", map[string]any{"keyword": "龟背竹"})
	if isErr || !strings.Contains(text, "散射光") {
		t.Errorf("library_search 应命中本地资料库: isErr=%v text=%s", isErr, text)
	}
}

func TestResources(t *testing.T) {
	d := newTestDeps(t, false)
	plantID := seedPlant(t)
	cs := connect(t, d)
	ctx := context.Background()

	resList, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatalf("resources/list 失败: %v", err)
	}
	uris := map[string]bool{}
	for _, r := range resList.Resources {
		uris[r.URI] = true
	}
	for _, want := range []string{"qingye://today", "qingye://weather/current"} {
		if !uris[want] {
			t.Errorf("缺少资源 %s", want)
		}
	}

	tplList, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatalf("resources/templates/list 失败: %v", err)
	}
	if len(tplList.ResourceTemplates) != 1 || tplList.ResourceTemplates[0].URITemplate != "qingye://plant/{id}/care-guide" {
		t.Errorf("资源模板异常: %+v", tplList.ResourceTemplates)
	}

	read := func(uri string) (string, error) {
		res, err := cs.ReadResource(ctx, &sdkmcp.ReadResourceParams{URI: uri})
		if err != nil {
			return "", err
		}
		return res.Contents[0].Text, nil
	}

	if text, err := read("qingye://today"); err != nil || !strings.Contains(text, `"tasks"`) {
		t.Errorf("读取 qingye://today 异常: err=%v text=%s", err, text)
	}
	if text, err := read("qingye://weather/current"); err != nil || !strings.Contains(text, `"config"`) {
		t.Errorf("读取 qingye://weather/current 异常: err=%v text=%s", err, text)
	}
	text, err := read("qingye://plant/1/care-guide")
	if err != nil || !strings.Contains(text, "散射光") {
		t.Errorf("读取养护指南异常: err=%v text=%s", err, text)
	}
	if !strings.Contains(text, `"found": true`) {
		t.Errorf("养护指南应命中资料库: %s", text)
	}
	if _, err := read("qingye://plant/99999/care-guide"); err == nil {
		t.Error("不存在的植物资源应报 not found")
	}
	if _, err := read("qingye://plant/abc/care-guide"); err == nil {
		t.Error("非法植物 ID 资源应报 not found")
	}
	_ = plantID
}

func TestPrompts(t *testing.T) {
	cs := connect(t, newTestDeps(t, false))
	ctx := context.Background()

	list, err := cs.ListPrompts(ctx, nil)
	if err != nil {
		t.Fatalf("prompts/list 失败: %v", err)
	}
	got := map[string]bool{}
	for _, p := range list.Prompts {
		got[p.Name] = true
	}
	for _, name := range []string{"daily_care_brief", "diagnose_plant", "adjust_for_weather"} {
		if !got[name] {
			t.Errorf("缺少提示词 %s", name)
		}
	}

	res, err := cs.GetPrompt(ctx, &sdkmcp.GetPromptParams{Name: "daily_care_brief"})
	if err != nil {
		t.Fatalf("获取 daily_care_brief 失败: %v", err)
	}
	if len(res.Messages) == 0 {
		t.Fatal("提示词无消息")
	}
	tc, ok := res.Messages[0].Content.(*sdkmcp.TextContent)
	if !ok || !strings.Contains(tc.Text, "qingye://today") {
		t.Errorf("daily_care_brief 文案异常: %+v", res.Messages[0].Content)
	}

	res, err = cs.GetPrompt(ctx, &sdkmcp.GetPromptParams{
		Name:      "diagnose_plant",
		Arguments: map[string]string{"plant_id": "7", "symptom": "叶片发黄"},
	})
	if err != nil {
		t.Fatalf("获取 diagnose_plant 失败: %v", err)
	}
	tc, _ = res.Messages[0].Content.(*sdkmcp.TextContent)
	if tc == nil || !strings.Contains(tc.Text, "叶片发黄") || !strings.Contains(tc.Text, "qingye://plant/7/care-guide") {
		t.Errorf("diagnose_plant 未带入参数: %+v", tc)
	}
}
