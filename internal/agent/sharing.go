package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

type sharingFile struct {
	Clients      []string `json:"clients"`
	RelaySharing []string `json:"relaySharing"`
}

// syncShares watches the LM Computer plugin's sharing file and mirrors it to
// the relay. Only the server owner can change this local file.
func (a *Agent) syncShares(ctx context.Context) {
	var last string
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		cfg := a.config()
		path := strings.TrimSpace(cfg.SharingFile)
		if path != "" {
			endpoint, err := sharesEndpoint(cfg.RelayURL)
			if err != nil {
				a.log.Warn("sharing disabled", "error", err)
			} else if body, err := readSharingFile(path); err != nil {
				if !errors.Is(err, os.ErrNotExist) {
					a.log.Warn("could not read sharing file", "file", path, "error", err)
				}
			} else if body != last {
				if err := a.pushShares(ctx, endpoint, body); err != nil {
					a.log.Warn("could not sync device shares", "error", err)
				} else {
					last = body
					a.log.Info("device shares synced", "file", path)
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func readSharingFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var file sharingFile
	if err := json.Unmarshal(data, &file); err != nil {
		return "", fmt.Errorf("parse sharing file: %w", err)
	}
	clean := make([]string, 0, len(file.Clients))
	seen := make(map[string]bool, len(file.Clients))
	list := file.Clients
	if file.RelaySharing != nil {
		list = file.RelaySharing
	}
	for _, name := range list {
		name = strings.TrimSpace(name)
		if name == "" || seen[strings.ToLower(name)] {
			continue
		}
		seen[strings.ToLower(name)] = true
		clean = append(clean, name)
	}
	body, err := json.Marshal(map[string]any{"clients": clean})
	if err != nil {
		return "", err
	}
	return string(body), nil
}

func (a *Agent) pushShares(ctx context.Context, endpoint, body string) error {
	cfg := a.config()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader([]byte(body)))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Device", cfg.DeviceID)
	request.Header.Set("Authorization", "Bearer "+cfg.AgentSecret)
	request.Header.Set("User-Agent", "lm-relay-agent/"+Version)
	response, err := a.client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return fmt.Errorf("relay returned %s: %s", response.Status, strings.TrimSpace(string(data)))
	}
	_, _ = io.Copy(io.Discard, response.Body)
	return nil
}

func sharesEndpoint(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", err
	}
	switch parsed.Scheme {
	case "wss":
		parsed.Scheme = "https"
	case "ws":
		parsed.Scheme = "http"
	default:
		return "", fmt.Errorf("unsupported relay scheme %q", parsed.Scheme)
	}
	parsed.Path = "/api/agent/shares"
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}
