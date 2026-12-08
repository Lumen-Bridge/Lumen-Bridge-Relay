package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/agent"
	"github.com/lumen-bridge/lumen-bridge-relay/internal/localpanel"
	"golang.org/x/term"
)

func main() {
	enrollCommand := len(os.Args) > 1 && os.Args[1] == "enroll"
	if enrollCommand {
		os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
	}
	configPath := flag.String("config", "agent.json", "path to the agent configuration")
	logLevel := flag.String("log-level", "info", "log level: debug, info, warn or error")
	printIdentity := flag.Bool("print-identity", false, "print the E2E public key and fingerprint, then exit")
	panelAddr := flag.String("panel", "127.0.0.1:8798", "loopback address of the local panel, or off")
	enroll := flag.Bool("enroll", enrollCommand, "create a device on the relay and write the config")
	relayURL := flag.String("relay", "", "relay URL for -enroll, e.g. https://lm.example.com")
	pairingCode := flag.String("code", "", "one-time pairing code for -enroll")
	username := flag.String("username", "", "account username for -enroll")
	password := flag.String("password", "", "account password for -enroll (prompted when empty)")
	deviceName := flag.String("device-name", "", "device name for -enroll (hostname by default)")
	lmstudioToken := flag.String("lmstudio-token", "", "optional LM Studio API token for account profiles")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: parseLevel(*logLevel),
	}))

	if *enroll {
		code := strings.TrimSpace(*pairingCode)
		pass := *password
		if pass == "" {
			// The Windows installer passes the password through the
			// environment so it does not show up in the process command line.
			pass = os.Getenv("LM_RELAY_PASSWORD")
		}
		if code == "" && pass == "" {
			fmt.Fprint(os.Stderr, "Пароль relay: ")
			value, err := term.ReadPassword(int(os.Stdin.Fd()))
			fmt.Fprintln(os.Stderr)
			if err != nil {
				logger.Error("could not read password", "error", err)
				os.Exit(1)
			}
			pass = string(value)
		}
		ctx := context.Background()
		cfg, err := agent.Enroll(ctx, agent.EnrollOptions{
			RelayURL:      *relayURL,
			PairingCode:   code,
			Username:      strings.TrimSpace(*username),
			Password:      pass,
			DeviceName:    *deviceName,
			ConfigPath:    *configPath,
			LMStudioToken: *lmstudioToken,
		}, logger)
		if err != nil {
			logger.Error("enrollment failed", "error", err)
			os.Exit(1)
		}
		fmt.Printf("Устройство %s привязано. Конфиг: %s\n", cfg.DeviceID, *configPath)
		return
	}

	cfg, err := agent.LoadConfig(*configPath)
	if err != nil {
		logger.Error("configuration error", "error", err)
		os.Exit(1)
	}
	if strings.TrimSpace(cfg.InstanceID) == "" {
		cfg.InstanceID = agent.NewInstanceID()
		if err := agent.SaveConfig(*configPath, cfg); err != nil {
			logger.Warn("could not save instance id", "error", err)
		}
	}
	runner, err := agent.New(cfg, logger)
	if err != nil {
		logger.Error("agent error", "error", err)
		os.Exit(1)
	}
	if *printIdentity {
		fmt.Printf("public_key: %s\n", runner.PublicKey())
		fmt.Printf("fingerprint: %s\n", runner.Fingerprint())
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if addr := strings.TrimSpace(*panelAddr); addr != "" && !strings.EqualFold(addr, "off") {
		panel, err := localpanel.New(runner, *configPath, logger)
		if err != nil {
			logger.Error("panel error", "error", err)
			os.Exit(1)
		}
		go func() {
			if err := panel.Run(ctx, addr); err != nil {
				logger.Error("panel stopped", "error", err)
			}
		}()
	}

	if err := runner.Run(ctx); err != nil {
		logger.Error("agent stopped", "error", err)
		os.Exit(1)
	}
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
