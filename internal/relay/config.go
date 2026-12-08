// Package relay implements the public side of the tunnel: it authenticates
// clients, routes requests to a device and multiplexes them into the agent's
// WebSocket connection.
package relay

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/protocol"
)

// Service names used by the agent and by the route table.
const (
	ServiceLMStudio = protocol.ServiceLMStudio
	ServiceBridge   = protocol.ServiceBridge
	ServicePlugin   = protocol.ServicePlugin
)

var knownServices = []string{
	ServiceLMStudio,
	ServiceBridge,
	ServicePlugin,
	protocol.ServiceE2E,
}

// Device is one LM Studio machine allowed to attach to this relay.
type Device struct {
	// AgentSecret authenticates the outbound WebSocket from the agent.
	AgentSecret string `json:"agent_secret"`
	// AccessToken authenticates the app's HTTP requests to this device.
	AccessToken string `json:"access_token"`
	// Services limits which local services the device exposes. Empty means
	// all three.
	Services []string `json:"services,omitempty"`
}

func (d Device) allows(service string) bool {
	if service == protocol.ServiceE2E {
		return true
	}
	if len(d.Services) == 0 {
		return true
	}
	return slices.Contains(d.Services, service)
}

// Config is the relay configuration file.
type Config struct {
	Listen          string            `json:"listen"`
	MaxBodyBytes    int64             `json:"max_body_bytes"`
	ResponseTimeout string            `json:"response_timeout"`
	MaxStreams      int               `json:"max_streams"`
	RatePerSecond   float64           `json:"rate_per_second"`
	RateBurst       float64           `json:"rate_burst"`
	Devices         map[string]Device `json:"devices,omitempty"`

	// SQLite database with accounts, devices, tokens and panel sessions.
	DBPath string `json:"db_path"`

	// End-to-end encrypted chat sync.
	SyncMaxBlobBytes int64 `json:"sync_max_blob_bytes"`
	SyncMaxBytes     int64 `json:"sync_max_bytes"`

	// Admin panel. It listens separately from the public relay front and is
	// served under a random secret path.
	PanelEnabled      *bool  `json:"panel_enabled,omitempty"`
	PanelListen       string `json:"panel_listen"`
	PanelPath         string `json:"panel_path"`
	PublicURL         string `json:"public_url"`
	PanelSessionHours int    `json:"panel_session_hours"`
	CookieSecure      *bool  `json:"cookie_secure,omitempty"`

	// First-run admin account. If AdminPassword is empty, a random password is
	// generated and printed once.
	AdminUser     string `json:"admin_user"`
	AdminPassword string `json:"admin_password"`

	// Auto-enrollment limits.
	AllowEnrollment   *bool `json:"allow_enrollment,omitempty"`
	MaxDevicesPerUser int   `json:"max_devices_per_user"`

	// Self-update. The panel writes a request file; a root path unit runs
	// deploy/lm-relay-update.sh. Empty UpdateRequestFile hides the button.
	UpdateEnabled     *bool  `json:"update_enabled,omitempty"`
	UpdateRequestFile string `json:"update_request_file"`
	UpdateStatusFile  string `json:"update_status_file"`
	UpdateRepo        string `json:"update_repo"`
}

// LoadConfig reads, defaults and validates a relay configuration.
func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c *Config) applyDefaults() {
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8787"
	}
	if c.MaxBodyBytes <= 0 {
		c.MaxBodyBytes = 16 << 20
	}
	if c.ResponseTimeout == "" {
		c.ResponseTimeout = "5m"
	}
	if c.MaxStreams <= 0 {
		c.MaxStreams = 64
	}
	if c.RatePerSecond <= 0 {
		c.RatePerSecond = 20
	}
	if c.RateBurst <= 0 {
		c.RateBurst = 40
	}
	if c.DBPath == "" {
		c.DBPath = "relay.db"
	}
	if c.SyncMaxBlobBytes <= 0 {
		c.SyncMaxBlobBytes = 16 << 20
	}
	if c.SyncMaxBytes <= 0 {
		c.SyncMaxBytes = 1 << 30
	}
	if c.PanelListen == "" {
		c.PanelListen = "127.0.0.1:8788"
	}
	if c.PanelEnabled == nil {
		enabled := true
		c.PanelEnabled = &enabled
	}
	if c.AllowEnrollment == nil {
		enabled := true
		c.AllowEnrollment = &enabled
	}
	if c.AdminUser == "" {
		c.AdminUser = "admin"
	}
	if c.MaxDevicesPerUser <= 0 {
		c.MaxDevicesPerUser = 5
	}
	if c.PanelSessionHours <= 0 {
		c.PanelSessionHours = 24
	}
	if c.CookieSecure == nil {
		secure := strings.HasPrefix(strings.ToLower(c.PublicURL), "https://")
		c.CookieSecure = &secure
	}
	if c.PanelPath != "" {
		c.PanelPath = "/" + strings.Trim(c.PanelPath, "/")
	}
	if strings.TrimSpace(c.UpdateRepo) == "" {
		c.UpdateRepo = "Lumen-Bridge/Lumen-Bridge-Relay"
	}
}

// PanelEnabledValue is the effective panel switch.
func (c Config) PanelEnabledValue() bool {
	return c.PanelEnabled == nil || *c.PanelEnabled
}

// EnrollmentEnabled is the effective enrollment switch.
func (c Config) EnrollmentEnabled() bool {
	return c.AllowEnrollment == nil || *c.AllowEnrollment
}

// UpdateEnabledValue reports whether the panel may trigger a self-update.
func (c Config) UpdateEnabledValue() bool {
	enabled := c.UpdateEnabled == nil || *c.UpdateEnabled
	return enabled && strings.TrimSpace(c.UpdateRequestFile) != ""
}

// CookieSecureValue is the effective cookie flag.
func (c Config) CookieSecureValue() bool {
	return c.CookieSecure != nil && *c.CookieSecure
}

func (c Config) validate() error {
	if _, err := c.ResponseDuration(); err != nil {
		return err
	}
	if c.PanelPath != "" {
		if c.PanelPath == "/" || strings.Contains(c.PanelPath, "//") {
			return fmt.Errorf("relay: panel_path must be a non-root path")
		}
	}
	for id, dev := range c.Devices {
		if id == "" {
			return fmt.Errorf("relay: empty device id")
		}
		if len(dev.AgentSecret) < 16 {
			return fmt.Errorf("relay: device %q agent_secret must be at least 16 bytes", id)
		}
		if len(dev.AccessToken) < 16 {
			return fmt.Errorf("relay: device %q access_token must be at least 16 bytes", id)
		}
		for _, service := range dev.Services {
			if !slices.Contains(knownServices, service) {
				return fmt.Errorf("relay: device %q has unknown service %q", id, service)
			}
		}
	}
	return nil
}

// ResponseDuration is the parsed response timeout.
func (c Config) ResponseDuration() (time.Duration, error) {
	d, err := time.ParseDuration(c.ResponseTimeout)
	if err != nil {
		return 0, fmt.Errorf("relay: response_timeout: %w", err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("relay: response_timeout must be positive")
	}
	return d, nil
}
