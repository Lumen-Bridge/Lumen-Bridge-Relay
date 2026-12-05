package agent

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Config is the agent configuration file.
type Config struct {
	// RelayURL is the public WebSocket endpoint, e.g.
	// wss://lm.example.com/_tunnel.
	RelayURL string `json:"relay_url"`
	// DeviceID selects the device entry on the relay.
	DeviceID string `json:"device_id"`
	// AgentSecret is the relay-side secret for this device.
	AgentSecret string `json:"agent_secret"`
	// InstanceID identifies this installation during enrollment so a repeated
	// enroll rotates the same device instead of creating a duplicate.
	InstanceID string `json:"instance_id,omitempty"`
	// Services maps a service name to a local base URL.
	Services map[string]string `json:"services"`
	// CAFile optionally pins a private CA for a self-signed relay.
	CAFile string `json:"ca_file,omitempty"`
	// PluginTokenFile holds the lm-computer token. The agent adds it to plugin
	// and bridge requests when the app did not supply one (account mode).
	PluginTokenFile string `json:"plugin_token_file,omitempty"`
	// LMStudioToken is optional. When LM Studio requires an API token, the
	// agent adds it to LM Studio requests made by account-mode profiles.
	LMStudioToken string `json:"lmstudio_token,omitempty"`
	// AllowShutdown lets remote clients call POST /api/shutdown. It is off by
	// default because the plugin would then stay down until someone touches
	// the machine.
	AllowShutdown bool `json:"allow_shutdown"`
	// IdentityFile is the agent's X25519 key. It is created on first start.
	IdentityFile string `json:"identity_file,omitempty"`
	// SharingFile is written by the LM Computer plugin and lists client
	// usernames allowed to use this server.
	SharingFile string `json:"sharing_file,omitempty"`
}

var defaultServices = map[string]string{
	"lmstudio": "http://127.0.0.1:1234",
	"bridge":   "http://127.0.0.1:1235",
	"plugin":   "http://127.0.0.1:1236",
}

// SaveConfig writes a configuration with owner-only permissions.
func SaveConfig(path string, cfg Config) error {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// InstanceID returns a stable random id for this installation.
func NewInstanceID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("instance-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

// LocalEndpoints replaces loopback hosts with LAN addresses so the app can try
// the local route before falling back to the relay.
func LocalEndpoints(cfg Config, relayURL string) map[string]string {
	host := primaryLANAddress(relayURL)
	out := make(map[string]string, len(cfg.Services))
	for name, raw := range cfg.Services {
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		switch parsed.Hostname() {
		case "127.0.0.1", "localhost", "::1", "0.0.0.0":
			if host != "" {
				parsed.Host = net.JoinHostPort(host, defaultPort(parsed))
			}
		}
		out[name] = parsed.String()
	}
	return out
}

func defaultPort(parsed *url.URL) string {
	if parsed.Port() != "" {
		return parsed.Port()
	}
	if parsed.Scheme == "https" {
		return "443"
	}
	return "80"
}

func primaryLANAddress(relayURL string) string {
	parsed, err := url.Parse(relayURL)
	if err == nil && parsed.Hostname() != "" {
		port := parsed.Port()
		if port == "" {
			if parsed.Scheme == "wss" || parsed.Scheme == "https" {
				port = "443"
			} else {
				port = "80"
			}
		}
		if conn, err := net.DialTimeout("udp", net.JoinHostPort(parsed.Hostname(), port), 2*time.Second); err == nil {
			host, _, _ := net.SplitHostPort(conn.LocalAddr().String())
			_ = conn.Close()
			if host != "" && host != "127.0.0.1" && host != "::1" {
				return host
			}
		}
	}
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP.IsLoopback() {
				continue
			}
			if ipNet.IP.To4() != nil && ipNet.IP.IsPrivate() {
				return ipNet.IP.String()
			}
		}
	}
	return ""
}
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
	if c.PluginTokenFile == "" {
		if home, err := os.UserHomeDir(); err == nil {
			c.PluginTokenFile = filepath.Join(home, ".config", "lm-computer", "token.txt")
		}
	}
	if c.SharingFile == "" {
		if home, err := os.UserHomeDir(); err == nil {
			c.SharingFile = filepath.Join(home, ".config", "lm-computer", "config.json")
		}
	}
	if c.Services == nil {
		c.Services = make(map[string]string, len(defaultServices))
	}
	for name, address := range defaultServices {
		if _, ok := c.Services[name]; !ok {
			c.Services[name] = address
		}
	}
}

func (c Config) validate() error {
	u, err := url.Parse(c.RelayURL)
	if err != nil {
		return fmt.Errorf("agent: relay_url: %w", err)
	}
	if u.Scheme != "ws" && u.Scheme != "wss" {
		return fmt.Errorf("agent: relay_url must use ws:// or wss://")
	}
	if u.Host == "" {
		return fmt.Errorf("agent: relay_url has no host")
	}
	if strings.TrimSpace(c.DeviceID) == "" {
		return fmt.Errorf("agent: device_id is empty")
	}
	if len(c.AgentSecret) < 16 {
		return fmt.Errorf("agent: agent_secret must be at least 16 bytes")
	}
	if len(c.Services) == 0 {
		return fmt.Errorf("agent: no services configured")
	}
	for name, address := range c.Services {
		if !slices.Contains([]string{"lmstudio", "bridge", "plugin"}, name) {
			return fmt.Errorf("agent: unknown service %q", name)
		}
		target, err := url.Parse(address)
		if err != nil {
			return fmt.Errorf("agent: service %q: %w", name, err)
		}
		if target.Scheme != "http" && target.Scheme != "https" {
			return fmt.Errorf("agent: service %q must use http:// or https://", name)
		}
		if target.Host == "" {
			return fmt.Errorf("agent: service %q has no host", name)
		}
	}
	return nil
}
