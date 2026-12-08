// Package panel serves the relay administration UI. It is deliberately small:
// server-rendered HTML, a tiny embedded script and embedded templates.
package panel

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lumen-bridge/lumen-bridge-relay/internal/store"
)

const pageSize = 25

const assetJS = `(function () {
  const root = document.documentElement;
  const base = root.dataset.base || '';

  document.addEventListener('submit', function (event) {
    const form = event.target.closest('form[data-confirm]');
    if (form && !window.confirm(form.dataset.confirm)) event.preventDefault();
  });

  const navToggle = document.querySelector('[data-nav-toggle]');
  if (navToggle) {
    navToggle.addEventListener('click', function () {
      document.body.classList.toggle('nav-open');
    });
    document.querySelectorAll('[data-nav-close], .nav-item').forEach(function (node) {
      node.addEventListener('click', function () {
        document.body.classList.remove('nav-open');
      });
    });
    document.addEventListener('keydown', function (event) {
      if (event.key === 'Escape') document.body.classList.remove('nav-open');
    });
  }

  document.addEventListener('click', async function (event) {
    const button = event.target.closest('[data-copy]');
    if (!button) return;
    event.preventDefault();
    let text = button.dataset.copy;
    if (text === '@self') text = (button.textContent || '').trim();
    try {
      await navigator.clipboard.writeText(text);
    } catch (err) {
      const area = document.createElement('textarea');
      area.value = text;
      area.style.position = 'fixed';
      area.style.opacity = '0';
      document.body.appendChild(area);
      area.select();
      document.execCommand('copy');
      area.remove();
    }
    const label = button.dataset.copied || 'Скопировано';
    if (!button.dataset.original) button.dataset.original = button.textContent;
    const previous = button.dataset.original;
    button.textContent = label;
    button.classList.add('copied');
    setTimeout(function () {
      button.textContent = previous;
      button.classList.remove('copied');
    }, 1500);
  });

  const statusNodes = document.querySelectorAll('[data-status-device]');
  if (statusNodes.length && base) {
    setInterval(async function () {
      try {
        const response = await fetch(base + '/status.json', {
          headers: { Accept: 'application/json' },
          credentials: 'same-origin'
        });
        if (!response.ok) return;
        const data = await response.json();
        statusNodes.forEach(function (node) {
          const device = data.devices[node.dataset.statusDevice];
          if (!device) return;
          node.classList.remove('ok', 'off', 'err');
          if (device.online) {
            node.classList.add('ok');
            node.textContent = 'онлайн · ' + device.streams;
          } else {
            node.classList.add('off');
            node.textContent = 'офлайн';
          }
        });
        document.querySelectorAll('[data-stat]').forEach(function (node) {
          if (data.stats && data.stats[node.dataset.stat] !== undefined) {
            node.textContent = data.stats[node.dataset.stat];
          }
        });
      } catch (err) {
        /* keep the last known state */
      }
    }, 15000);
  }
})();
`

// OnlineFunc reports whether an agent is connected.
type OnlineFunc func(deviceID string) (bool, int)

// Config controls the panel listener and its secret path.
type Config struct {
	BasePath          string
	PublicURL         string
	CookieSecure      bool
	SessionTTL        time.Duration
	Version           string
	DBPath            string
	MaxDevicesPerUser int
	EnrollmentEnabled bool
	UpdateEnabled     bool
	UpdateRequestFile string
	UpdateStatusFile  string
	UpdateRepo        string
	UpdateAPI         string
}

// Server is the panel HTTP handler.
type Server struct {
	store     *store.Store
	cfg       Config
	online    OnlineFunc
	log       *slog.Logger
	tmpl      map[string]*template.Template
	startedAt time.Time
	loginMu   sync.Mutex
	attempts  map[string]loginAttempt

	updateMu        sync.Mutex
	updateCheckedAt time.Time
	updateLatest    string
	updateCheckErr  string
}

type loginAttempt struct {
	count int
	until time.Time
}

// New creates the panel, generating and persisting a secret path if needed.
func New(st *store.Store, cfg Config, online OnlineFunc, logger *slog.Logger) (*Server, error) {
	if logger == nil {
		logger = slog.Default()
	}
	base := normalizePath(cfg.BasePath)
	if base == "" {
		stored, ok, err := st.Setting("panel_path")
		if err != nil {
			return nil, err
		}
		if ok && stored != "" {
			base = normalizePath(stored)
		}
	}
	if base == "" {
		random, err := randomToken(18)
		if err != nil {
			return nil, err
		}
		base = "/" + random + "/panel"
	}
	if err := st.SetSetting("panel_path", base); err != nil {
		return nil, err
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = 24 * time.Hour
	}
	if online == nil {
		online = func(string) (bool, int) { return false, 0 }
	}
	s := &Server{
		store:     st,
		cfg:       cfg,
		online:    online,
		log:       logger,
		tmpl:      templates(),
		startedAt: time.Now(),
		attempts:  make(map[string]loginAttempt),
	}
	s.cfg.BasePath = base
	return s, nil
}

// BasePath is the secret prefix, e.g. /AbC.../panel.
func (s *Server) BasePath() string { return s.cfg.BasePath }

// URL is the public panel URL, if configured.
func (s *Server) URL() string {
	if s.cfg.PublicURL == "" {
		return s.cfg.BasePath
	}
	return strings.TrimRight(s.cfg.PublicURL, "/") + s.cfg.BasePath
}

