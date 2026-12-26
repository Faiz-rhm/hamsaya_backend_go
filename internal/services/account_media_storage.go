package services

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/database"
	"go.uber.org/zap"
)

type uploadOwnerKey struct{}

// WithUploadOwner attributes a server-generated upload to the authenticated user.
func WithUploadOwner(ctx context.Context, userID string) context.Context {
	return context.WithValue(ctx, uploadOwnerKey{}, userID)
}

// TrackAccountUploads enables the ownership ledger for real user uploads.
func (s *StorageService) TrackAccountUploads(db *database.DB) {
	s.accountMediaDB = db
}

func (s *StorageService) recordAccountUpload(ctx context.Context, photo *models.Photo) error {
	owner, _ := ctx.Value(uploadOwnerKey{}).(string)
	if owner == "" || s.accountMediaDB == nil || s.client == nil {
		return nil
	}
	urls := []string{photo.URL}
	for _, variant := range []string{photo.ThumbURL, photo.MediumURL} {
		if variant != "" {
			urls = append(urls, variant)
		}
	}
	cached := s.cfg.Storage.CDNURL != "" && strings.Contains(s.cfg.Storage.Endpoint, ".r2.cloudflarestorage.com")
	_, err := s.accountMediaDB.Pool.Exec(ctx, `
		INSERT INTO account_media_uploads (user_id, url, cached)
		SELECT DISTINCT $1::uuid, link, $3::boolean FROM unnest($2::text[]) AS media(link)
	`, owner, urls, cached)
	if err == nil {
		return nil
	}
	// An upload must belong to an account even if its request was cancelled or
	// account deletion raced it. The generated objects are safe to roll back.
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	for _, link := range urls {
		if deleteErr := s.client.DeleteByURL(cleanup, link); deleteErr != nil {
			s.logger.Error("Failed to roll back untracked upload", zap.Error(deleteErr))
		}
	}
	return utils.NewInternalError("Failed to record upload ownership", err)
}

func (s *StorageService) deleteAccountObject(ctx context.Context, link string) error {
	if s.client == nil {
		return fmt.Errorf("object storage is unavailable")
	}
	return s.client.DeleteByURL(ctx, link)
}

func (s *StorageService) purgeAccountMedia(ctx context.Context, links []string) error {
	zone, token := s.cfg.Storage.CachePurgeZoneID, s.cfg.Storage.CachePurgeToken
	if zone == "" || token == "" {
		return fmt.Errorf("Cloudflare cache purge is unconfigured")
	}
	payload, err := json.Marshal(struct {
		Files []string `json:"files"`
	}{Files: links})
	if err != nil {
		return err
	}
	endpoint := "https://api.cloudflare.com/client/v4/zones/" + url.PathEscape(zone) + "/purge_cache"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Cloudflare cache purge returned HTTP %d", resp.StatusCode)
	}
	var result struct{ Success bool }
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return err
	}
	if !result.Success {
		return fmt.Errorf("Cloudflare cache purge was unsuccessful")
	}
	return nil
}
