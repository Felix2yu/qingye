package services

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"qingye/server/internal/models"
	"qingye/server/internal/repositories"

	"gorm.io/gorm"
)

const (
	// maxImportPreviewRows 预览明细最多保留的行数。超出后继续解析并统计
	// Valid/Invalid，但不再为每行构造 map 等明细，避免大文件整表常驻内存。
	maxImportPreviewRows = 5000
	// importBatchSize 批量落库的每批行数（每批一个事务）。
	importBatchSize = 500
)

// ImportService 批量导入业务（CSV 植物/任务 + 模板复制），支持先预览后确认
type ImportService struct {
	plants *repositories.PlantRepo
	rooms  *repositories.RoomRepo
	tasks  *repositories.TaskRepo
}

// NewImportService 构造
func NewImportService() *ImportService {
	return &ImportService{
		plants: repositories.NewPlantRepo(),
		rooms:  repositories.NewRoomRepo(),
		tasks:  repositories.NewTaskRepo(),
	}
}

// newCSVReader 构造统一的 CSV 读取器（按 UTF-8，逗号分隔，支持引号）
func newCSVReader(content string) *csv.Reader {
	r := csv.NewReader(strings.NewReader(content))
	r.FieldsPerRecord = -1 // 允许每行字段数不一致，后续按列名对齐
	r.TrimLeadingSpace = true
	return r
}

// estimateCSVRows 粗略预估 CSV 数据行数，用于切片预分配容量
func estimateCSVRows(content string) int {
	if content == "" {
		return 0
	}
	n := strings.Count(content, "\n") + 1
	if n > 200000 {
		n = 200000
	}
	return n
}

// previewPrealloc 计算预览明细的预分配容量，封顶为 maxImportPreviewRows
func previewPrealloc(content string) int {
	n := estimateCSVRows(content)
	if n > maxImportPreviewRows {
		n = maxImportPreviewRows
	}
	return n
}

// appendPreviewRow 追加预览明细行；超过上限后丢弃明细（计数仍继续）
func appendPreviewRow(preview *models.ImportPreview, row models.ImportRow) {
	if len(preview.Rows) < maxImportPreviewRows {
		preview.Rows = append(preview.Rows, row)
	}
}

// parseCSV 读取 CSV 文本为二维切片（按 UTF-8，逗号分隔，支持引号）
func parseCSV(content string) ([][]string, error) {
	r := newCSVReader(content)
	records := make([][]string, 0, estimateCSVRows(content))
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("CSV 解析失败: %w", err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// columnIndex 根据表头行找到列下标，找不到返回 -1
func columnIndex(header []string, names ...string) int {
	for i, h := range header {
		hl := strings.ToLower(strings.TrimSpace(h))
		for _, n := range names {
			if hl == strings.ToLower(strings.TrimSpace(n)) {
				return i
			}
		}
	}
	return -1
}

// cell 安全取单元格
func cell(row []string, idx int) string {
	if idx < 0 || idx >= len(row) {
		return ""
	}
	return strings.TrimSpace(row[idx])
}

// ---------- 植物 CSV ----------

// PreviewPlants 解析植物 CSV，返回预览
// 表头示例：name,species,room,note
func (s *ImportService) PreviewPlants(content string) (*models.ImportPreview, error) {
	r := newCSVReader(content)
	header, err := r.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("文件至少包含表头与一行数据")
	}
	if err != nil {
		return nil, fmt.Errorf("CSV 解析失败: %w", err)
	}
	nameIdx := columnIndex(header, "name", "名称", "植物名")
	speciesIdx := columnIndex(header, "species", "品种", "学名")
	roomIdx := columnIndex(header, "room", "房间", "分组", "位置")
	noteIdx := columnIndex(header, "note", "备注", "notes")
	locationIdx := columnIndex(header, "location", "位置", "方位")
	acquiredIdx := columnIndex(header, "acquiredDate", "acquired", "获得日期", "入库日期")
	lightIdx := columnIndex(header, "lightReq", "light", "光照", "光照需求")
	attrIdx := columnIndex(header, "attributes", "attr", "属性", "扩展")

	preview := &models.ImportPreview{Kind: "plants", Rows: make([]models.ImportRow, 0, previewPrealloc(content))}
	seen := map[string]bool{}
	line := 0
	for {
		row, rerr := r.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("CSV 解析失败: %w", rerr)
		}
		line++
		name := cell(row, nameIdx)
		if name == "" {
			preview.Invalid++
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: models.ImportError, Reason: "缺少植物名称",
			})
			continue
		}
		room := cell(row, roomIdx)
		status := models.ImportOK
		reason := ""
		if room != "" {
			status = models.ImportWarning
			reason = "房间「" + room + "」不存在时将自动创建"
		}
		if seen[name] {
			status = models.ImportWarning
			reason = joinReason(reason, "名称重复")
		}
		seen[name] = true
		if status != models.ImportError {
			preview.Valid++
		} else {
			preview.Invalid++
		}
		if len(preview.Rows) < maxImportPreviewRows {
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: status, Reason: reason,
				Data: map[string]any{
					"name":         name,
					"species":      cell(row, speciesIdx),
					"room":         room,
					"note":         cell(row, noteIdx),
					"location":     cell(row, locationIdx),
					"acquiredDate": cell(row, acquiredIdx),
					"lightReq":     cell(row, lightIdx),
					"attributes":   cell(row, attrIdx),
				},
			})
		}
	}
	if line == 0 {
		return nil, fmt.Errorf("文件至少包含表头与一行数据")
	}
	total := preview.Valid + preview.Invalid
	preview.Summary = fmt.Sprintf("共解析 %d 株植物，其中 %d 行可导入、%d 行错误。", total, preview.Valid, preview.Invalid)
	if total > len(preview.Rows) {
		preview.Summary += fmt.Sprintf("仅展示前 %d 行明细。", len(preview.Rows))
	}
	return preview, nil
}