// Handler returns the panel routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	base := s.cfg.BasePath
	mux.HandleFunc(base+"/login", s.handleLogin)
	mux.HandleFunc(base+"/logout", s.handleLogout)
	mux.HandleFunc(base+"/users", s.handleUsers)
	mux.HandleFunc(base+"/users/create", s.handleUserCreate)
	mux.HandleFunc(base+"/users/password", s.handleUserPassword)
	mux.HandleFunc(base+"/users/toggle", s.handleUserToggle)
	mux.HandleFunc(base+"/users/role", s.handleUserRole)
	mux.HandleFunc(base+"/users/delete", s.handleUserDelete)
	mux.HandleFunc(base+"/users/tokens/revoke", s.handleUserTokensRevoke)
	mux.HandleFunc(base+"/users/", s.handleUserDetail)
	mux.HandleFunc(base+"/devices", s.handleDevices)
	mux.HandleFunc(base+"/devices/rotate", s.handleDeviceRotate)
	mux.HandleFunc(base+"/devices/owner", s.handleDeviceOwner)
	mux.HandleFunc(base+"/devices/rename", s.handleDeviceRename)
	mux.HandleFunc(base+"/devices/revoke", s.handleDeviceRevoke)
	mux.HandleFunc(base+"/devices/delete", s.handleDeviceDelete)
	mux.HandleFunc(base+"/devices/tokens/revoke", s.handleDeviceTokensRevoke)
	mux.HandleFunc(base+"/devices/", s.handleDeviceDetail)
	mux.HandleFunc(base+"/tokens", s.handleTokens)
	mux.HandleFunc(base+"/tokens/revoke", s.handleTokenRevoke)
	mux.HandleFunc(base+"/audit", s.handleAudit)
	mux.HandleFunc(base+"/audit.csv", s.handleAuditCSV)
	mux.HandleFunc(base+"/settings", s.handleSettings)
	mux.HandleFunc(base+"/update", s.handleUpdate)
	mux.HandleFunc(base+"/status.json", s.handleStatus)
	mux.HandleFunc(base+"/assets/app.js", s.handleAssetJS)
	mux.HandleFunc(base+"/", s.handleDashboard)
	mux.HandleFunc(base, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, base+"/", http.StatusFound)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})
	return s.securityHeaders(mux)
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; form-action 'self'; base-uri 'none'")
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- auth

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		s.renderLogin(w, "", "")
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ip := clientIP(r)
	if s.blocked(ip) {
		s.renderLogin(w, "", "Слишком много попыток. Подождите минуту.")
		return
	}
	if err := r.ParseForm(); err != nil {
		s.renderLogin(w, "", "Некорректная форма.")
		return
	}
	user, err := s.store.Authenticate(r.FormValue("username"), r.FormValue("password"))
	if err != nil {
		s.failed(ip)
		s.store.Audit("", "panel.login.failed", r.FormValue("username"), ip)
		s.renderLogin(w, r.FormValue("username"), "Неверный логин или пароль.")
		return
	}
	if !user.IsAdmin() {
		s.failed(ip)
		s.store.Audit(user.ID, "panel.login.denied", user.Username, ip)
		s.renderLogin(w, r.FormValue("username"), "Панель доступна только администратору.")
		return
	}
	token, _, err := s.store.CreateSession(user.ID, s.cfg.SessionTTL)
	if err != nil {
		s.renderLogin(w, "", "Не удалось создать сессию.")
		return
	}
	s.clearAttempts(ip)
	http.SetCookie(w, &http.Cookie{
		Name:     "lm_relay_panel",
		Value:    token,
		Path:     s.cfg.BasePath,
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.cfg.SessionTTL.Seconds()),
	})
	s.store.Audit(user.ID, "panel.login", user.Username, ip)
	http.Redirect(w, r, s.cfg.BasePath+"/", http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	if cookie, err := r.Cookie("lm_relay_panel"); err == nil {
		_ = s.store.DeleteSession(cookie.Value)
	}
	s.store.Audit(user.ID, "panel.logout", user.Username, clientIP(r))
	http.SetCookie(w, &http.Cookie{Name: "lm_relay_panel", Value: "", Path: s.cfg.BasePath, MaxAge: -1})
	http.Redirect(w, r, s.cfg.BasePath+"/login", http.StatusFound)
}

// ---------------------------------------------------------------- pages

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices("")
	rows := s.rows(devices)
	tokenCounts, _ := s.store.TokenCounts()
	now := time.Now()
	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UnixMilli()
	_, eventsToday, _ := s.store.ListAuditFiltered(store.AuditFilter{From: dayStart, Limit: 1})
	audit, _ := s.store.ListAudit(8)
	data := s.baseData("Обзор", "dashboard", user, session)
	data.Subtitle = "Состояние relay, устройства и последние действия"
	data.Devices = rows
	data.Audit = audit
	data.Stats = statsFor(rows, users, tokenCounts, eventsToday)
	data.Alerts = s.alerts(users, rows)
	data.PanelURL = s.URL()
	s.render(w, "dashboard", data)
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices("")
	data := s.baseData("Пользователи", "users", user, session)
	data.Subtitle = "Аккаунты, роли и доступ к relay"
	data.Users = s.userRows(users, devices)
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.render(w, "users", data)
}

