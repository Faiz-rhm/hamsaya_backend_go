package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/database"
	"go.uber.org/zap"
)

type SavedSearchAdminHandler struct {
	db     *database.DB
	logger *zap.Logger
}

func NewSavedSearchAdminHandler(db *database.DB, logger *zap.Logger) *SavedSearchAdminHandler {
	return &SavedSearchAdminHandler{db: db, logger: logger}
}

func (h *SavedSearchAdminHandler) Stats(c *gin.Context) {
	var stats struct {
		ActiveSearches int64 `json:"active_searches"`
		SearchOwners   int64 `json:"search_owners"`
		Deliveries24h  int64 `json:"deliveries_24h"`
		Deliveries7d   int64 `json:"deliveries_7d"`
	}
	err := h.db.Pool.QueryRow(c.Request.Context(), `
		SELECT (SELECT COUNT(*) FROM saved_sale_searches),
		       (SELECT COUNT(DISTINCT user_id) FROM saved_sale_searches),
		       (SELECT COUNT(*) FROM notifications WHERE type='SAVED_SEARCH_MATCH' AND created_at >= NOW()-INTERVAL '24 hours'),
		       (SELECT COUNT(*) FROM notifications WHERE type='SAVED_SEARCH_MATCH' AND created_at >= NOW()-INTERVAL '7 days')
	`).Scan(&stats.ActiveSearches, &stats.SearchOwners, &stats.Deliveries24h, &stats.Deliveries7d)
	if err != nil {
		h.logger.Error("Failed to load saved-search alert metrics", zap.Error(err))
		utils.SendInternalServerError(c, "Failed to load saved-search alert metrics", err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Saved-search alert metrics retrieved", stats)
}
