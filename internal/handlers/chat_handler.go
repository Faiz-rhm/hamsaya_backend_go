package handlers

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/hamsaya/backend/config"
	"github.com/hamsaya/backend/internal/models"
	"github.com/hamsaya/backend/internal/services"
	"github.com/hamsaya/backend/internal/utils"
	ws "github.com/hamsaya/backend/pkg/websocket"
	"go.uber.org/zap"
)

// ChatHandler handles chat-related endpoints
type ChatHandler struct {
	chatService *services.ChatService
	wsHub       *ws.Hub
	validator   *utils.Validator
	logger      *zap.Logger
	upgrader    websocket.Upgrader
}

// NewChatHandler creates a new chat handler
func NewChatHandler(
	chatService *services.ChatService,
	wsHub *ws.Hub,
	validator *utils.Validator,
	logger *zap.Logger,
	cfg *config.Config,
) *ChatHandler {
	// Create upgrader with proper origin checking
	allowedOrigins := cfg.CORS.AllowedOrigins

	return &ChatHandler{
		chatService: chatService,
		wsHub:       wsHub,
		validator:   validator,
		logger:      logger,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  1024,
			WriteBufferSize: 1024,
			CheckOrigin: func(r *http.Request) bool {
				origin := r.Header.Get("Origin")

				// Native mobile clients (iOS/Android) commonly omit the Origin
				// header. The auth middleware already validated the bearer
				// token before this handler runs, so missing-Origin requests
				// are still authenticated — let them through.
				if origin == "" {
					return true
				}

				// Parse the origin URL for safe comparison
				parsedOrigin, err := url.Parse(origin)
				if err != nil {
					logger.Warn("WebSocket connection rejected: invalid origin URL",
						zap.String("origin", origin),
						zap.Error(err),
					)
					return false
				}

				// Check if origin is in allowed list
				for _, allowedOrigin := range allowedOrigins {
					// Handle wildcard
					if allowedOrigin == "*" {
						return true
					}

					// Exact match (full URL)
					if origin == allowedOrigin {
						return true
					}

					// Safe subdomain matching: parse allowed origin and compare hosts
					parsedAllowed, err := url.Parse(allowedOrigin)
					if err != nil {
						continue
					}

					// Exact host match
					if parsedOrigin.Host == parsedAllowed.Host {
						return true
					}

					// Safe subdomain check: origin host must end with ".allowedHost"
					// This prevents "evil.localhost" from matching "localhost"
					if strings.HasSuffix(parsedOrigin.Host, "."+parsedAllowed.Host) {
						return true
					}
				}

				logger.Warn("WebSocket connection rejected: origin not allowed",
					zap.String("origin", origin),
					zap.Strings("allowed_origins", allowedOrigins),
				)
				return false
			},
		},
	}
}

// HandleWebSocket handles WebSocket connections for real-time chat
func (h *ChatHandler) HandleWebSocket(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Upgrade connection to WebSocket. If the client offered a subprotocol
	// (mobile uses `bearer.<token>` to pass the access token without putting
	// it in the URL), RFC 6455 requires the server to echo the chosen
	// subprotocol in the response — otherwise dart:io / browsers drop the
	// upgrade. We echo back the same `bearer.…` token; the auth middleware
	// has already validated it before this handler runs.
	var respHeader http.Header
	if proto := c.GetHeader("Sec-WebSocket-Protocol"); proto != "" {
		for _, p := range strings.Split(proto, ",") {
			p = strings.TrimSpace(p)
			if strings.HasPrefix(p, "bearer.") {
				respHeader = http.Header{}
				respHeader.Set("Sec-WebSocket-Protocol", p)
				break
			}
		}
	}
	conn, err := h.upgrader.Upgrade(c.Writer, c.Request, respHeader)
	if err != nil {
		h.logger.Error("Failed to upgrade WebSocket connection",
			zap.Error(err),
			zap.String("user_id", userID.(string)),
		)
		return
	}

	// Create client
	client := &ws.Client{
		ID:   userID.(string),
		Conn: conn,
		Hub:  h.wsHub,
		Send: make(chan []byte, 256),
	}

	// Register client with hub
	h.wsHub.Register(client)

	// Start client goroutines
	go client.WritePump()
	go client.ReadPump()

	h.logger.Info("WebSocket connection established",
		zap.String("user_id", userID.(string)),
	)
}