func (s *Server) handleUserDetail(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	id := pathID(r.URL.Path, s.cfg.BasePath+"/users/")
	if id == "" {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	target, err := s.store.UserByID(id)
	if err != nil {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices(target.ID)
	rows := s.rows(devices)
	tokens, _, _ := s.store.ListTokens(store.TokenFilter{UserID: target.ID, Limit: 50})
	audit, _, _ := s.store.ListAuditFiltered(store.AuditFilter{UserID: target.ID, Limit: 25})
	data := s.baseData(target.Username, "users", user, session)
	data.Subtitle = "Профиль пользователя и его доступ"
	data.UserDetail = ptr(s.userRow(*target, devices))
	data.UserDevices = rows
	data.Tokens = tokenRows(tokens)
	data.Audit = audit
	data.ActiveAdmins = activeAdmins(users)
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.render(w, "user", data)
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices("")
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	status := r.URL.Query().Get("status")
	owner := r.URL.Query().Get("owner")
	rows := make([]deviceRow, 0, len(devices))
	for _, device := range devices {
		row := s.row(device)
		if owner != "" && device.UserID != owner {
			continue
		}
		if status != "" && status != "all" && row.Status != status {
			continue
		}
		if query != "" && !matchesDevice(row, query) {
			continue
		}
		rows = append(rows, row)
	}
	data := s.baseData("Устройства", "devices", user, session)
	data.Subtitle = "Компьютеры с агентом, их владельцы и локальные адреса"
	data.Devices = rows
	data.Owners = users
	data.Query = query
	data.Status = status
	data.Owner = owner
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.render(w, "devices", data)
}

func (s *Server) handleDeviceDetail(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	id := pathID(r.URL.Path, s.cfg.BasePath+"/devices/")
	if id == "" {
		s.redirect(w, r, "", "Устройство не найдено", s.cfg.BasePath+"/devices")
		return
	}
	device, err := s.store.DeviceByID(id)
	if err != nil {
		s.redirect(w, r, "", "Устройство не найдено", s.cfg.BasePath+"/devices")
		return
	}
	owner, _ := s.store.UserByID(device.UserID)
	tokens, _, _ := s.store.ListTokens(store.TokenFilter{DeviceID: device.ID, Limit: 50})
	audit, _, _ := s.store.ListAuditFiltered(store.AuditFilter{Query: device.ID, Limit: 25})
	users, _ := s.store.ListUsers()
	data := s.baseData(device.Name, "devices", user, session)
	data.Subtitle = "Карточка устройства, токены и история"
	data.Device = ptr(s.row(*device))
	data.DeviceUser = owner
	data.Shares, _ = s.store.ListDeviceShares(device.ID)
	data.Tokens = tokenRows(tokens)
	data.Audit = audit
	data.Owners = users
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.render(w, "device", data)
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	filter := tokenFilter(r)
	rows, total, _ := s.store.ListTokens(filter)
	users, _ := s.store.ListUsers()
	data := s.baseData("Токены", "tokens", user, session)
	data.Subtitle = "Доступы приложения к relay и их состояние"
	data.Tokens = tokenRows(rows)
	data.Users = s.userRows(users, nil)
	data.TokenFilter = filter
	data.Total = total
	data.Query = filter.Query
	data.Kind = filter.Kind
	data.TokenState = filter.State
	data.Owner = filter.UserID
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.paginate(&data, r, total, filter.Limit, filter.Offset)
	s.render(w, "tokens", data)
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	filter := auditFilter(r)
	entries, total, _ := s.store.ListAuditFiltered(filter)
	users, _ := s.store.ListUsers()
	actions, _ := s.store.AuditActions()
	data := s.baseData("Журнал", "audit", user, session)
	data.Subtitle = "Кто и что менял в relay"
	data.Audit = entries
	data.Users = s.userRows(users, nil)
	data.Actions = actions
	data.AuditFilter = filter
	data.Total = total
	data.Query = filter.Query
	data.AuditAction = filter.Action
	data.Owner = filter.UserID
	data.From = dateValue(filter.From)
	data.To = dateValue(filter.To)
	data.QueryString = r.URL.RawQuery
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.paginate(&data, r, total, filter.Limit, filter.Offset)
	s.render(w, "audit", data)
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices("")
	tokenCounts, _ := s.store.TokenCounts()
	data := s.baseData("Настройки", "settings", user, session)
	data.Subtitle = "Параметры relay и панели"
	data.PanelURL = s.URL()
	data.PublicURL = s.cfg.PublicURL
	data.DBPath = s.cfg.DBPath
	data.DBSize = databaseSize(s.cfg.DBPath)
	data.StartedAt = s.startedAt
	data.Uptime = humanDuration(time.Since(s.startedAt))
	data.MaxDevices = s.cfg.MaxDevicesPerUser
	data.EnrollmentEnabled = s.cfg.EnrollmentEnabled
	data.UpdateEnabled = s.cfg.UpdateEnabled && strings.TrimSpace(s.cfg.UpdateRequestFile) != ""
	data.UpdateStatus = readUpdateStatus(s.cfg.UpdateStatusFile)
	if data.UpdateEnabled {
		latest, err := s.latestRelease(r.URL.Query().Get("check") == "1")
		data.UpdateLatest = latest
		if err != nil {
			data.UpdateCheckError = err.Error()
		} else if latest != "" {
			data.UpdateAvailable = compareVersions(latest, s.cfg.Version) > 0
		}
	}
	data.Stats = statsFor(s.rows(devices), users, tokenCounts, 0)
	data.ActiveAdmins = activeAdmins(users)
	data.Notice = r.URL.Query().Get("notice")
	data.Error = r.URL.Query().Get("error")
	s.render(w, "settings", data)
}

// handleUpdate writes a request file that a root systemd path unit picks up.
// The relay process itself runs unprivileged and cannot replace its binary.
func (s *Server) handleUpdate(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	fallback := s.cfg.BasePath + "/settings"
	if !s.cfg.UpdateEnabled || strings.TrimSpace(s.cfg.UpdateRequestFile) == "" {
		s.redirect(w, r, "", "самообновление не настроено", fallback)
		return
	}
	latest, err := s.latestRelease(false)
	if err != nil {
		s.redirect(w, r, "", "не удалось проверить обновления: "+err.Error(), fallback)
		return
	}
	if latest != "" && compareVersions(latest, s.cfg.Version) <= 0 {
		s.redirect(w, r, "Установлена последняя версия "+s.cfg.Version, "", fallback)
		return
	}
	payload := fmt.Sprintf("requested by %s at %s\n",
		user.Username, time.Now().UTC().Format(time.RFC3339))
	if err := os.WriteFile(s.cfg.UpdateRequestFile, []byte(payload), 0o644); err != nil {
		s.store.Audit(user.ID, "relay.update.failed", err.Error(), clientIP(r))
		s.redirect(w, r, "", "не удалось поставить обновление: "+err.Error(), fallback)
		return
	}
	s.store.Audit(user.ID, "relay.update", "", clientIP(r))
	s.redirect(w, r,
		"Обновление запущено. Relay перезапустится, панель вернётся через несколько секунд.",
		"", fallback)
}

// latestRelease returns the newest published relay tag. Results are cached for
// five minutes so opening the settings page does not burn the GitHub rate
// limit.
func (s *Server) latestRelease(force bool) (string, error) {
	if !s.cfg.UpdateEnabled {
		return "", nil
	}
	s.updateMu.Lock()
	if !force && !s.updateCheckedAt.IsZero() && time.Since(s.updateCheckedAt) < 5*time.Minute {
		latest, checkErr := s.updateLatest, s.updateCheckErr
		s.updateMu.Unlock()
		if checkErr != "" {
			return latest, errors.New(checkErr)
		}
		return latest, nil
	}
	s.updateMu.Unlock()

	repo := strings.TrimSpace(s.cfg.UpdateRepo)
	if repo == "" {
		repo = "Lumen-Bridge/Lumen-Bridge-Relay"
	}
	apiBase := strings.TrimSpace(s.cfg.UpdateAPI)
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	endpoint := strings.TrimRight(apiBase, "/") + "/repos/" + repo + "/releases/latest"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "lm-relay-panel/"+s.cfg.Version)
	request.Header.Set("Accept", "application/vnd.github+json")
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		err = fmt.Errorf("GitHub API: %w", err)
	} else {
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			err = fmt.Errorf("GitHub API ответил %d", response.StatusCode)
		} else {
			var payload struct {
				TagName string `json:"tag_name"`
			}
			if decodeErr := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); decodeErr != nil {
				err = fmt.Errorf("release JSON: %w", decodeErr)
			} else {
				latest := strings.TrimPrefix(strings.TrimSpace(payload.TagName), "v")
				if latest == "" {
					err = errors.New("GitHub не вернул тег релиза")
				} else {
					s.updateMu.Lock()
					s.updateCheckedAt = time.Now()
					s.updateLatest = latest
					s.updateCheckErr = ""
					s.updateMu.Unlock()
					return latest, nil
				}
			}
		}
	}

	s.updateMu.Lock()
	s.updateCheckedAt = time.Now()
	s.updateCheckErr = err.Error()
	s.updateMu.Unlock()
	return "", err
}

