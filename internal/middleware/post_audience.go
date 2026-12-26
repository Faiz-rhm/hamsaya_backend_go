package middleware

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/database"
)

// RequirePostAudience protects child resources that can be read or changed
// independently of the post detail endpoint. Attach after authentication.
func RequirePostAudience(db *database.DB, parameter string) gin.HandlerFunc {
	postID := "$1::uuid"
	switch parameter {
	case "comment_id":
		postID = "(SELECT post_id FROM post_comments WHERE id = $1)"
	case "poll_id":
		postID = "(SELECT post_id FROM polls WHERE id = $1)"
	}
	query := `SELECT EXISTS (
		SELECT 1 FROM posts
		WHERE id = ` + postID + ` AND deleted_at IS NULL
		  AND post_owner_is_active(user_id, business_id)
		  AND can_view_post_audience(visibility, user_id, NULLIF($2, '')::uuid)
	)`

	return func(c *gin.Context) {
		id, err := uuid.Parse(c.Param(parameter))
		if err != nil {
			c.Abort()
			utils.SendError(c, http.StatusNotFound, "Post not found", utils.ErrNotFound)
			return
		}

		var allowed bool
		err = db.Pool.QueryRow(c.Request.Context(), query, id.String(), c.GetString("user_id")).Scan(&allowed)
		if err != nil {
			c.Abort()
			utils.SendError(c, http.StatusServiceUnavailable, "Post access is temporarily unavailable", utils.ErrInternalServer)
			return
		}
		if !allowed {
			c.Abort()
			utils.SendError(c, http.StatusNotFound, "Post not found", utils.ErrNotFound)
		}
	}
}
