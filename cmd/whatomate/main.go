package main

import (
	"context"
	"flag"
	"fmt"
	"github.com/google/uuid"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/shridarpatil/whatomate/internal/assignment"
	"github.com/shridarpatil/whatomate/internal/calling"
	"github.com/shridarpatil/whatomate/internal/antimalware"
	"github.com/shridarpatil/whatomate/internal/config"
	"github.com/shridarpatil/whatomate/internal/database"
	"github.com/shridarpatil/whatomate/internal/frontend"
	"github.com/shridarpatil/whatomate/internal/handlers"
	"github.com/shridarpatil/whatomate/internal/middleware"
	"github.com/shridarpatil/whatomate/internal/push"
	"github.com/shridarpatil/whatomate/internal/queue"
	"github.com/shridarpatil/whatomate/internal/storage"
	"github.com/shridarpatil/whatomate/internal/tts"
	"github.com/shridarpatil/whatomate/internal/usage"
	"github.com/shridarpatil/whatomate/internal/websocket"
	"github.com/shridarpatil/whatomate/internal/worker"
	"github.com/shridarpatil/whatomate/pkg/whatsapp"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

var (
	Version   = "dev"
	BuildTime = "unknown"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "server":
		runServer(os.Args[2:])
	case "worker":
		runWorker(os.Args[2:])
	case "knowledge":
		runKnowledge(os.Args[2:])
	case "contacts":
		runContacts(os.Args[2:])
	case "antimalware":
		runAntimalware(os.Args[2:])
	case "verify-template-names":
		runVerifyTemplateNames(os.Args[2:])
	case "otp-uncertain":
		runOTPUncertain(os.Args[2:])
	case "otp-validity-report":
		runOTPValidityReport(os.Args[2:])
	case "audit-queue-otp":
		runAuditQueueOTP(os.Args[2:])
	case "mask-auth-codes":
		runMaskAuthCodes(os.Args[2:])
	case "version":
		fmt.Printf("Whatomate %s (built %s)\n", Version, BuildTime)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Printf("Unknown command: %s\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`Whatomate - WhatsApp Business API Platform

Usage:
  whatomate <command> [options]

Commands:
  server    Start the API server (with optional embedded workers)
  worker    Start background workers only (no API server)
  knowledge Knowledge base tools (knowledge import-manuals | reindex -org <id>)
  version   Show version information
  help      Show this help message

Server Options:
  -config string    Path to config file (default "config.toml")
  -migrate          Run database migrations on startup
  -workers int      Number of embedded workers (0 to disable) (default 1)

Worker Options:
  -config string    Path to config file (default "config.toml")
  -workers int      Number of workers to run (default 1)

Examples:
  whatomate server                     # API + 1 embedded worker
  whatomate server -workers 0          # API only (no workers)
  whatomate server -workers 4          # API + 4 embedded workers
  whatomate server -migrate            # Run migrations and start server
  whatomate worker -workers 4          # 4 workers only (no API)

Deployment Scenarios:
  All-in-one:    whatomate server
  Separate:      whatomate server -workers 0  (on API server)
                 whatomate worker -workers 4  (on worker server)`)
}

// ============================================================================
// SERVER COMMAND
// ============================================================================

func runServer(args []string) {
	serverFlags := flag.NewFlagSet("server", flag.ExitOnError)
	configPath := serverFlags.String("config", "config.toml", "Path to config file")
	migrate := serverFlags.Bool("migrate", false, "Run database migrations")
	numWorkers := serverFlags.Int("workers", 1, "Number of workers to run (0 to disable embedded workers)")
	_ = serverFlags.Parse(args)

	// Initialize logger
	lo := logf.New(logf.Opts{
		EnableColor:     true,
		Level:           logf.DebugLevel,
		EnableCaller:    true,
		TimestampFormat: "2006-01-02 15:04:05",
		DefaultFields:   []any{"app", "whatomate"},
	})

	lo.Info("Starting Whatomate server...", "version", Version)

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		lo.Fatal("Failed to load config", "error", err)
	}

	// Validate JWT secret
	if cfg.App.Environment == "production" && len(cfg.JWT.Secret) < 32 {
		lo.Fatal("JWT secret must be at least 32 characters in production")
	}
	if cfg.JWT.Secret == "" {
		lo.Warn("JWT secret is empty, using a random secret (tokens will not persist across restarts)")
	}

	// Warn if debug mode is on in production
	if cfg.App.Environment == "production" && cfg.App.Debug {
		lo.Warn("Debug mode is enabled in production! This may expose sensitive information.")
	}

	// Require explicit CORS origins in production
	if cfg.App.Environment == "production" && cfg.Server.AllowedOrigins == "" {
		lo.Fatal("server.allowed_origins must be set in production (e.g. \"https://app.example.com\")")
	}

	// Set log level based on environment
	if cfg.App.Environment == "production" {
		lo = logf.New(logf.Opts{
			Level:           logf.InfoLevel,
			TimestampFormat: "2006-01-02 15:04:05",
			DefaultFields:   []any{"app", "whatomate"},
		})
	}

	// Connect to PostgreSQL
	db, err := database.NewPostgres(&cfg.Database, cfg.App.Debug)
	if err != nil {
		lo.Fatal("Failed to connect to database", "error", err)
	}
	lo.Info("Connected to PostgreSQL")

	// Run migrations if requested
	if *migrate {
		if err := database.RunMigrationWithProgress(db, &cfg.DefaultAdmin); err != nil {
			lo.Fatal("Migration failed", "error", err)
		}
		// Backfill v2 graph for any legacy chatbot flow still on Steps[].
		// Idempotent — re-running is a no-op once every row is converted.
		if err := handlers.BackfillChatbotFlowGraph(db, lo); err != nil {
			lo.Fatal("Chatbot flow graph backfill failed", "error", err)
		}
		// Registers every file that already exists for antimalware scanning (pending: closed until a
		// clean verdict). Idempotent; deletes nothing.
		if err := database.BackfillFileScans(db, lo); err != nil {
			lo.Fatal("File scan backfill failed", "error", err)
		}
		// Concede as permissões do CRM a quem já tem a capacidade equivalente.
		// Precisa rodar aqui, no bloco de migração: o ListenAndServe só
		// acontece depois, então nenhuma requisição chega antes de os papéis
		// estarem corrigidos e não existe janela de 403.
		if err := database.BackfillOccurrencePermissions(db, lo); err != nil {
			lo.Fatal("Occurrence permissions backfill failed", "error", err)
		}

		// Mesma janela: roda antes do ListenAndServe, então nenhuma requisição
		// chega antes de os papéis estarem corrigidos.
		if err := database.BackfillContactNamePermission(db, lo); err != nil {
			lo.Fatal("Contact name permission backfill failed", "error", err)
		}

		// Mesma janela: as onze permissões novas do catálogo de Help Desk
		// (unidades, departamentos, categorias, políticas de SLA) precisam
		// alcançar organizações existentes antes da primeira requisição.
		if err := database.BackfillHelpdeskCatalogPermissions(db, lo); err != nil {
			lo.Fatal("Helpdesk catalog permissions backfill failed", "error", err)
		}

		// Same window: occurrences.what_happened is a new resource added after
		// the helpdesk catalog backfill above, so it needs its own guard rather
		// than piggybacking on that one's already-migrated check.
		if err := database.BackfillWhatHappenedPermission(db, lo); err != nil {
			lo.Fatal("What-happened permission backfill failed", "error", err)
		}

		// Same window: sales_opportunities is a brand-new resource, needs its
		// own guard rather than piggybacking on an existing one.
		if err := database.BackfillSalesOpportunityPermissions(db, lo); err != nil {
			lo.Fatal("Sales opportunity permissions backfill failed", "error", err)
		}

		// Settling a customer send of unknown outcome is its own permission (additive, once per organization).
		if err := database.BackfillResolveUncertainSendPermission(db, lo); err != nil {
			// Not optional: without it nobody may settle an uncertain send, which the index step's own recovery needs.
			lo.Fatal("Resolve-send permission backfill failed", "error", err)
		}

		// Team preset keys and the SAC triage permission (chat:triage): additive, once per organization.
		if err := database.BackfillTeamProfileKeysAndChatTriage(db, lo); err != nil {
			lo.Fatal("Chat triage permission backfill failed", "error", err)
		}

		// Same window: supervising cases became its own permission. Grant it to
		// whoever could (conversations:view_all), THEN narrow the untouched preset.
		if err := database.BackfillOccurrenceViewAll(db, lo); err != nil {
			lo.Fatal("Occurrence view_all backfill failed", "error", err)
		}
		if err := database.ReconcileSupervisorSACPreset(db, lo); err != nil {
			lo.Fatal("Supervisor de SAC preset reconcile failed", "error", err)
		}

		// Same window: xprocess_integration is a brand-new resource, needs its
		// own guard rather than piggybacking on an existing one.
		if err := database.BackfillXProcessIntegrationPermission(db, lo); err != nil {
			lo.Fatal("XProcess integration permission backfill failed", "error", err)
		}

		// Same window: knowledge is a new resource; only the system admin role gets it.
		if err := database.BackfillKnowledgePermissions(db, lo); err != nil {
			lo.Fatal("Knowledge permissions backfill failed", "error", err)
		}

		// Same window: ai_tools is a new resource; only the system admin role gets it.
		if err := database.BackfillAIToolsPermissions(db, lo); err != nil {
			lo.Fatal("AI tools permissions backfill failed", "error", err)
		}

		// Same window: crm.stages / crm.pipelines are new resources (CRM pipeline, etapa 2).
		if err := database.BackfillCRMStagePermissions(db, lo); err != nil {
			lo.Fatal("CRM stage permissions backfill failed", "error", err)
		}

		// Same window: whatsapp_usage is a new resource; admin reads and writes, manager reads.
		if err := database.BackfillWhatsAppUsagePermissions(db, lo); err != nil {
			lo.Fatal("WhatsApp usage permissions backfill failed", "error", err)
		}

		// Same window: occurrences.processes is a new resource added after the
		// what-happened backfill above, so it needs its own guard rather than
		// piggybacking on that one's already-migrated check.
		if err := database.BackfillOccurrenceProcessesPermission(db, lo); err != nil {
			lo.Fatal("Occurrence processes permission backfill failed", "error", err)
		}

		// Same window: team_chat is a new resource; system admin, manager and
		// agent roles get it, custom roles never do (see teamChatGrants).
		if err := database.BackfillTeamChatPermissions(db, lo); err != nil {
			lo.Fatal("Team chat permissions backfill failed", "error", err)
		}

		// Same window: sip_calls and sip_extensions are new resources (softphone).
		if err := database.BackfillSoftphonePermissions(db, lo); err != nil {
			lo.Fatal("Softphone permissions backfill failed", "error", err)
		}

		// Same window: team_chat:join_any is a new action of an existing resource, so
		// it needs its own guard; only the system admin role gets it.
		if err := database.BackfillTeamChatJoinAnyPermission(db, lo); err != nil {
			lo.Fatal("Team chat join_any permission backfill failed", "error", err)
		}

		// Data fix, not a schema migration: AutoMigrate adding occurrences.source
		// with a DB default backfilled every existing row to 'whatsapp',
		// including cases opened manually. Runs once, guarded by the column's
		// own default value, so re-running is a no-op.
		if err := database.BackfillOccurrenceSourceForManualCases(db); err != nil {
			lo.Fatal("Occurrence source backfill failed", "error", err)
		}

		if err := database.BackfillWhatHappenedCategory(db); err != nil {
			lo.Fatal("What-happened category backfill failed", "error", err)
		}

		// Semeia a linha única de configuração de marca do sistema. Precisa
		// rodar aqui, depois do AutoMigrate (a tabela precisa existir) e antes
		// do ListenAndServe — os handlers de branding assumem que a linha já
		// existe, nunca fazem get-or-create.
		if err := database.EnsureBrandingSettingsRow(db); err != nil {
			lo.Fatal("Branding settings seed failed", "error", err)
		}

		// Encrypt AI provider API keys that were stored in plaintext. Idempotent,
		// verified, never logs a key; with an empty app.encryption_key it changes
		// nothing and says so.
		if _, _, err := database.EncryptChatbotAIKeys(db, cfg.App.EncryptionKey, lo); err != nil {
			lo.Fatal("AI API key encryption failed", "error", err)
		}

		// LAST step: the one-open-send index. If existing data would break it, the migration stops HERE, after
		// everything else (schema, permissions, roles, backfills) is in place, and says what to do. Nothing is
		// deleted or changed to make it fit.
		if err := database.EnsureOpenSendIntentUniqueness(db); err != nil {
			lo.Fatal("Open-send index failed", "error", err)
		}
	}

	// Without the index nothing can stop two people sending to one customer from one case at the same time, so
	// customer sends from cases are REFUSED until it is there (see claimSendIntent: the check runs inside every new claim). Say so loudly.
	if err := database.VerifyOpenSendIntentGuard(db); err != nil {
		lo.Error("Customer sends from cases are DISABLED: "+err.Error(), "error", err)
	}

	// Connect to Redis
	rdb, err := database.NewRedis(&cfg.Redis)
	if err != nil {
		lo.Fatal("Failed to connect to Redis", "error", err)
	}
	lo.Info("Connected to Redis")

	// The limiters (auth, global API, chat uploads) share this client. PING above does not prove they can
	// run their Lua script, so check that too; a failure is only reported (limiters fail open as before).
	middleware.ProbeRateLimiter(context.Background(), rdb, lo)

	// Drop cached chatbot settings once per start: entries written by an older
	// version held the AI API key in plaintext, and must not outlive the upgrade.
	if n, err := handlers.FlushChatbotSettingsCache(context.Background(), rdb); err != nil {
		lo.Warn("Failed to flush chatbot settings cache", "error", err)
	} else if n > 0 {
		lo.Info("Flushed cached chatbot settings", "entries", n)
	}

	// Initialize job queue
	jobQueue := queue.NewRedisQueue(rdb, lo)
	lo.Info("Job queue initialized")

	// Initialize Fastglue
	g := fastglue.NewGlue()

	// Initialize WhatsApp client
	waClient := whatsapp.NewWithBaseURL(lo, cfg.WhatsApp.BaseURL)

	// Initialize WebSocket hub
	wsHub := websocket.NewHub(lo)
	go wsHub.Run()
	lo.Info("WebSocket hub started")

	// Initialize app with dependencies
	// Shared HTTP client with connection pooling for external API calls
	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			DialContext:         handlers.SSRFSafeDialer(),
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     90 * time.Second,
		},
	}

	app := &handlers.App{
		Config:     cfg,
		DB:         db,
		Redis:      rdb,
		Log:        lo,
		WhatsApp:   waClient,
		WSHub:      wsHub,
		Queue:      jobQueue,
		HTTPClient: httpClient,
		Usage:      usage.New(db, cfg.Usage),
	}
	// Telephony plays audio only after a clean verdict (checked from memory, never during a call).
	calling.SetAudioGate(app.AudioGate())
	app.AudioGate().Refresh()

	// Push to the Android app. A wrong file is a configuration mistake, not a reason to stay down.
	if file := cfg.Push.FCMCredentialsFile; file != "" {
		if fcm, err := push.NewFCM(file); err != nil {
			lo.Error("Push is NOT configured: phones will not ring", "error", err)
		} else {
			app.SIPGateway = handlers.NewSIPGateway(app, fcm, nil)
			lo.Info("Softphone gateway configured")
		}
	}

	// Antimalware engine (clamd on the private network). Without an address nothing can be cleared, so
	// every scan-gated file stays closed: say so loudly instead of failing quietly.
	if cfg.Antimalware.Address != "" {
		app.Scanner = &antimalware.Clamd{Addr: cfg.Antimalware.Address, Timeout: time.Duration(max(cfg.Antimalware.TimeoutSeconds, 30)) * time.Second}
		lo.Info("Antimalware scanner configured", "address", cfg.Antimalware.Address)
	} else {
		lo.Warn("Antimalware is NOT configured (antimalware.address): uploaded files and media stay blocked until a scanner clears them")
	}

	// Wire the conversation authorizer into the hub now that the App (which owns
	// the single visibility rule) exists. This gates all WebSocket conversation
	// delivery — without it the hub would fall back to legacy (insecure) behaviour.
	wsHub.SetConversationAuthorizer(app.CanViewConversationByID)
	wsHub.SetOccurrenceAuthorizer(app.CanViewOccurrenceByID)

	// Presence reaper: releases an agent's attendances only after they stay
	// disconnected past the grace period (reconnects within it change nothing).
	presenceReaper := handlers.NewPresenceReaper(app, handlers.DefaultPresenceGrace, 10*time.Second)
	// A restart drops every connection at once: close the open presence intervals
	// before the hub accepts connections instead of recording a mass "offline".
	app.ResetPresenceLogOnBoot()
	wsHub.SetPresenceListener(func(orgID, userID uuid.UUID, online bool) {
		presenceReaper.OnPresenceChange(orgID, userID, online)
		app.RecordPresence(orgID, userID)
		app.BroadcastAgentPresence(orgID, userID, online)
	})

	// Initialize S3 client for call recordings (optional)
	var s3Client *storage.S3Client
	if cfg.Calling.RecordingEnabled && cfg.Storage.S3Bucket != "" {
		var err error
		s3Client, err = storage.NewS3Client(&cfg.Storage)
		if err != nil {
			lo.Warn("Failed to initialize S3 client for recordings, recording disabled", "error", err)
		} else {
			lo.Info("S3 client initialized for call recordings", "bucket", cfg.Storage.S3Bucket)
		}
	}

	// Initialize shared assignment engine (used by both chat and call transfers)
	assigner := assignment.New(db, rdb, lo)
	// Presence-aware eligibility: an agent without a live WebSocket never
	// receives new attendances or calls, whatever their persisted flag says.
	assigner.SetPresence(wsHub.IsUserOnline)
	app.Assigner = assigner

	// Initialize CallManager (per-org calling_enabled DB setting controls access)
	app.CallManager = calling.NewManager(&cfg.Calling, s3Client, db, rdb, waClient, wsHub, assigner, lo)
	app.S3Client = s3Client
	lo.Info("Call manager initialized")

	// Initialize TTS if configured (requires piper binary + model)
	if cfg.TTS.PiperBinary != "" && cfg.TTS.PiperModel != "" {
		app.TTS = &tts.PiperTTS{
			BinaryPath:    cfg.TTS.PiperBinary,
			ModelPath:     cfg.TTS.PiperModel,
			OpusencBinary: cfg.TTS.OpusencBinary,
			AudioDir:      cfg.Calling.AudioDir,
		}
		lo.Info("TTS initialized", "piper", cfg.TTS.PiperBinary, "model", cfg.TTS.PiperModel)
	}

	// Start campaign stats subscriber for real-time WebSocket updates from worker
	if err := app.StartCampaignStatsSubscriber(); err != nil {
		lo.Error("Failed to start campaign stats subscriber", "error", err)
	}

	// Parse allowed origins for CORS
	allowedOrigins := middleware.ParseAllowedOrigins(cfg.Server.AllowedOrigins)

	// Setup middleware (CORS is handled by corsWrapper at fasthttp level)
	g.Before(middleware.SecurityHeaders())
	g.Before(middleware.RequestLogger(lo))
	g.Before(middleware.Recovery(lo))
	g.Before(middleware.CSRFProtection())

	// Setup routes
	setupRoutes(g, app, lo, cfg.Server.BasePath, rdb, cfg)

	// Create server with CORS wrapper
	server := &fasthttp.Server{
		Handler:            corsWrapper(g.Handler(), allowedOrigins),
		ReadTimeout:        time.Duration(cfg.Server.ReadTimeout) * time.Second,
		WriteTimeout:       time.Duration(cfg.Server.WriteTimeout) * time.Second,
		MaxRequestBodySize: 15 * 1024 * 1024,
		Name:               "Whatomate",
	}

	// Start server in goroutine
	addr := fmt.Sprintf("%s:%d", cfg.Server.Host, cfg.Server.Port)
	go func() {
		lo.Info("Server listening", "address", addr)
		if err := server.ListenAndServe(addr); err != nil {
			lo.Fatal("Server failed", "error", err)
		}
	}()

	// Start SLA processor (runs every minute)
	slaProcessor := handlers.NewSLAProcessor(app, time.Minute)
	slaCtx, slaCancel := context.WithCancel(context.Background())
	go slaProcessor.Start(slaCtx)
	lo.Info("SLA processor started")

	// Chat attachment housekeeping (abandoned uploads, files of deleted messages)
	chatFilesCtx, chatFilesCancel := context.WithCancel(context.Background())
	go app.RunChatAttachmentCleanup(chatFilesCtx, time.Hour)

	// Antimalware: scans new and pre-existing files at a gentle pace, retries after an outage
	fileScanCtx, fileScanCancel := context.WithCancel(context.Background())
	go app.RunFileScanWorker(fileScanCtx)

	// Customer communications of forwarded cases (templates via the case's logistics account)
	notifierCtx, notifierCancel := context.WithCancel(context.Background())
	go app.StartOccurrenceNotifier(notifierCtx)
	go app.StartSendIntentReconciler(notifierCtx)
	// AI agent wait: answers customers once they paused; recovers waits left by a previous run
	go app.StartAIWaitWorker(notifierCtx)
	// Softphone calls whose browser went silent
	go app.RunSIPCallReaper(notifierCtx, time.Minute)

	// Android app: holds the extensions of who has it, to ring phones with the app closed
	sipGatewayDone := make(chan struct{})
	go func() {
		defer close(sipGatewayDone)
		if app.SIPGateway != nil {
			app.SIPGateway.Run(notifierCtx)
		}
	}()

	// Start presence reaper (sweeps every 10s; grace is 60s)
	presenceCtx, presenceCancel := context.WithCancel(context.Background())
	go presenceReaper.Start(presenceCtx)

	// AI tool reconciler (Fase 9D): closes confirmations a crash left in "confirmed". Recovery only,
	// never an authorization; ai_tools.reconcile_interval_seconds = 0 turns it off.
	aiToolReconciler := handlers.NewAIToolReconciler(app)
	go aiToolReconciler.Start(presenceCtx)

	// WhatsApp usage integrity job: completes the consumption ledger (messages without a row,
	// unlinked wamids, pending rows past the deadline). Idempotent and safe to run on several
	// replicas; usage.record_enabled = false turns it off. Windows and deadlines come from [usage].
	go app.Usage.RunIntegrity(presenceCtx, lo)

	// Start XProcess reconciler (checks once daily, first tick after 2am)
	xprocessReconciler := handlers.NewXProcessReconciler(app, 15*time.Minute, 2)
	xprocessCtx, xprocessCancel := context.WithCancel(context.Background())
	go xprocessReconciler.Start(xprocessCtx)
	lo.Info("XProcess reconciler started")

	// Start embedded workers
	var workers []*worker.Worker
	var workerCancel context.CancelFunc
	if *numWorkers > 0 {
		var workerCtx context.Context
		workerCtx, workerCancel = context.WithCancel(context.Background())

		for i := 0; i < *numWorkers; i++ {
			w, err := worker.New(cfg, db, rdb, lo)
			if err != nil {
				lo.Fatal("Failed to create worker", "error", err, "worker_num", i+1)
			}
			workers = append(workers, w)

			workerNum := i + 1
			go func() {
				lo.Info("Worker started", "worker_num", workerNum)
				if err := w.Run(workerCtx); err != nil && err != context.Canceled {
					lo.Error("Worker error", "error", err, "worker_num", workerNum)
				}
			}()
		}
		lo.Info("Embedded workers started", "count", *numWorkers)
	} else {
		lo.Info("Embedded workers disabled, run workers separately")
	}

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	lo.Info("Shutting down...")

	// Stop campaign stats subscriber
	lo.Info("Stopping campaign stats subscriber...")
	app.StopCampaignStatsSubscriber()
	lo.Info("Campaign stats subscriber stopped")

	// Stop SLA processor
	lo.Info("Stopping SLA processor...")
	slaCancel()
	chatFilesCancel()
	fileScanCancel()
	notifierCancel()
	<-sipGatewayDone
	slaProcessor.Stop()
	presenceCancel()
	presenceReaper.Stop()
	aiToolReconciler.Stop()
	lo.Info("SLA processor stopped")

	// Stop XProcess reconciler
	lo.Info("Stopping XProcess reconciler...")
	xprocessCancel()
	xprocessReconciler.Stop()
	lo.Info("XProcess reconciler stopped")

	// Stop workers first
	if workerCancel != nil {
		lo.Info("Stopping workers...", "count", len(workers))
		workerCancel()
		for _, w := range workers {
			_ = w.Close()
		}
		lo.Info("Workers stopped")
	}

	// Then stop server
	lo.Info("Stopping server...")
	if err := server.Shutdown(); err != nil {
		lo.Error("Server shutdown error", "error", err)
	}
	lo.Info("Server stopped")
}

// ============================================================================
// WORKER COMMAND
// ============================================================================

func runWorker(args []string) {
	workerFlags := flag.NewFlagSet("worker", flag.ExitOnError)
	configPath := workerFlags.String("config", "config.toml", "Path to config file")
	workerCount := workerFlags.Int("workers", 1, "Number of workers to run")
	_ = workerFlags.Parse(args)

	// Initialize logger
	lo := logf.New(logf.Opts{
		EnableColor:     true,
		Level:           logf.DebugLevel,
		EnableCaller:    true,
		TimestampFormat: "2006-01-02 15:04:05",
		DefaultFields:   []any{"app", "whatomate-worker"},
	})

	lo.Info("Starting Whatomate worker...", "version", Version)

	// Load configuration
	cfg, err := config.Load(*configPath)
	if err != nil {
		lo.Fatal("Failed to load config", "error", err)
	}

	// Set log level based on environment
	if cfg.App.Environment == "production" {
		lo = logf.New(logf.Opts{
			Level:           logf.InfoLevel,
			TimestampFormat: "2006-01-02 15:04:05",
			DefaultFields:   []any{"app", "whatomate-worker"},
		})
	}

	// Connect to PostgreSQL
	db, err := database.NewPostgres(&cfg.Database, cfg.App.Debug)
	if err != nil {
		lo.Fatal("Failed to connect to database", "error", err)
	}
	lo.Info("Connected to PostgreSQL")

	// Connect to Redis
	rdb, err := database.NewRedis(&cfg.Redis)
	if err != nil {
		lo.Fatal("Failed to connect to Redis", "error", err)
	}
	lo.Info("Connected to Redis")

	// Setup context with cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Handle shutdown signals
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	// Create and run workers
	workers := make([]*worker.Worker, *workerCount)
	errCh := make(chan error, *workerCount)

	for i := 0; i < *workerCount; i++ {
		w, err := worker.New(cfg, db, rdb, lo)
		if err != nil {
			lo.Fatal("Failed to create worker", "error", err, "worker_num", i+1)
		}
		workers[i] = w

		go func(workerNum int) {
			lo.Info("Worker started", "worker_num", workerNum)
			errCh <- w.Run(ctx)
		}(i + 1)
	}

	lo.Info("Workers started", "count", *workerCount)

	// Wait for shutdown signal or error
	select {
	case sig := <-quit:
		lo.Info("Received shutdown signal", "signal", sig)
		cancel()
	case err := <-errCh:
		if err != nil && err != context.Canceled {
			lo.Error("Worker error", "error", err)
			cancel()
		}
	}

	// Cleanup
	lo.Info("Shutting down workers...")
	for _, w := range workers {
		if w != nil {
			if err := w.Close(); err != nil {
				lo.Error("Error closing worker", "error", err)
			}
		}
	}
	lo.Info("Workers stopped")
}

// ============================================================================
// ROUTES
// ============================================================================

func setupRoutes(g *fastglue.Fastglue, app *handlers.App, lo logf.Logger, basePath string, rdb *redis.Client, cfg *config.Config) {
	// Health check
	g.GET("/health", app.HealthCheck)
	g.GET("/ready", app.ReadyCheck)

	g.GET("/api/embedded-signup/config", app.GetEmbeddedSignupConfig)

	// Auth routes (public, optionally rate-limited)
	if cfg.RateLimit.Enabled {
		window := time.Duration(cfg.RateLimit.WindowSeconds) * time.Second
		lo.Info("Rate limiting enabled on auth endpoints",
			"login_max", cfg.RateLimit.LoginMaxAttempts,
			"register_max", cfg.RateLimit.RegisterMaxAttempts,
			"refresh_max", cfg.RateLimit.RefreshMaxAttempts,
			"sso_max", cfg.RateLimit.SSOMaxAttempts,
			"window_seconds", cfg.RateLimit.WindowSeconds)

		g.POST("/api/auth/login", withRateLimit(app.Login, middleware.RateLimitOpts{
			Redis: rdb, Log: lo, Max: cfg.RateLimit.LoginMaxAttempts, Window: window, KeyPrefix: "login", TrustProxy: cfg.RateLimit.TrustProxy,
		}))
		g.POST("/api/auth/register", withRateLimit(app.Register, middleware.RateLimitOpts{
			Redis: rdb, Log: lo, Max: cfg.RateLimit.RegisterMaxAttempts, Window: window, KeyPrefix: "register", TrustProxy: cfg.RateLimit.TrustProxy,
		}))
		g.POST("/api/auth/refresh", withRateLimit(app.RefreshToken, middleware.RateLimitOpts{
			Redis: rdb, Log: lo, Max: cfg.RateLimit.RefreshMaxAttempts, Window: window, KeyPrefix: "refresh", TrustProxy: cfg.RateLimit.TrustProxy,
		}))
	} else {
		g.POST("/api/auth/login", app.Login)
		g.POST("/api/auth/register", app.Register)
		g.POST("/api/auth/refresh", app.RefreshToken)
	}
	g.POST("/api/auth/logout", app.Logout)
	g.POST("/api/auth/switch-org", app.SwitchOrg)
	g.GET("/api/auth/ws-token", app.GetWSToken)

	// SSO routes (public, optionally rate-limited)
	g.GET("/api/auth/sso/providers", app.GetPublicSSOProviders)
	if cfg.RateLimit.Enabled {
		window := time.Duration(cfg.RateLimit.WindowSeconds) * time.Second
		g.GET("/api/auth/sso/{provider}/init", withRateLimit(app.InitSSO, middleware.RateLimitOpts{
			Redis: rdb, Log: lo, Max: cfg.RateLimit.SSOMaxAttempts, Window: window, KeyPrefix: "sso_init", TrustProxy: cfg.RateLimit.TrustProxy,
		}))
		g.GET("/api/auth/sso/{provider}/callback", withRateLimit(app.CallbackSSO, middleware.RateLimitOpts{
			Redis: rdb, Log: lo, Max: cfg.RateLimit.SSOMaxAttempts, Window: window, KeyPrefix: "sso_callback", TrustProxy: cfg.RateLimit.TrustProxy,
		}))
	} else {
		g.GET("/api/auth/sso/{provider}/init", app.InitSSO)
		g.GET("/api/auth/sso/{provider}/callback", app.CallbackSSO)
	}

	// Branding do sistema (config única, não por organização) — os dois GETs
	// são públicos porque a tela de login carrega antes de qualquer auth.
	g.GET("/api/branding", app.GetPublicBranding)
	g.PUT("/api/branding/footer", app.UpdateBrandingFooter)
	g.GET("/api/branding/login-background", app.ServeLoginBackground)
	g.POST("/api/branding/login-background", app.UploadLoginBackground)
	g.DELETE("/api/branding/login-background", app.DeleteLoginBackground)
	g.GET("/api/branding/logo", app.ServeLogo)
	g.POST("/api/branding/logo", app.UploadLogo)
	g.DELETE("/api/branding/logo", app.DeleteLogo)
	g.GET("/api/branding/wallpaper", app.ServeWallpaper)
	g.POST("/api/branding/wallpaper", app.UploadWallpaper)
	g.DELETE("/api/branding/wallpaper", app.DeleteWallpaper)

	// Webhook routes (public - for Meta)
	g.GET("/api/webhook", app.WebhookVerify)
	g.POST("/api/webhook", app.WebhookHandler)

	// WebSocket route (auth via message-based flow after upgrade)
	g.GET("/ws", app.WebSocketHandler)

	// For protected routes, we'll use a path-based middleware approach
	// Apply auth middleware globally but check path in the middleware
	g.Before(func(r *fastglue.Request) *fastglue.Request {
		// Skip auth for OPTIONS preflight requests (handled by CORS middleware)
		if string(r.RequestCtx.Method()) == "OPTIONS" {
			return r
		}
		path := string(r.RequestCtx.Path())
		// Skip auth for public routes
		if path == "/health" || path == "/ready" ||
			path == "/api/auth/login" || path == "/api/auth/register" || path == "/api/auth/refresh" ||
			path == "/api/auth/logout" || path == "/api/webhook" || path == "/ws" ||
			path == "/api/branding" {
			return r
		}
		// /api/branding/login-background and /api/branding/logo are public for
		// GET (the login page loads them before any auth) but the POST/DELETE
		// below require auth — only skip the middleware for the read.
		if (path == "/api/branding/login-background" || path == "/api/branding/logo" || path == "/api/branding/wallpaper") &&
			string(r.RequestCtx.Method()) == "GET" {
			return r
		}
		// Skip auth for SSO routes (they handle their own auth via state tokens)
		if len(path) >= 13 && path[:13] == "/api/auth/sso" {
			return r
		}
		// Skip auth for custom action redirects (uses one-time token)
		if len(path) >= 28 && path[:28] == "/api/custom-actions/redirect" {
			return r
		}
		// Apply auth for all other /api routes (supports both JWT and API key)
		if len(path) > 4 && path[:4] == "/api" {
			return middleware.AuthWithDB(app.Config.JWT.Secret, app.DB)(r)
		}
		return r
	})

	// Global rate limit on all /api/ routes, keyed by user ID (or IP if unauthenticated).
	// Runs after auth so the user identity is available.
	if cfg.RateLimit.Enabled {
		apiMax := cfg.RateLimit.APIMaxRequests
		if apiMax == 0 {
			apiMax = 200
		}
		apiWindow := cfg.RateLimit.APIWindowSeconds
		if apiWindow == 0 {
			apiWindow = 60
		}
		apiRL := middleware.UserAwareRateLimit(middleware.RateLimitOpts{
			Redis:      rdb,
			Log:        lo,
			Max:        apiMax,
			Window:     time.Duration(apiWindow) * time.Second,
			KeyPrefix:  "api_global",
			TrustProxy: cfg.RateLimit.TrustProxy,
		})
		g.Before(func(r *fastglue.Request) *fastglue.Request {
			path := string(r.RequestCtx.Path())
			if len(path) > 4 && path[:4] == "/api" {
				return apiRL(r)
			}
			return r
		})
	}

	// Role-based access control middleware
	g.Before(func(r *fastglue.Request) *fastglue.Request {
		method := string(r.RequestCtx.Method())

		// Skip OPTIONS preflight requests
		if method == "OPTIONS" {
			return r
		}

		// Route-level permission checks are now handled at the handler level
		// using the granular permission system (HasPermission checks)
		return r
	})

	// API description (OpenAPI), for authenticated users
	g.GET("/api/openapi.json", app.GetOpenAPISpec)
	g.GET("/api/docs", app.GetAPIDocs)
	g.GET("/api/docs/swagger-ui-bundle.js", app.GetAPIDocsScript)
	g.GET("/api/docs/swagger-ui.css", app.GetAPIDocsStyle)
	g.GET("/api/docs/init.js", app.GetAPIDocsInit)

	// Current User (all authenticated users)
	g.GET("/api/me", app.GetCurrentUser)
	g.PUT("/api/me/settings", app.UpdateCurrentUserSettings)
	g.PUT("/api/me/password", app.ChangePassword)
	g.PUT("/api/me/availability", app.UpdateAvailability)
	g.GET("/api/me/organizations", app.ListMyOrganizations)

	// User Management (admin only - enforced by middleware)
	g.GET("/api/users", app.ListUsers)
	g.POST("/api/users", app.CreateUser)
	g.GET("/api/users/{id}", app.GetUser)
	g.PUT("/api/users/{id}", app.UpdateUser)
	g.DELETE("/api/users/{id}", app.DeleteUser)

	// Roles & Permissions (admin only - enforced by middleware)
	g.GET("/api/roles", app.ListRoles)
	g.POST("/api/roles", app.CreateRole)
	g.GET("/api/roles/{id}", app.GetRole)
	g.PUT("/api/roles/{id}", app.UpdateRole)
	g.DELETE("/api/roles/{id}", app.DeleteRole)
	g.GET("/api/permissions", app.ListPermissions)

	// API Keys (admin only - enforced by middleware)
	g.GET("/api/api-keys", app.ListAPIKeys)
	g.GET("/api/api-keys/{id}", app.GetAPIKey)
	g.POST("/api/api-keys", app.CreateAPIKey)
	g.PUT("/api/api-keys/{id}", app.UpdateAPIKey)
	g.DELETE("/api/api-keys/{id}", app.DeleteAPIKey)

	// Accounts
	g.GET("/api/accounts", app.ListAccounts)
	g.POST("/api/accounts", app.CreateAccount)
	g.POST("/api/accounts/exchange-token", app.ExchangeToken) // Embedded signup
	g.GET("/api/accounts/{id}", app.GetAccount)
	g.PUT("/api/accounts/{id}", app.UpdateAccount)
	g.DELETE("/api/accounts/{id}", app.DeleteAccount)
	g.POST("/api/accounts/{id}/register", app.RegisterPhoneNumber) // Embedded signup manual/2fa registration
	g.POST("/api/accounts/{id}/test", app.TestAccountConnection)
	g.POST("/api/accounts/{id}/subscribe", app.SubscribeApp)
	g.GET("/api/accounts/{id}/business_profile", app.GetBusinessProfile)
	g.PUT("/api/accounts/{id}/business_profile", app.UpdateBusinessProfile)
	g.POST("/api/accounts/{id}/business_profile/photo", app.UpdateProfilePicture)

	// Contacts
	g.GET("/api/contacts/find", app.LookupContacts)
	g.GET("/api/contacts", app.ListContacts)
	// Registered before /api/contacts/{id} so "counts" is not captured as an id
	g.GET("/api/contacts/counts", app.GetContactStatusCounts)
	g.GET("/api/contacts/lookup", app.LookupContactByPhone)
	g.POST("/api/contacts", app.CreateContact)
	g.GET("/api/contacts/{id}", app.GetContact)
	g.PUT("/api/contacts/{id}", app.UpdateContact)
	g.DELETE("/api/contacts/{id}", app.DeleteContact)
	g.PUT("/api/contacts/{id}/assign", app.AssignContact)
	g.PUT("/api/contacts/{id}/tags", app.UpdateContactTags)
	g.PUT("/api/contacts/{id}/name", app.UpdateContactName)
	g.PUT("/api/contacts/{id}/status", app.UpdateContactStatus)
	g.PUT("/api/contacts/{id}/pin", app.PinConversation)
	g.DELETE("/api/contacts/{id}/pin", app.UnpinConversation)
	g.POST("/api/contacts/{id}/typing", app.NotifyTyping)
	g.GET("/api/contacts/{id}/session-data", app.GetContactSessionData)

	// Generic Import/Export
	g.POST("/api/export", app.ExportData)
	g.POST("/api/import", app.ImportData)
	g.GET("/api/export/{table}/config", app.GetExportConfig)
	g.GET("/api/import/{table}/config", app.GetImportConfig)

	// Tags
	g.GET("/api/tags", app.ListTags)
	g.POST("/api/tags", app.CreateTag)
	g.PUT("/api/tags/{name}", app.UpdateTag)
	g.DELETE("/api/tags/{name}", app.DeleteTag)

	// Messages
	g.GET("/api/contacts/{id}/messages", app.GetMessages)
	g.POST("/api/contacts/{id}/messages", app.SendMessage)
	g.POST("/api/contacts/{id}/mark-read", app.MarkContactRead)
	g.POST("/api/contacts/{id}/messages/{message_id}/reaction", app.SendReaction)
	g.POST("/api/messages", app.SendMessage) // Legacy route
	g.POST("/api/messages/template", app.SendTemplateMessage)
	g.POST("/api/messages/media", app.SendMediaMessage)
	g.PUT("/api/messages/{id}/read", app.MarkMessageRead)

	// Conversation Notes
	g.GET("/api/contacts/{id}/notes", app.ListConversationNotes)
	g.GET("/api/contacts/{id}/status-events", app.ListContactStatusEvents)
	g.POST("/api/contacts/{id}/notes", app.CreateConversationNote)
	g.PUT("/api/contacts/{id}/notes/{note_id}", app.UpdateConversationNote)
	g.DELETE("/api/contacts/{id}/notes/{note_id}", app.DeleteConversationNote)

	// Chat interno (team_chat)
	g.GET("/api/team-chat/channels", app.ListChatChannels)
	g.POST("/api/team-chat/channels", app.CreateChatChannel)
	g.POST("/api/team-chat/dm", app.CreateChatDM)
	g.GET("/api/team-chat/users", app.ListChatUsers)
	g.GET("/api/team-chat/occurrence-search", app.SearchChatOccurrences)
	g.GET("/api/team-chat/channels/{id}/messages", app.ListChatMessages)
	g.POST("/api/team-chat/channels/{id}/messages", app.SendChatMessage)
	g.POST("/api/team-chat/channels/{id}/read", app.MarkChatChannelRead)
	g.POST("/api/team-chat/channels/{id}/typing", app.NotifyChatTyping)
	// Phase A: channel management
	g.GET("/api/team-chat/channels/{id}/members", app.ListChatChannelMembers)
	g.POST("/api/team-chat/channels/{id}/members", app.AddChatChannelMember)
	g.PUT("/api/team-chat/channels/{id}/members/{member_id}", app.SetChatMemberRole)
	g.DELETE("/api/team-chat/channels/{id}/members/{member_id}", app.RemoveChatChannelMember)
	g.POST("/api/team-chat/channels/{id}/leave", app.LeaveChatChannel)
	g.PUT("/api/team-chat/channels/{id}", app.RenameChatChannel)
	g.POST("/api/team-chat/channels/{id}/archive", app.ArchiveChatChannel)
	g.POST("/api/team-chat/channels/{id}/reopen", app.ReopenChatChannel)
	g.POST("/api/team-chat/channels/{id}/join", app.JoinChatChannel)
	g.GET("/api/team-chat/admin/channels", app.ListChatAdminChannels)
	g.POST("/api/team-chat/channels/{id}/attachments", app.UploadChatAttachment)
	g.DELETE("/api/team-chat/channels/{id}/attachments/{aid}", app.DeleteChatAttachment)
	g.GET("/api/team-chat/attachments/{id}", app.DownloadChatAttachment)
	g.GET("/api/team-chat/messages/{id}", app.GetChatMessage)
	g.POST("/api/team-chat/channels/{id}/polls", app.CreateChatPoll)
	g.POST("/api/team-chat/channels/{id}/nextcloud-files", app.AttachNextcloudFile)
	g.GET("/api/occurrences/{id}/files", app.ListOccurrenceFiles)
	g.POST("/api/occurrences/{id}/files", app.UploadOccurrenceFile)
	g.POST("/api/occurrences/{id}/files/nextcloud", app.AttachNextcloudToOccurrence)
	g.GET("/api/occurrences/{id}/files/{fid}/download", app.DownloadOccurrenceFile)
	g.DELETE("/api/occurrences/{id}/files/{fid}", app.DeleteOccurrenceFile)
	g.GET("/api/retention", app.GetRetention)
	g.PUT("/api/retention/policies/{category}", app.PutRetentionPolicy)
	g.POST("/api/retention/simulate", app.SimulateRetention)
	g.GET("/api/retention/holds", app.ListRetentionHolds)
	g.POST("/api/retention/holds", app.CreateRetentionHold)
	g.POST("/api/retention/holds/{id}/revoke", app.RevokeRetentionHold)
	g.GET("/api/retention/history", app.RetentionHistory)
	g.GET("/api/integrations/antimalware", app.AntimalwareStatus)
	g.POST("/api/integrations/antimalware/retry", app.RetryAntimalwareScans)
	g.GET("/api/integrations/nextcloud", app.GetNextcloudStatus)
	g.PUT("/api/integrations/nextcloud", app.PutNextcloudSettings)
	g.PUT("/api/integrations/nextcloud/me", app.ConnectNextcloud)
	g.DELETE("/api/integrations/nextcloud/me", app.DisconnectNextcloud)
	g.GET("/api/integrations/nextcloud/files", app.ListNextcloudFiles)
	g.GET("/api/integrations/nextcloud/calendar", app.GetNextcloudCalendar)
	g.PUT("/api/integrations/nextcloud/calendar", app.PutNextcloudCalendar)
	g.POST("/api/integrations/nextcloud/calendar/test", app.TestNextcloudCalendar)
	g.GET("/api/integrations/nextcloud/calendar/embed", app.GetCalendarEmbed)
	g.PUT("/api/team-chat/messages/{id}/poll-vote", app.VoteChatPoll)
	g.PUT("/api/team-chat/messages/{id}/reactions/{code}", app.PutChatReaction)
	g.DELETE("/api/team-chat/messages/{id}/reactions/{code}", app.DeleteChatReaction)
	g.PUT("/api/team-chat/messages/{id}", app.UpdateChatMessage)
	g.DELETE("/api/team-chat/messages/{id}", app.DeleteChatMessage)

	// CRM — etapas de ocorrência
	g.GET("/api/occurrence-stages", app.ListOccurrenceStages)
	g.POST("/api/occurrence-stages", app.CreateOccurrenceStage)
	g.POST("/api/occurrence-stages/reorder", app.ReorderOccurrenceStages)
	g.PUT("/api/occurrence-stages/{id}", app.UpdateOccurrenceStage)
	g.DELETE("/api/occurrence-stages/{id}", app.DeleteOccurrenceStage)

	// CRM — ocorrências
	g.GET("/api/occurrences", app.ListOccurrences)
	g.GET("/api/occurrences/summary", app.GetOccurrencesSummary)
	g.GET("/api/occurrences/forward-targets", app.ListForwardTargets)
	g.GET("/api/occurrences/scope-audit", app.GetOccurrenceScopeAudit)
	g.POST("/api/occurrences/scope-audit/apply", app.ApplyOccurrenceScopeSuggestions)
	g.PUT("/api/occurrences/{id}/scope", app.SetOccurrenceScope)
	g.POST("/api/occurrences/{id}/reassign", app.ReassignOccurrence)
	g.GET("/api/occurrence-alerts", app.ListOccurrenceAlerts)
	g.PUT("/api/occurrence-alerts/seen", app.MarkOccurrenceAlertsSeen)
	g.PUT("/api/occurrence-alerts/dismiss-all", app.DismissAllOccurrenceAlerts)
	g.PUT("/api/occurrence-alerts/{id}/dismiss", app.DismissOccurrenceAlert)
	g.GET("/api/sales-task-alerts", app.ListSalesTaskAlerts)
	g.PUT("/api/sales-task-alerts/seen", app.MarkSalesTaskAlertsSeen)
	g.PUT("/api/sales-task-alerts/dismiss-all", app.DismissAllSalesTaskAlerts)
	g.PUT("/api/sales-task-alerts/{id}/dismiss", app.DismissSalesTaskAlert)
	g.PUT("/api/sales-task-alerts/{id}/seen", app.MarkSalesTaskAlertSeen)
	g.GET("/api/occurrences/{id}/notifications", app.ListOccurrenceNotifications)
	g.POST("/api/occurrences/{id}/notifications/{nid}/resolve", app.ResolveOccurrenceNotification)
	g.GET("/api/occurrences/{id}/chat", app.GetOccurrenceChat)
	g.GET("/api/occurrences/{id}/whatsapp", app.GetOccurrenceWhatsApp)
	g.POST("/api/occurrences/{id}/whatsapp", app.SendOccurrenceWhatsApp)
	g.GET("/api/occurrences/{id}/participants", app.ListOccurrenceParticipants)
	g.POST("/api/occurrences/{id}/participants", app.AddOccurrenceParticipant)
	g.GET("/api/occurrences/{id}/support-options", app.ListSupportOptions)
	g.GET("/api/occurrences/{id}/transfers", app.ListOccurrenceTransfers)
	g.POST("/api/occurrences/{id}/forward", app.ForwardOccurrence)
	g.POST("/api/occurrences/{id}/return", app.ReturnOccurrence)
	g.DELETE("/api/occurrences/{id}/participants/{userId}", app.RemoveOccurrenceParticipant)
	g.GET("/api/occurrence-channel-config", app.ListOccurrenceChannelConfigs)
	g.PUT("/api/occurrence-channel-config", app.SetOccurrenceChannelConfig)
	g.DELETE("/api/occurrence-channel-config/{id}", app.DeleteOccurrenceChannelConfig)
	g.POST("/api/occurrences", app.CreateOccurrence)
	g.POST("/api/occurrences/internal", app.CreateInternalTicket)
	g.GET("/api/contacts/{id}/occurrences", app.ListContactOccurrences)
	g.GET("/api/occurrences/{id}", app.GetOccurrence)
	g.PUT("/api/occurrences/{id}", app.UpdateOccurrence)
	g.DELETE("/api/occurrences/{id}", app.DeleteOccurrence)
	g.PUT("/api/occurrences/{id}/stage", app.ChangeOccurrenceStage)
	g.POST("/api/occurrences/{id}/claim", app.ClaimOccurrence)
	g.GET("/api/occurrences/{id}/events", app.ListOccurrenceEvents)
	g.GET("/api/occurrences/{id}/history", app.ListOccurrenceHistory)
	g.GET("/api/occurrences/{id}/export/options", app.GetOccurrenceExportOptions)
	g.POST("/api/occurrences/{id}/export", app.ExportOccurrence)
	g.POST("/api/occurrences/{id}/events", app.CreateOccurrenceEvent)
	g.POST("/api/occurrences/{id}/send-protocol", app.SendOccurrenceProtocol)
	g.GET("/api/occurrences/{id}/protocol-sends", app.GetOccurrenceProtocolSendByKey)
	g.GET("/api/occurrences/{id}/protocol-sends/{send_id}", app.GetOccurrenceProtocolSend)
	g.POST("/api/occurrences/{id}/protocol-sends/{send_id}/resolve", app.ResolveOccurrenceProtocolSend)
	g.POST("/api/occurrences/{id}/reply", app.ReplyToOccurrence)
	g.GET("/api/occurrences/{id}/documents", app.ListOccurrenceDocuments)
	g.POST("/api/occurrences/{id}/documents", app.CreateOccurrenceDocument)
	g.POST("/api/occurrences/{id}/documents/extract", app.ExtractOccurrenceInvoice)
	g.DELETE("/api/occurrences/{id}/documents/{docId}", app.DeleteOccurrenceDocument)
	g.POST("/api/occurrences/{id}/documents/{docId}/attachment", app.UploadOccurrenceDocumentAttachment)
	g.GET("/api/occurrences/{id}/documents/{docId}/attachment", app.ServeOccurrenceDocumentAttachment)

	// CRM — central de vendas
	g.POST("/api/sales-opportunities", app.CreateSalesOpportunity)
	g.GET("/api/sales-opportunities", app.ListSalesOpportunities)
	g.GET("/api/sales-opportunities/summary", app.GetSalesOpportunitiesSummary)
	g.GET("/api/sales-opportunities/report", app.GetSalesOpportunitiesReport)
	g.GET("/api/sales-opportunities/scope", app.GetSalesOpportunitiesScope)
	g.GET("/api/sales-opportunities/{id}", app.GetSalesOpportunity)
	g.GET("/api/sales-opportunities/{id}/events", app.ListSalesOpportunityEvents)
	g.PUT("/api/sales-opportunities/{id}/stage", app.ChangeSalesOpportunityStage)
	g.PUT("/api/sales-opportunities/{id}/direcionamento", app.ChangeSalesOpportunityDirecionamento)
	g.PUT("/api/sales-opportunities/{id}/details", app.UpdateSalesOpportunityDetails)
	g.POST("/api/sales-opportunities/{id}/convert", app.ConvertSalesOpportunity)
	g.POST("/api/sales-opportunities/{id}/lose", app.LoseSalesOpportunity)
	g.GET("/api/sales-opportunities/{id}/xprocess-link", app.GetSalesOpportunityXProcessLink)
	g.PUT("/api/sales-opportunities/{id}/xprocess-link", app.UpsertSalesOpportunityXProcessLink)
	g.GET("/api/sales-opportunities/{id}/xprocess-candidates", app.ListSalesOpportunityXProcessCandidates)
	g.DELETE("/api/sales-opportunities/{id}", app.DeleteSalesOpportunity)

	// CRM — pipelines e etapas
	g.GET("/api/crm/pipelines", app.ListCRMPipelines)
	g.POST("/api/crm/pipelines/{id}/stages", app.CreateCRMStage)
	g.PUT("/api/crm/pipelines/{id}/stages/order", app.ReorderCRMStages)
	g.PUT("/api/crm/stages/{id}", app.UpdateCRMStage)
	g.DELETE("/api/crm/stages/{id}", app.DeleteCRMStage)

	// CRM — integração X2 ERP
	g.GET("/api/sales-features", app.GetSalesFeatures)
	g.GET("/api/xprocess-integration", app.GetXProcessIntegration)
	g.PUT("/api/xprocess-integration", app.UpsertXProcessIntegration)
	g.POST("/api/xprocess-integration/test", app.TestXProcessIntegrationConnection)

	// AI tools governance (Fase 9B): which catalog tools the organization enabled
	g.GET("/api/ai-tools", app.ListAITools)
	g.GET("/api/ai-tools/calls", app.ListAIToolCalls)
	g.GET("/api/ai-tools/confirmations", app.ListAIToolConfirmations)
	g.PUT("/api/ai-tools/{name}", app.SetAIToolEnabled)

	// Knowledge base (Fase 8A)
	g.GET("/api/knowledge/search", app.SearchKnowledge)
	g.GET("/api/knowledge/documents", app.ListKnowledgeDocuments)
	g.POST("/api/knowledge/documents", app.CreateKnowledgeDocument)
	g.GET("/api/knowledge/documents/{id}", app.GetKnowledgeDocument)
	g.GET("/api/knowledge/documents/{id}/chunks", app.ListKnowledgeChunks)
	g.POST("/api/knowledge/documents/{id}/reindex", app.ReindexKnowledgeDocument)
	g.POST("/api/knowledge/reindex", app.ReindexKnowledge)
	g.GET("/api/knowledge/status", app.KnowledgeIndexStatus)
	g.GET("/api/knowledge/scopes", app.KnowledgeScopes)
	g.PUT("/api/knowledge/documents/{id}", app.UpdateKnowledgeDocument)
	g.DELETE("/api/knowledge/documents/{id}", app.DeleteKnowledgeDocument)

	// CRM — unidades
	g.GET("/api/units", app.ListUnits)
	g.GET("/api/units/xprocess-lojas", app.ListUnitXProcessLojas)
	g.POST("/api/units/xprocess-import", app.ImportUnitsFromXProcess)
	g.POST("/api/units", app.CreateUnit)
	g.PUT("/api/units/{id}", app.UpdateUnit)
	g.PUT("/api/units/{id}/xprocess-loja", app.SetUnitXProcessLoja)
	g.DELETE("/api/units/{id}", app.DeleteUnit)

	// CRM — departamentos
	g.GET("/api/departments", app.ListDepartments)
	g.POST("/api/departments", app.CreateDepartment)
	g.PUT("/api/departments/{id}", app.UpdateDepartment)
	g.DELETE("/api/departments/{id}", app.DeleteDepartment)

	// CRM — categorias de ocorrência
	g.GET("/api/occurrence-categories", app.ListOccurrenceCategories)
	g.POST("/api/occurrence-categories", app.CreateOccurrenceCategory)
	g.PUT("/api/occurrence-categories/{id}", app.UpdateOccurrenceCategory)
	g.DELETE("/api/occurrence-categories/{id}", app.DeleteOccurrenceCategory)

	g.GET("/api/occurrence-what-happened", app.ListOccurrenceWhatHappened)
	g.POST("/api/occurrence-what-happened", app.CreateOccurrenceWhatHappened)
	g.PUT("/api/occurrence-what-happened/{id}", app.UpdateOccurrenceWhatHappened)
	g.DELETE("/api/occurrence-what-happened/{id}", app.DeleteOccurrenceWhatHappened)

	// CRM — processos/motivos e mensagens sugeridas por etapa
	g.GET("/api/occurrence-processes", app.ListOccurrenceProcesses)
	g.POST("/api/occurrence-processes", app.CreateOccurrenceProcess)
	g.GET("/api/occurrence-processes/resolve", app.ResolveOccurrenceProcess)
	g.PUT("/api/occurrence-processes/{id}", app.UpdateOccurrenceProcess)
	g.DELETE("/api/occurrence-processes/{id}", app.DeleteOccurrenceProcess)
	g.GET("/api/occurrence-processes/{id}/messages", app.ListOccurrenceProcessMessages)
	g.PUT("/api/occurrence-processes/{id}/messages/{stage}", app.UpsertOccurrenceProcessMessage)
	g.GET("/api/occurrence-processes/{id}/messages/{stage}/preview", app.PreviewOccurrenceProcessMessage)
	g.POST("/api/occurrences/{id}/process-messages/use", app.LogOccurrenceProcessMessageUse)

	// CRM — políticas de SLA
	g.GET("/api/occurrence-sla-policies", app.ListOccurrenceSLAPolicies)
	g.PUT("/api/occurrence-sla-policies/{priority}", app.UpsertOccurrenceSLAPolicy)

	// Media (serves media files for messages, auth-protected)
	g.GET("/api/media-status", app.MediaScanStatus)
	g.GET("/api/media/{message_id}", app.ServeMedia)

	// Templates
	g.GET("/api/templates", app.ListTemplates)
	g.POST("/api/templates", app.CreateTemplate)
	g.GET("/api/templates/{id}", app.GetTemplate)
	g.PUT("/api/templates/{id}", app.UpdateTemplate)
	g.DELETE("/api/templates/{id}", app.DeleteTemplate)
	g.POST("/api/templates/sync", app.SyncTemplates)
	g.POST("/api/templates/{id}/publish", app.SubmitTemplate)
	g.POST("/api/templates/upload-media", app.UploadTemplateMedia)

	// WhatsApp Flows
	g.GET("/api/flows", app.ListFlows)
	g.POST("/api/flows", app.CreateFlow)
	g.GET("/api/flows/{id}", app.GetFlow)
	g.PUT("/api/flows/{id}", app.UpdateFlow)
	g.DELETE("/api/flows/{id}", app.DeleteFlow)
	g.POST("/api/flows/{id}/save-to-meta", app.SaveFlowToMeta)
	g.POST("/api/flows/{id}/publish", app.PublishFlow)
	g.POST("/api/flows/{id}/deprecate", app.DeprecateFlow)
	g.POST("/api/flows/{id}/duplicate", app.DuplicateFlow)
	g.POST("/api/flows/sync", app.SyncFlows)

	// Bulk Campaigns
	g.GET("/api/campaigns", app.ListCampaigns)
	g.POST("/api/campaigns", app.CreateCampaign)
	g.GET("/api/campaigns/{id}", app.GetCampaign)
	g.PUT("/api/campaigns/{id}", app.UpdateCampaign)
	g.DELETE("/api/campaigns/{id}", app.DeleteCampaign)
	g.POST("/api/campaigns/{id}/start", app.StartCampaign)
	g.POST("/api/campaigns/{id}/pause", app.PauseCampaign)
	g.POST("/api/campaigns/{id}/cancel", app.CancelCampaign)
	g.POST("/api/campaigns/{id}/retry-failed", app.RetryFailed)
	g.GET("/api/campaigns/{id}/progress", app.GetCampaign)
	g.POST("/api/campaigns/{id}/recipients/import", app.ImportRecipients)
	g.POST("/api/campaigns/{id}/recipients/from-contacts", app.AddRecipientsFromContacts)
	g.GET("/api/campaigns/{id}/recipients", app.GetCampaignRecipients)
	g.DELETE("/api/campaigns/{id}/recipients/{recipientId}", app.DeleteCampaignRecipient)
	g.POST("/api/campaigns/{id}/media", app.UploadCampaignMedia)
	g.GET("/api/campaigns/{id}/media", app.ServeCampaignMedia)

	// Chatbot Settings
	g.GET("/api/chatbot/settings", app.GetChatbotSettings)
	g.PUT("/api/chatbot/settings", app.UpdateChatbotSettings)

	// Keyword Rules
	g.GET("/api/chatbot/keywords", app.ListKeywordRules)
	g.POST("/api/chatbot/keywords", app.CreateKeywordRule)
	g.GET("/api/chatbot/keywords/{id}", app.GetKeywordRule)
	g.PUT("/api/chatbot/keywords/{id}", app.UpdateKeywordRule)
	g.DELETE("/api/chatbot/keywords/{id}", app.DeleteKeywordRule)

	// Chatbot Flows
	g.GET("/api/chatbot/flows", app.ListChatbotFlows)
	g.POST("/api/chatbot/flows", app.CreateChatbotFlow)
	g.GET("/api/chatbot/flows/{id}", app.GetChatbotFlow)
	g.PUT("/api/chatbot/flows/{id}", app.UpdateChatbotFlow)
	g.DELETE("/api/chatbot/flows/{id}", app.DeleteChatbotFlow)

	// Chatbot Flow export/import (portable JSON between installations)
	g.POST("/api/chatbot/export", app.ChatbotExport)
	g.POST("/api/chatbot/import", app.ChatbotImport)

	// AI Contexts
	g.POST("/api/chatbot/ai/models", app.ListAIModels)
	g.GET("/api/chatbot/ai-contexts", app.ListAIContexts)
	g.POST("/api/chatbot/ai-contexts", app.CreateAIContext)
	g.GET("/api/chatbot/ai-contexts/{id}", app.GetAIContext)
	g.PUT("/api/chatbot/ai-contexts/{id}", app.UpdateAIContext)
	g.DELETE("/api/chatbot/ai-contexts/{id}", app.DeleteAIContext)

	// AI Agents
	g.GET("/api/chatbot/ai-agents", app.ListAIAgents)
	g.POST("/api/chatbot/ai-agents", app.CreateAIAgent)
	g.GET("/api/chatbot/ai-agents/{id}", app.GetAIAgent)
	g.PUT("/api/chatbot/ai-agents/{id}", app.UpdateAIAgent)
	g.DELETE("/api/chatbot/ai-agents/{id}", app.DeleteAIAgent)
	g.GET("/api/chatbot/ai-agents/{id}/readiness", app.GetAIAgentReadiness)

	// Agent Transfers
	g.GET("/api/chatbot/transfers", app.ListAgentTransfers)
	g.POST("/api/chatbot/transfers", app.CreateAgentTransfer)
	g.POST("/api/chatbot/transfers/pick", app.PickNextTransfer)
	g.PUT("/api/chatbot/transfers/{id}/resume", app.ResumeFromTransfer)
	g.PUT("/api/chatbot/transfers/{id}/assign", app.AssignAgentTransfer)
	g.GET("/api/chatbot/transfers/agents", app.ListTransferAgents)
	g.GET("/api/chatbot/transfers/teams", app.ListTransferTeams)
	g.PUT("/api/chatbot/transfers/{id}/unassign", app.UnassignTransfer)

	// Teams (admin/manager - access control in handler)
	g.GET("/api/teams", app.ListTeams)
	g.POST("/api/teams", app.CreateTeam)
	g.GET("/api/teams/{id}", app.GetTeam)
	g.PUT("/api/teams/{id}", app.UpdateTeam)
	g.DELETE("/api/teams/{id}", app.DeleteTeam)
	g.GET("/api/teams/{id}/members", app.ListTeamMembers)
	g.POST("/api/teams/{id}/members", app.AddTeamMember)
	g.DELETE("/api/teams/{id}/members/{member_user_id}", app.RemoveTeamMember)

	// Audit Logs
	g.GET("/api/audit-logs", app.ListAuditLogs)
	g.GET("/api/audit-logs/{id}", app.GetAuditLog)

	// Canned Responses
	g.GET("/api/canned-responses", app.ListCannedResponses)
	g.POST("/api/canned-responses", app.CreateCannedResponse)
	g.GET("/api/canned-responses/{id}", app.GetCannedResponse)
	g.PUT("/api/canned-responses/{id}", app.UpdateCannedResponse)
	g.DELETE("/api/canned-responses/{id}", app.DeleteCannedResponse)
	g.POST("/api/canned-responses/{id}/use", app.IncrementCannedResponseUsage)

	// Sessions (admin/debug)
	g.GET("/api/chatbot/sessions", app.ListChatbotSessions)
	g.GET("/api/chatbot/sessions/{id}", app.GetChatbotSession)

	// Analytics
	g.GET("/api/analytics/dashboard", app.GetDashboardStats)
	g.GET("/api/analytics/messages", app.GetMessageAnalytics)
	g.GET("/api/analytics/chatbot", app.GetChatbotAnalytics)
	g.GET("/api/analytics/agents", app.GetAgentAnalytics)
	g.GET("/api/analytics/agents/{id}", app.GetAgentDetails)
	g.GET("/api/analytics/agents/comparison", app.GetAgentComparison)
	g.GET("/api/analytics/agents/live", app.GetLiveAgents)
	g.GET("/api/analytics/agents/attendance", app.GetAgentAttendance)

	// Meta WhatsApp Analytics
	// WhatsApp consumption (whatsapp_usage:read|write)
	g.GET("/api/whatsapp-usage/summary", app.GetWhatsAppUsageSummary)
	g.GET("/api/whatsapp-usage/messages", app.ListWhatsAppUsageMessages)
	g.POST("/api/whatsapp-usage/reprice", app.RepriceWhatsAppUsage)
	g.PUT("/api/whatsapp-usage/recording", app.SetWhatsAppUsageRecording)
	g.GET("/api/whatsapp-rates", app.ListWhatsAppRates)
	g.POST("/api/whatsapp-rates", app.CreateWhatsAppRate)
	g.PUT("/api/whatsapp-rates/{id}", app.UpdateWhatsAppRate)
	g.DELETE("/api/whatsapp-rates/{id}", app.DeleteWhatsAppRate)
	g.GET("/api/analytics/meta", app.GetMetaAnalytics)
	g.GET("/api/analytics/meta/accounts", app.ListMetaAccountsForAnalytics)
	g.POST("/api/analytics/meta/refresh", app.RefreshMetaAnalyticsCache)

	// Widgets (customizable analytics)
	g.GET("/api/widgets", app.ListWidgets)
	g.POST("/api/widgets", app.CreateWidget)
	g.GET("/api/widgets/data-sources", app.GetWidgetDataSources)
	g.GET("/api/widgets/data", app.GetAllWidgetsData)
	g.GET("/api/widgets/{id}", app.GetWidget)
	g.PUT("/api/widgets/{id}", app.UpdateWidget)
	g.DELETE("/api/widgets/{id}", app.DeleteWidget)
	g.GET("/api/widgets/{id}/data", app.GetWidgetData)
	g.POST("/api/widgets/layout", app.SaveWidgetLayout)

	// Organization Settings
	g.GET("/api/org/settings", app.GetOrganizationSettings)
	g.PUT("/api/org/settings", app.UpdateOrganizationSettings)
	g.POST("/api/org/audio", app.UploadOrgAudio)

	// Organizations
	g.GET("/api/organizations", app.ListOrganizations)
	g.POST("/api/organizations", app.CreateOrganization)
	g.GET("/api/organizations/current", app.GetCurrentOrganization)
	g.GET("/api/organizations/members", app.ListOrganizationMembers)
	g.POST("/api/organizations/members", app.AddOrganizationMember)
	g.PUT("/api/organizations/members/{member_id}", app.UpdateOrganizationMemberRole)
	g.DELETE("/api/organizations/members/{member_id}", app.RemoveOrganizationMember)

	// SSO Settings (admin only - enforced by middleware)
	g.GET("/api/settings/sso", app.GetSSOSettings)
	g.PUT("/api/settings/sso/{provider}", app.UpdateSSOProvider)
	g.DELETE("/api/settings/sso/{provider}", app.DeleteSSOProvider)

	// Webhooks
	g.GET("/api/webhooks", app.ListWebhooks)
	g.POST("/api/webhooks", app.CreateWebhook)
	g.GET("/api/webhooks/{id}", app.GetWebhook)
	g.PUT("/api/webhooks/{id}", app.UpdateWebhook)
	g.DELETE("/api/webhooks/{id}", app.DeleteWebhook)
	g.POST("/api/webhooks/{id}/test", app.TestWebhook)

	// Custom Actions
	g.GET("/api/custom-actions", app.ListCustomActions)
	g.POST("/api/custom-actions", app.CreateCustomAction)
	g.GET("/api/custom-actions/{id}", app.GetCustomAction)
	g.PUT("/api/custom-actions/{id}", app.UpdateCustomAction)
	g.DELETE("/api/custom-actions/{id}", app.DeleteCustomAction)
	g.POST("/api/custom-actions/{id}/execute", app.ExecuteCustomAction)
	g.GET("/api/custom-actions/redirect/{token}", app.CustomActionRedirect)

	// IVR Flows
	g.GET("/api/ivr-flows", app.ListIVRFlows)
	g.GET("/api/ivr-flows/{id}", app.GetIVRFlow)
	g.POST("/api/ivr-flows", app.CreateIVRFlow)
	g.PUT("/api/ivr-flows/{id}", app.UpdateIVRFlow)
	g.DELETE("/api/ivr-flows/{id}", app.DeleteIVRFlow)
	g.POST("/api/ivr-flows/audio", app.UploadIVRAudio)
	g.GET("/api/ivr-flows/audio/{filename}", app.ServeIVRAudio)

	// Call Logs
	g.GET("/api/call-logs", app.ListCallLogs)
	g.GET("/api/call-logs/{id}", app.GetCallLog)
	g.GET("/api/call-logs/{id}/recording", app.GetCallRecording)

	// Call Transfers
	g.GET("/api/call-transfers", app.ListCallTransfers)
	g.GET("/api/call-transfers/{id}", app.GetCallTransfer)
	g.POST("/api/call-transfers/{id}/connect", app.ConnectCallTransfer)
	g.POST("/api/call-transfers/{id}/hangup", app.HangupCallTransfer)
	g.POST("/api/call-transfers/initiate", app.InitiateAgentTransfer)

	// Call Hold
	g.POST("/api/call-logs/{id}/hold", app.HoldCall)
	g.POST("/api/call-logs/{id}/resume", app.ResumeCall)

	// Outgoing Calls
	g.POST("/api/calls/outgoing", app.InitiateOutgoingCall)
	g.POST("/api/calls/outgoing/{id}/hangup", app.HangupOutgoingCall)
	g.POST("/api/calls/permission-request", app.SendCallPermissionRequest)
	g.GET("/api/calls/permission/{contactId}", app.GetCallPermission)
	g.GET("/api/calls/ice-servers", app.GetICEServers)

	// Softphone (browser <-> telephony provider; the server only keeps the extensions and the history)
	g.GET("/api/sip/config", app.GetSIPConfig)
	g.GET("/api/sip/contacts", app.ListSIPContacts)
	g.POST("/api/sip/calls", app.CreateSIPCall)
	g.POST("/api/sip/devices", app.RegisterSIPDevice)
	g.DELETE("/api/sip/devices/{id}", app.DeleteSIPDevice)
	g.GET("/api/sip/offers/{id}", app.GetSIPOffer)
	g.POST("/api/sip/offers/{id}/answer", app.AnswerSIPOffer)
	g.POST("/api/sip/offers/{id}/hangup", app.HangupSIPOffer)
	g.PUT("/api/sip/calls/{id}", app.UpdateSIPCall)
	g.POST("/api/sip/calls/{id}/heartbeat", app.HeartbeatSIPCall)
	g.GET("/api/sip/server", app.GetSIPServer)
	g.PUT("/api/sip/server", app.UpdateSIPServer)
	g.GET("/api/sip/extensions", app.ListSIPExtensions)
	g.POST("/api/sip/extensions", app.CreateSIPExtension)
	g.PUT("/api/sip/extensions/{id}", app.UpdateSIPExtension)
	g.DELETE("/api/sip/extensions/{id}", app.DeleteSIPExtension)

	// Catalogs
	g.GET("/api/catalogs", app.ListCatalogs)
	g.POST("/api/catalogs", app.CreateCatalog)
	g.GET("/api/catalogs/{id}", app.GetCatalog)
	g.DELETE("/api/catalogs/{id}", app.DeleteCatalog)
	g.POST("/api/catalogs/sync", app.SyncCatalogs)

	// Catalog Products
	g.GET("/api/catalogs/{id}/products", app.ListCatalogProducts)
	g.POST("/api/catalogs/{id}/products", app.CreateCatalogProduct)
	g.GET("/api/products/{id}", app.GetCatalogProduct)
	g.PUT("/api/products/{id}", app.UpdateCatalogProduct)
	g.DELETE("/api/products/{id}", app.DeleteCatalogProduct)

	// Serve embedded frontend (SPA)
	if frontend.IsEmbedded() {
		lo.Info("Serving embedded frontend", "base_path", basePath)
		frontendHandler := frontend.Handler(basePath)
		// Catch-all for frontend routes
		g.GET("/{path:*}", func(r *fastglue.Request) error {
			frontendHandler(r.RequestCtx)
			return nil
		})
		g.GET("/", func(r *fastglue.Request) error {
			frontendHandler(r.RequestCtx)
			return nil
		})
	} else {
		lo.Info("Frontend not embedded, API-only mode")
	}
}

// withRateLimit wraps a handler with the rate limit middleware.
func withRateLimit(handler fastglue.FastRequestHandler, opts middleware.RateLimitOpts) fastglue.FastRequestHandler {
	rl := middleware.RateLimit(opts)
	return func(r *fastglue.Request) error {
		if rl(r) == nil {
			return nil // Rate limited — response already sent.
		}
		return handler(r)
	}
}

// corsWrapper wraps a handler with CORS support at the fasthttp level.
// This ensures CORS headers are set even for auto-handled OPTIONS requests.
func corsWrapper(next fasthttp.RequestHandler, allowedOrigins map[string]bool) fasthttp.RequestHandler {
	return func(ctx *fasthttp.RequestCtx) {
		origin := string(ctx.Request.Header.Peek("Origin"))

		if origin != "" && middleware.IsOriginAllowed(origin, allowedOrigins) {
			ctx.Response.Header.Set("Access-Control-Allow-Origin", origin)
			ctx.Response.Header.Set("Access-Control-Allow-Credentials", "true")
		} else if len(allowedOrigins) == 0 && origin != "" {
			// Development: no whitelist configured
			ctx.Response.Header.Set("Access-Control-Allow-Origin", origin)
		}

		ctx.Response.Header.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS, PATCH")
		ctx.Response.Header.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-API-Key, X-Organization-ID, X-CSRF-Token")
		ctx.Response.Header.Set("Access-Control-Max-Age", "86400")

		// Handle preflight OPTIONS requests
		if string(ctx.Method()) == "OPTIONS" {
			ctx.SetStatusCode(fasthttp.StatusNoContent)
			return
		}

		next(ctx)
	}
}