// SendMessage handles POST /api/v1/chat/messages
func (h *ChatHandler) SendMessage(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Parse request
	var req models.SendMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", utils.ErrInvalidJSON)
		return
	}

	// Validate request
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	// Send message
	message, err := h.chatService.SendMessage(c.Request.Context(), userID.(string), &req)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusCreated, "Message sent successfully", message)
}

// GetInboxUnreadCount handles GET /api/v1/chat/unread-count.
func (h *ChatHandler) GetInboxUnreadCount(c *gin.Context) {
	userID := c.GetString("user_id")
	if userID == "" {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}
	count, err := h.chatService.GetInboxUnreadCount(c.Request.Context(), userID)
	if err != nil {
		h.handleError(c, err)
		return
	}
	utils.SendSuccess(c, http.StatusOK, "Inbox unread count", gin.H{"count": count})
}

// GetConversations handles GET /api/v1/chat/conversations
func (h *ChatHandler) GetConversations(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	// Parse pagination
	limit := 20
	offset := 0
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}
	if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
		}
	}

	// Optional business scope: when provided, return only conversations
	// addressed to that business (caller must own it; service will verify).
	var businessID *string
	if biz := c.Query("business_id"); biz != "" {
		businessID = &biz
	}

	// Get conversations
	conversations, err := h.chatService.GetConversations(c.Request.Context(), userID.(string), limit, offset, businessID)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Conversations retrieved successfully", conversations)
}

// GetMessages handles GET /api/v1/chat/conversations/:conversation_id/messages
func (h *ChatHandler) GetMessages(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	conversationID := c.Param("conversation_id")
	if conversationID == "" {
		utils.SendError(c, http.StatusBadRequest, "Conversation ID is required", utils.ErrBadRequest)
		return
	}

	// Parse pagination
	limit := 50
	offset := 0
	if limitStr := c.Query("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 100 {
			limit = l
		}
	}
	if offsetStr := c.Query("offset"); offsetStr != "" {
		if o, err := strconv.Atoi(offsetStr); err == nil && o >= 0 {
			offset = o
		}
	}

	// Get messages
	messages, err := h.chatService.GetMessages(c.Request.Context(), userID.(string), conversationID, limit, offset)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Messages retrieved successfully", messages)
}

// MarkConversationAsRead handles POST /api/v1/chat/conversations/:conversation_id/read
func (h *ChatHandler) MarkConversationAsRead(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	conversationID := c.Param("conversation_id")
	if conversationID == "" {
		utils.SendError(c, http.StatusBadRequest, "Conversation ID is required", utils.ErrBadRequest)
		return
	}

	// Mark as read
	if err := h.chatService.MarkConversationAsRead(c.Request.Context(), userID.(string), conversationID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Conversation marked as read", nil)
}

// DeleteMessage handles DELETE /api/v1/chat/messages/:message_id
func (h *ChatHandler) DeleteMessage(c *gin.Context) {
	// Get authenticated user ID
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	messageID := c.Param("message_id")
	if messageID == "" {
		utils.SendError(c, http.StatusBadRequest, "Message ID is required", utils.ErrBadRequest)
		return
	}

	// Delete message
	if err := h.chatService.DeleteMessage(c.Request.Context(), userID.(string), messageID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Message deleted successfully", nil)
}

// EditMessage handles PUT /api/v1/chat/messages/:message_id
// Replaces the text of a TEXT message the authenticated user sent. Returns the
// updated message.
func (h *ChatHandler) EditMessage(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	messageID := c.Param("message_id")
	if messageID == "" {
		utils.SendError(c, http.StatusBadRequest, "Message ID is required", utils.ErrBadRequest)
		return
	}

	var req models.EditMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", utils.ErrInvalidJSON)
		return
	}
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	updated, err := h.chatService.EditMessage(c.Request.Context(), userID.(string), messageID, req.Content)
	if err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Message updated", updated)
}

// DeleteMessageForMe handles POST /api/v1/chat/messages/:message_id/delete-for-me
// Hides the message for the requesting user only — other participants still
// see it. Any participant can call this (not just the sender).
func (h *ChatHandler) DeleteMessageForMe(c *gin.Context) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}

	messageID := c.Param("message_id")
	if messageID == "" {
		utils.SendError(c, http.StatusBadRequest, "Message ID is required", utils.ErrBadRequest)
		return
	}

	if err := h.chatService.DeleteMessageForMe(c.Request.Context(), userID.(string), messageID); err != nil {
		h.handleError(c, err)
		return
	}

	utils.SendSuccess(c, http.StatusOK, "Message hidden", nil)
}