func compareVersions(a, b string) int {
	split := func(value string) []int {
		parts := strings.Split(strings.TrimPrefix(value, "v"), ".")
		out := make([]int, 0, len(parts))
		for _, part := range parts {
			number, parseErr := strconv.Atoi(part)
			if parseErr != nil {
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

func readUpdateStatus(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 4096))
	if err != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.require(w, r); !ok {
		return
	}
	devices, _ := s.store.ListDevices("")
	users, _ := s.store.ListUsers()
	type deviceStatus struct {
		Online  bool `json:"online"`
		Streams int  `json:"streams"`
	}
	payload := struct {
		Devices map[string]deviceStatus `json:"devices"`
		Stats   map[string]int          `json:"stats"`
	}{
		Devices: make(map[string]deviceStatus, len(devices)),
		Stats:   make(map[string]int, 5),
	}
	var online, streams int
	for _, device := range devices {
		if device.Revoked() {
			payload.Devices[device.ID] = deviceStatus{}
			continue
		}
		up, active := s.online(device.ID)
		payload.Devices[device.ID] = deviceStatus{Online: up, Streams: active}
		if up {
			online++
			streams += active
		}
	}
	payload.Stats["online"] = online
	payload.Stats["streams"] = streams
	payload.Stats["devices"] = len(devices)
	payload.Stats["users"] = len(users)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(payload)
}

func (s *Server) handleAssetJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	_, _ = w.Write([]byte(assetJS))
}

// ---------------------------------------------------------------- actions

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	created, password, err := s.store.CreateUser(r.FormValue("username"), r.FormValue("password"), r.FormValue("role"))
	if err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users")
		return
	}
	s.store.Audit(user.ID, "user.create", created.Username, clientIP(r))
	if r.FormValue("password") == "" {
		s.renderSecret(w, user, session, "Пользователь "+created.Username+" создан", "Пароль показывается один раз:", password)
		return
	}
	s.redirect(w, r, "Пользователь "+created.Username+" создан", "", s.cfg.BasePath+"/users")
}

