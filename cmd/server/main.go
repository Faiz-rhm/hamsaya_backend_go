package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
	"github.com/hamsaya/backend/config"
	_ "github.com/hamsaya/backend/docs" // Import swagger docs
	"github.com/hamsaya/backend/internal/handlers"
	"github.com/hamsaya/backend/internal/middleware"
	"github.com/hamsaya/backend/internal/repositories"
	"github.com/hamsaya/backend/internal/services"
	"github.com/hamsaya/backend/internal/utils"
	"github.com/hamsaya/backend/pkg/bgtasks"
	"github.com/hamsaya/backend/pkg/cache"
	pkgcrypto "github.com/hamsaya/backend/pkg/crypto"
	"github.com/hamsaya/backend/pkg/database"
	"github.com/hamsaya/backend/pkg/notification"
	"github.com/hamsaya/backend/pkg/observability"
	"github.com/hamsaya/backend/pkg/redislock"
	"github.com/hamsaya/backend/pkg/secrets"
	"github.com/hamsaya/backend/pkg/transcode"
	"github.com/hamsaya/backend/pkg/websocket"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"go.opentelemetry.io/contrib/instrumentation/github.com/gin-gonic/gin/otelgin"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

// @title Hamsaya Backend API
// @version 1.0
// @description A production-ready Go backend for a social media mobile application with posts, business profiles, marketplace, real-time chat, and location services.
// @termsOfService https://hamsaya.app/terms/

// @contact.name API Support
// @contact.url https://hamsaya.app/support
// @contact.email support@hamsaya.app

// @license.name MIT
// @license.url https://opensource.org/licenses/MIT

// @host localhost:8080
// @BasePath /api/v1

// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Type "Bearer" followed by a space and JWT token.

