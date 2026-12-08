package localpanel

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/agent"
)

const (
	updateRepo    = "Lumen-Bridge/Lumen-Bridge-Relay"
	updateTimeout = 10 * time.Minute
)

// updateState is both the API payload and the in-memory progress of one
// self-update run.
type updateState struct {
	Current     string    `json:"current"`
	Latest      string    `json:"latest,omitempty"`
	Available   bool      `json:"available"`
	Phase       string    `json:"phase,omitempty"`
	Percent     int       `json:"percent"`
	Message     string    `json:"message,omitempty"`
	Error       string    `json:"error,omitempty"`
	CheckedAt   time.Time `json:"checked_at,omitempty"`
	LastVersion string    `json:"last_version,omitempty"`
	LastAt      time.Time `json:"last_at,omitempty"`
	LastError   string    `json:"last_error,omitempty"`
}

type releaseAsset struct {
	Version  string
	Name     string
	URL      string
	SumsURL  string
	SumsName string
}

type releaseFile struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

type markerFile struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
	Error   string    `json:"error,omitempty"`
}

func (s *Server) updateStatus() updateState {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	state := s.update
	state.Current = agent.Version
	return state
}

func (s *Server) mutateUpdate(fn func(*updateState)) {
	s.updateMu.Lock()
	fn(&s.update)
	s.updateMu.Unlock()
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, http.StatusOK, s.updateStatus())
}

func (s *Server) handleUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("X-Panel-Token") != s.token {
		writeError(w, http.StatusForbidden, "invalid panel token")
		return
	}
	if s.updateBusy() {
		writeError(w, http.StatusConflict, "обновление уже идёт")
		return
	}
	asset, err := s.checkRelease(r.Context())
	if err != nil {
		s.mutateUpdate(func(state *updateState) {
			state.Error = err.Error()
			state.Phase = ""
			state.Percent = 0
		})
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, s.updateStatus())
	_ = asset
}

func (s *Server) handleAgentUpdate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("X-Panel-Token") != s.token {
		writeError(w, http.StatusForbidden, "invalid panel token")
		return
	}
	if s.updateBusy() {
		writeError(w, http.StatusConflict, "обновление уже идёт")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	asset, err := s.checkRelease(ctx)
	cancel()
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}
	if !s.updateAvailable() {
		writeError(w, http.StatusConflict, "установлена последняя версия "+agent.Version)
		return
	}
	s.mutateUpdate(func(state *updateState) {
		state.Error = ""
		state.Phase = "starting"
		state.Percent = 0
	})
	go s.applyUpdate(asset)
	writeJSON(w, http.StatusAccepted, s.updateStatus())
}

func (s *Server) updateBusy() bool {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	switch s.update.Phase {
	case "starting", "downloading", "verifying", "installing", "restarting":
		return true
	}
	return false
}

func (s *Server) updateAvailable() bool {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	return s.update.Available
}

