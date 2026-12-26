package api

import (
	"encoding/csv"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/acdc-awa/xpanel/internal/models"
	"github.com/acdc-awa/xpanel/internal/pkg/util"
)

const (
	auditListDetailCap = 8 * 1024 // 列表接口单条 detail 截断（完整内容走 GET /:id）
	auditExportMaxRows = 50000    // 单次导出上限：超限提示缩小时间窗
)

// splitAuditFilterValues 解析查询参数中的多值筛选（同时兼容重复参数 ?k=a&k=b 与逗号分隔 ?k=a,b）。
func splitAuditFilterValues(c *gin.Context, key string) []string {
	raws := c.QueryArray(key)
	if len(raws) == 0 {
		return nil
	}
	out := make([]string, 0, len(raws))
	seen := make(map[string]bool, len(raws))
	for _, raw := range raws {
		for _, part := range strings.Split(raw, ",") {
			v := strings.TrimSpace(part)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func splitAuditIntFilterValues(c *gin.Context, key string, allowZero bool) []int {
	parts := splitAuditFilterValues(c, key)
	if len(parts) == 0 {
		return nil
	}
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			continue
		}
		if allowZero {
			if v >= 0 {
				out = append(out, v)
			}
		} else if v > 0 {
			out = append(out, v)
		}
	}
	return out
}

func applyAuditInFilter(q *gorm.DB, col string, vals []string, exclude bool) *gorm.DB {
	if len(vals) == 0 {
		return q
	}
	if exclude {
		return q.Where("("+col+" IS NULL OR "+col+" NOT IN ?)", vals)
	}
	if len(vals) == 1 {
		return q.Where(col+" = ?", vals[0])
	}
	return q.Where(col+" IN ?", vals)
}

func applyAuditIntInFilter(q *gorm.DB, col string, vals []int, exclude bool) *gorm.DB {
	if len(vals) == 0 {
		return q
	}
	if exclude {
		return q.Where("("+col+" IS NULL OR "+col+" NOT IN ?)", vals)
	}
	if len(vals) == 1 {
		return q.Where(col+" = ?", vals[0])
	}
	return q.Where(col+" IN ?", vals)
}

// buildAuditQuery 组装列表/导出共用的结构化 SQL 筛选条件（唯一入口，避免两处口径漂移）。
// 关键词筛选因需对齐前端渲染出的中文标题与摘要，统一由 queryAuditLogs 走 matchAuditKeyword 处理。
// 离散字段均支持对应的 exclude_* 反选参数（重复参数或逗号分隔均可）。
func (d *Deps) buildAuditQuery(c *gin.Context) *gorm.DB {
	q := d.DB.Model(&models.AuditLog{})

	// 1. action 筛选
	q = applyAuditInFilter(q, "action", splitAuditFilterValues(c, "action"), false)
	q = applyAuditInFilter(q, "action", splitAuditFilterValues(c, "exclude_action"), true)

	// 2. 模块分类筛选：按写入时落库的 category 列匹配（单源见 models.AuditCategory）。
	q = applyAuditInFilter(q, "category", splitAuditFilterValues(c, "category"), false)
	q = applyAuditInFilter(q, "category", splitAuditFilterValues(c, "exclude_category"), true)

	// 3. 操作人筛选
	q = applyAuditIntInFilter(q, "operator_id", splitAuditIntFilterValues(c, "operator_id", false), false)
	q = applyAuditIntInFilter(q, "operator_id", splitAuditIntFilterValues(c, "exclude_operator_id", false), true)
	q = applyAuditInFilter(q, "operator_type", splitAuditFilterValues(c, "operator_type"), false)
	q = applyAuditInFilter(q, "operator_type", splitAuditFilterValues(c, "exclude_operator_type"), true)
	q = applyAuditInFilter(q, "operator_name", splitAuditFilterValues(c, "operator_name"), false)
	q = applyAuditInFilter(q, "operator_name", splitAuditFilterValues(c, "exclude_operator_name"), true)

	// 4. 来源 IP 筛选（支持精确匹配与多 IP 排除，如查找异常登录 IP）
	q = applyAuditInFilter(q, "ip", splitAuditFilterValues(c, "ip"), false)
	q = applyAuditInFilter(q, "ip", splitAuditFilterValues(c, "exclude_ip"), true)

	// 5. 目标筛选（v5 新增）
	q = applyAuditInFilter(q, "target_type", splitAuditFilterValues(c, "target_type"), false)
	q = applyAuditInFilter(q, "target_type", splitAuditFilterValues(c, "exclude_target_type"), true)
	q = applyAuditIntInFilter(q, "target_id", splitAuditIntFilterValues(c, "target_id", false), false)
	q = applyAuditIntInFilter(q, "target_id", splitAuditIntFilterValues(c, "exclude_target_id", false), true)

	// 6. 结果筛选（v5 新增）：status 精确值，或用 result=success|fail 粗筛（均支持 exclude_* 反选）
	q = applyAuditIntInFilter(q, "status", splitAuditIntFilterValues(c, "status", true), false)
	q = applyAuditIntInFilter(q, "status", splitAuditIntFilterValues(c, "exclude_status", true), true)
	for _, r := range splitAuditFilterValues(c, "result") {
		switch strings.ToLower(r) {
		case "success":
			q = q.Where("status >= 200 AND status < 400")
		case "fail":
			q = q.Where("status >= 400")
		}
	}
	for _, r := range splitAuditFilterValues(c, "exclude_result") {
		switch strings.ToLower(r) {
		case "success":
			q = q.Where("(status < 200 OR status >= 400)")
		case "fail":
			q = q.Where("status < 400")
		}
	}

	// 7. 时间范围筛选（入库与查询统一为 UTC：进程本地时区已在 main 固定为 UTC，
	//    存量非 UTC 时间戳由 models.NormalizeTimesToUTC 在启动迁移时归一）
	if st := strings.TrimSpace(c.Query("start_time")); st != "" {
		if t, err := time.Parse(time.RFC3339, st); err == nil {
			q = q.Where("created_at >= ?", t.UTC())
		}
	}
	if et := strings.TrimSpace(c.Query("end_time")); et != "" {
		if t, err := time.Parse(time.RFC3339, et); err == nil {
			q = q.Where("created_at <= ?", t.UTC())
		}
	}
	return q
}

// queryAuditLogs 统一执行审计日志筛选（列表与导出共用，保证口径一致）。
//   - 无 keyword：直接走 SQL COUNT + OFFSET/LIMIT，零额外开销；
//   - 有 keyword：流式扫描候选行并调用 matchAuditKeyword（直接复用前端同款 title/summary 翻译）。
//
// 当 maxTotal > 0 且命中总数超过 maxTotal 时立即中止并返回 exceeded=true（供导出防爆）。
func (d *Deps) queryAuditLogs(c *gin.Context, offset, limit, maxTotal int) (list []models.AuditLog, total int64, exceeded bool, err error) {
	q := d.buildAuditQuery(c)
	kw := strings.ToLower(strings.TrimSpace(c.Query("keyword")))
	if kw == "" {
		if err = q.Count(&total).Error; err != nil {
			return nil, 0, false, err
		}
		if maxTotal > 0 && total > int64(maxTotal) {
			return nil, total, true, nil
		}
		err = q.Order("id DESC").Offset(offset).Limit(limit).Find(&list).Error
		return list, total, false, err
	}

	rows, err := q.Order("id DESC").Rows()
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()

	list = make([]models.AuditLog, 0, limit)
	for rows.Next() {
		var row models.AuditLog
		if err = d.DB.ScanRows(rows, &row); err != nil {
			return nil, 0, false, err
		}
		if !matchAuditKeyword(row, kw) {
			continue
		}
		total++
		if maxTotal > 0 && total > int64(maxTotal) {
			return nil, total, true, nil
		}
		if total > int64(offset) && len(list) < limit {
			list = append(list, row)
		}
	}
	if err = rows.Err(); err != nil {
		return nil, 0, false, err
	}
	return list, total, false, nil
}

// truncateAuditDetail 列表用截断：超过 cap 时按 rune 边界切，避免切出半个汉字。
func truncateAuditDetail(s string) (string, bool) {
	if len(s) <= auditListDetailCap {
		return s, false
	}
	cut := auditListDetailCap
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut <= 0 {
		cut = auditListDetailCap
	}
	return s[:cut], true
}

// AuditLogView 审计列表/详情对外结构（列表与单条共用，避免字段漂移）。
type AuditLogView struct {
	ID              uint64    `json:"id"`
	OperatorType    string    `json:"operator_type"`
	OperatorID      uint64    `json:"operator_id"`
	OperatorName    string    `json:"operator_name"`
	Action          string    `json:"action"`
	Category        string    `json:"category"`
	CategoryLabel   string    `json:"category_label"`
	TargetType      string    `json:"target_type"`
	TargetID        uint64    `json:"target_id"`
	TargetName      string    `json:"target_name"`
	Status          int       `json:"status"`
	Detail          string    `json:"detail"`
	DetailTruncated bool      `json:"detail_truncated,omitempty"`
	IP              string    `json:"ip"`
	CreatedAt       time.Time `json:"created_at"`
}

// toAuditLogView 行 → 对外结构；truncate 控制是否对 detail 做列表级截断。
func (d *Deps) toAuditLogView(l models.AuditLog, operatorFallback string, truncate bool) AuditLogView {
	cat := auditCategoryOr(l.Category, l.Action)
	detail := l.Detail
	truncated := false
	if truncate {
		detail, truncated = truncateAuditDetail(detail)
	}
	return AuditLogView{
		ID: l.ID, OperatorType: l.OperatorType, OperatorID: l.OperatorID,
		OperatorName:  auditOperatorName(l.OperatorName, operatorFallback),
		Action:        l.Action,
		Category:      cat,
		CategoryLabel: models.AuditCategoryLabel(cat),
		TargetType:    l.TargetType, TargetID: l.TargetID, TargetName: l.TargetName,
		Status: l.Status, Detail: detail, DetailTruncated: truncated,
		IP: l.IP, CreatedAt: l.CreatedAt,
	}
}

// auditOperatorFallback 批量补历史行的操作人邮箱（仅快照为空时用；含软删用户）。
func (d *Deps) auditOperatorFallback(list []models.AuditLog) map[uint64]string {
	ids := make([]uint64, 0, len(list))
	seen := make(map[uint64]bool, len(list))
	for _, l := range list {
		if l.OperatorID != 0 && l.OperatorName == "" && !seen[l.OperatorID] {
			seen[l.OperatorID] = true
			ids = append(ids, l.OperatorID)
		}
	}
	out := make(map[uint64]string, len(ids))
	if len(ids) == 0 {
		return out
	}
	var operators []models.User
	if err := d.DB.Unscoped().Select("id", "email").Where("id IN ?", ids).Find(&operators).Error; err == nil {
		for _, u := range operators {
			out[u.ID] = u.Email
		}
	}
	return out
}

// AdminAuditLogs GET /api/v1/admin/audit-logs —— 审计日志（分页）。
func (d *Deps) AdminAuditLogs(c *gin.Context) {
	page := atoiDefault(c.Query("page"), 1)
	size := atoiDefault(c.Query("size"), 20)
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 100 {
		size = 20
	}
	list, total, _, err := d.queryAuditLogs(c, (page-1)*size, size, 0)
	if err != nil {
		util.ServerError(c, "查询失败")
		return
	}

	// 操作人显示名优先读写入时快照（operator_name 列）：改邮箱/删号都不会改写历史行。
	fallback := d.auditOperatorFallback(list)
	items := make([]AuditLogView, 0, len(list))
	for _, l := range list {
		items = append(items, d.toAuditLogView(l, fallback[l.OperatorID], true))
	}
	util.OK(c, gin.H{"total": total, "page": page, "size": size, "items": items})
}

// AdminAuditLogDetail GET /api/v1/admin/audit-logs/:id —— 单条完整 detail（列表截断后的全文）。
func (d *Deps) AdminAuditLogDetail(c *gin.Context) {
	id := uint64(atoiDefault(c.Param("id"), 0))
	if id == 0 {
		util.BadRequest(c, "无效的 ID")
		return
	}
	var row models.AuditLog
	if err := d.DB.First(&row, id).Error; err != nil {
		util.Fail(c, 404, "日志不存在")
		return
	}
	fallback := ""
	if row.OperatorName == "" && row.OperatorID > 0 {
		var u models.User
		if err := d.DB.Unscoped().Select("id", "email").First(&u, row.OperatorID).Error; err == nil {
			fallback = u.Email
		}
	}
	util.OK(c, d.toAuditLogView(row, fallback, false))
}

// AdminExportAuditLogs GET /api/v1/admin/audit-logs/export —— 按当前筛选导出 CSV。
// 上限 50000 行：超限不静默截断，直接提示缩小时间窗（导出一份不完整的取证材料比拒绝导出更危险）。
func (d *Deps) AdminExportAuditLogs(c *gin.Context) {
	list, _, exceeded, err := d.queryAuditLogs(c, 0, auditExportMaxRows, auditExportMaxRows)
	if err != nil {
		util.ServerError(c, "查询失败")
		return
	}
	if exceeded {
		util.BadRequest(c, fmt.Sprintf("匹配结果超过单次导出上限 %d 条，请缩小时间范围或补充筛选条件", auditExportMaxRows))
		return
	}

	fallback := d.auditOperatorFallback(list)
	filename := "audit-logs-" + time.Now().UTC().Format("20060102-150405") + ".csv"
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)
	_, _ = c.Writer.Write([]byte("\ufeff")) // UTF-8 BOM：让 Excel 直接识别中文
	w := csv.NewWriter(c.Writer)
	_ = w.Write([]string{"时间(UTC)", "分类", "操作人", "操作", "目标类型", "目标", "结果", "IP", "详情"})
	for _, l := range list {
		_ = w.Write(auditCSVRow(l, fallback[l.OperatorID]))
	}
	w.Flush()

	// 导出本身不写审计：它是只读动作（不改任何数据），记下来只会让「谁看了一眼日志」
	// 淹没真正的配置变更（2026-11-16 精简）。要看导出行为请走访问日志。
}

