package main

import (
	"context"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
	"github.com/redis/go-redis/v9"

	"knotera/internal/controller"
	"knotera/internal/engine"
	"knotera/internal/node"
	"knotera/internal/repository"
	"knotera/internal/safenet"
	"knotera/internal/service"
	"knotera/internal/worker"
)

//go:embed migrations/*.sql
var migrations embed.FS

type config struct {
	databaseURL, redisURL, port, publicURL, staticDir string
	https, allowSignup, trustProxy                    bool
	allowedPrivate                                    []netip.Prefix
	encryptionKey                                     []byte
	concurrency, retentionDays                        int

	// Not configurable; tests use smaller values and their own queue.
	bcryptCost int
	retryDelay time.Duration
	queue      string
	transport  http.RoundTripper // replaces the network for HTTP requests
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("configuration:\n%w", err)
	}
	db, rdb, err := connect(ctx, cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	defer rdb.Close()

	handler, jobs, err := build(cfg, db, rdb)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr: ":" + cfg.port, Handler: handler,
		ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	serverDone, jobsDone := make(chan error, 1), make(chan error, 1)
	go func() { defer stop(); serverDone <- server.ListenAndServe() }()
	go func() { defer stop(); jobsDone <- jobs.Run(ctx) }()
	slog.Info("listening", "port", cfg.port)

	<-ctx.Done() // a signal, or one of the two stopped
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = server.Shutdown(shutdownCtx)
	if serveErr := <-serverDone; !errors.Is(serveErr, http.ErrServerClosed) {
		err = serveErr
	}
	return errors.Join(err, <-jobsDone)
}

// loadConfig reports every configuration problem at once.
func loadConfig(getenv func(string) string) (config, error) {
	var errs []error
	required := func(name string) string {
		value := getenv(name)
		if value == "" {
			errs = append(errs, fmt.Errorf("%s is required", name))
		}
		return value
	}

	cfg := config{databaseURL: required("DATABASE_URL"), redisURL: required("REDIS_URL"), port: "8080", concurrency: 10, retentionDays: 30,
		staticDir:  getenv("STATIC_DIR"),
		bcryptCost: 12, retryDelay: time.Second, queue: "default"}
	if public := required("PUBLIC_URL"); public != "" {
		u, err := url.Parse(public)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			errs = append(errs, errors.New("PUBLIC_URL must be an http or https URL"))
		} else {
			cfg.publicURL, cfg.https = public, u.Scheme == "https"
		}
	}
	if encoded := required("ENCRYPTION_KEY"); encoded != "" {
		var err error
		if cfg.encryptionKey, err = base64.StdEncoding.DecodeString(encoded); err != nil || len(cfg.encryptionKey) != 32 {
			errs = append(errs, errors.New("ENCRYPTION_KEY must be 32 random bytes in base64, e.g. from: openssl rand -base64 32"))
		}
	}
	if port := getenv("PORT"); port != "" {
		cfg.port = port
	}
	for name, target := range map[string]*bool{"ALLOW_SIGNUP": &cfg.allowSignup, "TRUST_PROXY": &cfg.trustProxy} {
		if value := getenv(name); value != "" {
			var err error
			if *target, err = strconv.ParseBool(value); err != nil {
				errs = append(errs, fmt.Errorf("%s must be true or false", name))
			}
		}
	}
	if value := getenv("WORKER_CONCURRENCY"); value != "" {
		var err error
		if cfg.concurrency, err = strconv.Atoi(value); err != nil || cfg.concurrency < 1 {
			errs = append(errs, errors.New("WORKER_CONCURRENCY must be a positive number"))
		}
	}
	if value := getenv("EXECUTION_RETENTION_DAYS"); value != "" {
		var err error
		if cfg.retentionDays, err = strconv.Atoi(value); err != nil || cfg.retentionDays < 0 {
			errs = append(errs, errors.New("EXECUTION_RETENTION_DAYS must be a number of days, or 0 to keep everything"))
		}
	}
	for _, value := range strings.FieldsFunc(getenv("ALLOWED_PRIVATE_CIDRS"), func(r rune) bool { return r == ',' }) {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(value))
		if err != nil {
			errs = append(errs, errors.New("ALLOWED_PRIVATE_CIDRS must be a comma-separated list such as 10.0.0.0/8"))
			break
		}
		cfg.allowedPrivate = append(cfg.allowedPrivate, prefix)
	}
	return cfg, errors.Join(errs...)
}

// connect opens PostgreSQL and Redis and applies pending migrations.
func connect(ctx context.Context, cfg config) (*pgxpool.Pool, *redis.Client, error) {
	redisOptions, err := redis.ParseURL(cfg.redisURL)
	if err != nil {
		return nil, nil, fmt.Errorf("REDIS_URL: %w", err)
	}
	db, err := pgxpool.New(ctx, cfg.databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("DATABASE_URL: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		db.Close()
		return nil, nil, fmt.Errorf("migrate: %w", err)
	}
	rdb := redis.NewClient(redisOptions)
	if err := rdb.Ping(ctx).Err(); err != nil {
		db.Close()
		rdb.Close()
		return nil, nil, fmt.Errorf("redis: %w", err)
	}
	return db, rdb, nil
}

func migrate(ctx context.Context, db *pgxpool.Pool) error {
	files, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker() // instances may start together
	if err != nil {
		return err
	}
	conn := stdlib.OpenDBFromPool(db)
	defer conn.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, conn, files, goose.WithSessionLocker(locker))
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}

// build wires the components together.
func build(cfg config, db *pgxpool.Pool, rdb *redis.Client) (http.Handler, *worker.Worker, error) {
	executionRepo := repository.NewExecutions(db)
	credentialRepo, err := repository.NewCredentials(db, cfg.encryptionKey)
	if err != nil {
		return nil, nil, err
	}
	dialer := safenet.NewDialer(cfg.allowedPrivate)
	client := safenet.NewClient(dialer)
	if cfg.transport != nil {
		client.Transport = cfg.transport
	}
	nodeTypes := node.All(client, dialer)
	credentialTypes := node.CredentialTypes(strings.TrimSuffix(cfg.publicURL, "/") + "/api/oauth/callback")
	eng := engine.New(executionRepo, credentialRepo, nodeTypes, credentialTypes, client, cfg.retryDelay)
	queue := worker.NewQueue(rdb, cfg.queue)

	authService, err := service.NewAuth(repository.NewUsers(db), rdb, cfg.allowSignup, cfg.bcryptCost)
	if err != nil {
		return nil, nil, err
	}
	limiter := service.NewLimiter(rdb)

	mux := http.NewServeMux()
	auth := controller.NewAuth(authService, limiter, cfg.https, cfg.trustProxy)
	auth.Routes(mux)
	executions := service.NewExecutions(executionRepo, credentialRepo, queue)
	controller.NewWorkflows(service.NewWorkflows(repository.NewWorkflows(db), executions, credentialRepo, eng, cfg.publicURL), nodeTypes).Routes(mux, auth.RequireUser)
	controller.NewExecutions(executions, limiter).Routes(mux, auth.RequireUser)
	controller.NewCredentials(service.NewCredentials(credentialRepo, credentialTypes, rdb, client), credentialTypes).Routes(mux, auth.RequireUser)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := errors.Join(db.Ping(ctx), rdb.Ping(ctx).Err()); err != nil {
			slog.Error("health check failed", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	if cfg.staticDir != "" {
		mux.Handle("GET /", controller.Static(cfg.staticDir))
	}
	return controller.ProtectCrossOrigin(mux), worker.New(rdb, queue, cfg.concurrency, cfg.retentionDays, eng, executionRepo), nil
}