// ReactToMessage handles POST /api/v1/chat/messages/:message_id/react
// Adds an emoji reaction by the authenticated user.
func (h *ChatHandler) ReactToMessage(c *gin.Context) {
	h.reactToMessage(c, true)
}

// UnreactToMessage handles DELETE /api/v1/chat/messages/:message_id/react
// Removes the authenticated user's emoji reaction.
func (h *ChatHandler) UnreactToMessage(c *gin.Context) {
	h.reactToMessage(c, false)
}

// ReportMessage accepts reports from participants for incoming messages.
func (h *ChatHandler) ReportMessage(reports *services.ReportService) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Reason string `json:"reason" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			utils.SendError(c, http.StatusBadRequest, "A report reason is required", utils.ErrValidation)
			return
		}
		ctx := c.Request.Context()
		reporter := c.GetString("user_id")
		message, err := h.chatService.MessageToReport(ctx, reporter, c.Param("message_id"))
		if err != nil {
			h.handleError(c, err)
			return
		}
		if err := reports.ReportChatMessage(ctx, reporter, message, req.Reason); err != nil {
			h.handleError(c, err)
			return
		}
		utils.SendSuccess(c, http.StatusOK, "Message reported", nil)
	}
}

func (h *ChatHandler) reactToMessage(c *gin.Context, add bool) {
	userID, exists := c.Get("user_id")
	if !exists {
		utils.SendError(c, http.StatusUnauthorized, "User not authenticated", utils.ErrUnauthorized)
		return
	}
	messageID := c.Param("message_id")
	if messageID == "" {
		utils.SendError(c, http.StatusBadRequest, "Message ID is required", utils.ErrBadRequest)
		return
	}

	var req models.ReactToMessageRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, "Invalid request body", utils.ErrInvalidJSON)
		return
	}
	if err := h.validator.Validate(&req); err != nil {
		utils.SendError(c, http.StatusBadRequest, err.Error(), utils.ErrValidation)
		return
	}

	if err := h.chatService.ReactToMessage(c.Request.Context(), userID.(string), messageID, req.Emoji, add); err != nil {
		h.handleError(c, err)
		return
	}

	msg := "Reaction added"
	if !add {
		msg = "Reaction removed"
	}
	utils.SendSuccess(c, http.StatusOK, msg, nil)
}

// handleError handles service errors and sends appropriate HTTP responses
func (h *ChatHandler) handleError(c *gin.Context, err error) {
	// Check if it's an AppError
	if appErr, ok := err.(*utils.AppError); ok {
		utils.SendError(c, appErr.Code, appErr.Message, appErr.Err)
		return
	}

	// Default to internal server error
	h.logger.Error("Unhandled error in chat handler", zap.Error(err))
	utils.SendError(c, http.StatusInternalServerError, "An error occurred", err)
}
