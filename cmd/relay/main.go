package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/creator-mine/lm-chat/tools/lm-relay/internal/relay"
	"github.com/creator-mine/lm-chat/tools/lm-relay/internal/store"
)

func main() {
	configPath := flag.String("config", "relay.json", "path to the relay configuration")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn or error")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: parseLevel(*logLevel),
	}))

	cfg, err := relay.LoadConfig(*configPath)
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}

	db, err := store.Open(cfg.DBPath)
	if err != nil {
		logger.Error("database error", "path", cfg.DBPath, "error", err)
		os.Exit(1)
	}
	defer db.Close()

	admin, generated, err := ensureAdmin(db, cfg)
	if err != nil {
		logger.Error("admin bootstrap failed", "error", err)
		os.Exit(1)
	}
	if generated != "" {
		fmt.Fprintf(os.Stderr, "\nLM Relay: создан администратор %q\nПароль (показывается один раз): %s\n\n", admin.Username, generated)
	}

	legacy := make(map[string]store.LegacyDevice, len(cfg.Devices))
	for id, device := range cfg.Devices {
		legacy[id] = store.LegacyDevice{
			ID:          id,
			AgentSecret: device.AgentSecret,
			AccessToken: device.AccessToken,
			Services:    device.Services,
		}
	}
	if err := db.ImportLegacy(admin.ID, legacy); err != nil {
		logger.Error("legacy device import failed", "error", err)
		os.Exit(1)
	}

	server, err := relay.NewWithStore(cfg, db, logger)
	if err != nil {
		logger.Error("relay startup failed", "error", err)
		os.Exit(1)
	}
	if url := server.PanelURL(); url != "" {
		fmt.Fprintf(os.Stderr, "LM Relay panel: %s\n", url)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go runTokenPruner(ctx, db, logger)

	if err := server.Run(ctx); err != nil {
		logger.Error("relay stopped", "error", err)
		os.Exit(1)
	}
}

const (
	tokenAccessRetention  = 7 * 24 * time.Hour
	tokenRefreshRetention = 30 * 24 * time.Hour
	tokenPruneInterval    = 24 * time.Hour
)

func runTokenPruner(ctx context.Context, db *store.Store, logger *slog.Logger) {
	pruneTokens(db, logger)
	ticker := time.NewTicker(tokenPruneInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pruneTokens(db, logger)
		}
	}
}

func pruneTokens(db *store.Store, logger *slog.Logger) {
	removed, err := db.PruneTokens(tokenAccessRetention, tokenRefreshRetention)
	if err != nil {
		logger.Warn("token prune failed", "error", err)
		return
	}
	if removed > 0 {
		logger.Info("pruned old tokens", "count", removed)
	}
}

func ensureAdmin(db *store.Store, cfg relay.Config) (*store.User, string, error) {
	admin, err := db.UserByUsername(cfg.AdminUser)
	if err == nil {
		if !admin.IsAdmin() {
			if err := db.SetUserRole(admin.ID, store.RoleAdmin); err != nil {
				return nil, "", err
			}
			admin.Role = store.RoleAdmin
		}
		return admin, "", nil
	}
	hasUsers, err := db.HasUsers()
	if err != nil {
		return nil, "", err
	}
	if hasUsers {
		users, err := db.ListUsers()
		if err != nil {
			return nil, "", err
		}
		for _, user := range users {
			if user.IsAdmin() {
				return &user, "", nil
			}
		}
	}
	created, password, err := db.CreateUser(cfg.AdminUser, cfg.AdminPassword, store.RoleAdmin)
	if err != nil {
		return nil, "", err
	}
	if cfg.AdminPassword != "" {
		password = ""
	}
	return created, password, nil
}

func parseLevel(value string) slog.Level {
	switch value {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