// ConfirmPlants 确认落库植物（仅导入 accepted 中的行，默认全部有效行）
func (s *ImportService) ConfirmPlants(preview *models.ImportPreview, accepted []int) (*models.ImportResult, error) {
	acceptSet := toSet(accepted)
	res := &models.ImportResult{Kind: "plants"}
	roomByName, err := s.loadRoomIndex()
	if err != nil {
		return nil, err
	}
	batch := make([]*models.Plant, 0, importBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ids, skipped := s.createPlantBatch(batch)
		res.Created += len(ids)
		res.Skipped += skipped
		res.PlantIDs = append(res.PlantIDs, ids...)
		batch = batch[:0]
	}
	for _, r := range preview.Rows {
		if r.Status == models.ImportError {
			res.Skipped++
			continue
		}
		if len(acceptSet) > 0 && !acceptSet[r.Line] {
			res.Skipped++
			continue
		}
		m := r.Data.(map[string]any)
		name := m["name"].(string)
		roomName, _ := m["room"].(string)
		var roomID uint
		if roomName != "" {
			room, ok := roomByName[roomName]
			if !ok {
				room = &models.Room{Name: roomName}
				if cerr := s.rooms.Create(room); cerr != nil {
					res.Skipped++
					continue
				}
				roomByName[roomName] = room
			}
			roomID = room.ID
		}
		plant := &models.Plant{
			Name:       name,
			Species:    optStr(m["species"]),
			RoomID:     roomID,
			Note:       optStr(m["note"]),
			Location:   optStr(m["location"]),
			LightReq:   optStr(m["lightReq"]),
			Attributes: optStr(m["attributes"]),
		}
		if ad := optStr(m["acquiredDate"]); ad != "" {
			if t, perr := time.Parse("2006-01-02", ad); perr == nil {
				plant.AcquiredDate = &t
			}
		}
		batch = append(batch, plant)
		if len(batch) >= importBatchSize {
			flush()
		}
	}
	flush()
	res.Message = fmt.Sprintf("成功导入 %d 株植物，跳过 %d 行。", res.Created, res.Skipped)
	return res, nil
}

