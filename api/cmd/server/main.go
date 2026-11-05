package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/forgecommerce/api/internal/ai"
	"github.com/forgecommerce/api/internal/auth"
	"github.com/forgecommerce/api/internal/config"
	"github.com/forgecommerce/api/internal/database"
	db "github.com/forgecommerce/api/internal/database/gen"
	adminhandlers "github.com/forgecommerce/api/internal/handlers/admin"
	apihandlers "github.com/forgecommerce/api/internal/handlers/api"
	"github.com/forgecommerce/api/internal/middleware"
	"github.com/forgecommerce/api/internal/services/attribute"
	"github.com/forgecommerce/api/internal/services/bom"
	"github.com/forgecommerce/api/internal/services/cart"
	"github.com/forgecommerce/api/internal/services/category"
	"github.com/forgecommerce/api/internal/services/customer"
	"github.com/forgecommerce/api/internal/services/discount"
	"github.com/forgecommerce/api/internal/services/globalattr"
	"github.com/forgecommerce/api/internal/services/media"
	"github.com/forgecommerce/api/internal/storage"
	"github.com/forgecommerce/api/internal/services/order"
	"github.com/forgecommerce/api/internal/services/production"
	"github.com/forgecommerce/api/internal/services/product"
	"github.com/forgecommerce/api/internal/services/rawmaterial"
	"github.com/forgecommerce/api/internal/services/report"
	"github.com/forgecommerce/api/internal/services/revision"
	"github.com/forgecommerce/api/internal/services/shipping"
	"github.com/forgecommerce/api/internal/services/variant"
	"github.com/forgecommerce/api/internal/services/webhook"
	forgestripe "github.com/forgecommerce/api/internal/stripe"
	"github.com/forgecommerce/api/internal/vat"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelInfo,
	}))
	slog.SetDefault(logger)

	cfg, err := config.Load()
	if err != nil {
		slog.Error("failed to load config", "error", err)
		slog.Info("hint: set required env vars or use .env file")
		os.Exit(1)
	}

	// Connect to database
	pool, err := database.Connect(context.Background(), cfg.DatabaseURL)
	if err != nil {
		slog.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	slog.Info("database connected")

	// Run migrations
	if err := database.Migrate(cfg.DatabaseURL); err != nil {
		slog.Error("failed to run migrations", "error", err)
		os.Exit(1)
	}

	slog.Info("migrations complete")

	// Initialize auth services
	sessionMgr := auth.NewSessionManager(pool, 8*time.Hour)
	authService := auth.NewService(pool, sessionMgr, logger, cfg.TOTPIssuer)
	jwtMgr := auth.NewJWTManager(cfg.JWTSecret)

	// Initialize Stripe service
	stripeSvc := forgestripe.NewService(cfg.StripeSecretKey, logger)

	// Initialize VAT services
	vatCache := vat.NewRateCache()
	vatSyncer := vat.NewRateSyncer(pool, cfg.VAT, logger, vatCache)
	vatScheduler := vat.NewScheduler(vatSyncer, logger)
	vatSvc := vat.NewVATService(pool, vatCache, logger)
	viesClient := vat.NewVIESClient(pool, cfg.VAT.VIESTimeout, cfg.VAT.VIESCacheTTL, logger)

	// Initialize storage backends
	var publicStore storage.Storage
	var privateStore storage.Storage

	switch cfg.MediaStorage {
	case "s3":
		slog.Info("using S3 storage", "endpoint", cfg.S3.Endpoint, "public_bucket", cfg.S3.PublicBucket)
		var err error
		publicStore, err = storage.NewS3(context.Background(), storage.S3Config{
			Endpoint:       cfg.S3.Endpoint,
			Region:         cfg.S3.Region,
			AccessKey:      cfg.S3.AccessKey,
			SecretKey:      cfg.S3.SecretKey,
			ForcePathStyle: cfg.S3.ForcePathStyle,
			Bucket:         cfg.S3.PublicBucket,
			PublicURL:       cfg.S3.PublicBucketURL,
		})
		if err != nil {
			slog.Error("failed to initialize public S3 storage", "error", err)
			os.Exit(1)
		}
		if cfg.S3.PrivateBucket != "" {
			privateStore, err = storage.NewS3(context.Background(), storage.S3Config{
				Endpoint:       cfg.S3.Endpoint,
				Region:         cfg.S3.Region,
				AccessKey:      cfg.S3.AccessKey,
				SecretKey:      cfg.S3.SecretKey,
				ForcePathStyle: cfg.S3.ForcePathStyle,
				Bucket:         cfg.S3.PrivateBucket,
				PublicURL:       "", // private — no public URL
			})
			if err != nil {
				slog.Error("failed to initialize private S3 storage", "error", err)
				os.Exit(1)
			}
		}
	default:
		slog.Info("using local storage", "path", cfg.MediaPath)
		publicStore = storage.NewLocal(cfg.MediaPath, "/media")
		privateStore = storage.NewLocal(filepath.Join(cfg.MediaPath, "private"), "")
	}

	// Initialize services
	productSvc := product.NewService(pool, logger)
	categorySvc := category.NewService(pool, logger)
	rawMaterialSvc := rawmaterial.NewService(pool, logger)
	attributeSvc := attribute.NewService(pool, logger)
	variantSvc := variant.NewService(pool, logger)
	bomSvc := bom.NewService(pool, logger)
	orderSvc := order.NewService(pool, logger)
	customerSvc := customer.NewService(pool, logger)
	discountSvc := discount.NewService(pool, logger)
	shippingSvc := shipping.NewService(pool, logger)
	cartSvc := cart.NewService(pool, logger)
	reportSvc := report.NewService(pool, logger)
	productionSvc := production.NewService(pool, logger)
	mediaSvc := media.NewService(pool, publicStore, privateStore, logger)
	webhookSvc := webhook.NewService(pool, logger)
	globalAttrSvc := globalattr.NewService(pool, logger)
	revisionSvc := revision.NewService(pool, logger)

	// Initialize AI services
	aiRegistry := ai.NewRegistry(cfg.AI, logger)
	aiSvc := ai.NewService(aiRegistry, logger)

	// Initialize public API handlers
	queries := db.New(pool)
	publicHandler := apihandlers.NewPublicHandler(productSvc, categorySvc, variantSvc, pool, logger)
	cartHandler := apihandlers.NewCartHandler(cartSvc, logger)
	customerHandler := apihandlers.NewCustomerHandler(customerSvc, jwtMgr, logger)
	vatNumberHandler := apihandlers.NewVATNumberHandler(cartSvc, viesClient, logger)
	checkoutHandler := apihandlers.NewCheckoutHandler(
		cartSvc, orderSvc, vatSvc, shippingSvc, queries, logger,
		cfg.BaseURL+"/checkout/success?session_id={CHECKOUT_SESSION_ID}",
		cfg.BaseURL+"/checkout/cancel",
	)
	webhookHandler := apihandlers.NewWebhookHandler(stripeSvc, orderSvc, logger, cfg.StripeWebhookKey)

	// Initialize admin handlers
	adminHandler := adminhandlers.NewHandler(authService, logger)
	productHandler := adminhandlers.NewProductHandler(productSvc, categorySvc, revisionSvc, logger)
	categoryHandler := adminhandlers.NewCategoryHandler(categorySvc, logger)
	rawMaterialHandler := adminhandlers.NewRawMaterialHandler(rawMaterialSvc, logger)
	settingsHandler := adminhandlers.NewSettingsHandler(pool, vatSyncer, logger)
	productVATHandler := adminhandlers.NewProductVATHandler(productSvc, pool, logger)
	attributeHandler := adminhandlers.NewAttributeHandler(attributeSvc, productSvc, logger)
	variantHandler := adminhandlers.NewVariantHandler(variantSvc, attributeSvc, productSvc, revisionSvc, logger)
	bomHandler := adminhandlers.NewBOMHandler(bomSvc, productSvc, rawMaterialSvc, variantSvc, logger)
	orderHandler := adminhandlers.NewOrderHandler(orderSvc, logger)
	discountHandler := adminhandlers.NewDiscountHandler(discountSvc, logger)
	shippingHandler := adminhandlers.NewShippingHandler(shippingSvc, logger)
	dashboardHandler := adminhandlers.NewDashboardHandler(pool, queries, logger)
	userHandler := adminhandlers.NewUserHandler(authService, logger)
	reportHandler := adminhandlers.NewReportHandler(reportSvc, logger)
	productionHandler := adminhandlers.NewProductionHandler(productionSvc, productSvc, logger)
	imageHandler := adminhandlers.NewImageHandler(mediaSvc, variantSvc, logger)
	adminWebhookHandler := adminhandlers.NewWebhookHandler(webhookSvc, logger)
	csvioHandler := adminhandlers.NewCSVIOHandler(productSvc, rawMaterialSvc, orderSvc, logger)
	globalAttrHandler := adminhandlers.NewGlobalAttributeHandler(globalAttrSvc, productSvc, logger)
	aiHandler := adminhandlers.NewAIHandler(aiSvc, logger)
	revisionHandler := adminhandlers.NewRevisionHandler(productSvc, revisionSvc, logger)

	// Admin server (HTMX + templ)
	adminMux := http.NewServeMux()

	// Health check
	adminMux.HandleFunc("GET /admin/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, `{"status":"ok"}`)
	})

	// Static files
	adminMux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))

	// Public admin routes (login, 2FA) — wrapped with brute-force rate limiting
	loginMux := http.NewServeMux()
	adminHandler.RegisterRoutes(loginMux)
	adminMux.Handle("/admin/login", middleware.LoginRateLimiter()(loginMux))
	adminMux.Handle("/admin/login/", middleware.LoginRateLimiter()(loginMux))
	adminMux.Handle("/admin/setup-2fa", loginMux)
	adminMux.Handle("/admin/setup-2fa/", loginMux)

	// Protected admin routes — wrap in auth middleware
	protectedMux := http.NewServeMux()
	adminHandler.RegisterProtectedRoutes(protectedMux)
	productHandler.RegisterRoutes(protectedMux)
	categoryHandler.RegisterRoutes(protectedMux)
	rawMaterialHandler.RegisterRoutes(protectedMux)
	settingsHandler.RegisterRoutes(protectedMux)
	productVATHandler.RegisterRoutes(protectedMux)
	attributeHandler.RegisterRoutes(protectedMux)
	variantHandler.RegisterRoutes(protectedMux)
	bomHandler.RegisterRoutes(protectedMux)
	orderHandler.RegisterRoutes(protectedMux)
	discountHandler.RegisterRoutes(protectedMux)
	shippingHandler.RegisterRoutes(protectedMux)
	dashboardHandler.RegisterRoutes(protectedMux)
	userHandler.RegisterRoutes(protectedMux)
	reportHandler.RegisterRoutes(protectedMux)
	productionHandler.RegisterRoutes(protectedMux)
	imageHandler.RegisterRoutes(protectedMux)
	adminWebhookHandler.RegisterRoutes(protectedMux)
	csvioHandler.RegisterRoutes(protectedMux)
	globalAttrHandler.RegisterRoutes(protectedMux)
	aiHandler.RegisterRoutes(protectedMux)
	revisionHandler.RegisterRoutes(protectedMux)
	adminMux.Handle("/admin/", middleware.RequireAuth(authService)(protectedMux))

	// Media file server (local storage only — S3 serves directly via public URL)
	if cfg.MediaStorage != "s3" {
		adminMux.Handle("GET /media/", http.StripPrefix("/media/", http.FileServer(http.Dir(cfg.MediaPath))))
	}

	// Root redirect
	adminMux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/login", http.StatusSeeOther)
	})

	// Apply global middleware stack
	var adminChain http.Handler = adminMux
	adminChain = middleware.CSRF(adminChain)
	adminChain = middleware.SecurityHeaders(adminChain)
	adminChain = middleware.RateLimiter(30, 60)(adminChain) // General admin rate limiting (30 req/s, burst 60)
	adminChain = middleware.Recover(logger)(adminChain)
	adminChain = middleware.RequestLogger(logger)(adminChain)

	adminServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.AdminPort),
		Handler:      adminChain,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// API server (JSON REST)
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, `{"status":"ok"}`)
	})

	// Media file server (local storage only — S3 serves directly via public URL)
	if cfg.MediaStorage != "s3" {
		apiMux.Handle("GET /media/", http.StripPrefix("/media/", http.FileServer(http.Dir(cfg.MediaPath))))
	}

	// Register public API routes (no auth required)
	publicHandler.RegisterRoutes(apiMux)
	cartHandler.RegisterRoutes(apiMux)
	customerHandler.RegisterPublicRoutes(apiMux)
	vatNumberHandler.RegisterRoutes(apiMux)
	checkoutHandler.RegisterRoutes(apiMux)
	webhookHandler.RegisterRoutes(apiMux)

	// Register protected customer API routes (JWT auth required)
	customerProtectedMux := http.NewServeMux()
	customerHandler.RegisterProtectedRoutes(customerProtectedMux)
	apiMux.Handle("/api/v1/customers/me", middleware.RequireCustomerAuth(jwtMgr)(customerProtectedMux))
	apiMux.Handle("/api/v1/customers/me/", middleware.RequireCustomerAuth(jwtMgr)(customerProtectedMux))

	// Apply API middleware stack (CORS for storefront, rate limiting, logging, recovery)
	var apiChain http.Handler = apiMux
	apiChain = middleware.CORS(cfg.BaseURL)(apiChain)
	apiChain = middleware.RateLimiter(20, 40)(apiChain) // 20 req/s, burst 40 per IP
	apiChain = middleware.Recover(logger)(apiChain)
	apiChain = middleware.RequestLogger(logger)(apiChain)

	apiServer := &http.Server{
		Addr:         fmt.Sprintf(":%d", cfg.Port),
		Handler:      apiChain,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	// Start VAT rate sync scheduler
	if cfg.VAT.SyncEnabled {
		vatScheduler.Start(context.Background())
	}

	// Start servers
	errCh := make(chan error, 2)

	go func() {
		slog.Info("admin server starting", "port", cfg.AdminPort)
		if err := adminServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("admin server: %w", err)
		}
	}()

	go func() {
		slog.Info("API server starting", "port", cfg.Port)
		if err := apiServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errCh <- fmt.Errorf("api server: %w", err)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	select {
	case sig := <-quit:
		slog.Info("shutting down", "signal", sig)
	case err := <-errCh:
		slog.Error("server error", "error", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Stop VAT scheduler
	vatScheduler.Stop()

	if err := adminServer.Shutdown(ctx); err != nil {
		slog.Error("admin server shutdown error", "error", err)
	}
	if err := apiServer.Shutdown(ctx); err != nil {
		slog.Error("api server shutdown error", "error", err)
	}

	slog.Info("servers stopped")
}