func (s *Server) handleUserPassword(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	password := r.FormValue("password")
	if password == "" {
		var err error
		password, err = randomToken(12)
		if err != nil {
			s.redirect(w, r, "", "Не удалось создать пароль", s.cfg.BasePath+"/users")
			return
		}
	}
	if err := s.store.SetUserPassword(r.FormValue("id"), password); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users")
		return
	}
	targetName := r.FormValue("id")
	if target, err := s.store.UserByID(r.FormValue("id")); err == nil {
		targetName = target.Username
	}
	s.store.Audit(user.ID, "user.password", targetName, clientIP(r))
	s.renderSecret(w, user, session, "Новый пароль", "Пароль показывается один раз:", password)
}

func (s *Server) handleUserToggle(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	target, err := s.store.UserByID(r.FormValue("id"))
	if err != nil {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	disabled := r.FormValue("disabled") == "1"
	if target.ID == user.ID && disabled {
		s.redirect(w, r, "", "Нельзя отключить свой аккаунт", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	if err := s.store.SetUserDisabled(target.ID, disabled); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	action := "user.enable"
	if disabled {
		action = "user.disable"
	}
	s.store.Audit(user.ID, action, target.Username, clientIP(r))
	s.redirect(w, r, "Пользователь обновлён", "", s.cfg.BasePath+"/users/"+target.ID)
}

func (s *Server) handleUserRole(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	target, err := s.store.UserByID(r.FormValue("id"))
	if err != nil {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	role := r.FormValue("role")
	if role != store.RoleAdmin && role != store.RoleUser {
		s.redirect(w, r, "", "Неизвестная роль", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	users, _ := s.store.ListUsers()
	if target.IsAdmin() && role == store.RoleUser && activeAdmins(users) <= 1 {
		s.redirect(w, r, "", "Нельзя снять роль с последнего администратора", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	if err := s.store.SetUserRole(target.ID, role); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	s.store.Audit(user.ID, "user.role", target.Username+" → "+role, clientIP(r))
	s.redirect(w, r, "Роль обновлена", "", s.cfg.BasePath+"/users/"+target.ID)
}

func (s *Server) handleUserDelete(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	target, err := s.store.UserByID(r.FormValue("id"))
	if err != nil {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	if target.ID == user.ID {
		s.redirect(w, r, "", "Нельзя удалить свой аккаунт", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	devices, _ := s.store.ListDevices(target.ID)
	if len(devices) > 0 {
		s.redirect(w, r, "", "Сначала удалите или передайте устройства пользователя", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	users, _ := s.store.ListUsers()
	if target.IsAdmin() && activeAdmins(users) <= 1 {
		s.redirect(w, r, "", "Нельзя удалить последнего администратора", s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	if err := s.store.DeleteUser(target.ID); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users/"+target.ID)
		return
	}
	s.store.Audit(user.ID, "user.delete", target.Username, clientIP(r))
	s.redirect(w, r, "Пользователь "+target.Username+" удалён", "", s.cfg.BasePath+"/users")
}

func (s *Server) handleUserTokensRevoke(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	target, err := s.store.UserByID(id)
	if err != nil {
		s.redirect(w, r, "", "Пользователь не найден", s.cfg.BasePath+"/users")
		return
	}
	if err := s.store.RevokeUserTokens(id); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/users/"+id)
		return
	}
	s.store.Audit(user.ID, "user.tokens.revoke", target.Username, clientIP(r))
	s.redirect(w, r, "Токены пользователя отозваны", "", s.cfg.BasePath+"/users/"+id)
}

func (s *Server) handleDeviceRotate(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	device, err := s.store.DeviceByID(id)
	if err != nil {
		s.redirect(w, r, "", "Устройство не найдено", s.cfg.BasePath+"/devices")
		return
	}
	secret, err := s.store.RotateAgentSecret(id)
	if err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.rotate", id, clientIP(r))
	config, _ := json.MarshalIndent(map[string]any{
		"relay_url":    strings.Replace(strings.TrimRight(s.cfg.PublicURL, "/"), "https://", "wss://", 1) + "/_tunnel",
		"device_id":    device.ID,
		"agent_secret": secret,
	}, "", "  ")
	s.renderSecret(w, user, session, "Новый секрет устройства "+device.Name, "Скопируйте конфиг агенту. Секрет больше не будет показан:", string(config))
}

func (s *Server) handleDeviceOwner(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.SetDeviceOwner(id, r.FormValue("user")); err != nil {
		s.redirect(w, r, "", "Не удалось изменить владельца", s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.owner", id, clientIP(r))
	s.redirect(w, r, "Владелец устройства изменён", "", s.cfg.BasePath+"/devices/"+id)
}

func (s *Server) handleDeviceRename(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.RenameDevice(id, r.FormValue("name")); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.rename", id, clientIP(r))
	s.redirect(w, r, "Устройство переименовано", "", s.cfg.BasePath+"/devices/"+id)
}

func (s *Server) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.RevokeDevice(id); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.revoke", id, clientIP(r))
	s.redirect(w, r, "Устройство отозвано", "", s.cfg.BasePath+"/devices/"+id)
}

func (s *Server) handleDeviceDelete(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.DeleteRevokedDevice(id); err != nil {
		s.redirect(w, r, "", "Удалить можно только отозванное устройство", s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.delete", id, clientIP(r))
	s.redirect(w, r, "Устройство удалено", "", s.cfg.BasePath+"/devices")
}

func (s *Server) handleDeviceTokensRevoke(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.RevokeDeviceTokens(id); err != nil {
		s.redirect(w, r, "", errText(err), s.cfg.BasePath+"/devices/"+id)
		return
	}
	s.store.Audit(user.ID, "device.tokens.revoke", id, clientIP(r))
	s.redirect(w, r, "Токены устройства отозваны", "", s.cfg.BasePath+"/devices/"+id)
}

func (s *Server) handleTokenRevoke(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	if err := s.store.RevokeTokenByID(id); err != nil {
		s.redirect(w, r, "", "Токен не найден или уже отозван", s.cfg.BasePath+"/tokens")
		return
	}
	s.store.Audit(user.ID, "token.revoke", id, clientIP(r))
	s.redirect(w, r, "Токен отозван", "", s.cfg.BasePath+"/tokens")
}

func (s *Server) handleAuditCSV(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.require(w, r); !ok {
		return
	}
	filter := auditFilter(r)
	filter.Limit = -1
	filter.Offset = 0
	entries, _, err := s.store.ListAuditFiltered(filter)
	if err != nil {
		http.Error(w, "failed to export audit", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="lm-relay-audit.csv"`)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	writer := csv.NewWriter(w)
	_ = writer.Write([]string{"time", "user", "action", "target", "ip"})
	for _, entry := range entries {
		_ = writer.Write([]string{
			time.UnixMilli(entry.TS).Format("2006-01-02 15:04:05"),
			entry.Username,
			entry.Action,
			entry.Target,
			entry.IP,
		})
	}
	writer.Flush()
}

// ---------------------------------------------------------------- helpers

func (s *Server) require(w http.ResponseWriter, r *http.Request) (*store.User, *store.Session, bool) {
	cookie, err := r.Cookie("lm_relay_panel")
	if err != nil {
		http.Redirect(w, r, s.cfg.BasePath+"/login", http.StatusFound)
		return nil, nil, false
	}
	session, user, err := s.store.VerifySession(cookie.Value)
	if err != nil || !user.IsAdmin() {
		http.Redirect(w, r, s.cfg.BasePath+"/login", http.StatusFound)
		return nil, nil, false
	}
	return user, session, true
}

func (s *Server) requirePost(w http.ResponseWriter, r *http.Request) (*store.User, *store.Session, bool) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, nil, false
	}
	user, session, ok := s.require(w, r)
	if !ok {
		return nil, nil, false
	}
	_ = r.ParseForm()
	if subtle.ConstantTimeCompare([]byte(r.FormValue("csrf")), []byte(session.CSRF)) != 1 {
		http.Error(w, "invalid csrf token", http.StatusForbidden)
		return nil, nil, false
	}
	return user, session, true
}

func (s *Server) row(device store.Device) deviceRow {
	online, streams := s.online(device.ID)
	status := "offline"
	if device.Revoked() {
		status = "revoked"
		online = false
		streams = 0
	} else if online {
		status = "online"
	}
	return deviceRow{Device: device, Online: online, Streams: streams, Status: status}
}

func (s *Server) rows(devices []store.Device) []deviceRow {
	out := make([]deviceRow, 0, len(devices))
	for _, device := range devices {
		out = append(out, s.row(device))
	}
	return out
}

func (s *Server) userRow(user store.User, devices []store.Device) userRow {
	row := userRow{User: user}
	for _, device := range devices {
		if device.UserID != user.ID {
			continue
		}
		row.Devices++
		if !device.Revoked() {
			if online, _ := s.online(device.ID); online {
				row.Online++
			}
		}
	}
	_, row.Tokens, _ = s.store.ListTokens(store.TokenFilter{UserID: user.ID, State: "active", Limit: 1})
	return row
}

func (s *Server) userRows(users []store.User, devices []store.Device) []userRow {
	out := make([]userRow, 0, len(users))
	for _, user := range users {
		out = append(out, s.userRow(user, devices))
	}
	return out
}

func (s *Server) baseData(title, section string, user *store.User, session *store.Session) pageData {
	return pageData{
		Title:   title,
		Section: section,
		User:    user,
		CSRF:    session.CSRF,
		Base:    s.cfg.BasePath,
		Version: s.cfg.Version,
	}
}

func (s *Server) paginate(data *pageData, r *http.Request, total, limit, offset int) {
	if limit <= 0 {
		limit = pageSize
	}
	if offset < 0 {
		offset = 0
	}
	data.Total = total
	if offset > 0 {
		previous := offset - limit
		if previous < 0 {
			previous = 0
		}
		data.PrevHref = pageHref(r, previous, limit)
	}
	if offset+limit < total {
		data.NextHref = pageHref(r, offset+limit, limit)
	}
}

func (s *Server) alerts(users []store.User, devices []deviceRow) []alert {
	var out []alert
	revoked := 0
	missingKey := 0
	for _, device := range devices {
		if device.Revoked() {
			revoked++
		} else if device.E2EPublicKey == "" {
			missingKey++
		}
	}
	disabled := 0
	for _, user := range users {
		if user.Disabled {
			disabled++
		}
	}
	if revoked > 0 {
		out = append(out, alert{
			Text: fmt.Sprintf("Отозванных устройств: %d — их можно удалить.", revoked),
			Href: s.cfg.BasePath + "/devices?status=revoked",
		})
	}
	if missingKey > 0 {
		out = append(out, alert{
			Text: fmt.Sprintf("Без E2E-ключа: %d — агент подключится и передаст ключ.", missingKey),
			Href: s.cfg.BasePath + "/devices",
		})
	}
	if disabled > 0 {
		out = append(out, alert{
			Text: fmt.Sprintf("Выключенных пользователей: %d.", disabled),
			Href: s.cfg.BasePath + "/users",
		})
	}
	return out
}

func (s *Server) render(w http.ResponseWriter, name string, data pageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	data.Base = s.cfg.BasePath
	tmpl, ok := s.tmpl[name]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}
	if err := tmpl.ExecuteTemplate(w, "base", data); err != nil {
		s.log.Error("panel render", "page", name, "error", err)
	}
}

func (s *Server) renderLogin(w http.ResponseWriter, username, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	tmpl, ok := s.tmpl["login"]
	if !ok {
		http.Error(w, "login unavailable", http.StatusInternalServerError)
		return
	}
	_ = tmpl.Execute(w, loginData{
		Base:     s.cfg.BasePath,
		Version:  s.cfg.Version,
		Username: username,
		Error:    message,
	})
}

func (s *Server) renderSecret(w http.ResponseWriter, user *store.User, session *store.Session, title, hint, secret string) {
	data := s.baseData("Секрет", "settings", user, session)
	data.Secret = secret
	data.SecretTitle = title
	data.SecretHint = hint
	s.render(w, "secret", data)
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request, notice, errMsg, fallback string) {
	target := s.safeBack(r, fallback)
	value := notice
	key := "notice"
	if errMsg != "" {
		value = errMsg
		key = "error"
	}
	query := url.Values{}
	if value != "" {
		query.Set(key, value)
	}
	if encoded := query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) safeBack(r *http.Request, fallback string) string {
	back := strings.TrimSpace(r.FormValue("back"))
	if back == "" || !strings.HasPrefix(back, s.cfg.BasePath+"/") ||
		strings.HasPrefix(back, "//") || strings.Contains(back, "://") {
		return fallback
	}
	return back
}

func (s *Server) blocked(ip string) bool {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	attempt, ok := s.attempts[ip]
	if !ok {
		return false
	}
	if time.Now().After(attempt.until) {
		delete(s.attempts, ip)
		return false
	}
	return attempt.count >= 8
}

func (s *Server) failed(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	now := time.Now()
	for key, attempt := range s.attempts {
		if now.After(attempt.until) {
			delete(s.attempts, key)
		}
	}
	if len(s.attempts) > 10000 {
		s.attempts = make(map[string]loginAttempt)
	}
	attempt := s.attempts[ip]
	attempt.count++
	attempt.until = now.Add(time.Minute)
	s.attempts[ip] = attempt
}

func (s *Server) clearAttempts(ip string) {
	s.loginMu.Lock()
	defer s.loginMu.Unlock()
	delete(s.attempts, ip)
}

func tokenFilter(r *http.Request) store.TokenFilter {
	limit, offset := paginationParams(r)
	filter := store.TokenFilter{
		UserID: strings.TrimSpace(r.URL.Query().Get("user")),
		Kind:   strings.TrimSpace(r.URL.Query().Get("kind")),
		State:  strings.TrimSpace(r.URL.Query().Get("state")),
		Query:  strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:  limit,
		Offset: offset,
	}
	return filter
}

func auditFilter(r *http.Request) store.AuditFilter {
	limit, offset := paginationParams(r)
	query := r.URL.Query()
	from, _ := parseDate(query.Get("from"))
	to, _ := parseDate(query.Get("to"))
	if to > 0 {
		to += 24*time.Hour.Milliseconds() - 1
	}
	return store.AuditFilter{
		UserID: strings.TrimSpace(query.Get("user")),
		Action: strings.TrimSpace(query.Get("action")),
		Query:  strings.TrimSpace(query.Get("q")),
		From:   from,
		To:     to,
		Limit:  limit,
		Offset: offset,
	}
}

func paginationParams(r *http.Request) (int, int) {
	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			page = value
		}
	}
	return pageSize, (page - 1) * pageSize
}

func pageHref(r *http.Request, offset, limit int) string {
	page := offset/limit + 1
	query := r.URL.Query()
	query.Set("page", strconv.Itoa(page))
	return "?" + query.Encode()
}

func parseDate(value string) (int64, error) {
	if strings.TrimSpace(value) == "" {
		return 0, nil
	}
	parsed, err := time.ParseInLocation("2006-01-02", value, time.Local)
	if err != nil {
		return 0, err
	}
	return parsed.UnixMilli(), nil
}

func dateValue(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Format("2006-01-02")
}

func pathID(path, prefix string) string {
	if !strings.HasPrefix(path, prefix) {
		return ""
	}
	id := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	if id == "" || strings.Contains(id, "/") {
		return ""
	}
	if decoded, err := url.PathUnescape(id); err == nil {
		id = decoded
	}
	return id
}

func matchesDevice(row deviceRow, query string) bool {
	value := strings.ToLower(query)
	fields := []string{
		row.ID, row.Name, row.Username, row.LocalLMStudio, row.LocalBridge,
		row.LocalPlugin, row.AgentVersion, row.InstanceID,
	}
	for _, field := range fields {
		if strings.Contains(strings.ToLower(field), value) {
			return true
		}
	}
	return false
}

func activeAdmins(users []store.User) int {
	count := 0
	for _, user := range users {
		if user.IsAdmin() && !user.Disabled {
			count++
		}
	}
	return count
}

func tokenRows(tokens []store.TokenRow) []tokenRow {
	now := time.Now().UnixMilli()
	out := make([]tokenRow, 0, len(tokens))
	for _, token := range tokens {
		status := "active"
		if token.RevokedAt > 0 {
			status = "revoked"
		} else if token.ExpiresAt > 0 && token.ExpiresAt <= now {
			status = "expired"
		}
		out = append(out, tokenRow{TokenRow: token, Status: status})
	}
	return out
}

func humanDuration(d time.Duration) string {
	if d < time.Minute {
		return "меньше минуты"
	}
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	minutes := int(d.Minutes()) % 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d д", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d ч", hours))
	}
	if minutes > 0 && days == 0 {
		parts = append(parts, fmt.Sprintf("%d мин", minutes))
	}
	return strings.Join(parts, " ")
}

func databaseSize(path string) int64 {
	if strings.TrimSpace(path) == "" {
		return 0
	}
	var total int64
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(path + suffix); err == nil && info.Mode().IsRegular() {
			total += info.Size()
		}
	}
	return total
}

func humanSize(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d Б", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cБ", float64(size)/float64(div), "КМГТ"[exp])
}

func normalizePath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	return "/" + strings.Trim(value, "/")
}

func randomToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return strings.ToLower(base64.RawURLEncoding.EncodeToString(buf)), nil
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	// Only trust forwarding headers from the local nginx. A directly exposed
	// panel must not let clients spoof their address in the journal.
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
			if first := strings.TrimSpace(strings.Split(forwarded, ",")[0]); first != "" {
				return first
			}
		}
	}
	return host
}

func ptr[T any](value T) *T { return &value }

func statsFor(devices []deviceRow, users []store.User, tokens store.TokenCounts, events int) statsData {
	var online, streams, revoked int
	for _, device := range devices {
		if device.Status == "revoked" {
			revoked++
		}
		if device.Online {
			online++
			streams += device.Streams
		}
	}
	disabled := 0
	for _, user := range users {
		if user.Disabled {
			disabled++
		}
	}
	return statsData{
		Users:        len(users),
		Devices:      len(devices),
		Online:       online,
		Streams:      streams,
		Tokens:       tokens.Active,
		Sessions:     tokens.ActiveRefresh,
		Expired:      tokens.Expired,
		TokenRevoked: tokens.Revoked,
		Revoked:      revoked,
		Archive:      tokens.Expired + tokens.Revoked,
		Disabled:     disabled,
		EventsToday:  events,
	}
}

type statsData struct {
	Users        int
	Devices      int
	Online       int
	Streams      int
	Tokens       int
	Sessions     int
	Expired      int
	TokenRevoked int
	Revoked      int
	Archive      int
	Disabled     int
	EventsToday  int
}

type deviceRow struct {
	store.Device
	Online  bool
	Streams int
	Status  string
}

type userRow struct {
	store.User
	Devices int
	Online  int
	Tokens  int
}

type tokenRow struct {
	store.TokenRow
	Status string
}

type alert struct {
	Text string
	Href string
}

type pageData struct {
	Title    string
	Section  string
	Subtitle string
	Base     string
	Version  string
	User     *store.User
	CSRF     string
	Notice   string
	Error    string

	Stats  statsData
	Alerts []alert

	Users             []userRow
	Devices           []deviceRow
	Tokens            []tokenRow
	Audit             []store.AuditEntry
	Shares            []store.DeviceShare
	Actions           []string
	Owners            []store.User
	Device            *deviceRow
	DeviceUser        *store.User
	UserDetail        *userRow
	UserDevices       []deviceRow
	ActiveAdmins      int
	TokenFilter       store.TokenFilter
	AuditFilter       store.AuditFilter
	Query             string
	Status            string
	Owner             string
	Kind              string
	TokenState        string
	AuditAction       string
	From              string
	To                string
	Total             int
	QueryString       string
	PrevHref          string
	NextHref          string
	PanelURL          string
	PublicURL         string
	DBPath            string
	DBSize            int64
	StartedAt         time.Time
	Uptime            string
	MaxDevices        int
	EnrollmentEnabled bool
	UpdateEnabled     bool
	UpdateStatus      string
	UpdateLatest      string
	UpdateAvailable   bool
	UpdateCheckError  string
	Secret            string
	SecretTitle       string
	SecretHint        string
}

type loginData struct {
	Base     string
	Version  string
	Username string
	Error    string
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, store.ErrConflict) {
		return "Такой пользователь уже существует"
	}
	return err.Error()
}
