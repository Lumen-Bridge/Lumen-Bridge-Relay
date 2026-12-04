// Package panel serves the relay administration UI. It is deliberately small:
// server-rendered HTML, no build step, embedded templates.
package panel

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/creator-mine/lm-chat/tools/lm-relay/internal/store"
)

// OnlineFunc reports whether an agent is connected.
type OnlineFunc func(deviceID string) (bool, int)

// Config controls the panel listener and its secret path.
type Config struct {
	BasePath     string
	PublicURL    string
	CookieSecure bool
	SessionTTL   time.Duration
	Version      string
}

// Server is the panel HTTP handler.
type Server struct {
	store    *store.Store
	cfg      Config
	online   OnlineFunc
	log      *slog.Logger
	tmpl     map[string]*template.Template
	loginMu  sync.Mutex
	attempts map[string]loginAttempt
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
		store:    st,
		cfg:      cfg,
		online:   online,
		log:      logger,
		tmpl:     templates(),
		attempts: make(map[string]loginAttempt),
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
	mux.HandleFunc(base+"/devices", s.handleDevices)
	mux.HandleFunc(base+"/devices/rotate", s.handleDeviceRotate)
	mux.HandleFunc(base+"/devices/owner", s.handleDeviceOwner)
	mux.HandleFunc(base+"/devices/rename", s.handleDeviceRename)
	mux.HandleFunc(base+"/devices/revoke", s.handleDeviceRevoke)
	mux.HandleFunc(base+"/audit", s.handleAudit)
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
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; form-action 'self'")
		next.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- pages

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
		s.renderLogin(w, r.FormValue("username"), "Панель доступна только администратору.")
		return
	}
	token, csrf, err := s.store.CreateSession(user.ID, s.cfg.SessionTTL)
	if err != nil {
		s.renderLogin(w, "", "Не удалось создать сессию.")
		return
	}
	_ = csrf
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
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if cookie, err := r.Cookie("lm_relay_panel"); err == nil {
		_ = s.store.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "lm_relay_panel", Value: "", Path: s.cfg.BasePath, MaxAge: -1})
	http.Redirect(w, r, s.cfg.BasePath+"/login", http.StatusFound)
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	devices, _ := s.store.ListDevices("")
	rows := s.rows(devices)
	audit, _ := s.store.ListAudit(8)
	s.render(w, "dashboard", pageData{
		Title:   "Обзор",
		User:    user,
		CSRF:    session.CSRF,
		Base:    s.cfg.BasePath,
		Version: s.cfg.Version,
		Users:   users,
		Devices: rows,
		Audit:   audit,
		Stats:   statsFor(rows, len(users)),
		Notice:  r.URL.Query().Get("notice"),
		Error:   r.URL.Query().Get("error"),
	})
}

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	users, _ := s.store.ListUsers()
	s.render(w, "users", pageData{
		Title:   "Пользователи",
		User:    user,
		CSRF:    session.CSRF,
		Base:    s.cfg.BasePath,
		Version: s.cfg.Version,
		Users:   users,
		Notice:  r.URL.Query().Get("notice"),
		Error:   r.URL.Query().Get("error"),
	})
}

func (s *Server) handleUserCreate(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	created, password, err := s.store.CreateUser(r.FormValue("username"), r.FormValue("password"), r.FormValue("role"))
	if err != nil {
		s.redirectErr(w, r, err.Error())
		return
	}
	s.store.Audit(user.ID, "user.create", created.Username, clientIP(r))
	_ = session
	if r.FormValue("password") == "" {
		s.renderSecret(w, user, session, "Пользователь "+created.Username+" создан", "Пароль показывается один раз:", password)
		return
	}
	s.redirectNotice(w, r, "Пользователь "+created.Username+" создан")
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
			s.redirectErr(w, r, "Не удалось создать пароль")
			return
		}
	}
	if err := s.store.SetUserPassword(r.FormValue("id"), password); err != nil {
		s.redirectErr(w, r, err.Error())
		return
	}
	s.store.Audit(user.ID, "user.password", r.FormValue("id"), clientIP(r))
	s.renderSecret(w, user, session, "Новый пароль", "Пароль показывается один раз:", password)
}

