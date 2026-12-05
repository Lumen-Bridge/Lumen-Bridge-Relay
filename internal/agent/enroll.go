package agent

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/creator-mine/lm-chat/tools/lm-relay/internal/e2e"
)

// EnrollOptions configures one-time device enrollment.
type EnrollOptions struct {
	RelayURL      string
	PairingCode   string
	Username      string
	Password      string
	DeviceName    string
	ConfigPath    string
	CAFile        string
	LMStudioToken string
}

type enrollResponse struct {
	OK          bool   `json:"ok"`
	DeviceID    string `json:"device_id"`
	AgentSecret string `json:"agent_secret"`
	RelayURL    string `json:"relay_url"`
	Error       string `json:"error"`
}

// Enroll authenticates an account on the relay, creates a device and writes the
// agent configuration. The password is used once and is never stored.
func Enroll(ctx context.Context, opts EnrollOptions, logger *slog.Logger) (Config, error) {
	if logger == nil {
		logger = slog.Default()
	}
	wsURL, apiURL, err := relayEndpoints(opts.RelayURL)
	if err != nil {
		return Config{}, err
	}
	if strings.TrimSpace(opts.PairingCode) == "" {
		if strings.TrimSpace(opts.Username) == "" {
			return Config{}, errors.New("agent: username is required")
		}
		if opts.Password == "" {
			return Config{}, errors.New("agent: password is required")
		}
	}
	hostname, err := os.Hostname()
	if err != nil || strings.TrimSpace(hostname) == "" {
		hostname = "LM Studio"
	}
	deviceName := strings.TrimSpace(opts.DeviceName)
	if deviceName == "" {
		deviceName = hostname
	}

	identityPath, err := e2e.DefaultIdentityPath()
	if err != nil {
		return Config{}, err
	}
	identity, err := e2e.LoadOrCreateIdentity(identityPath)
	if err != nil {
		return Config{}, err
	}

	cfg := Config{
		RelayURL:      wsURL,
		Services:      cloneServices(defaultServices),
		CAFile:        opts.CAFile,
		IdentityFile:  identityPath,
		InstanceID:    NewInstanceID(),
		LMStudioToken: strings.TrimSpace(opts.LMStudioToken),
	}
	if opts.ConfigPath != "" {
		if existing, err := LoadConfig(opts.ConfigPath); err == nil {
			if strings.TrimSpace(existing.InstanceID) != "" {
				cfg.InstanceID = existing.InstanceID
			}
			if len(existing.Services) > 0 {
				cfg.Services = cloneServices(existing.Services)
			}
			if strings.TrimSpace(cfg.LMStudioToken) == "" {
				cfg.LMStudioToken = existing.LMStudioToken
			}
			if strings.TrimSpace(existing.DeviceID) != "" {
				cfg.DeviceID = strings.TrimSpace(existing.DeviceID)
			}
			if strings.TrimSpace(existing.SharingFile) != "" {
				cfg.SharingFile = existing.SharingFile
			}
		}
	}
	local := LocalEndpoints(cfg, wsURL)
	request := map[string]any{
		"pairing_code":   strings.TrimSpace(opts.PairingCode),
		"username":       opts.Username,
		"password":       opts.Password,
		"device_id":      cfg.DeviceID,
		"device_name":    deviceName,
		"instance_id":    cfg.InstanceID,
		"agent_version":  Version,
		"local":          local,
		"e2e_public_key": identity.PublicKey(),
	}
	body, err := json.Marshal(request)
	if err != nil {
		return Config{}, err
	}

	tlsConfig, err := enrollmentTLS(opts.CAFile)
	if err != nil {
		return Config{}, err
	}
	client := &http.Client{
		Transport: newTransport(tlsConfig),
		Timeout:   25 * time.Second,
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, apiURL, bytes.NewReader(body))
	if err != nil {
		return Config{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "lm-relay-agent/"+Version)
	response, err := client.Do(req)
	if err != nil {
		return Config{}, fmt.Errorf("agent: enroll: %w", err)
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	var result enrollResponse
	_ = json.Unmarshal(data, &result)
	if response.StatusCode != http.StatusOK || result.Error != "" || !result.OK {
		message := result.Error
		if message == "" {
			message = strings.TrimSpace(string(data))
		}
		if message == "" {
			message = response.Status
		}
		return Config{}, fmt.Errorf("agent: enroll: %s", message)
	}
	if result.DeviceID == "" || result.AgentSecret == "" {
		return Config{}, errors.New("agent: relay returned an incomplete enrollment")
	}
	cfg.DeviceID = result.DeviceID
	cfg.AgentSecret = result.AgentSecret
	if result.RelayURL != "" {
		cfg.RelayURL = result.RelayURL
	}
	if opts.ConfigPath != "" {
		if err := SaveConfig(opts.ConfigPath, cfg); err != nil {
			return Config{}, err
		}
	}
	logger.Info("agent enrolled", "device", cfg.DeviceID, "config", opts.ConfigPath)
	return cfg, nil
}

func relayEndpoints(raw string) (string, string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", "", errors.New("agent: relay URL is required")
	}
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" {
		return "", "", errors.New("agent: invalid relay URL")
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "https", "wss":
		scheme = "https"
	case "http", "ws":
		scheme = "http"
	default:
		return "", "", errors.New("agent: relay URL must be http(s) or ws(s)")
	}
	host := parsed.Host
	wsScheme := "wss"
	if scheme == "http" {
		wsScheme = "ws"
	}
	return wsScheme + "://" + host + "/_tunnel", scheme + "://" + host + "/api/agent/enroll", nil
}

func enrollmentTLS(caFile string) (*tls.Config, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("agent: CA file contains no certificates")
	}
	return &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, nil
}

func cloneServices(source map[string]string) map[string]string {
	out := make(map[string]string, len(source))
	for name, address := range source {
		out[name] = address
	}
	return out
}