// @schemes http https
// @accept json
// @produce json
func main() {
	// Initialize the secrets source. Default backend is process env (no
	// behavior change). SECRETS_BACKEND=ssm switches to AWS SSM Parameter
	// Store (stub today — see pkg/secrets/ssm.go header for wiring).
	secretsCtx, secretsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	secretsSource, secretsLabel, secretsErr := secrets.FromEnvOrBackend(secretsCtx)
	secretsCancel()
	if secretsErr != nil {
		fmt.Printf("Failed to initialize secrets source: %v\n", secretsErr)
		os.Exit(1)
	}
	_ = secretsSource // reserved for future use by config.Load (overlay)

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		fmt.Printf("Failed to load configuration: %v\n", err)
		os.Exit(1)
	}

	// Initialize logger
	if err := utils.InitLogger(cfg.Server.LogLevel); err != nil {
		fmt.Printf("Failed to initialize logger: %v\n", err)
		os.Exit(1)
	}
	defer utils.Sync()

	logger := utils.GetBaseLogger()
	sugaredLogger := utils.GetLogger()

	// Wire the background-task pool early so any service (incl. notification
	// fanout, comment notifications, post fanout) can dispatch fire-and-forget
	// work that is awaited on graceful shutdown.
	bgtasks.Init(logger)
	sugaredLogger.Info("Starting Hamsaya Backend API...")
	sugaredLogger.Infow("Secrets backend", "source", secretsLabel)
	sugaredLogger.Infow("Configuration loaded",
		"env", cfg.Server.Env,
		"port", cfg.Server.Port,
	)

	// Initialize OpenTelemetry observability (traces, metrics, logs) with fallback to no-op
	otelCfg := observability.Config{
		ServiceName:    "hamsaya-backend",
		ServiceVersion: "1.0.0",
		Environment:    cfg.Server.Env,
		OTLPEndpoint:   cfg.Monitoring.OTLPEndpoint,
		SamplingRate:   cfg.Monitoring.TraceSamplingRate,
		Enabled:        cfg.Monitoring.ObservabilityEnabled,
	}

	var telem observability.TelemetryProvider
	concrete, err := observability.NewTelemetry(context.Background(), otelCfg, logger)
	switch {
	case err != nil:
		sugaredLogger.Warnw("OpenTelemetry init failed, falling back to no-op",
			"error", err, "endpoint", otelCfg.OTLPEndpoint, "enabled", otelCfg.Enabled)
		telem = observability.NewNoopTelemetry(otelCfg, logger)
	case concrete == nil:
		// Init returned (nil, nil) — observability disabled or endpoint unreachable.
		// Emit a clear startup signal instead of silently degrading.
		if otelCfg.Enabled {
			sugaredLogger.Warnw("OpenTelemetry enabled but exporter unreachable, falling back to no-op",
				"endpoint", otelCfg.OTLPEndpoint)
		} else {
			sugaredLogger.Infow("OpenTelemetry disabled (set OBSERVABILITY_ENABLED=true to enable)")
		}
		telem = observability.NewNoopTelemetry(otelCfg, logger)
	default:
		telem = concrete
		sugaredLogger.Infow("OpenTelemetry initialized",
			"endpoint", otelCfg.OTLPEndpoint, "sampling_rate", otelCfg.SamplingRate)
	}
	defer func() {
		shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer shutdownCancel()
		if err := telem.Shutdown(shutdownCtx); err != nil {
			sugaredLogger.Errorw("Failed to shutdown observability", "error", err)
		}
	}()

	// Optional: wrap logger so logs are also exported via OTLP when endpoint is set
	if stack := telem.Stack(); stack != nil {
		logger = stack.WrapLoggerWithOTel(logger, "hamsaya-backend")
		sugaredLogger = logger.Sugar()
	}

	// Install the metrics handle as the package-wide singleton so services
	// can call observability.RecordPostCreated / RecordUserCreated /
	// RecordMessageCreated / WebSocketConnected without us threading the
	// telemetry struct through every constructor. Safe with nil — the
	// helpers become no-ops when telemetry was disabled or init failed.
	observability.SetGlobal(telem.Metrics())

	// Initialize validator
	validator := utils.NewValidator()

	// Connect to database
	sugaredLogger.Info("Connecting to database...")
	// Chain two pgx tracers: SlowQueryTracer logs anything over 200ms,
	// and NewPGXTracer emits db_queries_total / db_query_duration_seconds
	// to the OTel meter so Grafana panels show per-table query rates +
	// latency without manual instrumentation in every repo.
	db, err := database.NewWithTracer(&cfg.Database, database.NewMultiTracer(
		&database.SlowQueryTracer{
			Logger:    logger.Named("pgx"),
			Threshold: 200 * time.Millisecond,
		},
		observability.NewPGXTracer(),
	))
	if err != nil {
		sugaredLogger.Fatalw("Failed to connect to database", "error", err)
	}
	defer db.Close()
	sugaredLogger.Info("Database connected successfully")

	// Mirror warn+ log entries to the app_logs table so the admin /logs page
	// can surface them. The sink runs in a background goroutine bounded by a
	// 256-entry channel; oversize bursts evict oldest rather than block.
	dbLogSink := observability.NewDBLogSink(db, zapcore.WarnLevel, 256)
	dbLogSink.Start(context.Background())
	logger = utils.WrapWithCore(logger, dbLogSink)
	sugaredLogger = logger.Sugar()

	// Connect to Redis
	sugaredLogger.Info("Connecting to Redis...")
	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.GetAddr(),
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	defer func() { _ = redisClient.Close() }()

	// Test Redis connection
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := redisClient.Ping(ctx).Err(); err != nil {
		sugaredLogger.Fatalw("Failed to connect to Redis", "error", err)
	}
	sugaredLogger.Info("Redis connected successfully")

	// Initialize WebSocket hub
	sugaredLogger.Info("Initializing WebSocket hub...")
	wsHub := websocket.NewHub(logger)
	go wsHub.Run()
	sugaredLogger.Info("WebSocket hub started")

	// Cross-instance fanout via Redis pub/sub. Enabled when WS_FANOUT=true
	// (multi-pod deployments). Single-pod runs leave it disabled — the local
	// shards handle everything.
	if os.Getenv("WS_FANOUT") == "true" {
		hostname, _ := os.Hostname()
		fanout := websocket.NewFanout(redisClient, wsHub, hostname, logger)
		fanout.Start()
		wsHub.AttachFanout(fanout)
		sugaredLogger.Infow("WebSocket pub/sub fanout enabled", "process_id", hostname)
		defer fanout.Stop()
	}

	// Initialize Firebase Cloud Messaging (optional - only if credentials are provided)
	var fcmClient *notification.FCMClient
	fcmCfg := notification.FCMConfig{
		CredentialsPath: cfg.Firebase.CredentialsPath,
		ProjectID:       cfg.Firebase.ProjectID,
		PrivateKey:      cfg.Firebase.PrivateKey,
		ClientEmail:     cfg.Firebase.ClientEmail,
	}
	if fcmCfg.CredentialsPath != "" || (fcmCfg.ProjectID != "" && fcmCfg.PrivateKey != "" && fcmCfg.ClientEmail != "") {
		sugaredLogger.Info("Initializing Firebase Cloud Messaging...")
		fcmClient, err = notification.NewFCMClient(fcmCfg, logger)
		if err != nil {
			sugaredLogger.Warnw("Failed to initialize FCM client (push notifications will be disabled)", "error", err)
			fcmClient = nil
		}
	} else {
		sugaredLogger.Info("Firebase credentials not provided, push notifications will be disabled")
	}

	// Initialize direct APNs (optional). Delivers iOS push straight to Apple,
	// bypassing FCM/Google — required because Google endpoints are blocked in
	// Afghanistan, so iOS devices can't mint an FCM token without a VPN.
	var apnsClient *notification.APNsClient
	apnsCfg := notification.APNsConfig{
		KeyP8:      cfg.APNs.KeyP8,
		KeyID:      cfg.APNs.KeyID,
		TeamID:     cfg.APNs.TeamID,
		BundleID:   cfg.APNs.BundleID,
		Production: cfg.APNs.Production,
	}
	if apnsCfg.KeyP8 != "" && apnsCfg.KeyID != "" && apnsCfg.TeamID != "" && apnsCfg.BundleID != "" {
		sugaredLogger.Info("Initializing direct APNs client...")
		apnsClient, err = notification.NewAPNsClient(apnsCfg, logger)
		if err != nil {
			sugaredLogger.Warnw("Failed to initialize APNs client (iOS direct push disabled)", "error", err)
			apnsClient = nil
		}
	} else {
		sugaredLogger.Info("APNs credentials not provided, iOS direct push disabled")
	}

	// At-rest encryption for MFA secrets. Plaintext fallback is logged loudly.
	var mfaCipher *pkgcrypto.SecretCipher
	if cfg.Crypto.MFASecretKey != "" {
		c, cErr := pkgcrypto.NewSecretCipher(cfg.Crypto.MFASecretKey)
		if cErr != nil {
			sugaredLogger.Fatalf("invalid MFA_SECRET_ENCRYPTION_KEY: %v", cErr)
		}
		mfaCipher = c
		sugaredLogger.Info("MFA secret at-rest encryption: enabled")
	} else if cfg.Server.Env == "production" {
		sugaredLogger.Fatal("MFA_SECRET_ENCRYPTION_KEY is required in production — refusing to start with plaintext MFA secrets")
	} else {
		sugaredLogger.Warn("MFA_SECRET_ENCRYPTION_KEY not set — MFA secrets stored plaintext (NOT compliant for prod)")
	}

	// Initialize repositories
	sugaredLogger.Info("Initializing repositories...")
	userRepo := repositories.NewUserRepository(db)
	mfaRepo := repositories.NewMFARepository(db, mfaCipher)
	relationshipsRepo := repositories.NewRelationshipsRepository(db)
	postRepo := repositories.NewPostRepository(db)
	commentRepo := repositories.NewCommentRepository(db)
	pollRepo := repositories.NewPollRepository(db)
	eventRepo := repositories.NewEventRepository(db)
	businessRepo := repositories.NewBusinessRepository(db)
	businessReviewRepo := repositories.NewBusinessReviewRepository(db)
	businessVerificationRepo := repositories.NewBusinessVerificationRepository(db)
	categoryRepo := repositories.NewCategoryRepository(db)
	conversationRepo := repositories.NewConversationRepository(db)
	messageRepo := repositories.NewMessageRepository(db)
	notificationRepo := repositories.NewNotificationRepository(db)
	notificationSettingsRepo := repositories.NewNotificationSettingsRepository(db)
	searchRepo := repositories.NewSearchRepository(db)
	reportRepo := repositories.NewReportRepository(db)
	feedbackRepo := repositories.NewFeedbackRepository(db)
	adminRepo := repositories.NewAdminRepository(db)
	fanoutRepo := repositories.NewFanoutRepository(db)
	helpChatRepo := repositories.NewHelpChatRepository(db)
	dailyLimitRepo := repositories.NewDailyLimitRepository(db)
	monetizationRepo := repositories.NewMonetizationRepository(db)
	appLogRepo := repositories.NewAppLogRepository(db)

	// Initialize services
	sugaredLogger.Info("Initializing services...")
	jwtService := services.NewJWTService(&cfg.JWT)
	passwordService := services.NewPasswordService()
	emailService := services.NewEmailService(&cfg.Email, logger)
	tokenStorage := services.NewTokenStorageService(redisClient, logger)
	mfaService := services.NewMFAService(mfaRepo, userRepo, passwordService, logger)
	oauthService := services.NewOAuthService(cfg, userRepo, logger)
	storageService := services.NewStorageService(cfg, logger)
	storageService.TrackAccountUploads(db)

	// Async WebP transcode pool. Opt-in via TRANSCODE_ASYNC=true so the
	// existing synchronous-encode upload path keeps working until handlers
	// are migrated to enqueue jobs. Pool runs only when storage is real.
	if os.Getenv("TRANSCODE_ASYNC") == "true" && storageService.Client() != nil {
		transcodeQueue := transcode.NewQueue(redisClient, "")
		transcodePool := transcode.NewPool(transcodeQueue, storageService.Client(), logger, 4)
		transcodeCtx, transcodeCancel := context.WithCancel(context.Background())
		go transcodePool.Run(transcodeCtx)
		defer transcodeCancel()
		sugaredLogger.Info("Transcode pool started (4 workers)")
	}
	profileService := services.NewProfileService(userRepo, postRepo, commentRepo, relationshipsRepo, logger)
	notificationService := services.NewNotificationService(notificationRepo, notificationSettingsRepo, userRepo, fcmClient, redisClient, wsHub, logger).
		WithCache(cache.New(redisClient, "notifications", logger)).
		WithAPNs(apnsClient)
	relationshipsService := services.NewRelationshipsService(relationshipsRepo, userRepo, notificationService, logger)
	businessService := services.NewBusinessService(businessRepo, userRepo, notificationService, logger).
		WithCache(cache.New(redisClient, "businesses", logger))
	businessReviewService := services.NewBusinessReviewService(businessReviewRepo, businessRepo, userRepo, notificationService, logger)
	businessVerificationService := services.NewBusinessVerificationService(businessVerificationRepo, businessRepo, notificationService, logger).
		WithBusinessCache(cache.New(redisClient, "businesses", logger))
	categoryService := services.NewCategoryService(categoryRepo, logger).
		WithCache(cache.New(redisClient, "categories", logger))
	fanoutService := services.NewFanoutService(fanoutRepo, logger)
	dailyLimitService := services.NewDailyLimitService(dailyLimitRepo, db, redisClient, logger)
	monetizationService := services.NewMonetizationService(monetizationRepo, storageService, logger)
	automodService := services.NewAutomodService(db, logger)
	postService := services.NewPostService(postRepo, pollRepo, userRepo, businessRepo, relationshipsRepo, categoryRepo, eventRepo, notificationService, fanoutService, fanoutRepo, dailyLimitService, automodService, cfg.Storage.BucketName, logger)
	commentService := services.NewCommentService(commentRepo, postRepo, userRepo, businessRepo, notificationService, logger)
	pollService := services.NewPollService(pollRepo, postRepo, userRepo, notificationService, logger)
	eventService := services.NewEventService(eventRepo, postRepo, userRepo, notificationService, logger)
	authService := services.NewAuthService(userRepo, adminRepo, passwordService, jwtService, emailService, tokenStorage, mfaService, cfg, logger)
	authService.SetNotificationService(notificationService)
	chatService := services.NewChatService(conversationRepo, messageRepo, userRepo, businessRepo, relationshipsRepo, notificationService, wsHub, logger)
	searchService := services.NewSearchService(searchRepo, postRepo, userRepo, businessRepo, categoryRepo, relationshipsRepo, logger).
		WithCache(cache.New(redisClient, "discover", logger))
	reportService := services.NewReportService(reportRepo, postRepo, userRepo, validator)
	feedbackService := services.NewFeedbackService(feedbackRepo, validator)
	adminService := services.NewAdminService(adminRepo, db, fcmClient, notificationService, logger)
	helpChatService := services.NewHelpChatService(helpChatRepo, logger)
	helpChatService.SetNotificationService(notificationService)
	// Proactive re-engagement jobs (event reminders, dormant win-back, sell
	// expiring-soon). Scheduled hourly + leader-elected below.
	engagementService := services.NewEngagementService(db, notificationService, logger).
		WithEmail(emailService, redisClient).
		WithVerification(tokenStorage, jwtService)

	// Initialize middleware
	sugaredLogger.Info("Initializing middleware...")
	authMiddleware := middleware.NewAuthMiddleware(jwtService, userRepo, tokenStorage, logger)
	// verifiedAuth requires email verification; use for create/update/delete (post, comment, follow, etc.)
	verifiedAuth := authMiddleware.RequireVerifiedEmail()
	rateLimiter := middleware.NewRateLimiter(redisClient, logger)
	// IP-keyed cap for the unauthenticated read surface — makes catalog
	// scraping impractical while leaving real browsing untouched.
	publicReadRL := rateLimiter.LimitByType("public-read")
	banMiddleware := middleware.NewBanMiddleware(adminRepo, logger)

	// Set Gin mode
	if cfg.Server.Env == "production" {
		gin.SetMode(gin.ReleaseMode)
	}

	// Create router
	router := gin.New()

	// Trust only the configured reverse-proxy network for X-Forwarded-For.
	// Without this Gin trusts ALL proxies, letting any client spoof XFF and
	// bypass IP bans / rate limits. Defaults to private docker ranges.
	if err := router.SetTrustedProxies(cfg.Server.TrustedProxies); err != nil {
		sugaredLogger.Warnw("failed to set trusted proxies; falling back to gin default", "error", err)
	}

	// Set max multipart memory (10 MB for file uploads)
	router.MaxMultipartMemory = 10 << 20

	// Global middleware.
	router.Use(gin.Recovery())
	router.Use(middleware.Logger(sugaredLogger))
	router.Use(middleware.CORS(cfg.CORS))
	router.Use(middleware.RequestID())
	router.Use(middleware.SecurityHeaders())
	router.Use(middleware.BodyLimit(middleware.DefaultMaxBodyBytes))
	router.Use(middleware.Timeout(middleware.DefaultRequestTimeout))
	router.Use(banMiddleware.Enforce())

	// gzip JSON responses (excludes uploads, websocket, metrics)
	router.Use(gzip.Gzip(
		gzip.DefaultCompression,
		gzip.WithExcludedPaths([]string{
			"/api/v1/posts/upload-image",
			"/api/v1/users/me/avatar",
			"/api/v1/users/me/cover",
			"/api/v1/businesses/", // covers /:id/avatar /cover /attachments
			"/api/v1/chat/ws",
			"/metrics",
			"/health",
		}),
	))

	// OpenTelemetry: in-flight count, request duration/count metrics, and tracing
	router.Use(telem.MeterRequestsInFlight())
	router.Use(telem.MeterRequestDuration())
	if telem.Stack() != nil {
		router.Use(otelgin.Middleware("hamsaya-backend"))
		sugaredLogger.Info("OpenTelemetry tracing and metrics middleware enabled")
	}

	// Initialize handlers
	sugaredLogger.Info("Initializing handlers...")
	healthHandler := handlers.NewHealthHandler(db, redisClient)
	authHandler := handlers.NewAuthHandler(authService, validator, logger)
	adminCookieCfg := utils.NewCookieConfig(cfg.Server.Env, cfg.Server.AdminCookieDomain)
	featureFlagRepo := repositories.NewFeatureFlagRepository(db)
	systemHandler := handlers.NewSystemHandler(db, redisClient, featureFlagRepo, wsHub, storageService.Client(), logger)
	storageHandler := handlers.NewStorageHandler(storageService.Client(), logger)
	backupService, err := services.NewBackupService(db, cfg, logger)
	if err != nil {
		logger.Fatal("Failed to create backup service", zap.Error(err))
	}
	backupHandler := handlers.NewBackupHandler(backupService, logger)

	deletionRequestService := services.NewDeletionRequestService(db, logger).WithStorage(storageService)
	deletionRequestHandler := handlers.NewDeletionRequestHandler(deletionRequestService, adminService, logger)
	savedSearchAdminHandler := handlers.NewSavedSearchAdminHandler(db, logger)

	automodHandler := handlers.NewAutomodHandler(automodService, adminService, logger)

	mediaModerationService := services.NewMediaModerationService(db, logger)
	mediaModerationHandler := handlers.NewMediaModerationHandler(mediaModerationService, adminService, logger)
	customRoleRepo := repositories.NewCustomRoleRepository(db)
	adminAuthHandler := handlers.NewAdminAuthHandler(authService, customRoleRepo, validator, logger, adminCookieCfg, cfg.JWT)
	customRoleHandler := handlers.NewCustomRoleHandler(customRoleRepo, logger)
	mfaHandler := handlers.NewMFAHandler(mfaService, validator, logger)
	oauthHandler := handlers.NewOAuthHandler(authService, oauthService, validator, logger)
	profileHandler := handlers.NewProfileHandler(profileService, storageService, deletionRequestService, validator, logger)
	relationshipsHandler := handlers.NewRelationshipsHandler(relationshipsService, logger)
	postHandler := handlers.NewPostHandler(postService, storageService, validator, logger)
	commentHandler := handlers.NewCommentHandler(commentService, validator, logger)
	pollHandler := handlers.NewPollHandler(pollService, validator, logger)
	eventHandler := handlers.NewEventHandler(eventService, validator, logger)
	businessHandler := handlers.NewBusinessHandler(businessService, storageService, validator, logger)
	businessReviewHandler := handlers.NewBusinessReviewHandler(businessReviewService, userRepo, validator, logger)
	businessVerificationHandler := handlers.NewBusinessVerificationHandler(businessVerificationService, storageService, adminService, validator, logger)
	categoryHandler := handlers.NewCategoryHandler(categoryService, validator, logger)
	chatHandler := handlers.NewChatHandler(chatService, wsHub, validator, logger, cfg)
	notificationHandler := handlers.NewNotificationHandler(notificationService, validator, logger)
	searchHandler := handlers.NewSearchHandler(searchService, validator, logger)
	reportHandler := handlers.NewReportHandler(reportService)
	feedbackHandler := handlers.NewFeedbackHandler(feedbackService)
	adminHandler := handlers.NewAdminHandler(adminService, mfaService, authService, validator, logger)
	helpChatHandler := handlers.NewHelpChatHandler(helpChatService, validator, logger)
	dailyLimitHandler := handlers.NewDailyLimitHandler(dailyLimitService, userRepo, validator, logger)
	monetizationHandler := handlers.NewMonetizationHandler(monetizationService, storageService, validator, logger, redisClient)
	appLogHandler := handlers.NewAppLogHandler(appLogRepo, logger)
	appVersionHandler := handlers.NewAppVersionHandler(cfg.AppVersion)

	// Health check routes (no versioning)
	router.GET("/health", healthHandler.Health)
	router.GET("/health/live", healthHandler.Live)
	router.GET("/health/ready", healthHandler.Ready)
	router.GET("/health/startup", healthHandler.Startup)
	router.GET("/health/version", healthHandler.Version)
	router.GET("/health/metrics", healthHandler.Metrics)

	// Infra-internal diagnostics leak pool/connection internals — only exposed
	// outside production. In prod use /metrics + Grafana instead.
	if cfg.Server.Env != "production" {
		router.GET("/health/db-stats", healthHandler.DBStats)
		router.GET("/health/redis-stats", healthHandler.RedisStats)
	}

	// Prometheus metrics endpoint for scraping. Optionally token-gated: when
	// METRICS_TOKEN is set, callers must send `Authorization: Bearer <token>`
	// (configure prometheus.yml with a matching bearer_token). Left open when
	// unset for backward compatibility — set it in production, where the host
	// is reachable through Traefik.
	metricsHandler := gin.WrapH(promhttp.Handler())
	metricsToken := os.Getenv("METRICS_TOKEN")
	router.GET("/metrics", func(c *gin.Context) {
		if metricsToken != "" && c.GetHeader("Authorization") != "Bearer "+metricsToken {
			c.AbortWithStatus(http.StatusUnauthorized)
			return
		}
		metricsHandler(c)
	})
	if metricsToken == "" && cfg.Server.Env == "production" {
		sugaredLogger.Warn("METRICS_TOKEN not set — /metrics is unauthenticated; set it to require a bearer token")
	}

	// Swagger API documentation — non-production only (publishes full API surface).
	if cfg.Server.Env != "production" {
		router.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))
		sugaredLogger.Info("Swagger UI available at /swagger/index.html")
	} else {
		sugaredLogger.Info("Swagger UI disabled in production")
	}

	// Brand icon served to email recipients. Public, no auth — referenced as
	// `<img src>` from transactional email templates. Long Cache-Control because
	// the asset is embedded in the binary and immutable per deploy.
	router.GET("/email-icon.jpg", func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=86400")
		c.Data(http.StatusOK, "image/jpeg", services.EmailIconBytes())
	})

	// API v1 routes
	v1 := router.Group("/api/v1")
	{
		// Storage stream proxy — public, no auth (bucket itself is public-read).
		// Used by the admin panel when it can't reach MinIO directly + as a
		// stable single-origin media URL for clients. Rate-limited by IP so
		// the open endpoint can't be abused for bandwidth.
		v1.GET("/storage/*key", rateLimiter.LimitByType("storage-stream"), storageHandler.Stream)

		// App update gate — public, no auth (runs before login). Backend-driven
		// so it works where Google Play / iTunes lookups are blocked.
		v1.GET("/app/version", appVersionHandler.GetAppVersion)
		// Platform-aware "Open Hamsaya" redirect for emails (iOS→App Store,
		// Android→Play, else→website). Public, no auth.
		v1.GET("/app/open", appVersionHandler.OpenApp)

		// Explicit /users/me/* routes first so they always match (avoid 404 from param route)
		v1.GET("/users/me/posts", authMiddleware.RequireAuth(), postHandler.GetMyPosts)
		v1.GET("/users/me/bookmarks", authMiddleware.RequireAuth(), postHandler.GetMyBookmarks)
		v1.GET("/users/me/events", authMiddleware.RequireAuth(), postHandler.GetMyEvents)

		// Public auth routes (with rate limiting)
		auth := v1.Group("/auth")
		{
			// Registration and login with strict rate limiting
			auth.POST("/register", rateLimiter.LimitAuth(), authHandler.Register)
			auth.POST("/login", rateLimiter.LimitLoginAttempts(), authHandler.Login)
			auth.POST("/unified", rateLimiter.LimitLoginAttempts(), authHandler.UnifiedAuth)
			auth.POST("/refresh", rateLimiter.LimitAuth(), authHandler.RefreshToken)
			auth.POST("/device/login", rateLimiter.LimitAuth(), authHandler.DeviceLogin)

			// Email and password flows
			auth.POST("/verify-email", rateLimiter.LimitAuth(), authHandler.VerifyEmail)
			auth.POST("/forgot-password", rateLimiter.LimitStrict(), authHandler.ForgotPassword)
			auth.POST("/verify-reset-code", rateLimiter.LimitPasswordReset(), authHandler.VerifyResetCode)
			auth.POST("/reset-password", rateLimiter.LimitPasswordReset(), authHandler.ResetPassword)

			// MFA verification
			auth.POST("/mfa/verify", rateLimiter.LimitAuth(), authHandler.VerifyMFA)

			// OAuth authentication
			auth.POST("/oauth/google", rateLimiter.LimitAuth(), oauthHandler.GoogleOAuth)
			auth.POST("/oauth/facebook", rateLimiter.LimitAuth(), oauthHandler.FacebookOAuth)
			auth.POST("/oauth/apple", rateLimiter.LimitAuth(), oauthHandler.AppleOAuth)

			// Admin SPA cookie-auth flow (HttpOnly + CSRF). Parallel to the
			// JSON-token endpoints above; mobile clients keep using /login.
			// Rate limiting intentionally disabled on /admin/login and the
			// MFA/refresh helpers per operator request. Brute-force defence
			// for the admin panel must come from external means (IP allow-
			// list at the reverse proxy, MFA on every admin, account lockout
			// after N failed attempts in auth_service).
			auth.POST("/admin/login", adminAuthHandler.AdminLogin)
			auth.POST("/admin/refresh", adminAuthHandler.AdminRefresh)
			auth.POST("/admin/mfa/verify", adminAuthHandler.AdminMFAVerify)
			auth.POST("/admin/logout", authMiddleware.RequireAuth(), middleware.CSRF(), adminAuthHandler.AdminLogout)

			// Protected auth routes (require authentication)
			auth.POST("/logout", authMiddleware.RequireAuth(), authHandler.Logout)
			auth.POST("/logout-all", authMiddleware.RequireAuth(), authHandler.LogoutAll)
			auth.POST("/send-verification-email", authMiddleware.RequireAuth(), authHandler.SendVerificationEmail)
			auth.POST("/change-password", verifiedAuth, authHandler.ChangePassword)
			auth.GET("/sessions", authMiddleware.RequireAuth(), authHandler.GetActiveSessions)
			auth.POST("/device/register", authMiddleware.RequireAuth(), authHandler.RegisterDevice)
			auth.DELETE("/device/:id", authMiddleware.RequireAuth(), authHandler.RevokeDevice)
		}

		// MFA routes (require verified email — enrolling/disabling MFA on an unverified account is an account-takeover vector)
		mfaHandler.RegisterRoutes(v1, verifiedAuth)

		// Profile routes
		users := v1.Group("/users")
		{
			// /me/posts, /me/bookmarks, /me/events are registered above on v1

			// Protected routes (require authentication)
			users.GET("/me", authMiddleware.RequireAuth(), profileHandler.GetMyProfile)
			users.PUT("/me", authMiddleware.RequireAuth(), profileHandler.UpdateProfile)
			users.DELETE("/me", verifiedAuth, profileHandler.DeleteAccount)
			users.POST("/me/avatar", verifiedAuth, profileHandler.UploadAvatar)
			users.DELETE("/me/avatar", verifiedAuth, profileHandler.DeleteAvatar)
			users.POST("/me/cover", verifiedAuth, profileHandler.UploadCover)
			users.DELETE("/me/cover", verifiedAuth, profileHandler.DeleteCover)
			// GDPR Article 20: per-user data export. 1 / 24h. Requires verified email so unverified accounts can't exfiltrate data.
			users.GET("/me/export", verifiedAuth, rateLimiter.LimitDataExport(), profileHandler.ExportData)

			// Require auth for user profile and relationship views
			users.GET("/:user_id", authMiddleware.OptionalAuth(), publicReadRL, profileHandler.GetUserProfile)

			// Relationship routes (require authentication)
			users.POST("/:user_id/follow", verifiedAuth, relationshipsHandler.FollowUser)
			users.DELETE("/:user_id/follow", verifiedAuth, relationshipsHandler.UnfollowUser)
			users.GET("/:user_id/followers", authMiddleware.RequireAuth(), relationshipsHandler.GetFollowers)
			// Gin can't mix "me" literal with :user_id wildcard at the same
			// segment — reuse the wildcard and treat it as the follower id.
			users.DELETE("/:user_id/follower", authMiddleware.RequireAuth(), relationshipsHandler.RemoveFollower)
			users.GET("/:user_id/following", authMiddleware.RequireAuth(), relationshipsHandler.GetFollowing)
			users.POST("/:user_id/block", verifiedAuth, relationshipsHandler.BlockUser)
			users.DELETE("/:user_id/block", verifiedAuth, relationshipsHandler.UnblockUser)
			users.GET("/blocked", authMiddleware.RequireAuth(), relationshipsHandler.GetBlockedUsers)
			users.GET("/:user_id/relationship", authMiddleware.RequireAuth(), relationshipsHandler.GetRelationshipStatus)

			// User reporting (require authentication + rate limiting)
			users.POST("/:user_id/report", verifiedAuth, rateLimiter.LimitReports(), reportHandler.ReportUser)
		}

		// Post routes
		postAudience := middleware.RequirePostAudience(db, "post_id")
		commentAudience := middleware.RequirePostAudience(db, "comment_id")
		pollAudience := middleware.RequirePostAudience(db, "poll_id")
		posts := v1.Group("/posts")
		{
			// Feed + detail reads are public (guest browsing); engagement fields
			// (liked_by_me etc.) are only populated when a token is present.
			posts.GET("", authMiddleware.OptionalAuth(), publicReadRL, postHandler.GetFeed)
			// /posts/feed must be registered before /:post_id to avoid the param route catching it
			posts.GET("/feed", authMiddleware.RequireAuth(), postHandler.GetPersonalizedFeed)
			// Daily limit usage — must come before /:post_id for the same reason.
			posts.GET("/daily-limits", authMiddleware.RequireAuth(), dailyLimitHandler.GetMyDailyLimits)
			posts.GET("/slug/:slug", authMiddleware.OptionalAuth(), publicReadRL, postHandler.GetPostByPublicSlug)
			posts.GET("/:post_id", authMiddleware.OptionalAuth(), publicReadRL, postHandler.GetPost)
			// Users who liked a post (for the "liked by" sheet).
			posts.GET("/:post_id/likes", authMiddleware.RequireAuth(), postAudience, postHandler.GetPostLikes)
			// Record a unique post view (feeds the total-views count).
			posts.POST("/:post_id/view", authMiddleware.RequireAuth(), postAudience, postHandler.RecordPostView)

			// Protected routes (require verified email)
			posts.POST("", verifiedAuth, rateLimiter.LimitPostsCreate(), postHandler.CreatePost)
			posts.POST("/upload-image", verifiedAuth, rateLimiter.LimitPostsCreate(), postHandler.UploadPostImage)
			posts.PUT("/:post_id", verifiedAuth, postHandler.UpdatePost)
			posts.DELETE("/:post_id", verifiedAuth, postHandler.DeletePost)

			// Post interactions (require verified email)
			posts.POST("/:post_id/like", verifiedAuth, postAudience, postHandler.LikePost)
			posts.DELETE("/:post_id/like", verifiedAuth, postHandler.UnlikePost)
			posts.POST("/:post_id/bookmark", verifiedAuth, postAudience, postHandler.BookmarkPost)
			posts.DELETE("/:post_id/bookmark", verifiedAuth, postHandler.UnbookmarkPost)
			posts.POST("/:post_id/share", verifiedAuth, postAudience, postHandler.SharePost)
			posts.POST("/:post_id/resell", verifiedAuth, postHandler.ResellPost)
			posts.POST("/:post_id/report", verifiedAuth, rateLimiter.LimitReports(), postAudience, reportHandler.ReportPost)

			// Comment routes
			posts.GET("/:post_id/comments", authMiddleware.OptionalAuth(), publicReadRL, postAudience, commentHandler.GetPostComments)
			posts.POST("/:post_id/comments", verifiedAuth, postAudience, commentHandler.CreateComment)

			// Poll routes
			posts.GET("/:post_id/polls", authMiddleware.OptionalAuth(), publicReadRL, postAudience, pollHandler.GetPostPoll)
			posts.POST("/:post_id/polls", verifiedAuth, postAudience, pollHandler.CreatePoll)
		}

		// Comment routes
		comments := v1.Group("/comments")
		{
			comments.GET("/:comment_id", authMiddleware.RequireAuth(), commentAudience, commentHandler.GetComment)
			comments.PUT("/:comment_id", verifiedAuth, commentHandler.UpdateComment)
			comments.DELETE("/:comment_id", verifiedAuth, commentHandler.DeleteComment)
			comments.GET("/:comment_id/replies", authMiddleware.RequireAuth(), commentAudience, commentHandler.GetCommentReplies)
			comments.POST("/:comment_id/like", verifiedAuth, commentAudience, commentHandler.LikeComment)
			comments.DELETE("/:comment_id/like", verifiedAuth, commentHandler.UnlikeComment)
			comments.POST("/:comment_id/report", verifiedAuth, rateLimiter.LimitReports(), commentAudience, reportHandler.ReportComment)
		}

		// Poll routes
		polls := v1.Group("/polls")
		{
			polls.GET("/:poll_id", authMiddleware.RequireAuth(), pollAudience, pollHandler.GetPoll)
			polls.POST("/:poll_id/vote", verifiedAuth, pollAudience, pollHandler.VotePoll)
			polls.DELETE("/:poll_id/vote", verifiedAuth, pollAudience, pollHandler.DeleteVote)
		}

		// Event routes
		events := v1.Group("/events")
		{
			events.GET("/:post_id/interest", authMiddleware.RequireAuth(), postAudience, eventHandler.GetEventInterestStatus)
			events.POST("/:post_id/interest", verifiedAuth, postAudience, eventHandler.SetEventInterest)
			events.DELETE("/:post_id/interest", verifiedAuth, postAudience, eventHandler.RemoveEventInterest)
			events.GET("/:post_id/interested", authMiddleware.RequireAuth(), postAudience, eventHandler.GetInterestedUsers)
			events.GET("/:post_id/going", authMiddleware.RequireAuth(), postAudience, eventHandler.GetGoingUsers)
		}

		// Business routes
		businesses := v1.Group("/businesses")
		{
			// Static and more specific routes first (before /:business_id)
			businesses.GET("/search", authMiddleware.OptionalAuth(), publicReadRL, businessHandler.ListBusinesses)
			businesses.GET("/categories", authMiddleware.OptionalAuth(), businessHandler.GetCategories)
			businesses.GET("/:business_id/hours", businessHandler.GetBusinessHours)
			businesses.GET("/:business_id/attachments", authMiddleware.OptionalAuth(), publicReadRL, businessHandler.GetGallery)
			businesses.GET("/:business_id/insights", authMiddleware.RequireAuth(), businessHandler.GetBusinessInsights)

			// Business verification (owner submits documents; requires verified email)
			businesses.POST("/:business_id/verification", verifiedAuth, businessVerificationHandler.SubmitVerification)
			businesses.GET("/:business_id/verification", authMiddleware.RequireAuth(), businessVerificationHandler.GetVerificationStatus)

			businesses.GET("/:business_id", authMiddleware.OptionalAuth(), publicReadRL, businessHandler.GetBusiness)

			// Protected routes (require verified email)
			businesses.GET("", authMiddleware.RequireAuth(), businessHandler.GetMyBusinesses)
			businesses.POST("", verifiedAuth, businessHandler.CreateBusiness)
			businesses.PUT("/:business_id", verifiedAuth, businessHandler.UpdateBusiness)
			businesses.DELETE("/:business_id", verifiedAuth, businessHandler.DeleteBusiness)

			// Business media (require verified email)
			businesses.POST("/:business_id/avatar", verifiedAuth, businessHandler.UploadAvatar)
			businesses.POST("/:business_id/cover", verifiedAuth, businessHandler.UploadCover)
			businesses.POST("/:business_id/attachments", verifiedAuth, businessHandler.AddGalleryImage)
			businesses.DELETE("/:business_id/attachments/:attachment_id", verifiedAuth, businessHandler.DeleteGalleryImage)

			// Business hours (POST requires verified email)
			businesses.POST("/:business_id/hours", verifiedAuth, businessHandler.SetBusinessHours)

			// Business following (require verified email)
			businesses.POST("/:business_id/follow", verifiedAuth, businessHandler.FollowBusiness)
			businesses.DELETE("/:business_id/follow", verifiedAuth, businessHandler.UnfollowBusiness)

			// Business reporting (require verified email + rate limiting)
			businesses.POST("/:business_id/report", verifiedAuth, rateLimiter.LimitReports(), reportHandler.ReportBusiness)

			// Business reviews. List + stats are public (cached/owner discovery).
			// Write paths require verified email so spam reviews are gated.
			businesses.GET("/:business_id/reviews", businessReviewHandler.ListReviews)
			businesses.GET("/:business_id/reviews/stats", businessReviewHandler.GetStats)
			businesses.GET("/:business_id/reviews/me", authMiddleware.RequireAuth(), businessReviewHandler.GetMyReview)
			businesses.POST("/:business_id/reviews", verifiedAuth, businessReviewHandler.SubmitReview)
			businesses.PUT("/:business_id/reviews/:review_id", verifiedAuth, businessReviewHandler.UpdateReview)
			businesses.DELETE("/:business_id/reviews/:review_id", verifiedAuth, businessReviewHandler.DeleteReview)
		}

		// Category routes (marketplace categories)
		savedSearchHandler := handlers.NewSavedSaleSearchHandler(db)
		savedSearches := v1.Group("/saved-sale-searches", authMiddleware.RequireAuth())
		savedSearches.GET("", savedSearchHandler.List)
		savedSearches.POST("", savedSearchHandler.Create)
		savedSearches.DELETE("/:id", savedSearchHandler.Delete)

		categories := v1.Group("/categories")
		{
			categories.GET("", authMiddleware.OptionalAuth(), categoryHandler.ListCategories)
			categories.GET("/:category_id", authMiddleware.RequireAuth(), categoryHandler.GetCategory)
		}

		// Chat routes — WS uses plain auth (only needs to receive frames, no
		// email verification required). Send/write endpoints use verifiedAuth.
		chat := v1.Group("/chat")
		{
			// WebSocket: plain auth — unverified users still need real-time
			// notification + chat frames.
			chat.GET("/ws", authMiddleware.RequireAuth(), chatHandler.HandleWebSocket)

			// HTTP endpoints — write operations still require verified email
			chat.POST("/messages", verifiedAuth, rateLimiter.LimitChatSend(), chatHandler.SendMessage)
			chat.GET("/conversations", authMiddleware.RequireAuth(), chatHandler.GetConversations)
			chat.GET("/unread-count", authMiddleware.RequireAuth(), chatHandler.GetInboxUnreadCount)
			chat.GET("/conversations/:conversation_id/messages", authMiddleware.RequireAuth(), chatHandler.GetMessages)
			chat.POST("/conversations/:conversation_id/read", authMiddleware.RequireAuth(), chatHandler.MarkConversationAsRead)
			chat.PUT("/messages/:message_id", verifiedAuth, chatHandler.EditMessage)
			chat.DELETE("/messages/:message_id", verifiedAuth, chatHandler.DeleteMessage)
			chat.POST("/messages/:message_id/delete-for-me", verifiedAuth, chatHandler.DeleteMessageForMe)
			chat.POST("/messages/:message_id/report", authMiddleware.RequireAuth(), rateLimiter.LimitReports(), chatHandler.ReportMessage(reportService))
			chat.POST("/messages/:message_id/react", verifiedAuth, chatHandler.ReactToMessage)
			chat.DELETE("/messages/:message_id/react", verifiedAuth, chatHandler.UnreactToMessage)
		}

		// Notification routes (require auth for reads; verified email for writes)
		notifications := v1.Group("/notifications")
		{
			// Notification management (reads: auth only; writes: verified email)
			notifications.GET("", authMiddleware.RequireAuth(), notificationHandler.GetNotifications)
			notifications.GET("/unread-count", authMiddleware.RequireAuth(), notificationHandler.GetUnreadCount)
			notifications.POST("/:notification_id/read", verifiedAuth, notificationHandler.MarkAsRead)
			notifications.POST("/read-all", verifiedAuth, notificationHandler.MarkAllAsRead)
			notifications.DELETE("/:notification_id", verifiedAuth, notificationHandler.DeleteNotification)

			// Notification settings (read: auth; update: verified email)
			notifications.GET("/settings", authMiddleware.RequireAuth(), notificationHandler.GetNotificationSettings)
			notifications.PUT("/settings", verifiedAuth, notificationHandler.UpdateNotificationSetting)

			// FCM token registration (auth only — token must be registerable before email is verified)
			notifications.POST("/fcm-token", authMiddleware.RequireAuth(), notificationHandler.RegisterFCMToken)
			notifications.DELETE("/fcm-token", authMiddleware.RequireAuth(), notificationHandler.UnregisterFCMToken)

			// APNs token registration (iOS direct-to-Apple path; works where Google is blocked)
			notifications.POST("/apns-token", authMiddleware.RequireAuth(), notificationHandler.RegisterAPNsToken)
			notifications.DELETE("/apns-token", authMiddleware.RequireAuth(), notificationHandler.UnregisterAPNsToken)
		}

		// Search and discovery routes — public reads for guest browsing, but
		// rate-limited (full-text + geospatial queries are the most expensive
		// read path). /search/users stays auth-only (user directory).
		searchRL := rateLimiter.LimitByType("search")
		v1.GET("/search", authMiddleware.OptionalAuth(), searchRL, searchHandler.Search)
		v1.GET("/search/posts", authMiddleware.OptionalAuth(), searchRL, searchHandler.SearchPosts)
		v1.GET("/search/users", authMiddleware.RequireAuth(), searchRL, searchHandler.SearchUsers)
		v1.GET("/search/businesses", authMiddleware.OptionalAuth(), searchRL, searchHandler.SearchBusinesses)
		v1.GET("/discover", authMiddleware.OptionalAuth(), searchRL, searchHandler.Discover)

		// Feedback routes (require verified email to submit)
		feedback := v1.Group("/feedback")
		{
			feedback.POST("", verifiedAuth, feedbackHandler.SubmitFeedback)
			feedback.GET("/status", authMiddleware.RequireAuth(), feedbackHandler.GetFeedbackStatus)
		}

		// Help chat routes (user ↔ support)
		helpChat := v1.Group("/help-chat")
		helpChat.Use(authMiddleware.RequireAuth())
		{
			helpChat.POST("/messages", helpChatHandler.SendMessage)
			helpChat.GET("/messages", helpChatHandler.GetMessages)
		}

		// Admin routes — base group requires moderator-or-above. Per-endpoint
		// middleware tightens this where the action exceeds moderator scope.
		// Tier semantics:
		//   RequireAdmin      → moderator, admin, super_admin
		//   RequireAdminOnly  → admin, super_admin (excludes moderator)
		//   RequireSuperAdmin → super_admin only
		adminOnly := authMiddleware.RequireAdminOnly()
		superOnly := authMiddleware.RequireSuperAdmin()

		requirePermission := func(permission string) gin.HandlerFunc {
			return middleware.RequireCustomAdminPermission(customRoleRepo, logger, permission)
		}

		admin := v1.Group("/admin")
		admin.Use(authMiddleware.RequireAdmin())
		{
			// Dashboard & Analytics — admin-tier (mods don't see analytics).
			admin.GET("/stats", adminOnly, requirePermission("ANALYTICS_VIEW"), adminHandler.GetDashboardStats)
			admin.GET("/inbox-counts", requirePermission("REPORTS_VIEW"), adminHandler.GetInboxCounts)
			admin.GET("/analytics/users", adminOnly, requirePermission("ANALYTICS_VIEW"), adminHandler.GetUserAnalytics)
			admin.GET("/analytics/posts", adminOnly, requirePermission("ANALYTICS_VIEW"), adminHandler.GetPostAnalytics)
			admin.GET("/analytics/engagement", adminOnly, requirePermission("ANALYTICS_VIEW"), adminHandler.GetEngagementAnalytics)
			admin.GET("/analytics/businesses", adminOnly, requirePermission("ANALYTICS_VIEW"), adminHandler.GetBusinessAnalytics)
			admin.GET("/analytics/saved-search-alerts", adminOnly, requirePermission("ANALYTICS_VIEW"), savedSearchAdminHandler.Stats)
			admin.GET("/revenue", adminOnly, requirePermission("CREDITS_MANAGE"), adminHandler.GetRevenueSummary)
			admin.GET("/top-content", requirePermission("ANALYTICS_VIEW"), adminHandler.GetTopContent)

			// User Management — read for all admins; suspend/unsuspend admin-only;
			// delete admin-only; role change super_admin-only.
			admin.GET("/users", requirePermission("USERS_VIEW"), adminHandler.ListUsers)
			admin.GET("/users/province-stats", requirePermission("USERS_VIEW"), adminHandler.GetUserProvinceStats)
			admin.GET("/users/:user_id", requirePermission("USERS_VIEW"), adminHandler.GetUser)
			admin.POST("/users/:user_id/suspend", adminOnly, requirePermission("USERS_MUTATE"), adminHandler.SuspendUser)
			admin.POST("/users/:user_id/unsuspend", adminOnly, requirePermission("USERS_MUTATE"), adminHandler.UnsuspendUser)
			admin.DELETE("/users/:user_id", adminOnly, requirePermission("USERS_DELETE"), adminHandler.DeleteUser)
			admin.PUT("/users/:user_id/role", superOnly, requirePermission("USERS_CHANGE_ROLE"), adminHandler.UpdateUserRole)
			admin.POST("/users/:user_id/force-disable-mfa", adminOnly, requirePermission("USERS_MUTATE"), adminHandler.ForceDisableUserMFA)
			admin.POST("/users/:user_id/logout-all", adminOnly, requirePermission("USERS_FORCE_LOGOUT"), adminHandler.ForceLogoutUser)
			admin.GET("/users/:user_id/sessions", adminOnly, requirePermission("USERS_FORCE_LOGOUT"), adminHandler.UserSessionsList)
			admin.POST("/users/:user_id/shadowban", adminOnly, requirePermission("SHADOWBAN"), adminHandler.SetUserShadowban)
			admin.PATCH("/users/:user_id/verification", adminOnly, requirePermission("USERS_VERIFICATION_OVERRIDE"), adminHandler.SetUserVerification)
			admin.GET("/rate-limit-overrides", adminOnly, requirePermission("RATE_LIMITS_OVERRIDE"), adminHandler.RateLimitOverridesList)
			admin.PUT("/users/:user_id/rate-limit", adminOnly, requirePermission("RATE_LIMITS_OVERRIDE"), adminHandler.SetRateLimitOverride)
			admin.DELETE("/users/:user_id/rate-limit", adminOnly, requirePermission("RATE_LIMITS_OVERRIDE"), adminHandler.DeleteRateLimitOverride)

			// Content Moderation — moderator-and-above.
			admin.GET("/posts", requirePermission("POSTS_VIEW"), adminHandler.ListAllPosts)
			admin.GET("/posts/:post_id", requirePermission("POSTS_VIEW"), adminHandler.GetPostDetail)
			admin.DELETE("/posts/:post_id", requirePermission("POSTS_DELETE"), adminHandler.DeletePost)
			admin.POST("/posts/bulk-delete", requirePermission("POSTS_DELETE"), adminHandler.BulkDeletePosts)
			admin.PUT("/posts/:post_id/status", requirePermission("POSTS_MUTATE"), adminHandler.UpdatePostStatus)
			admin.PATCH("/posts/:post_id", requirePermission("POSTS_MUTATE"), adminHandler.UpdatePost)
			admin.GET("/comments", requirePermission("COMMENTS_VIEW"), adminHandler.ListAllComments)
			admin.GET("/comments/:comment_id", requirePermission("COMMENTS_VIEW"), adminHandler.GetComment)
			admin.PATCH("/comments/:comment_id", requirePermission("COMMENTS_MUTATE"), adminHandler.UpdateCommentContent)
			admin.PUT("/comments/:comment_id/restore", requirePermission("COMMENTS_MUTATE"), adminHandler.RestoreComment)
			admin.DELETE("/comments/:comment_id", requirePermission("COMMENTS_DELETE"), adminHandler.DeleteComment)
			admin.POST("/comments/bulk-delete", requirePermission("COMMENTS_DELETE"), adminHandler.BulkDeleteComments)

			// Reports — moderator-and-above.
			admin.GET("/reports/posts", requirePermission("REPORTS_VIEW"), adminHandler.ListPostReports)
			admin.GET("/reports/posts/:report_id", requirePermission("REPORTS_VIEW"), adminHandler.GetPostReport)
			admin.GET("/reports/comments", requirePermission("REPORTS_VIEW"), adminHandler.ListCommentReports)
			admin.GET("/reports/comments/:report_id", requirePermission("REPORTS_VIEW"), adminHandler.GetCommentReport)
			admin.GET("/reports/users", requirePermission("REPORTS_VIEW"), adminHandler.ListUserReports)
			admin.GET("/reports/users/:report_id", requirePermission("REPORTS_VIEW"), adminHandler.GetUserReport)
			admin.GET("/reports/businesses", requirePermission("REPORTS_VIEW"), adminHandler.ListBusinessReports)
			admin.GET("/reports/businesses/:report_id", requirePermission("REPORTS_VIEW"), adminHandler.GetBusinessReport)
			admin.PUT("/reports/:report_type/:report_id/status", requirePermission("REPORTS_RESOLVE"), adminHandler.UpdateReportStatus)

			// Feedback — list for all admins; resolve admin-only.
			admin.GET("/feedback", requirePermission("REPORTS_VIEW"), adminHandler.ListFeedback)
			admin.PUT("/feedback/:feedback_id/resolve", adminOnly, requirePermission("REPORTS_RESOLVE"), adminHandler.ResolveFeedback)

			// Business Management — read+approve for all admins; create+delete admin-only.
			admin.POST("/businesses", adminOnly, requirePermission("BUSINESSES_APPROVE"), businessHandler.CreateBusinessForOwner)
			admin.GET("/businesses", requirePermission("BUSINESSES_VIEW"), adminHandler.ListAllBusinesses)
			admin.GET("/businesses/:business_id", requirePermission("BUSINESSES_VIEW"), adminHandler.GetBusinessDetail)
			admin.PUT("/businesses/:business_id/status", requirePermission("BUSINESSES_APPROVE"), adminHandler.UpdateBusinessStatus)
			admin.DELETE("/businesses/:business_id", adminOnly, requirePermission("BUSINESSES_DELETE"), adminHandler.DeleteBusiness)

			// Business verification review queue — admin-only (grants a
			// public trust mark; moderators don't review these).
			admin.GET("/business-verifications", adminOnly, requirePermission("BUSINESSES_VIEW"), businessVerificationHandler.ListVerifications)
			admin.PATCH("/business-verifications/:request_id", adminOnly, requirePermission("BUSINESSES_APPROVE"), businessVerificationHandler.ReviewVerification)

			// Categories — admin-only (platform config).
			admin.GET("/categories", adminOnly, requirePermission("CATEGORIES_MANAGE"), categoryHandler.GetAllCategories)
			admin.POST("/categories", adminOnly, requirePermission("CATEGORIES_MANAGE"), categoryHandler.CreateCategory)
			admin.PUT("/categories/:category_id", adminOnly, requirePermission("CATEGORIES_MANAGE"), categoryHandler.UpdateCategory)
			admin.DELETE("/categories/:category_id", adminOnly, requirePermission("CATEGORIES_MANAGE"), categoryHandler.DeleteCategory)

			// Push Notifications — broadcast admin-only; targeted super_admin-only
			// (named-user push has higher abuse potential than mass broadcast).
			admin.POST("/notifications/broadcast", adminOnly, requirePermission("NOTIFICATIONS_BROADCAST"), adminHandler.BroadcastNotification)
			admin.POST("/notifications/send", superOnly, requirePermission("NOTIFICATIONS_TARGETED"), adminHandler.SendTargetedNotification)
			admin.GET("/notifications/history", adminOnly, requirePermission("NOTIFICATIONS_BROADCAST"), adminHandler.ListBroadcastHistory)

			// Audit Logs — admin-and-above. Mods don't audit other admins.
			admin.GET("/audit-logs", adminOnly, requirePermission("AUDIT_LOG_VIEW"), adminHandler.ListAuditLogs)

			// Custom named roles — super_admin only for mutations, admin+ for reads.
			admin.GET("/custom-roles", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.List)
			admin.POST("/custom-roles", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.Create)
			admin.GET("/custom-roles/:role_id", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.Get)
			admin.PUT("/custom-roles/:role_id", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.Update)
			admin.DELETE("/custom-roles/:role_id", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.Delete)
			admin.GET("/custom-roles/:role_id/users", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.ListRoleUsers)
			admin.POST("/users/:user_id/custom-role", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.Assign)
			admin.GET("/users/:user_id/custom-role", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), customRoleHandler.GetUserCustomRole)

			// Admin Account Management — list admin-only; mutations super-only.
			admin.GET("/accounts", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), adminHandler.ListAdmins)
			admin.GET("/accounts/invites", adminOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), adminHandler.ListAdminInvites)
			admin.POST("/accounts/invites", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), adminHandler.CreateAdminInvite)
			admin.DELETE("/accounts/invites/:invite_id", superOnly, requirePermission("ADMIN_ACCOUNTS_MANAGE"), adminHandler.RevokeAdminInvite)

			// IP / Device Bans — admin-only (safety hammer).
			admin.GET("/bans/ip", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.ListIPBans)
			admin.POST("/bans/ip", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.CreateIPBan)
			admin.DELETE("/bans/ip/:ban_id", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.DeleteIPBan)
			admin.GET("/bans/devices", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.ListDeviceBans)
			admin.POST("/bans/devices", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.CreateDeviceBan)
			admin.DELETE("/bans/devices/:ban_id", adminOnly, requirePermission("BANS_MANAGE"), adminHandler.DeleteDeviceBan)

			// Help chat — moderator-and-above.
			admin.GET("/help-chat", requirePermission("REPORTS_VIEW"), helpChatHandler.AdminGetThreads)
			admin.GET("/help-chat/:user_id", requirePermission("REPORTS_VIEW"), helpChatHandler.AdminGetUserThread)
			admin.POST("/help-chat/:user_id/reply", requirePermission("REPORTS_RESOLVE"), helpChatHandler.AdminReply)

			// Daily-post-limit management — admin-only.
			admin.GET("/daily-limits", adminOnly, requirePermission("DAILY_LIMITS_MANAGE"), dailyLimitHandler.AdminListLimits)
			admin.PUT("/daily-limits/:post_type", adminOnly, requirePermission("DAILY_LIMITS_MANAGE"), dailyLimitHandler.AdminUpdateLimit)
			admin.GET("/daily-limits/overrides", adminOnly, requirePermission("DAILY_LIMITS_OVERRIDE"), dailyLimitHandler.AdminListAllOverrides)
			admin.GET("/users/:user_id/daily-limits", adminOnly, requirePermission("DAILY_LIMITS_OVERRIDE"), dailyLimitHandler.AdminListOverridesForUser)
			admin.PUT("/users/:user_id/daily-limits/:post_type", adminOnly, requirePermission("DAILY_LIMITS_OVERRIDE"), dailyLimitHandler.AdminSetOverrideForUser)
			admin.DELETE("/users/:user_id/daily-limits/:post_type", adminOnly, requirePermission("DAILY_LIMITS_OVERRIDE"), dailyLimitHandler.AdminDeleteOverrideForUser)

			// Monetization — admin-only. The user-facing surface (advertiser
			// submission, boost purchase, credit topup) lives elsewhere; these
			// routes are oversight + ad review only.
			admin.GET("/ads", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.ListAds)
			admin.POST("/ads", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.CreateAd)
			admin.GET("/ads/:ad_id", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.GetAd)
			admin.PUT("/ads/:ad_id", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.UpdateAd)
			admin.PUT("/ads/:ad_id/approve", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.ApproveAd)
			admin.PUT("/ads/:ad_id/reject", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.RejectAd)
			admin.DELETE("/ads/:ad_id", adminOnly, requirePermission("ADS_MANAGE"), monetizationHandler.DeleteAd)

			admin.GET("/credits", adminOnly, requirePermission("CREDITS_MANAGE"), monetizationHandler.ListBalances)
			admin.GET("/credits/:user_id", adminOnly, requirePermission("CREDITS_MANAGE"), monetizationHandler.GetUserCredits)
			admin.POST("/credits/:user_id/adjust", adminOnly, requirePermission("CREDITS_MANAGE"), monetizationHandler.AdjustUserCredits)

			admin.GET("/boosts", adminOnly, requirePermission("BOOSTS_MANAGE"), monetizationHandler.ListBoosts)
			admin.PUT("/boosts/:boost_id/cancel", adminOnly, requirePermission("BOOSTS_MANAGE"), monetizationHandler.CancelBoost)

			// /admin/system/* — super_admin exclusive platform telemetry +
			// feature-flag controls. RequireSuperAdmin replaces (not stacks
			// with) the group middleware here, but Gin runs both — moderator
			// requests are rejected by RequireSuperAdmin before reaching the
			// handler, which is the desired behavior.
			admin.GET("/system/build-info", superOnly, requirePermission("SYSTEM_HEALTH"), systemHandler.BuildInfo)
			admin.GET("/system/health", superOnly, requirePermission("SYSTEM_HEALTH"), systemHandler.ServiceHealth)
			admin.GET("/system/table-stats", superOnly, requirePermission("SYSTEM_HEALTH"), systemHandler.TableStats)
			admin.GET("/system/sessions", superOnly, requirePermission("SYSTEM_SETTINGS"), systemHandler.SessionsList)
			admin.POST("/system/sessions/:session_id/revoke", superOnly, requirePermission("SYSTEM_SETTINGS"), systemHandler.SessionRevoke)
			admin.GET("/system/flags", superOnly, requirePermission("FEATURE_FLAGS"), systemHandler.FlagsList)
			admin.PUT("/system/flags/:key", superOnly, requirePermission("FEATURE_FLAGS"), systemHandler.FlagsToggle)
			admin.GET("/system/denylist-stats", superOnly, requirePermission("SYSTEM_HEALTH"), systemHandler.DenylistStats)

			// Database backups (super_admin only — read history, trigger
			// ad-hoc, presigned download). Restore is intentionally NOT a
			// route; that operation must run from a trusted operator
			// shell, never via the dashboard.
			// Automod rules — admin CRUD.
			admin.GET("/automod/rules", adminOnly, requirePermission("AUTOMOD_MANAGE"), automodHandler.List)
			admin.POST("/automod/rules", adminOnly, requirePermission("AUTOMOD_MANAGE"), automodHandler.Create)
			admin.PUT("/automod/rules/:id", adminOnly, requirePermission("AUTOMOD_MANAGE"), automodHandler.Update)
			admin.DELETE("/automod/rules/:id", adminOnly, requirePermission("AUTOMOD_MANAGE"), automodHandler.Delete)

			// Media moderation queue — review uploaded attachments after publish.
			admin.GET("/media-moderation", adminOnly, requirePermission("MEDIA_MODERATION"), mediaModerationHandler.List)
			admin.POST("/media-moderation/:attachment_id/approve", adminOnly, requirePermission("MEDIA_MODERATION"), mediaModerationHandler.Approve)
			admin.POST("/media-moderation/:attachment_id/reject", adminOnly, requirePermission("MEDIA_MODERATION"), mediaModerationHandler.Reject)

			// GDPR / DSAR account deletion request queue.
			admin.GET("/deletion-requests", adminOnly, requirePermission("DELETION_REQUESTS_MANAGE"), deletionRequestHandler.List)
			admin.POST("/deletion-requests", adminOnly, requirePermission("DELETION_REQUESTS_MANAGE"), deletionRequestHandler.Create)
			admin.POST("/deletion-requests/:id/approve", adminOnly, requirePermission("DELETION_REQUESTS_MANAGE"), deletionRequestHandler.Approve)
			admin.POST("/deletion-requests/:id/reject", adminOnly, requirePermission("DELETION_REQUESTS_MANAGE"), deletionRequestHandler.Reject)

			admin.GET("/system/backups", superOnly, requirePermission("BACKUPS_MANAGE"), backupHandler.List)
			admin.POST("/system/backups/run", superOnly, requirePermission("BACKUPS_MANAGE"), backupHandler.Run)
			admin.GET("/system/backups/:id/download", superOnly, requirePermission("BACKUPS_MANAGE"), backupHandler.Download)

			// Application logs — super_admin only. Backed by the DBLogSink
			// (pkg/observability) which mirrors warn+ entries to app_logs.
			admin.GET("/logs", superOnly, requirePermission("LOGS_VIEW"), appLogHandler.List)

			// Business review moderation. Hide/unhide a review without deleting
			// it (preserves audit trail; trigger updates aggregates).
			admin.GET("/businesses/:business_id/reviews", requirePermission("BUSINESSES_VIEW"), businessReviewHandler.AdminListReviews)
			admin.PATCH("/business-reviews/:review_id/hidden", requirePermission("BUSINESSES_APPROVE"), businessReviewHandler.SetHidden)
			admin.DELETE("/business-reviews/:review_id", requirePermission("BUSINESSES_APPROVE"), businessReviewHandler.DeleteReview)
		}

		// Public-facing ads — mobile feed fetches active placements without
		// authentication so logged-out browsing still serves ads. Impression
		// and click counters are best-effort, fire-and-forget. The handler
		// performs per-(ad, IP) Redis SETNX dedupe so repeat fires from the
		// same client collapse to one count; the rate-limit middleware caps
		// raw request volume so script-driven floods can't pin Redis or DB.
		v1.GET("/ads/active", monetizationHandler.ListActiveAdsPublic)
		v1.POST("/ads/:ad_id/impression", rateLimiter.LimitByType("ad-tracking"), monetizationHandler.RecordAdImpression)
		v1.POST("/ads/:ad_id/click", rateLimiter.LimitByType("ad-tracking"), monetizationHandler.RecordAdClick)

		// Placeholder for future routes
		v1.GET("/ping", func(c *gin.Context) {
			utils.SendSuccess(c, http.StatusOK, "pong", gin.H{
				"version": "1.0.0",
				"service": "hamsaya-backend",
			})
		})
	}

	sugaredLogger.Info("Routes registered successfully")

	// Bind to all interfaces when host is empty or localhost so the app can connect via LAN IP (e.g. 192.168.x.x:8080)
	host := cfg.Server.Host
	if host == "" || host == "localhost" || host == "127.0.0.1" {
		host = "0.0.0.0"
	}
	port := cfg.Server.Port
	if port == "" {
		port = "8080"
	}
	addr := fmt.Sprintf("%s:%s", host, port)
	srv := &http.Server{
		Addr:           addr,
		Handler:        router,
		ReadTimeout:    15 * time.Second,
		WriteTimeout:   15 * time.Second,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 1 << 20, // 1 MB
	}

	// Boost expiry sweeper — flips ACTIVE boosts past their end_at to
	// EXPIRED every 15 minutes so the admin panel and public queries stay
	// accurate without relying on lazy filtering alone.
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()
		consecutiveFailures := 0
		for range ticker.C {
			// Per-tick timeout so a hung query never blocks subsequent runs.
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			res, err := db.Pool.Exec(ctx, `
				UPDATE boosts SET status = 'EXPIRED'
				WHERE status = 'ACTIVE' AND expires_at < NOW()
			`)
			cancel()
			if err != nil {
				consecutiveFailures++
				if consecutiveFailures >= 3 {
					sugaredLogger.Errorw("boost expiry sweep failing repeatedly",
						"failures", consecutiveFailures, "error", err)
				} else {
					sugaredLogger.Warnw("boost expiry sweep failed", "error", err)
				}
				continue
			}
			consecutiveFailures = 0
			if res.RowsAffected() > 0 {
				sugaredLogger.Infow("boost expiry sweep", "expired", res.RowsAffected())
			}
		}
	}()

	// Start server in a goroutine
	go func() {
		sugaredLogger.Infow("Starting HTTP server", "address", addr)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			sugaredLogger.Fatalw("Failed to start server", "error", err)
		}
	}()

	sugaredLogger.Infow("Server started successfully",
		"address", addr,
		"env", cfg.Server.Env,
	)

	// Wait for interrupt signal to gracefully shut down the server
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// runIfLeader executes fn only when this instance holds the named Redis lock.
	// Lock TTL is shorter than the job interval, so a crashed leader's lock expires
	// before the next tick and another instance can take over.
	runIfLeader := func(jobName, lockKey string, lockTTL time.Duration, fn func(context.Context) error) {
		runCtx, cancel := context.WithTimeout(context.Background(), lockTTL)
		defer cancel()
		lock, err := redislock.Acquire(runCtx, redisClient, lockKey, lockTTL)
		if err != nil {
			if errors.Is(err, redislock.ErrNotAcquired) {
				return // another instance is running the job
			}
			sugaredLogger.Warnw("Background job lock error", "job", jobName, "error", err)
			return
		}
		defer func() {
			if err := lock.Release(context.Background()); err != nil {
				sugaredLogger.Warnw("Background job lock release error", "job", jobName, "error", err)
			}
		}()
		if err := fn(runCtx); err != nil {
			sugaredLogger.Warnw("Background job failed", "job", jobName, "error", err)
		}
	}

	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			runIfLeader("account media deletion", "lock:account-media-deletion", 50*time.Second, deletionRequestService.RunMediaCleanup)
		}
	}()

	// Background job: expire unsold SELL posts and notify owners (runs every hour).
	// Leader-elected via Redis lock so only one instance executes per tick.
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		expireSellPosts := func(ctx context.Context) error {
			count, err := postService.ProcessExpiredSellPosts(ctx)
			if err != nil {
				return err
			}
			if count > 0 {
				sugaredLogger.Infow("Sell expiry job completed", "expired_count", count)
			}
			return nil
		}

		runIfLeader("sell-expiry", "lock:job:sell-expiry", 30*time.Minute, expireSellPosts)

		for {
			select {
			case <-ticker.C:
				runIfLeader("sell-expiry", "lock:job:sell-expiry", 30*time.Minute, expireSellPosts)
			case <-quit:
				return
			}
		}
	}()

	// Background job: proactive re-engagement pushes (event reminders, dormant
	// win-back, sell expiring-soon). Runs hourly, leader-elected so only one
	// instance sends per tick. Idempotent + deduped against the notifications
	// table; quiet hours + per-user frequency cap apply in the push path.
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		runIfLeader("engagement", "lock:job:engagement", 30*time.Minute, engagementService.RunHourly)

		for {
			select {
			case <-ticker.C:
				runIfLeader("engagement", "lock:job:engagement", 30*time.Minute, engagementService.RunHourly)
			case <-quit:
				return
			}
		}
	}()

	// Background job: purge expired and revoked sessions (runs every 24 hours).
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()

		purgeSessions := func(ctx context.Context) error {
			count, err := userRepo.DeleteExpiredSessions(ctx)
			if err != nil {
				return err
			}
			if count > 0 {
				sugaredLogger.Infow("Session cleanup completed", "deleted_count", count)
			}
			return nil
		}

		runIfLeader("session-cleanup", "lock:job:session-cleanup", 12*time.Hour, purgeSessions)

		for {
			select {
			case <-ticker.C:
				runIfLeader("session-cleanup", "lock:job:session-cleanup", 12*time.Hour, purgeSessions)
			case <-quit:
				return
			}
		}
	}()

	// Background job: encrypted database backup + GFS retention prune
	// (runs every 24 hours, leader-elected). Uses pg_dump piped through
	// gpg before anything lands on disk; artifacts go to a local volume
	// AND a separate MinIO bucket. Restore is operator-only.
	go func() {
		if !cfg.Backup.Enabled || cfg.Backup.Passphrase == "" {
			sugaredLogger.Warn("Backup job not started — set BACKUP_ENABLED=true and BACKUP_PASSPHRASE")
			return
		}

		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()

		runBackup := func(ctx context.Context) error {
			if _, err := backupService.Run(ctx, "cron", nil); err != nil {
				return err
			}
			if _, err := backupService.Prune(ctx); err != nil {
				return fmt.Errorf("prune: %w", err)
			}
			return nil
		}

		runIfLeader("db-backup", "lock:job:db-backup", 1*time.Hour, runBackup)

		for {
			select {
			case <-ticker.C:
				runIfLeader("db-backup", "lock:job:db-backup", 1*time.Hour, runBackup)
			case <-quit:
				return
			}
		}
	}()

	// Background job: app_logs retention by severity (runs every 24 hours).
	// Industry-standard tiered retention — fatal class kept longer for
	// post-mortems, info/debug churned aggressively. Audit logs are NOT
	// touched; they live in audit_logs and are retained indefinitely for
	// compliance.
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()

		// Each row: SQL level filter + max age in days. Keep rules
		// data-driven so future policy tweaks are a single-line edit.
		type retentionRule struct {
			levels  []string
			maxDays int
		}
		rules := []retentionRule{
			{[]string{"fatal", "panic", "dpanic"}, 90},
			{[]string{"error"}, 30},
			{[]string{"warn"}, 14},
			{[]string{"info", "debug"}, 3},
		}

		purgeAppLogs := func(ctx context.Context) error {
			var totalDeleted int64
			for _, r := range rules {
				tag, err := db.Pool.Exec(ctx,
					`DELETE FROM app_logs WHERE level = ANY($1) AND created_at < NOW() - make_interval(days => $2)`,
					r.levels,
					r.maxDays,
				)
				if err != nil {
					return fmt.Errorf("purge %v: %w", r.levels, err)
				}
				totalDeleted += tag.RowsAffected()
			}
			if totalDeleted > 0 {
				sugaredLogger.Infow("app_logs retention completed", "deleted_count", totalDeleted)
			}
			return nil
		}

		runIfLeader("app-logs-retention", "lock:job:app-logs-retention", 1*time.Hour, purgeAppLogs)

		for {
			select {
			case <-ticker.C:
				runIfLeader("app-logs-retention", "lock:job:app-logs-retention", 1*time.Hour, purgeAppLogs)
			case <-quit:
				return
			}
		}
	}()

	<-quit

	sugaredLogger.Info("Shutting down server...")

	// Shut down WebSocket hub (close all client connections)
	sugaredLogger.Info("Shutting down WebSocket hub...")
	wsHub.Shutdown()

	// Drain background tasks (notification fanout, post fanout, etc.) up to
	// 10 s so in-flight work either completes or is cleanly cancelled.
	sugaredLogger.Info("Draining background tasks...")
	if !bgtasks.Shutdown(10 * time.Second) {
		sugaredLogger.Warn("bgtasks drain timed out — some tasks may not have completed")
	}

	// Graceful shutdown with timeout
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		sugaredLogger.Fatalw("Server forced to shutdown", "error", err)
	}

	sugaredLogger.Info("Server exited successfully")
}