func (s *Server) checkRelease(ctx context.Context) (*releaseAsset, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.updateAPI, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "lm-relay-agent/"+agent.Version)
	request.Header.Set("Accept", "application/vnd.github+json")
	response, err := s.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("GitHub API: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub API ответил %d", response.StatusCode)
	}
	var release struct {
		TagName string        `json:"tag_name"`
		Assets  []releaseFile `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&release); err != nil {
		return nil, fmt.Errorf("release JSON: %w", err)
	}
	asset, err := pickAgentAsset(release.Assets, runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	for _, item := range release.Assets {
		if item.Name == "SHA256SUMS" {
			asset.SumsURL = item.URL
			asset.SumsName = item.Name
			break
		}
	}
	if asset.SumsURL == "" {
		return nil, errors.New("в релизе нет SHA256SUMS")
	}
	available := compareVersions(asset.Version, agent.Version) > 0
	s.updateMu.Lock()
	s.release = *asset
	s.update.Latest = asset.Version
	s.update.Available = available
	s.update.CheckedAt = time.Now()
	s.update.Error = ""
	s.update.Phase = ""
	s.update.Percent = 0
	s.updateMu.Unlock()
	return asset, nil
}

func pickAgentAsset(assets []releaseFile, goos, goarch string) (*releaseAsset, error) {
	for _, item := range assets {
		version, ok := assetVersion(item.Name, goos, goarch)
		if !ok {
			continue
		}
		return &releaseAsset{Version: version, Name: item.Name, URL: item.URL}, nil
	}
	return nil, fmt.Errorf("в релизе нет агента для %s/%s", goos, goarch)
}

func (s *Server) applyUpdate(asset *releaseAsset) {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()
	fail := func(err error) {
		s.mutateUpdate(func(state *updateState) {
			state.Phase = "error"
			state.Error = err.Error()
			state.Message = ""
		})
		s.writeMarker(markerFile{At: time.Now(), Error: err.Error()})
	}

	dir := s.updateDir()
	if dir == "" {
		fail(errors.New("не удалось определить каталог обновления"))
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		fail(err)
		return
	}
	temp := filepath.Join(dir, asset.Name)
	if err := s.download(ctx, asset.URL, temp); err != nil {
		fail(err)
		return
	}

	s.mutateUpdate(func(state *updateState) {
		state.Phase = "verifying"
		state.Percent = -1
		state.Message = "Проверяю контрольную сумму"
	})
	sums, err := s.fetchSums(ctx, asset.SumsURL)
	if err != nil {
		fail(err)
		return
	}
	expected := sums[asset.Name]
	if expected == "" {
		fail(errors.New("в SHA256SUMS нет записи для " + asset.Name))
		return
	}
	actual, err := fileSHA256(temp)
	if err != nil {
		fail(err)
		return
	}
	if !strings.EqualFold(expected, actual) {
		fail(errors.New("контрольная сумма не совпала"))
		return
	}

	currentHash, _ := fileSHA256(s.execPath)
	if currentHash == actual {
		_ = os.Remove(temp)
		s.mutateUpdate(func(state *updateState) {
			state.Phase = "done"
			state.Percent = 100
			state.Message = "Уже установлена последняя версия"
			state.Available = false
		})
		s.writeMarker(markerFile{Version: asset.Version, At: time.Now()})
		return
	}

	s.mutateUpdate(func(state *updateState) {
		state.Phase = "installing"
		state.Percent = -1
		state.Message = "Устанавливаю " + asset.Version
	})
	if s.execPath == "" {
		fail(errors.New("не удалось определить путь к агенту"))
		return
	}
	backup := s.execPath + ".bak-" + agent.Version
	if err := copyFile(s.execPath, backup, 0o755); err != nil {
		fail(fmt.Errorf("бэкап агента: %w", err))
		return
	}
	if err := s.installFn(temp, s.execPath); err != nil {
		fail(fmt.Errorf("замена бинарника: %w", err))
		return
	}
	s.writeMarker(markerFile{Version: asset.Version, At: time.Now()})
	s.mutateUpdate(func(state *updateState) {
		state.Phase = "restarting"
		state.Percent = 100
		state.Message = "Перезапускаю агент"
		state.Available = false
	})
	s.restartFn(temp, s.execPath)
}

func (s *Server) updateDir() string {
	if s.stateDir == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "update")
}

func (s *Server) markerPath() string {
	if s.stateDir == "" {
		return ""
	}
	return filepath.Join(s.stateDir, "update-state.json")
}

func (s *Server) loadMarker() {
	path := s.markerPath()
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var marker markerFile
	if err := json.Unmarshal(data, &marker); err != nil {
		return
	}
	s.mutateUpdate(func(state *updateState) {
		state.LastVersion = marker.Version
		state.LastAt = marker.At
		state.LastError = marker.Error
	})
}

func (s *Server) writeMarker(marker markerFile) {
	path := s.markerPath()
	if path == "" {
		return
	}
	data, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return
	}
	_ = os.WriteFile(path, append(data, '\n'), 0o600)
	s.mutateUpdate(func(state *updateState) {
		state.LastVersion = marker.Version
		state.LastAt = marker.At
		state.LastError = marker.Error
	})
}

func (s *Server) download(ctx context.Context, url, dest string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "lm-relay-agent/"+agent.Version)
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("скачивание: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("скачивание: сервер ответил %d", response.StatusCode)
	}
	file, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := file.Chmod(0o755); err != nil {
		return err
	}
	s.mutateUpdate(func(state *updateState) {
		state.Phase = "downloading"
		state.Percent = 0
		state.Message = "Скачиваю " + filepath.Base(dest)
	})
	total := response.ContentLength
	buf := make([]byte, 64<<10)
	var done int64
	last := -1
	for {
		n, readErr := response.Body.Read(buf)
		if n > 0 {
			if _, err := file.Write(buf[:n]); err != nil {
				return err
			}
			done += int64(n)
			if total > 0 {
				percent := int(done * 100 / total)
				if percent != last {
					last = percent
					s.mutateUpdate(func(state *updateState) { state.Percent = percent })
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if total > 0 && done != total {
		return fmt.Errorf("скачано %d из %d байт", done, total)
	}
	return nil
}

func (s *Server) fetchSums(ctx context.Context, url string) (map[string]string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "lm-relay-agent/"+agent.Version)
	response, err := s.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SHA256SUMS: сервер ответил %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	sums := make(map[string]string)
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		sums[name] = fields[0]
	}
	return sums, nil
}

func fileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func copyFile(source, destination string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Chmod(destination, mode)
}

var agentAssetPattern = regexp.MustCompile(`^lm-relay-agent-([0-9][^/]*)-(linux|windows|darwin)-([a-z0-9]+)(\.exe)?$`)

func assetVersion(name, goos, goarch string) (string, bool) {
	match := agentAssetPattern.FindStringSubmatch(name)
	if match == nil {
		return "", false
	}
	if match[2] != goos || match[3] != goarch {
		return "", false
	}
	return match[1], true
}

func compareVersions(a, b string) int {
	split := func(value string) []int {
		parts := strings.Split(strings.TrimPrefix(value, "v"), ".")
		out := make([]int, 0, len(parts))
		for _, part := range parts {
			number, err := strconv.Atoi(part)
			if err != nil {
				break
			}
			out = append(out, number)
		}
		return out
	}
	left, right := split(a), split(b)
	for i := 0; i < len(left) || i < len(right); i++ {
		var x, y int
		if i < len(left) {
			x = left[i]
		}
		if i < len(right) {
			y = right[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
