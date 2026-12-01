package routes

import (
	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/gin-gonic/gin"
)

func registerWayviaQualityRoutes(admin *gin.RouterGroup, h *handler.Handlers) {
	account := h.Admin.Account
	g := admin.Group("/account-quality", account.RequireWayviaQuality)
	g.GET("/info", account.QualityInfo)
	g.GET("/questions", account.QualityQuestions)
	g.POST("/questions", account.QualityQuestions)
	g.PUT("/questions/:id", account.QualityQuestions)
	g.DELETE("/questions/:id", account.QualityQuestions)
	g.GET("/accounts", account.QualityAccounts)
	g.POST("/accounts", account.QualityAccounts)
	g.POST("/accounts/remove", account.QualityAccounts)
	g.GET("/accounts/:id/models", account.QualityModels)
	g.GET("/accounts/:id/history", account.QualityHistory)
	g.POST("/preview", account.QualityPreview)
	g.PUT("/schedule", account.QualitySchedule)
	g.POST("/batches", account.QualitySubmit)
	g.POST("/batches/:batch/cancel", account.QualityCancel)
	g.GET("/results", account.QualityResults)
	g.GET("/runs/:id", account.QualityRun)
	g.PUT("/runs/:id/review", account.QualityRun)
}
