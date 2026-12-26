package services

import (
	"context"

	"github.com/hamsaya/backend/internal/models"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"
)

// sendSavedSearchMatches sends recent public listings once per user and post.
// The hourly leader and durable delivery record keep retries and overlapping
// searches from producing duplicates.
func (s *EngagementService) sendSavedSearchMatches(ctx context.Context) int {
	if s.notif == nil {
		return 0
	}
	const query = `
		WITH matches AS (
		  SELECT DISTINCT ON (saved.user_id, p.id)
		    saved.user_id, p.id, COALESCE(p.title, '') AS listing_title, saved.locale, p.created_at
		  FROM posts p
		  LEFT JOIN sell_categories sc ON sc.id=p.category_id
		  LEFT JOIN business_profiles b ON b.id=p.business_id
		  JOIN users seller ON seller.id=COALESCE(p.user_id,b.user_id)
		    AND seller.deleted_at IS NULL AND seller.is_active AND seller.shadowbanned_at IS NULL
		  JOIN saved_sale_searches saved ON p.created_at >= saved.created_at
		  JOIN users viewer ON viewer.id=saved.user_id AND viewer.deleted_at IS NULL AND viewer.is_active
		  WHERE p.type='SELL' AND p.status AND NOT p.sold AND p.deleted_at IS NULL
		    AND p.visibility='PUBLIC' AND p.created_at >= NOW() - INTERVAL '2 days'
		    AND (p.expired_at IS NULL OR p.expired_at > NOW())
		    AND saved.user_id <> seller.id
		    AND (saved.category_id IS NULL OR saved.category_id=p.category_id)
		    AND (NOT saved.free_only OR p.free)
		    AND (NOT saved.discount_only OR p.discount > 0)
		    AND (saved.currency IS NULL OR saved.currency=p.currency)
		    AND (saved.min_price IS NULL OR (CASE WHEN p.free THEN 0 ELSE p.price*(100-LEAST(100,GREATEST(0,p.discount)))/100 END) >= saved.min_price)
		    AND (saved.max_price IS NULL OR (CASE WHEN p.free THEN 0 ELSE p.price*(100-LEAST(100,GREATEST(0,p.discount)))/100 END) <= saved.max_price)
		    AND (saved.query='' OR strpos(lower(COALESCE(p.title,'')),lower(saved.query))>0
		      OR strpos(lower(COALESCE(p.description,'')),lower(saved.query))>0
		      OR strpos(lower(COALESCE(sc.name,'')),lower(saved.query))>0)
		    AND (saved.radius_km IS NULL OR ST_DWithin(p.address_location,
		      ST_SetSRID(ST_MakePoint(saved.longitude,saved.latitude),4326)::geography,saved.radius_km*1000))
		    AND NOT EXISTS (SELECT 1 FROM user_blocks x
		      WHERE (x.blocker_id=saved.user_id AND x.blocked_id=seller.id)
		         OR (x.blocker_id=seller.id AND x.blocked_id=saved.user_id))
		    AND NOT EXISTS (SELECT 1 FROM saved_sale_search_deliveries d
		      WHERE d.user_id=saved.user_id AND d.post_id=p.id)
		  ORDER BY saved.user_id, p.id, saved.created_at DESC
		), ranked AS (
		  SELECT *, row_number() OVER (PARTITION BY user_id ORDER BY created_at DESC, id) AS position
		  FROM matches
		)
		SELECT user_id,id,listing_title,locale FROM ranked WHERE position<=3
		ORDER BY position, created_at ASC, id LIMIT 500`
	rows, err := s.db.Pool.Query(ctx, query)
	if err != nil {
		s.logger.Error("Saved search match query failed", zap.Error(err))
		return 0
	}
	type match struct{ userID, postID, listingTitle, locale string }
	matches, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (match, error) {
		var m match
		err := row.Scan(&m.userID, &m.postID, &m.listingTitle, &m.locale)
		return m, err
	})
	if err != nil {
		s.logger.Error("Saved search match read failed", zap.Error(err))
		return 0
	}
	count := 0
	for _, m := range matches {
		title := "New listing for your saved search"
		switch m.locale {
		case "fa":
			title = "آگهی تازه برای جستجوی ذخیره‌شدهٔ شما"
		case "ps":
			title = "ستاسو د خوندي شوې پلټنې لپاره نوی اعلان"
		}
		_, err := s.notif.CreateNotification(ctx, &models.CreateNotificationRequest{
			UserID: m.userID, Type: models.NotificationTypeSavedSearchMatch,
			Title: &title, Message: &m.listingTitle,
			Data: map[string]interface{}{"post_id": m.postID, "post_type": "SELL"},
		})
		if err != nil {
			s.logger.Warn("Saved search notification failed", zap.Error(err))
			continue
		}
		count++
	}
	return count
}
