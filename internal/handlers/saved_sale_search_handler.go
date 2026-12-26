package handlers

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const savedSearchLimit = 25

type SavedSaleSearchHandler struct{ db *database.DB }

func NewSavedSaleSearchHandler(db *database.DB) *SavedSaleSearchHandler {
	return &SavedSaleSearchHandler{db: db}
}

type savedSaleSearch struct {
	ID           string   `json:"id,omitempty"`
	Query        string   `json:"query" binding:"max=120"`
	CategoryID   *string  `json:"category_id" binding:"omitempty,uuid"`
	CategoryName *string  `json:"category_name,omitempty"`
	FreeOnly     bool     `json:"free_only"`
	DiscountOnly bool     `json:"discount_only"`
	Latitude     *float64 `json:"latitude" binding:"omitempty,min=-90,max=90"`
	Longitude    *float64 `json:"longitude" binding:"omitempty,min=-180,max=180"`
	RadiusKm     *float64 `json:"radius_km" binding:"omitempty,gt=0,max=200"`
	MinPrice     *float64 `json:"min_price" binding:"omitempty,min=0"`
	MaxPrice     *float64 `json:"max_price" binding:"omitempty,min=0"`
	Currency     *string  `json:"currency" binding:"omitempty,oneof=AFN USD"`
	Locale       string   `json:"locale" binding:"omitempty,oneof=en fa ps"`
}

func (h *SavedSaleSearchHandler) List(c *gin.Context) {
	rows, err := h.db.Pool.Query(c.Request.Context(), `
		SELECT s.id, s.query, s.category_id, sc.name, s.free_only, s.discount_only,
		       s.latitude, s.longitude, s.radius_km, s.locale, s.min_price, s.max_price, s.currency
		FROM saved_sale_searches s LEFT JOIN sell_categories sc ON sc.id=s.category_id
		WHERE s.user_id=$1 ORDER BY s.created_at DESC`, c.GetString("user_id"))
	if err != nil {
		utils.SendInternalServerError(c, "Unable to load saved searches", err)
		return
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (savedSaleSearch, error) {
		var item savedSaleSearch
		err := row.Scan(&item.ID, &item.Query, &item.CategoryID, &item.CategoryName,
			&item.FreeOnly, &item.DiscountOnly, &item.Latitude, &item.Longitude, &item.RadiusKm, &item.Locale,
			&item.MinPrice, &item.MaxPrice, &item.Currency)
		return item, err
	})
	if err != nil {
		utils.SendInternalServerError(c, "Unable to load saved searches", err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Saved searches", items)
}

func (h *SavedSaleSearchHandler) Create(c *gin.Context) {
	var item savedSaleSearch
	if err := c.ShouldBindJSON(&item); err != nil {
		utils.SendBadRequest(c, "Invalid search filters", err)
		return
	}
	item.Query = strings.TrimSpace(item.Query)
	if item.Locale == "" {
		item.Locale = "en"
	}
	if item.MinPrice != nil && item.MaxPrice != nil && *item.MinPrice > *item.MaxPrice {
		utils.SendBadRequest(c, "Minimum price cannot exceed maximum price", utils.ErrValidation)
		return
	}
	if (item.MinPrice != nil || item.MaxPrice != nil) != (item.Currency != nil) {
		utils.SendBadRequest(c, "A price range needs a currency", utils.ErrValidation)
		return
	}
	if (item.Latitude != nil) != (item.RadiusKm != nil) || (item.Longitude != nil) != (item.RadiusKm != nil) {
		utils.SendBadRequest(c, "A nearby search needs a location and radius", utils.ErrValidation)
		return
	}
	if item.Query == "" && item.CategoryID == nil && !item.FreeOnly && !item.DiscountOnly && item.RadiusKm == nil && item.MinPrice == nil && item.MaxPrice == nil {
		utils.SendBadRequest(c, "Enter a search or choose a filter", utils.ErrValidation)
		return
	}
	ctx := c.Request.Context()
	userID := c.GetString("user_id")
	tx, err := h.db.Pool.Begin(ctx)
	if err != nil {
		utils.SendInternalServerError(c, "Unable to save search", err)
		return
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var lockedID string
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, userID).Scan(&lockedID); err != nil {
		utils.SendInternalServerError(c, "Unable to save search", err)
		return
	}
	args := []any{userID, item.Query, item.CategoryID, item.FreeOnly, item.DiscountOnly,
		item.Latitude, item.Longitude, item.RadiusKm, item.Locale, item.MinPrice, item.MaxPrice, item.Currency}
	err = tx.QueryRow(ctx, `UPDATE saved_sale_searches SET locale=$9
		WHERE user_id=$1 AND query=$2 AND category_id IS NOT DISTINCT FROM $3
		  AND free_only=$4 AND discount_only=$5 AND latitude IS NOT DISTINCT FROM $6
		  AND longitude IS NOT DISTINCT FROM $7 AND radius_km IS NOT DISTINCT FROM $8
		  AND min_price IS NOT DISTINCT FROM $10 AND max_price IS NOT DISTINCT FROM $11
		  AND currency IS NOT DISTINCT FROM $12
		RETURNING id`, args...).Scan(&item.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO saved_sale_searches
			(user_id, query, category_id, free_only, discount_only, latitude, longitude, radius_km, locale, min_price, max_price, currency)
			SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12 WHERE
			(SELECT count(*) FROM saved_sale_searches WHERE user_id=$1) < $13
			RETURNING id`, append(args, savedSearchLimit)...).Scan(&item.ID)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		utils.SendConflict(c, "Saved search limit reached", utils.ErrConflict)
		return
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			utils.SendBadRequest(c, "Search category is unavailable", utils.ErrValidation)
			return
		}
		utils.SendInternalServerError(c, "Unable to save search", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		utils.SendInternalServerError(c, "Unable to save search", err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Search saved", gin.H{"id": item.ID})
}

func (h *SavedSaleSearchHandler) Delete(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		utils.SendBadRequest(c, "Invalid saved search ID", err)
		return
	}
	if _, err := h.db.Pool.Exec(c.Request.Context(), `DELETE FROM saved_sale_searches WHERE id=$1 AND user_id=$2`, id, c.GetString("user_id")); err != nil {
		utils.SendInternalServerError(c, "Unable to remove saved search", err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Search removed", nil)
}
