package server

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"

	"sc-telemetry-bridge/internal/config"
	"sc-telemetry-bridge/internal/events"
	"sc-telemetry-bridge/internal/telemetry"
)

type Server struct {
	cfg       *config.Store
	tc        *telemetry.Client
	hub       *events.Hub
	cooldowns cooldowns
	listen    config.Config
}

func New(cfg *config.Store, tc *telemetry.Client, hub *events.Hub) http.Handler {
	s := &Server{cfg: cfg, tc: tc, hub: hub, cooldowns: cooldowns{last: map[string]time.Time{}}, listen: cfg.Get()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", page(indexHTML))
	mux.HandleFunc("GET /studio", page(studioHTML))
	mux.HandleFunc("GET /api/config", localOnly(s.getConfig))
	mux.HandleFunc("PATCH /api/config", localOnly(s.patchConfig))
	mux.HandleFunc("POST /api/config/token", localOnly(s.newToken))
	mux.HandleFunc("GET /api/status", s.getStatus)
	mux.HandleFunc("GET /api/state", s.getState)
	mux.HandleFunc("GET /api/state/{part}", s.getState)
	mux.HandleFunc("GET /api/text/{name}", s.getText)
	mux.HandleFunc("GET /api/text", s.getTemplateText)
	mux.HandleFunc("GET /api/texts", s.listTexts)
	mux.HandleFunc("GET /api/value/{path...}", s.getValue)
	mux.HandleFunc("GET /api/actions", s.listActions)
	mux.HandleFunc("POST /api/actions/{name}", s.triggerAction)
	mux.HandleFunc("GET /api/events", s.streamEvents)
	mux.HandleFunc("GET /api/events/recent", s.recentEvents)
	mux.HandleFunc("GET /api/fields", s.listFields)
	mux.HandleFunc("GET /overlay/{name}", page(overlayHTML))
	mux.HandleFunc("GET /overlay/{name}/data", s.getOverlayData)
	mux.HandleFunc("POST /api/config/overlay-key", localOnly(s.newOverlayKey))
	return s.auth(mux)
}

// publicPage matches the pages themselves, which hold no data.
func publicPage(r *http.Request) bool {
	p := r.URL.Path
	return p == "/" || p == "/studio" || (strings.HasPrefix(p, "/overlay/") && strings.Count(p, "/") == 2)
}

// auth lets the game PC itself through; other machines need an allowed IP (when a list is set) and the API token
// (header, or ?token=), or for overlays the overlay key.
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r) && !publicPage(r) {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			cfg := s.cfg.Get()
			if len(cfg.AllowedIPs) > 0 && !slices.Contains(cfg.AllowedIPs, host) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				token = r.URL.Query().Get("token") // for callers that can't set headers; LAN only
			}
			if !overlayKeyOK(r, cfg) && (token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(cfg.APIToken)) != 1) {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) getStatus(w http.ResponseWriter, _ *http.Request) {
	resp := struct {
		telemetry.Status
		Sequence  uint64 `json:"sequence,omitempty"`
		GameState string `json:"gameState,omitempty"`
	}{Status: s.tc.Status()}
	if f := s.tc.Latest(); f != nil {
		resp.Sequence = f.GetHeader().GetSequence()
		resp.GameState = f.GetGame().GetState().String()
	}
	writeJSON(w, http.StatusOK, resp)
}

var jsonOpts = protojson.MarshalOptions{UseProtoNames: true}

func (s *Server) getState(w http.ResponseWriter, r *http.Request) {
	frame := s.tc.Latest()
	if frame == nil {
		writeJSON(w, http.StatusServiceUnavailable, s.tc.Status())
		return
	}
	var msg proto.Message = frame
	if part := r.PathValue("part"); part != "" {
		fd := frame.ProtoReflect().Descriptor().Fields().ByName(protoreflect.Name(part))
		if fd == nil || fd.Message() == nil {
			http.Error(w, "unknown part", http.StatusNotFound)
			return
		}
		if !frame.ProtoReflect().Has(fd) {
			http.Error(w, part+" not available right now", http.StatusNotFound)
			return
		}
		msg = frame.ProtoReflect().Get(fd).Message().Interface()
	}
	data, err := jsonOpts.Marshal(msg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