// createPlantBatch 批量落库一批植物。先走单事务批量插入；失败后回退逐条
// 插入并保留“跳过失败行”的原有语义。
func (s *ImportService) createPlantBatch(batch []*models.Plant) ([]uint, int) {
	if len(batch) == 0 {
		return nil, 0
	}
	if db := repositories.DB; db != nil {
		if err := db.Transaction(func(tx *gorm.DB) error {
			return tx.CreateInBatches(batch, len(batch)).Error
		}); err == nil {
			ids := make([]uint, len(batch))
			for i, p := range batch {
				ids[i] = p.ID
			}
			return ids, 0
		}
	}
	var ids []uint
	skipped := 0
	for _, p := range batch {
		if err := s.plants.Create(p); err != nil {
			skipped++
			continue
		}
		ids = append(ids, p.ID)
	}
	return ids, skipped
}

// loadRoomIndex 一次载入全部房间并建立名称索引，避免导入循环里逐行查库
func (s *ImportService) loadRoomIndex() (map[string]*models.Room, error) {
	rooms, err := s.rooms.List()
	if err != nil {
		return nil, err
	}
	byName := make(map[string]*models.Room, len(rooms))
	for i := range rooms {
		byName[rooms[i].Name] = &rooms[i]
	}
	return byName, nil
}

// ---------- 任务 CSV ----------

// PreviewTasks 解析任务 CSV，返回预览（按植物名匹配）
// 表头示例：plant,type,intervalDays,title,startDate
// type 取值：water(浇水) / fertilize(施肥) / repot(换盆) / prune(修剪) / other(其他)
func (s *ImportService) PreviewTasks(content string) (*models.ImportPreview, error) {
	r := newCSVReader(content)
	header, err := r.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("文件至少包含表头与一行数据")
	}
	if err != nil {
		return nil, fmt.Errorf("CSV 解析失败: %w", err)
	}
	plantIdx := columnIndex(header, "plant", "植物", "植物名")
	typeIdx := columnIndex(header, "type", "类型", "任务类型")
	intervalIdx := columnIndex(header, "intervalDays", "interval", "周期", "间隔天数")
	titleIdx := columnIndex(header, "title", "标题", "名称")
	startIdx := columnIndex(header, "startDate", "start", "开始日期")

	plants, err := s.plants.List(0)
	if err != nil {
		return nil, err
	}
	plantByName := make(map[string]models.Plant, len(plants))
	for _, p := range plants {
		plantByName[strings.ToLower(p.Name)] = p
	}

	preview := &models.ImportPreview{Kind: "tasks", Rows: make([]models.ImportRow, 0, previewPrealloc(content))}
	line := 0
	for {
		row, rerr := r.Read()
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return nil, fmt.Errorf("CSV 解析失败: %w", rerr)
		}
		line++
		plantName := cell(row, plantIdx)
		typeRaw := strings.ToLower(cell(row, typeIdx))
		intervalRaw := cell(row, intervalIdx)
		titleRaw := cell(row, titleIdx)
		startRaw := cell(row, startIdx)

		if plantName == "" || typeRaw == "" {
			preview.Invalid++
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: models.ImportError, Reason: "缺少植物名或任务类型",
			})
			continue
		}
		taskType, ok := normalizeTaskType(typeRaw)
		if !ok {
			preview.Invalid++
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: models.ImportError, Reason: "未知任务类型: " + typeRaw,
			})
			continue
		}
		interval, err := strconv.Atoi(intervalRaw)
		if err != nil || interval <= 0 {
			preview.Invalid++
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: models.ImportError, Reason: "周期(intervalDays)需为正整数: " + intervalRaw,
			})
			continue
		}
		if startRaw != "" {
			if _, perr := time.Parse("2006-01-02", startRaw); perr != nil {
				preview.Invalid++
				appendPreviewRow(preview, models.ImportRow{
					Line: line, Status: models.ImportError, Reason: "开始日期格式应为 YYYY-MM-DD: " + startRaw,
				})
				continue
			}
		}

		p, found := plantByName[strings.ToLower(plantName)]
		status := models.ImportOK
		reason := ""
		if !found {
			status = models.ImportError
			reason = "未找到植物「" + plantName + "」"
			preview.Invalid++
		} else {
			preview.Valid++
		}
		if len(preview.Rows) < maxImportPreviewRows {
			appendPreviewRow(preview, models.ImportRow{
				Line: line, Status: status, Reason: reason,
				Data: map[string]any{
					"plantName":    plantName,
					"plantId":      p.ID,
					"type":         taskType,
					"title":        titleRaw,
					"intervalDays": interval,
					"startDate":    startRaw,
				},
			})
		}
	}
	if line == 0 {
		return nil, fmt.Errorf("文件至少包含表头与一行数据")
	}
	total := preview.Valid + preview.Invalid
	preview.Summary = fmt.Sprintf("共解析 %d 条任务，其中 %d 行可导入、%d 行错误。", total, preview.Valid, preview.Invalid)
	if total > len(preview.Rows) {
		preview.Summary += fmt.Sprintf("仅展示前 %d 行明细。", len(preview.Rows))
	}
	return preview, nil
}

