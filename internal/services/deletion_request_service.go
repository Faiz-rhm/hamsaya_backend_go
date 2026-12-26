package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hamsaya/backend/pkg/database"
	"github.com/jackc/pgx/v5"
	"go.uber.org/zap"
)

// DeletionRequestService manages GDPR-style account deletion requests.
// The flow: the user or an admin creates a
// pending request, then an admin reviews and approves or rejects it.
// Approval removes account records. Completion follows tracked media cleanup.
// Splitting request from execution gives a paper trail for compliance.
type DeletionRequestService struct {
	db      *database.DB
	logger  *zap.Logger
	storage *StorageService
}

func NewDeletionRequestService(db *database.DB, logger *zap.Logger) *DeletionRequestService {
	return &DeletionRequestService{db: db, logger: logger}
}

func (s *DeletionRequestService) WithStorage(storage *StorageService) *DeletionRequestService {
	s.storage = storage
	return s
}

type DeletionRequestRow struct {
	ID            uuid.UUID  `json:"id"`
	UserID        uuid.UUID  `json:"user_id"`
	UserEmail     string     `json:"user_email"`
	RequestedAt   time.Time  `json:"requested_at"`
	Reason        *string    `json:"reason,omitempty"`
	UserIP        *string    `json:"user_ip,omitempty"`
	Status        string     `json:"status"`
	ReviewedAt    *time.Time `json:"reviewed_at,omitempty"`
	ReviewedBy    *string    `json:"reviewed_by,omitempty"`
	ReviewerEmail *string    `json:"reviewer_email,omitempty"`
	ReviewNotes   *string    `json:"review_notes,omitempty"`
	CompletedAt   *time.Time `json:"completed_at,omitempty"`
	PendingMedia  int        `json:"pending_media"`
}

// Create enqueues a new deletion request on behalf of a user. Used both
// for third-party DSAR requests an admin handles in support and for the
// admin-initiated path. The user_ip column is populated from the
// requesting client where appropriate.
func (s *DeletionRequestService) Create(ctx context.Context, userID, reason, ip string) (uuid.UUID, error) {
	id := uuid.New()
	if err := s.db.Pool.QueryRow(ctx, `
		INSERT INTO account_deletion_requests (id, user_id, reason, user_ip)
		SELECT $1, id, NULLIF($3,''), NULLIF($4,'') FROM users WHERE id=$2
		RETURNING id
	`, id, userID, reason, ip).Scan(&id); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// RequestFromUser records the request and deactivates the account in one transaction.
func (s *DeletionRequestService) RequestFromUser(ctx context.Context, userID, reason, ip string) (uuid.UUID, error) {
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		return uuid.Nil, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Serialize repeated requests for the same account before looking for an open one.
	var lockedID string
	if err = tx.QueryRow(ctx, `UPDATE users SET deleted_at=COALESCE(deleted_at,NOW()), updated_at=NOW() WHERE id=$1 RETURNING id`, userID).Scan(&lockedID); err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	err = tx.QueryRow(ctx, `SELECT id FROM account_deletion_requests
		WHERE user_id=$1 AND status IN ('pending','approved') ORDER BY requested_at DESC LIMIT 1`, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `INSERT INTO account_deletion_requests (user_id, reason, user_ip)
			VALUES ($1, NULLIF($2,''), NULLIF($3,'')) RETURNING id`, userID, reason, ip).Scan(&id)
	}
	if err != nil {
		return uuid.Nil, err
	}
	if _, err = tx.Exec(ctx, `UPDATE user_sessions SET revoked=true, revoked_at=NOW(), updated_at=NOW()
		WHERE user_id=$1 AND revoked=false`, userID); err != nil {
		return uuid.Nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return uuid.Nil, err
	}
	return id, nil
}

