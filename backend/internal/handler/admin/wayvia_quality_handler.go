package admin

import (
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (h *AccountHandler) RequireWayviaQuality(c *gin.Context) {
	if adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Forbidden(c, "降智检测仅开放给完整账号管理权限的管理员")
		c.Abort()
		return
	}
	if h.accountTestService == nil || h.accountTestService.Quality() == nil {
		response.InternalError(c, "降智检测模块不可用")
		c.Abort()
	}
}

func qualityRespond(c *gin.Context, data any, err error) {
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, data)
}

func bindQuality(c *gin.Context, in any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)
	if err := c.ShouldBindJSON(in); err != nil {
		response.BadRequest(c, "请求字段无效或内容过长")
		return false
	}
	return true
}

func (h *AccountHandler) QualityInfo(c *gin.Context) {
	response.Success(c, h.accountTestService.Quality().Info())
}

type qualityQuestionInput struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Prompt       string `json:"prompt"`
	Instructions string `json:"instructions"`
	Method       string `json:"method"`
	Expected     string `json:"expected"`
	Source       string `json:"source"`
	Notes        string `json:"notes"`
	Enabled      bool   `json:"enabled"`
}

func (h *AccountHandler) QualityQuestions(c *gin.Context) {
	s := h.accountTestService.Quality()
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodGet {
		questions, err := s.Questions(ctx)
		qualityRespond(c, questions, err)
		return
	}
	var id int64
	if c.Param("id") != "" {
		var ok bool
		id, ok = healthAccountID(c)
		if !ok {
			return
		}
	}
	if c.Request.Method == http.MethodDelete {
		qualityRespond(c, nil, s.DeleteQuestion(ctx, id))
		return
	}
	var in qualityQuestionInput
	if bindQuality(c, &in) {
		result, err := s.SaveQuestion(ctx, id, service.QualityQuestion{
			Name: in.Name, Kind: in.Kind, Prompt: in.Prompt, Instructions: in.Instructions,
			Method: in.Method, Expected: in.Expected, Source: in.Source, Notes: in.Notes, Enabled: in.Enabled,
		})
		qualityRespond(c, result, err)
	}
}

func qualityFilter(c *gin.Context) service.QualityFilter {
	page, size := response.ParsePagination(c)
	return service.QualityFilter{Page: page, Size: size, Search: c.Query("search"), Scope: c.Query("scope"),
		Model: c.Query("model"), Verdict: c.Query("verdict"), Source: c.Query("source")}
}

func (h *AccountHandler) QualityAccounts(c *gin.Context) {
	s := h.accountTestService.Quality()
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodGet {
		h.qualityAccountList(c, false)
		return
	}
	var in struct {
		AccountIDs []int64 `json:"account_ids"`
	}
	if !bindQuality(c, &in) {
		return
	}
	if c.FullPath() == "/api/v1/admin/account-quality/accounts/remove" {
		qualityRespond(c, nil, s.RemoveAccounts(ctx, in.AccountIDs))
		return
	}
	qualityRespond(c, nil, s.AddAccounts(ctx, in.AccountIDs))
}

func (h *AccountHandler) qualityAccountList(c *gin.Context, results bool) {
	f := qualityFilter(c)
	items, total, err := h.accountTestService.Quality().QualityAccountRows(c.Request.Context(), f, results)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, f.Page, f.Size)
}

func (h *AccountHandler) QualityResults(c *gin.Context) { h.qualityAccountList(c, true) }

func (h *AccountHandler) QualityModels(c *gin.Context) {
	if id, ok := healthAccountID(c); ok {
		models, err := h.accountTestService.Quality().Models(c.Request.Context(), id)
		qualityRespond(c, models, err)
	}
}

func (h *AccountHandler) QualityPreview(c *gin.Context) {
	var in struct {
		service.QualitySchedule
		Scheduled bool `json:"scheduled"`
	}
	if bindQuality(c, &in) {
		out, err := h.accountTestService.Quality().Preview(c.Request.Context(), in.QualitySchedule, in.Scheduled)
		qualityRespond(c, out, err)
	}
}

func (h *AccountHandler) QualitySchedule(c *gin.Context) {
	var in service.QualitySchedule
	if bindQuality(c, &in) {
		qualityRespond(c, nil, h.accountTestService.Quality().SaveSchedule(c.Request.Context(), in))
	}
}

func (h *AccountHandler) QualitySubmit(c *gin.Context) {
	var in struct {
		service.QualitySelection
		BatchID uuid.UUID `json:"batch_id"`
	}
	if !bindQuality(c, &in) {
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Forbidden(c, "无法确认操作管理员")
		return
	}
	batch, err := h.accountTestService.Quality().Submit(c.Request.Context(), subject.UserID, in.BatchID, in.QualitySelection)
	if err == nil {
		middleware.SetAuditExtra(c, map[string]any{"batch_id": batch.ID, "request_count": batch.RequestCount})
	}
	qualityRespond(c, batch, err)
}

func (h *AccountHandler) QualityCancel(c *gin.Context) {
	id, err := uuid.Parse(c.Param("batch"))
	if err != nil || id == uuid.Nil {
		response.BadRequest(c, "检测批次标识无效")
		return
	}
	qualityRespond(c, nil, h.accountTestService.Quality().CancelBatch(c.Request.Context(), id))
}

func (h *AccountHandler) QualityHistory(c *gin.Context) {
	id, ok := healthAccountID(c)
	if !ok {
		return
	}
	f := qualityFilter(c)
	items, total, err := h.accountTestService.Quality().History(c.Request.Context(), id, f)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, items, total, f.Page, f.Size)
}

func (h *AccountHandler) QualityRun(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id < 1 {
		response.BadRequest(c, "检测记录 ID 无效")
		return
	}
	s := h.accountTestService.Quality()
	ctx := c.Request.Context()
	if c.Request.Method == http.MethodGet {
		out, err := s.Run(ctx, id)
		qualityRespond(c, out, err)
		return
	}
	var in struct {
		Verdict string `json:"verdict"`
		Note    string `json:"note"`
	}
	if !bindQuality(c, &in) {
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok {
		response.Forbidden(c, "无法确认判定管理员")
		return
	}
	qualityRespond(c, nil, s.Review(ctx, id, subject.UserID, in.Verdict, in.Note))
}