// ConfirmTasks 确认落库任务
func (s *ImportService) ConfirmTasks(preview *models.ImportPreview, accepted []int) (*models.ImportResult, error) {
	acceptSet := toSet(accepted)
	res := &models.ImportResult{Kind: "tasks"}
	batch := make([]*models.Task, 0, importBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ids, skipped := s.createTaskBatch(batch)
		res.Created += len(ids)
		res.Skipped += skipped
		res.TaskIDs = append(res.TaskIDs, ids...)
		batch = batch[:0]
	}
	for _, r := range preview.Rows {
		if r.Status != models.ImportOK {
			res.Skipped++
			continue
		}
		if len(acceptSet) > 0 && !acceptSet[r.Line] {
			res.Skipped++
			continue
		}
		m := r.Data.(map[string]any)
		plantID := m["plantId"].(uint)
		taskType := m["type"].(string)
		interval := m["intervalDays"].(int)
		title, _ := m["title"].(string)
		startRaw, _ := m["startDate"].(string)

		now := time.Now()
		var startDate time.Time
		if startRaw != "" {
			startDate, _ = time.Parse("2006-01-02", startRaw)
		} else {
			startDate = now
		}
		nextDue := startDate.AddDate(0, 0, interval)
		task := &models.Task{
			PlantID:          plantID,
			Type:             taskType,
			Title:            title,
			IntervalDays:     interval,
			BaseIntervalDays: interval,
			NextDue:          nextDue,
			Active:           true,
		}
		batch = append(batch, task)
		if len(batch) >= importBatchSize {
			flush()
		}
	}
	flush()
	res.Message = fmt.Sprintf("成功创建 %d 条任务，跳过 %d 行。", res.Created, res.Skipped)
	return res, nil
}

// createTaskBatch 批量落库一批任务；事务失败后回退逐条插入并保留跳过语义
func (s *ImportService) createTaskBatch(batch []*models.Task) ([]uint, int) {
	if len(batch) == 0 {
		return nil, 0
	}
	if db := repositories.DB; db != nil {
		if err := db.Transaction(func(tx *gorm.DB) error {
			return tx.CreateInBatches(batch, len(batch)).Error
		}); err == nil {
			ids := make([]uint, len(batch))
			for i, t := range batch {
				ids[i] = t.ID
			}
			return ids, 0
		}
	}
	var ids []uint
	skipped := 0
	for _, t := range batch {
		if err := s.tasks.Create(t); err != nil {
			skipped++
			continue
		}
		ids = append(ids, t.ID)
	}
	return ids, skipped
}

// ---------- 模板复制 ----------

// PreviewTemplate 预览：把来源植物的任务配置复制到目标植物
func (s *ImportService) PreviewTemplate(sourceID uint, targetIDs []uint) (*models.ImportPreview, error) {
	if len(targetIDs) == 0 {
		return nil, fmt.Errorf("请选择至少一株目标植物")
	}
	sourcePlant, err := s.plants.Get(sourceID)
	if err != nil {
		return nil, fmt.Errorf("来源植物不存在: %w", err)
	}
	sourceTasks, err := s.tasks.List("", false, sourceID)
	if err != nil {
		return nil, err
	}
	preview := &models.ImportPreview{Kind: "template"}
	for _, tid := range targetIDs {
		target, err := s.plants.Get(tid)
		if err != nil {
			preview.Rows = append(preview.Rows, models.ImportRow{
				Line: int(tid), Status: models.ImportError, Reason: "目标植物不存在", Data: map[string]any{"targetId": tid},
			})
			preview.Invalid++
			continue
		}
		rowData := map[string]any{
			"targetId":   tid,
			"targetName": target.Name,
			"sourceName": sourcePlant.Name,
			"taskCount":  len(sourceTasks),
		}
		status := models.ImportOK
		reason := ""
		if len(sourceTasks) == 0 {
			status = models.ImportWarning
			reason = "来源暂无任务可复制"
		}
		preview.Rows = append(preview.Rows, models.ImportRow{Line: int(tid), Status: status, Reason: reason, Data: rowData})
		if status != models.ImportError {
			preview.Valid++
		}
	}
	preview.Summary = fmt.Sprintf("将为 %d 株目标植物复制 %d 条任务模板。", preview.Valid, len(sourceTasks))
	return preview, nil
}