func (s *Server) handleUserToggle(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	target, err := s.store.UserByID(r.FormValue("id"))
	if err != nil {
		s.redirectErr(w, r, "Пользователь не найден")
		return
	}
	disabled := r.FormValue("disabled") == "1"
	if target.ID == user.ID && disabled {
		s.redirectErr(w, r, "Нельзя отключить свой аккаунт")
		return
	}
	if err := s.store.SetUserDisabled(target.ID, disabled); err != nil {
		s.redirectErr(w, r, err.Error())
		return
	}
	s.store.Audit(user.ID, "user.toggle", target.Username, clientIP(r))
	s.redirectNotice(w, r, "Пользователь обновлён")
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	devices, _ := s.store.ListDevices("")
	users, _ := s.store.ListUsers()
	s.render(w, "devices", pageData{
		Title:   "Устройства",
		User:    user,
		CSRF:    session.CSRF,
		Base:    s.cfg.BasePath,
		Version: s.cfg.Version,
		Users:   users,
		Devices: s.rows(devices),
		Notice:  r.URL.Query().Get("notice"),
		Error:   r.URL.Query().Get("error"),
	})
}

func (s *Server) handleDeviceRotate(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	id := r.FormValue("id")
	device, err := s.store.DeviceByID(id)
	if err != nil {
		s.redirectErr(w, r, "Устройство не найдено")
		return
	}
	secret, err := s.store.RotateAgentSecret(id)
	if err != nil {
		s.redirectErr(w, r, err.Error())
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
	if err := s.store.SetDeviceOwner(r.FormValue("id"), r.FormValue("user")); err != nil {
		s.redirectErr(w, r, "Не удалось изменить владельца")
		return
	}
	s.store.Audit(user.ID, "device.owner", r.FormValue("id"), clientIP(r))
	s.redirectNotice(w, r, "Владелец устройства изменён")
}

func (s *Server) handleDeviceRename(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	if err := s.store.RenameDevice(r.FormValue("id"), r.FormValue("name")); err != nil {
		s.redirectErr(w, r, err.Error())
		return
	}
	s.store.Audit(user.ID, "device.rename", r.FormValue("id"), clientIP(r))
	s.redirectNotice(w, r, "Устройство переименовано")
}

func (s *Server) handleDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	user, _, ok := s.requirePost(w, r)
	if !ok {
		return
	}
	if err := s.store.RevokeDevice(r.FormValue("id")); err != nil {
		s.redirectErr(w, r, err.Error())
		return
	}
	s.store.Audit(user.ID, "device.revoke", r.FormValue("id"), clientIP(r))
	s.redirectNotice(w, r, "Устройство отозвано")
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	user, session, ok := s.require(w, r)
	if !ok {
		return
	}
	entries, _ := s.store.ListAudit(200)
	s.render(w, "audit", pageData{
		Title:   "Журнал",
		User:    user,
		CSRF:    session.CSRF,
		Base:    s.cfg.BasePath,
		Version: s.cfg.Version,
		Audit:   entries,
	})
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

func (s *Server) rows(devices []store.Device) []deviceRow {
	out := make([]deviceRow, 0, len(devices))
	for _, device := range devices {
		online, streams := s.online(device.ID)
		out = append(out, deviceRow{Device: device, Online: online, Streams: streams})
	}
	return out
}

func (s *Server) redirectNotice(w http.ResponseWriter, r *http.Request, notice string) {
	http.Redirect(w, r, s.cfg.BasePath+"/?notice="+url.QueryEscape(notice), http.StatusFound)
}

func (s *Server) redirectErr(w http.ResponseWriter, r *http.Request, message string) {
	http.Redirect(w, r, s.cfg.BasePath+"/?error="+url.QueryEscape(message), http.StatusFound)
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
	attempt := s.attempts[ip]
	attempt.count++
	attempt.until = time.Now().Add(time.Minute)
	s.attempts[ip] = attempt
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
		Username: username,
		Error:    message,
	})
}

func (s *Server) renderSecret(w http.ResponseWriter, user *store.User, session *store.Session, title, hint, secret string) {
	s.render(w, "secret", pageData{
		Title:       "Секрет",
		User:        user,
		CSRF:        session.CSRF,
		Base:        s.cfg.BasePath,
		Version:     s.cfg.Version,
		Secret:      secret,
		SecretTitle: title,
		SecretHint:  hint,
	})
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
	if forwarded := r.Header.Get("X-Forwarded-For"); forwarded != "" {
		return strings.TrimSpace(strings.Split(forwarded, ",")[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func statsFor(devices []deviceRow, users int) statsData {
	var online int
	for _, device := range devices {
		if device.Online {
			online++
		}
	}
	return statsData{Users: users, Devices: len(devices), Online: online}
}

type statsData struct {
	Users   int
	Devices int
	Online  int
}

type deviceRow struct {
	store.Device
	Online  bool
	Streams int
}

type pageData struct {
	Title       string
	User        *store.User
	CSRF        string
	Base        string
	Version     string
	Notice      string
	Error       string
	Users       []store.User
	Devices     []deviceRow
	Audit       []store.AuditEntry
	Stats       statsData
	Secret      string
	SecretTitle string
	SecretHint  string
}

type loginData struct {
	Base     string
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
