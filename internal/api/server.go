package api

import "net/http"

// TokenFunc returns the current auth token. Called on every request so config changes take effect.
type TokenFunc func() string

func authMiddleware(getToken TokenFunc, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := getToken()
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		auth := r.Header.Get("Authorization")
		if auth != "Bearer "+token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func NewServer(h *Handler, getToken TokenFunc, webFS http.FileSystem) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/api/", authMiddleware(getToken, newAPIMux(h)))
	if webFS != nil {
		mux.Handle("/", http.FileServer(webFS))
	}
	// Rejects cross-site writes from browsers (CSRF); curl and the CLI send no
	// Sec-Fetch-Site or Origin header and pass. The UI is same-origin and needs no CORS.
	return http.NewCrossOriginProtection().Handler(mux)
}

// NewControlServer builds the local control transport handler without external auth or static files.
func NewControlServer(h *Handler) http.Handler {
	return newAPIMux(h)
}

func newAPIMux(h *Handler) *http.ServeMux {
	apiMux := http.NewServeMux()
	apiMux.HandleFunc("GET /api/status", h.HandleGetStatus)
	apiMux.HandleFunc("GET /api/config", h.HandleGetConfig)
	apiMux.HandleFunc("PUT /api/config", h.HandleUpdateConfig)
	apiMux.HandleFunc("GET /api/health", h.HandleGetHealth)
	apiMux.HandleFunc("GET /api/logs", h.HandleGetLogs)
	apiMux.HandleFunc("POST /api/tunnel/up", h.HandleTunnelUp)
	apiMux.HandleFunc("POST /api/tunnel/down", h.HandleTunnelDown)
	apiMux.HandleFunc("POST /api/tunnel/restart", h.HandleTunnelRestart)
	return apiMux
}