// ConfirmTemplate 执行模板复制
func (s *ImportService) ConfirmTemplate(sourceID uint, targetIDs []uint) (*models.ImportResult, error) {
	sourceTasks, err := s.tasks.List("", false, sourceID)
	if err != nil {
		return nil, err
	}
	res := &models.ImportResult{Kind: "template"}
	batch := make([]*models.Task, 0, importBatchSize)
	flush := func() {
		if len(batch) == 0 {
			return
		}
		ids, skipped := s.createTaskBatch(batch)
		res.Created += len(ids)
		res.Skipped += skipped
		res.TaskIDs = append(res.TaskIDs, ids...)
		batch = batch[:0]
	}
	for _, tid := range targetIDs {
		target, err := s.plants.Get(tid)
		if err != nil {
			res.Skipped++
			continue
		}
		for _, st := range sourceTasks {
			now := time.Now()
			nextDue := now.AddDate(0, 0, st.IntervalDays)
			task := &models.Task{
				PlantID:          target.ID,
				Type:             st.Type,
				Title:            st.Title,
				IntervalDays:     st.IntervalDays,
				BaseIntervalDays: st.IntervalDays,
				NextDue:          nextDue,
				Active:           true,
			}
			batch = append(batch, task)
			if len(batch) >= importBatchSize {
				flush()
			}
		}
	}
	flush()
	res.Message = fmt.Sprintf("成功复制 %d 条任务到 %d 株植物，跳过 %d 项。", res.Created, len(targetIDs), res.Skipped)
	return res, nil
}

// ---------- 辅助 ----------

func joinReason(base, extra string) string {
	if base == "" {
		return extra
	}
	return base + "；" + extra
}

func toSet(accepted []int) map[int]bool {
	if len(accepted) == 0 {
		return nil
	}
	m := map[int]bool{}
	for _, a := range accepted {
		m[a] = true
	}
	return m
}

func optStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// ensureRoom 按名称查找房间，不存在则创建
func (s *ImportService) ensureRoom(name string) (*models.Room, error) {
	rooms, err := s.rooms.List()
	if err != nil {
		return nil, err
	}
	for i := range rooms {
		if rooms[i].Name == name {
			return &rooms[i], nil
		}
	}
	room := &models.Room{Name: name}
	if err := s.rooms.Create(room); err != nil {
		return nil, err
	}
	return room, nil
}

// normalizeTaskType 将用户输入的任务类型归一化为系统常量
// 系统支持：water(浇水) / fertilize(施肥) / mist(喷雾) / repot(换盆) / prune(修剪) / clean(清理) / pesticide(除虫) / other(其他)
func normalizeTaskType(raw string) (string, bool) {
	switch raw {
	case TaskTypeWater, "浇水":
		return TaskTypeWater, true
	case TaskTypeFertilize, "施肥":
		return TaskTypeFertilize, true
	case TaskTypeMist, "喷雾":
		return TaskTypeMist, true
	case TaskTypeRepot, "换盆":
		return TaskTypeRepot, true
	case TaskTypePrune, "修剪":
		return TaskTypePrune, true
	case TaskTypeClean, "清理":
		return TaskTypeClean, true
	case TaskTypePesticide, "除虫":
		return TaskTypePesticide, true
	case TaskTypeOther, "其他":
		return TaskTypeOther, true
	}
	return "", false
}
