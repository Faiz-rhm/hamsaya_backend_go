package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/hamsaya/backend/internal/repositories"
	"github.com/hamsaya/backend/internal/services"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestE2E_MobileChatReport(t *testing.T) {
	env := setupE2E(t)
	prefix := fmt.Sprintf("e2e-mobilereport-%d-", time.Now().UnixNano())
	t.Cleanup(func() { env.cleanupTestData(t, prefix+"%") })
	sender := register(t, env, prefix+"sender@test.local", "Password123!")
	recipient := register(t, env, prefix+"recipient@test.local", "Password123!")
	outsider := register(t, env, prefix+"outsider@test.local", "Password123!")
	messageID, _ := sendChatMessage(t, env, sender.AccessToken, recipient.UserID, "Reportable text")
	url := env.url("/api/v1/chat/messages/" + messageID + "/report")
	for _, tc := range []struct {
		token  string
		status int
	}{
		{sender.AccessToken, http.StatusBadRequest},
		{outsider.AccessToken, http.StatusNotFound},
		{recipient.AccessToken, http.StatusOK},
		{recipient.AccessToken, http.StatusOK},
	} {
		resp := env.do(bearerReq(http.MethodPost, url, tc.token, `{"reason":"spam_or_scam"}`))
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.Equal(t, tc.status, resp.StatusCode, string(body))
	}
	var description string
	var rows int
	err := env.db.Pool.QueryRow(context.Background(), `SELECT count(*), max(description) FROM user_reports
		WHERE message_id=$1 AND reported_user=$2 AND reported_by_id=$3`, messageID, sender.UserID, recipient.UserID).Scan(&rows, &description)
	require.NoError(t, err)
	require.Equal(t, 1, rows)
	require.Contains(t, description, "Reportable text")
}

func TestE2E_MobileSavedSaleSearch(t *testing.T) {
	env := setupE2E(t)
	ctx := context.Background()
	prefix := fmt.Sprintf("e2e-mobilesaved-%d-", time.Now().UnixNano())
	t.Cleanup(func() { env.cleanupTestData(t, prefix+"%") })
	buyer := register(t, env, prefix+"buyer@test.local", "Password123!")
	seller := register(t, env, prefix+"seller@test.local", "Password123!")
	searchURL := env.url("/api/v1/saved-sale-searches")
	query := fmt.Sprintf(`{"query":%q,"free_only":true,"locale":"fa"}`, prefix)
	var savedID string
	for range 2 {
		resp := env.do(bearerReq(http.MethodPost, searchURL, buyer.AccessToken, query))
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, string(body))
		var saved struct {
			Data struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(body, &saved))
		if savedID != "" {
			require.Equal(t, savedID, saved.Data.ID)
		}
		savedID = saved.Data.ID
	}
	require.NotEmpty(t, savedID)
	other := env.do(bearerReq(http.MethodDelete, searchURL+"/"+savedID, seller.AccessToken, ""))
	_ = other.Body.Close()
	require.Equal(t, http.StatusOK, other.StatusCode)

	var listingID string
	for _, item := range []struct {
		visibility string
		free       bool
	}{
		{"PRIVATE", true}, {"PUBLIC", false}, {"PUBLIC", true},
	} {
		var id string
		err := env.db.Pool.QueryRow(ctx, `INSERT INTO posts (user_id, title, type, visibility, free)
			VALUES ($1,$2,'SELL',$3,$4) RETURNING id`, seller.UserID, prefix+"phone", item.visibility, item.free).Scan(&id)
		require.NoError(t, err)
		t.Cleanup(func() { _, _ = env.db.Pool.Exec(ctx, `DELETE FROM posts WHERE id=$1`, id) })
		if item.visibility == "PUBLIC" && item.free {
			listingID = id
		}
	}
	logger := zap.NewNop()
	notifications := services.NewNotificationService(repositories.NewNotificationRepository(env.db),
		repositories.NewNotificationSettingsRepository(env.db), repositories.NewUserRepository(env.db), nil, env.redisClient, nil, logger)
	worker := services.NewEngagementService(env.db, notifications, logger)
	require.NoError(t, worker.RunHourly(ctx))
	var gotListing, title string
	err := env.db.Pool.QueryRow(ctx, `DELETE FROM notifications WHERE user_id=$1 AND type='SAVED_SEARCH_MATCH'
		RETURNING data->>'post_id',title`, buyer.UserID).Scan(&gotListing, &title)
	require.NoError(t, err)
	require.Equal(t, listingID, gotListing)
	require.Contains(t, title, "آگهی")
	require.NoError(t, worker.RunHourly(ctx))
	var alerts int
	require.NoError(t, env.db.Pool.QueryRow(ctx, `SELECT count(*) FROM notifications
		WHERE user_id=$1 AND type='SAVED_SEARCH_MATCH'`, buyer.UserID).Scan(&alerts))
	require.Zero(t, alerts, "dismissed alerts must not reappear")
	removed := env.do(bearerReq(http.MethodDelete, searchURL+"/"+savedID, buyer.AccessToken, ""))
	_ = removed.Body.Close()
	require.Equal(t, http.StatusOK, removed.StatusCode)
}
