package explorer

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
)

// Handler serves the explorer REST API under /api and the web UI (a static build) at /.
func Handler(s *Service, webDir string, log *slog.Logger) http.Handler {
	m := http.NewServeMux()
	write := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			code := http.StatusBadGateway
			if strings.Contains(err.Error(), "not served") || strings.Contains(err.Error(), "invalid") {
				code = http.StatusBadRequest
			}
			if strings.Contains(err.Error(), "not found") || strings.Contains(err.Error(), "out of range") {
				code = http.StatusNotFound
			}
			log.Warn("explorer request failed", "error", err)
			w.WriteHeader(code)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
			return
		}
		_ = json.NewEncoder(w).Encode(v)
	}
	m.HandleFunc("GET /api/channels", func(w http.ResponseWriter, _ *http.Request) {
		var out []*ChainInfo
		for _, ch := range s.Channels {
			info, err := s.Info(ch)
			if err != nil {
				write(w, nil, err)
				return
			}
			out = append(out, info)
		}
		write(w, out, nil)
	})
	m.HandleFunc("GET /api/channels/{ch}", func(w http.ResponseWriter, r *http.Request) {
		info, err := s.Info(r.PathValue("ch"))
		write(w, info, err)
	})
	m.HandleFunc("GET /api/channels/{ch}/blocks", func(w http.ResponseWriter, r *http.Request) {
		before, _ := strconv.ParseUint(r.URL.Query().Get("before"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 100 {
			limit = 20
		}
		bs, err := s.Blocks(r.PathValue("ch"), before, limit)
		write(w, bs, err)
	})
	m.HandleFunc("GET /api/channels/{ch}/blocks/{n}", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.ParseUint(r.PathValue("n"), 10, 64)
		if err != nil {
			write(w, nil, fmt.Errorf("invalid block number"))
			return
		}
		b, err := s.Block(r.PathValue("ch"), n)
		write(w, b, err)
	})
	m.HandleFunc("GET /api/channels/{ch}/transactions/{id}", func(w http.ResponseWriter, r *http.Request) {
		tx, err := s.Transaction(r.PathValue("ch"), r.PathValue("id"))
		write(w, tx, err)
	})
	m.HandleFunc("GET /api/channels/{ch}/chaincodes", func(w http.ResponseWriter, r *http.Request) {
		cc, err := s.Chaincodes(r.PathValue("ch"))
		write(w, cc, err)
	})
	m.HandleFunc("GET /api/channels/{ch}/config", func(w http.ResponseWriter, r *http.Request) {
		c, err := s.Config(r.PathValue("ch"))
		write(w, c, err)
	})
	// Server-sent events: new blocks as they are committed.
	m.HandleFunc("GET /api/channels/{ch}/events", func(w http.ResponseWriter, r *http.Request) {
		ch := r.PathValue("ch")
		info, err := s.Info(ch)
		if err != nil {
			write(w, nil, err)
			return
		}
		blocks, err := s.Subscribe(r.Context(), ch, info.Height)
		if err != nil {
			write(w, nil, err)
			return
		}
		fl, ok := w.(http.Flusher)
		if !ok {
			write(w, nil, fmt.Errorf("streaming unsupported"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		fl.Flush()
		for b := range blocks {
			data, _ := json.Marshal(b)
			_, _ = fmt.Fprintf(w, "event: block\ndata: %s\n\n", data)
			fl.Flush()
		}
	})
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	if webDir != "" {
		// Single-page app confined to webDir (os.Root): serve files, fall back to index.html
		// for client-side routes.
		root, err := os.OpenRoot(webDir)
		if err != nil {
			log.Error("web UI disabled", "dir", webDir, "error", err)
			return m
		}
		files := http.FileServerFS(root.FS())
		m.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
			if name != "" {
				if _, err := root.Stat(name); err != nil {
					r2 := r.Clone(r.Context())
					r2.URL.Path = "/"
					files.ServeHTTP(w, r2)
					return
				}
			}
			files.ServeHTTP(w, r)
		})
	}
	return m
}
