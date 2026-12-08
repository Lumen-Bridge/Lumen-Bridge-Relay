package localpanel

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

const maxJobDuration = 15 * time.Minute

type jobState struct {
	ID      string          `json:"id"`
	Kind    string          `json:"kind"`
	Started time.Time       `json:"started"`
	Done    bool            `json:"done"`
	Error   string          `json:"error,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
}

type jobStore struct {
	mu    sync.Mutex
	items map[string]*jobState
}

func newJobs() *jobStore {
	return &jobStore{items: make(map[string]*jobState)}
}

func (j *jobStore) start(kind string, run func(ctx context.Context) (any, error)) string {
	id := randomID()
	job := &jobState{ID: id, Kind: kind, Started: time.Now()}
	j.mu.Lock()
	j.items[id] = job
	for key, item := range j.items {
		if item.Done && time.Since(item.Started) > jobRetention {
			delete(j.items, key)
		}
	}
	j.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), maxJobDuration)
		defer cancel()
		result, err := run(ctx)
		j.mu.Lock()
		defer j.mu.Unlock()
		job.Done = true
		if err != nil {
			job.Error = err.Error()
			return
		}
		if data, err := json.Marshal(result); err == nil {
			job.Result = data
		}
	}()
	return id
}

func (j *jobStore) get(id string) (jobState, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	job, ok := j.items[id]
	if !ok {
		return jobState{}, false
	}
	return *job, true
}

func randomID() string {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}

func decodeBody(r *http.Request, destination any) error {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxPanelBody))
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return errors.New("пустое тело запроса")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("некорректный JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]any{"ok": false, "error": message})
}

func relayClient(caFile string) (*http.Client, error) {
	var tlsConfig *tls.Config
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("panel: ca_file: %w", err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("panel: ca_file contains no certificates")
		}
		tlsConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: &http.Transport{
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   false,
		MaxIdleConns:        16,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		TLSClientConfig:     tlsConfig,
	}}, nil
}
