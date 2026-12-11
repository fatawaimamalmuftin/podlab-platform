package router

import (
	"time"

	"podlab/internal/auth"
	"podlab/internal/config"
	"podlab/internal/containerruntime"
	"podlab/internal/handler"
	"podlab/internal/middleware"
	"podlab/internal/platform/postgres"
	"podlab/internal/repository"
	"podlab/internal/service"

	"github.com/gin-gonic/gin"
)

func New(db *postgres.Pool, cfg *config.Config) *gin.Engine {
	r := gin.New()
	r.Use(gin.Logger())
	r.Use(gin.Recovery())
	r.Use(middleware.CORSMiddleware(cfg.AllowedOrigins))

	// Forwarded client IP is trusted only through the explicit Northflank
	// ingress header option; all ordinary forwarded headers remain untrusted.
	r.SetTrustedProxies(nil)

	health := handler.NewHealthHandler(service.NewHealth(repository.NewHealth(db)))
	r.GET("/healthz", health.Healthz)
	r.GET("/readyz", health.Readyz)

	authSvc := service.NewAuthService(
		db,
		cfg.Auth.JWTSecret,
		cfg.Auth.JWTIssuer,
		cfg.Auth.JWTAudience,
		cfg.Auth.AccessTokenTTL,
		cfg.Auth.RefreshTokenTTL,
	)
	authHandler := handler.NewAuthHandler(authSvc, cfg.Auth.RefreshTokenTTL, cfg.Auth.CookieSecure)

	walletSvc := service.NewWalletService(db)
	walletHandler := handler.NewWalletHandler(walletSvc)
	walletGroup := r.Group("/api/v1/wallet")
	walletGroup.Use(middleware.AuthMiddleware(cfg.Auth))
	walletGroup.GET("", walletHandler.Get)
	walletGroup.GET("/transactions", walletHandler.Transactions)

	paymentProvider := service.NewMockPaymentProvider()
	paymentSvc := service.NewPaymentService(db, paymentProvider, &cfg.Payment, walletSvc.(*service.WalletServiceImpl))
	paymentHandler := handler.NewPaymentHandler(paymentSvc)

	containerService := service.NewContainerService(db, containerruntime.NewFakeRuntime())
	containerHandler := handler.NewContainerHandler(containerService)

	aiService := service.NewAIService(db, service.NewMockAIProvider(), walletSvc)
	aiHandler := handler.NewAIHandler(aiService)

	containerGroup := r.Group("/api/v1")
	containerGroup.Use(middleware.AuthMiddleware(cfg.Auth))
	containerGroup.GET("/container-templates", containerHandler.ListTemplates)
	containerGroup.POST("/containers", containerHandler.Create)
	containerGroup.GET("/containers", containerHandler.List)
	containerGroup.GET("/containers/:id", containerHandler.Get)
	containerGroup.POST("/containers/:id/start", containerHandler.Start)
	containerGroup.POST("/containers/:id/stop", containerHandler.Stop)
	containerGroup.POST("/containers/:id/remove", containerHandler.Remove)
	containerGroup.GET("/containers/:id/jobs", containerHandler.Jobs)

	aiGroup := r.Group("/api/v1/ai")
	aiGroup.Use(middleware.AuthMiddleware(cfg.Auth))
	aiGroup.GET("/models", aiHandler.ListModels)
	aiGroup.POST("/completions", aiHandler.Complete)
	aiGroup.GET("/usage", aiHandler.ListUsage)

	paymentGroup := r.Group("/api/v1/payments")
	paymentGroup.Use(middleware.AuthMiddleware(cfg.Auth))
	paymentGroup.POST("", paymentHandler.Create)
	paymentGroup.GET("/:id", paymentHandler.Get)

	if cfg.Payment.Provider == "mock" && cfg.Payment.EnableMockPaymentCompletion {
		devGroup := r.Group("/api/v1/dev/mock-payments")
		devGroup.Use(middleware.AuthMiddleware(cfg.Auth))
		devGroup.POST("/:id/complete", paymentHandler.CompleteMock)
	}

	// 5 requests per minute per client IP, shared by register and login.
	authLimiter := auth.NewRateLimiter(5, time.Minute)

	authGroup := r.Group("/api/v1/auth")
	authGroup.POST("/register", auth.RateLimitMiddleware(authLimiter, cfg.TrustNorthflankIngress), authHandler.Register)
	authGroup.POST("/login", auth.RateLimitMiddleware(authLimiter, cfg.TrustNorthflankIngress), authHandler.Login)
	authGroup.POST("/refresh", authHandler.Refresh)
	authGroup.POST("/logout", authHandler.Logout)
	authGroup.GET("/me", middleware.AuthMiddleware(cfg.Auth), authHandler.Me)

	return r
}
