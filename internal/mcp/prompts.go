package mcp

import (
	"context"
	"fmt"
	"strings"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// registerPrompts 注册面向用户的提示词模板（斜杠命令），把只读工具串成工作流：
// 读今日任务 → 核对天气策略 → 给出养护建议；写操作一律先向用户确认。
func (s *Server) registerPrompts() {
	s.srv.AddPrompt(&sdkmcp.Prompt{
		Name:        "daily_care_brief",
		Title:       "今日养护简报",
		Description: "读取今日任务、临近任务与天气策略，汇总成一份简洁的今日养护清单与优先级建议（只读）。",
	}, s.promptDailyCareBrief)

	s.srv.AddPrompt(&sdkmcp.Prompt{
		Name:        "diagnose_plant",
		Title:       "植物状况诊断",
		Description: "结合植物档案、养护指南、养护时间线与照片日记，分析某株植物的症状并给出可执行的处理建议（只读）。",
		Arguments: []*sdkmcp.PromptArgument{{
			Name:        "plant_id",
			Description: "植物 ID；不填则先列出植物让用户选择",
		}, {
			Name:        "symptom",
			Description: "观察到的症状，如「叶片发黄」「盆土久湿不干」；不填则先询问用户",
		}},
	}, s.promptDiagnosePlant)

	s.srv.AddPrompt(&sdkmcp.Prompt{
		Name:        "adjust_for_weather",
		Title:       "按天气调整养护",
		Description: "查看当前天气与策略配置，对照今日/临近任务，给出哪些任务需要推迟、延长或提前的建议（只读，修改任务前先确认）。",
	}, s.promptAdjustForWeather)
}

func promptArg(req *sdkmcp.GetPromptRequest, name string) string {
	if req == nil || req.Params == nil {
		return ""
	}
	return strings.TrimSpace(req.Params.Arguments[name])
}

func promptResult(desc, text string) *sdkmcp.GetPromptResult {
	return &sdkmcp.GetPromptResult{
		Description: desc,
		Messages: []*sdkmcp.PromptMessage{{
			Role:    "user",
			Content: &sdkmcp.TextContent{Text: text},
		}},
	}
}

func (s *Server) promptDailyCareBrief(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	return promptResult("今日养护简报", `请为「青野」做一份今日养护简报。全程只读，不要修改任何数据。

步骤：
1. 读取资源 qingye://today，拿到今日到期任务、未来 3 天临近任务和天气策略。
2. 如需单个任务细节，用 tasks_upcoming 补充未来几天的情况。
3. 若当前有天气快照，结合 weather_strategy 的阈值（低温/高温/降雨如何调整浇水与施肥）判断今天哪些任务应该推迟或调整。
4. 用自然中文输出一份紧凑清单：
   - 今日必做：按植物分组，每项写明植物名、养护类型、到期日；
   - 天气提示：仅在触发策略条件时给出（如「今日 3°C 低于低温阈值，室外浇水建议推迟」）；
   - 未来 3 天预告：只列有任务的日期；
   - 结束语不超过一句。
不要复述原始 JSON，不要列出 ID 以外的内部字段。`), nil
}

func (s *Server) promptDiagnosePlant(_ context.Context, req *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	id := promptArg(req, "plant_id")
	symptom := promptArg(req, "symptom")

	var b strings.Builder
	b.WriteString("请帮用户诊断一株「青野」植物的状况。全程只读，不要修改任何数据。\n\n")
	if id == "" {
		b.WriteString("用户未指定植物：先用 plants_list 列出植物，请用户选择后再继续。\n")
	} else {
		fmt.Fprintf(&b, "目标植物 ID：%s。用 plant_get 读取档案，并读取资源 qingye://plant/%s/care-guide 获取养护指南。\n", id, id)
	}
	if symptom == "" {
		b.WriteString("用户未描述症状：先请用户补充观察到的现象（叶片、茎干、盆土、光照、近期浇水施肥情况）。\n")
	} else {
		fmt.Fprintf(&b, "用户描述的症状：%s\n", symptom)
	}
	b.WriteString(`
步骤：
1. 读取植物档案（名称、学名、房间、光照需求、备注）与养护指南。
2. 用 care_logs_list 查该植物近期养护时间线，用 diaries_list 查照片日记，确认实际浇水/施肥频率与时间。
3. 用 weather_current 看最近天气与策略，必要时判断是否因低温/高温/降雨导致问题。
4. 必要时用 library_search / library_search_online 补充该植物的养护资料。
5. 输出：
   - 可能原因（按可能性从高到低，每条给出依据来自档案/记录/天气的哪一项）；
   - 建议动作（可立即执行的，并说明是否需要我帮你新建或调整任务；写操作需先经用户确认）；
   - 需要继续观察的指标与复查时间。
若信息不足以判断，先列出还缺哪些信息，不要臆测。`)
	return promptResult("植物状况诊断", b.String()), nil
}

func (s *Server) promptAdjustForWeather(_ context.Context, _ *sdkmcp.GetPromptRequest) (*sdkmcp.GetPromptResult, error) {
	return promptResult("按天气调整养护", `请根据「青野」当前天气检查养护计划是否需要调整。全程只读；任何修改任务的建议都要先向用户确认。

步骤：
1. 用 weather_strategy 读取天气策略配置（低温/高温阈值、浇水与施肥调整幅度、降雨推迟小时数）、当前天气快照和最近的策略调整日志。
2. 用 tasks_today 与 tasks_upcoming 读取今日与未来 3 天的任务；用 plants_list 了解植物所在房间（区分室内/室外）。
3. 对照当前温度与天气现象判断：
   - 低于低温阈值：浇水/施肥间隔应拉长，室外植物注意防寒；
   - 高于高温阈值：降低施肥频率，检查浇水是否需提前；
   - 降雨或刚下过雨：室外植物浇水任务是否应推迟（参考 RainDelayH）。
4. 输出一份紧凑结论：
   - 当前天气与命中规则（一句话）；
   - 建议推迟/提前的任务清单（植物名、任务、原到期日、建议日期与理由）；
   - 若没有需要调整的任务，直接说明「当前无需调整」。
不要直接执行修改；如用户要求落地，再使用 task_postpone 等写工具（需 QINGYE_MCP_WRITE 开启）。`), nil
}
