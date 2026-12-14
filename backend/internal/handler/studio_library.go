package handler

import (
	"encoding/json"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

func (h *StudioHandler) ResumeVideo(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		response.NotFound(c, "未找到任务")
		return
	}
	j := &studioJob{h: h, id: id.String(), dir: filepath.Join(h.root, id.String())}
	var raw []byte
	ctx := c.Request.Context()
	if h.db.QueryRowContext(ctx, `SELECT summary FROM studio_generations WHERE id=$1 AND user_id=$2 AND kind='video' AND summary->>'resumable'='true'`, j.id, uid).Scan(&raw) != nil || json.Unmarshal(raw, &j.info) != nil || !j.restoreCheckpoint() || !j.checkpoint.Sent || (j.checkpoint.Task == "" && j.checkpoint.URL == "") {
		response.NotFound(c, "没有可恢复的视频任务")
		return
	}
	if j.checkpoint.Base != "http://studio.local/v1" {
		var relay struct{ Base, Key string }
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
		if c.ShouldBindJSON(&relay) != nil || relay.Base != j.checkpoint.Base || relay.Key == "" {
			response.BadRequest(c, "请切换回原来的中转站并填写密钥")
			return
		}
		j.checkpoint.RelayKey = relay.Key
	}
	j.meta.Owner = uid
	j.info.State = "queued"
	j.info.Resumable = false
	j.info.Message = ""
	data, _ := json.Marshal(j.info)
	res, e := h.db.ExecContext(ctx, `UPDATE studio_generations SET summary=$3 WHERE id=$1 AND user_id=$2 AND summary->>'resumable'='true'`, j.id, uid, string(data))
	if e != nil {
		studioError(c)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		response.Error(c, 409, "任务已恢复")
		return
	}
	// A previous download link can have expired. Query the same task for a fresh one.
	if j.checkpoint.Task != "" {
		j.checkpoint.URL = ""
	}
	if j.persist() != nil {
		_, _ = h.db.ExecContext(ctx, `UPDATE studio_generations SET summary=$3 WHERE id=$1 AND user_id=$2 AND summary->>'state'='queued'`, j.id, uid, string(raw))
		studioError(c)
		return
	}
	h.enqueue(j)
	response.Accepted(c, true)
}
func (h *StudioHandler) Categories(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	rows, e := h.db.QueryContext(c.Request.Context(), "SELECT DISTINCT category FROM studio_generations WHERE user_id=$1 AND category<>'' ORDER BY category", uid)
	if e != nil {
		studioError(c)
		return
	}
	defer rows.Close()
	list := []string{}
	for rows.Next() {
		var name string
		if rows.Scan(&name) != nil {
			studioError(c)
			return
		}
		list = append(list, name)
	}
	if rows.Err() != nil {
		studioError(c)
		return
	}
	response.Success(c, list)
}
func (h *StudioHandler) Organize(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	var input struct {
		IDs      []string
		Favorite *bool
		Category *string
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16384)
	if c.ShouldBindJSON(&input) != nil || len(input.IDs) < 1 || len(input.IDs) > 100 || (input.Favorite == nil && input.Category == nil) {
		response.BadRequest(c, "请先选择作品")
		return
	}
	for _, id := range input.IDs {
		if uuid.Validate(id) != nil {
			response.BadRequest(c, "作品编号无效")
			return
		}
	}
	if input.Category != nil {
		*input.Category = strings.TrimSpace(*input.Category)
		if utf8.RuneCountInString(*input.Category) > 60 {
			response.BadRequest(c, "分类名称最多 60 个字")
			return
		}
	}
	ctx := c.Request.Context()
	tx, e := h.db.BeginTx(ctx, nil)
	if e != nil {
		studioError(c)
		return
	}
	defer tx.Rollback()
	res, e := tx.ExecContext(ctx, `UPDATE studio_generations SET favorite=coalesce($3::boolean,favorite),category=coalesce($4::text,category) WHERE user_id=$1 AND id=ANY($2::uuid[])`, uid, pq.Array(input.IDs), input.Favorite, input.Category)
	if e != nil {
		studioError(c)
		return
	}
	if n, _ := res.RowsAffected(); n != int64(len(input.IDs)) {
		response.NotFound(c, "部分作品不存在")
		return
	}
	if tx.Commit() != nil {
		studioError(c)
		return
	}
	response.Success(c, true)
}

// CacheBilling returns only the caller's settled request data. The baseline is
// the ordinary input rate on that very request, not today's model price.
func (h *StudioHandler) CacheBilling(c *gin.Context) {
	uid, ok := studioScope(c, false)
	if !ok {
		return
	}
	ids := strings.Split(c.Query("ids"), ",")
	if len(ids) > 60 {
		response.BadRequest(c, "一次最多查询 60 条记录")
		return
	}
	for i, id := range ids {
		if uuid.Validate(id) != nil {
			response.BadRequest(c, "请求编号无效")
			return
		}
		ids[i] = "client:" + id
	}
	rows, err := h.db.QueryContext(c.Request.Context(), `SELECT request_id,actual_cost,
 CASE WHEN cache_read_tokens=0 THEN 0
 WHEN billing_type=0 AND coalesce(billing_mode,'token')='token' AND input_tokens>0 AND input_cost>0
 AND image_input_tokens=0 AND cache_creation_tokens=0 AND NOT long_context_billing_applied
 AND abs(actual_cost-total_cost*rate_multiplier)<0.000001
 THEN greatest(0,(input_cost/input_tokens*cache_read_tokens-cache_read_cost)*rate_multiplier) ELSE NULL END
 FROM usage_logs WHERE user_id=$1 AND request_id=ANY($2::text[])`, uid, pq.Array(ids))
	if err != nil {
		studioError(c)
		return
	}
	defer rows.Close()
	results := gin.H{}
	for rows.Next() {
		var id string
		var actual float64
		var saved *float64
		if rows.Scan(&id, &actual, &saved) != nil {
			studioError(c)
			return
		}
		results[strings.TrimPrefix(id, "client:")] = gin.H{"actual": actual, "saved": saved}
	}
	if rows.Err() != nil {
		studioError(c)
		return
	}
	response.Success(c, results)
}