// auditCSVRow 单行 CSV。身份列沿用列表口径「名字 #id」：同名/同邮箱重建后只能靠 id 区分，
// 只写名字会让导出材料在「删了又建」的场景里失去唯一性。
func auditCSVRow(l models.AuditLog, operatorFallback string) []string {
	cat := auditCategoryOr(l.Category, l.Action)
	return []string{
		l.CreatedAt.UTC().Format("2006-01-02 15:04:05"),
		models.AuditCategoryLabel(cat),
		auditIdentityCell(auditOperatorName(l.OperatorName, operatorFallback), l.OperatorID),
		l.Action,
		l.TargetType,
		auditIdentityCell(l.TargetName, l.TargetID),
		strconv.Itoa(l.Status),
		l.IP,
		l.Detail,
	}
}

// auditIdentityCell 把「显示名 + 主键」拼成一个单元格；没有名字时至少留 #id。
func auditIdentityCell(name string, id uint64) string {
	switch {
	case name == "" && id > 0:
		return "#" + strconv.FormatUint(id, 10)
	case name != "" && id > 0:
		return name + " #" + strconv.FormatUint(id, 10)
	default:
		return name
	}
}

// auditCategoryOr 优先使用落库分类；空值（旧行/异常）按 action 现算，不返回空分类。
func auditCategoryOr(category, action string) string {
	if category != "" {
		return category
	}
	return models.AuditCategory(action)
}

// auditOperatorName 快照优先，缺失时用实时查询结果兜底（仅遗留行会走到）。
func auditOperatorName(snapshot, fallback string) string {
	if snapshot != "" {
		return snapshot
	}
	return fallback
}