// List returns a page of requests matching the status and search term.
func (s *DeletionRequestService) List(ctx context.Context, status, search string, limit, offset int) ([]DeletionRequestRow, bool, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `
		SELECT r.id, r.user_id, COALESCE(u.email,''), r.requested_at, r.reason,
		       r.user_ip, r.status, r.reviewed_at, r.reviewed_by::text,
		       rv.email, r.review_notes, r.completed_at,
		       (SELECT COUNT(*) FROM account_deletion_media m WHERE m.user_id = r.user_id)
		FROM account_deletion_requests r
		LEFT JOIN users u  ON u.id = r.user_id
		LEFT JOIN users rv ON rv.id = r.reviewed_by
		WHERE ($1 = '' OR r.status = $1)
		  AND ($2 = '' OR strpos(lower(concat_ws(' ', u.email, r.user_id::text, r.reason, r.review_notes)), $2) > 0)
		ORDER BY r.requested_at DESC, r.id DESC LIMIT $3 OFFSET $4
	`

	rows, err := s.db.Pool.Query(ctx, q, status, strings.ToLower(strings.TrimSpace(search)), limit+1, offset)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := make([]DeletionRequestRow, 0, limit)
	for rows.Next() {
		var r DeletionRequestRow
		if err := rows.Scan(&r.ID, &r.UserID, &r.UserEmail, &r.RequestedAt, &r.Reason,
			&r.UserIP, &r.Status, &r.ReviewedAt, &r.ReviewedBy, &r.ReviewerEmail,
			&r.ReviewNotes, &r.CompletedAt, &r.PendingMedia,
		); err != nil {
			return nil, false, err
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	if len(out) > limit {
		return out[:limit], true, nil
	}
	return out, false, nil
}

// Approve marks a request approved AND executes the user delete. The
// review_notes field captures any rationale.
func (s *DeletionRequestService) Approve(ctx context.Context, id, adminID, notes string) error {
	tx, err := s.db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var userID uuid.UUID
	if err := tx.QueryRow(ctx,
		`SELECT user_id FROM account_deletion_requests WHERE id=$1`,
		id,
	).Scan(&userID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("request not found")
		}
		return err
	}
	// Serialize with self-service requests, other approvals and the foreign key
	// taken by new uploads before copying the ownership ledger.
	var lockedID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 FOR UPDATE`, userID).Scan(&lockedID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var status string
	var databaseDeletedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT status, database_deleted_at FROM account_deletion_requests WHERE id=$1 FOR UPDATE`, id).
		Scan(&status, &databaseDeletedAt); err != nil {
		return err
	}
	if status == "completed" || databaseDeletedAt != nil {
		return nil
	}
	if status != "pending" && status != "approved" {
		return fmt.Errorf("request is %s, not pending", status)
	}

	if _, err := tx.Exec(ctx, `INSERT INTO account_deletion_media (user_id, url, cached)
		SELECT user_id, url, cached FROM account_media_uploads WHERE user_id=$1
		ON CONFLICT (url) DO NOTHING`, userID); err != nil {
		return fmt.Errorf("queue owned account media: %w", err)
	}

	// Posts can survive a user delete through ON DELETE SET NULL, leaving
	// personal content or violating the author check. Remove owned posts first.
	if _, err := tx.Exec(ctx, `DELETE FROM posts WHERE user_id=$1 OR business_id IN
		(SELECT id FROM business_profiles WHERE user_id=$1)`, userID); err != nil {
		return fmt.Errorf("remove account posts: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id=$1`, userID); err != nil {
		return fmt.Errorf("remove account: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE account_deletion_requests
		SET status='approved', reviewed_at=NOW(), reviewed_by=$1, review_notes=NULLIF($2,''),
		    database_deleted_at=NOW(), reason=NULL, user_ip=NULL
		WHERE user_id=$3 AND status IN ('pending','approved')`, adminID, notes, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, completeDeletionRequestsSQL+" AND user_id=$1", userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

const completeDeletionRequestsSQL = `UPDATE account_deletion_requests r
	SET status='completed', completed_at=NOW()
	WHERE r.status='approved' AND r.database_deleted_at IS NOT NULL
	  AND NOT EXISTS (SELECT 1 FROM account_deletion_media m WHERE m.user_id=r.user_id)`

// RunMediaCleanup claims a bounded batch. Jobs remain available for retry
// after failures or interrupted runs, including after a server restart.
func (s *DeletionRequestService) RunMediaCleanup(ctx context.Context) error {
	if s.storage == nil {
		return fmt.Errorf("media cleanup storage is unavailable")
	}
	rows, err := s.db.Pool.Query(ctx, `WITH claimed AS (
		SELECT url FROM account_deletion_media WHERE retry_at <= NOW()
		ORDER BY retry_at, url LIMIT 10 FOR UPDATE SKIP LOCKED
	) UPDATE account_deletion_media m SET retry_at=NOW()+INTERVAL '5 minutes'
	  FROM claimed WHERE m.url=claimed.url RETURNING m.url, m.cached`)
	if err != nil {
		return err
	}
	type mediaJob struct {
		URL    string
		Cached bool
	}
	jobs, err := pgx.CollectRows(rows, pgx.RowToStructByPos[mediaJob])
	if err != nil {
		return err
	}
	var removed, toPurge []string
	for _, job := range jobs {
		if ctx.Err() != nil {
			break
		}
		itemContext, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.storage.deleteAccountObject(itemContext, job.URL)
		cancel()
		if err != nil {
			s.logger.Warn("Tracked account media cleanup will retry", zap.Error(err))
			continue
		}
		if job.Cached {
			toPurge = append(toPurge, job.URL)
		} else {
			removed = append(removed, job.URL)
		}
	}
	if len(toPurge) > 0 {
		purgeContext, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.storage.purgeAccountMedia(purgeContext, toPurge)
		cancel()
		if err != nil {
			s.logger.Warn("Tracked account CDN cleanup will retry", zap.Error(err))
		} else {
			removed = append(removed, toPurge...)
		}
	}
	if len(removed) > 0 {
		if _, err := s.db.Pool.Exec(ctx, `DELETE FROM account_deletion_media WHERE url=ANY($1)`, removed); err != nil {
			return err
		}
	}
	_, err = s.db.Pool.Exec(ctx, completeDeletionRequestsSQL)
	return err
}

// Reject closes a request without deleting the user. notes is required
// (admins must explain rejections — kept on file for compliance).
func (s *DeletionRequestService) Reject(ctx context.Context, id, adminID, notes string) error {
	if notes == "" {
		return fmt.Errorf("rejection requires notes")
	}
	tag, err := s.db.Pool.Exec(ctx, `
		UPDATE account_deletion_requests
		SET status='rejected', reviewed_at=NOW(), reviewed_by=$1, review_notes=$2
		WHERE id=$3 AND status='pending'
	`, adminID, notes, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("no pending request with id %s", id)
	}
	return nil
}
