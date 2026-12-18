package server

import (
	"crypto/subtle"
	_ "embed"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/protobuf/reflect/protoreflect"

	"sc-telemetry-bridge/internal/config"
)

var (
	//go:embed ui/overlay.html
	overlayHTML []byte
	//go:embed ui/studio.html
	studioHTML []byte
)

func page(html []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		_, _ = w.Write(html)
	}
}

// overlayKeyOK lets an OBS browser source in with ?key=, for overlay data and the event stream only.
func overlayKeyOK(r *http.Request, cfg config.Config) bool {
	if r.Method != http.MethodGet || !(strings.HasPrefix(r.URL.Path, "/overlay/") || r.URL.Path == "/api/events") {
		return false
	}
	key := r.URL.Query().Get("key")
	return key != "" && subtle.ConstantTimeCompare([]byte(key), []byte(cfg.OverlayKey)) == 1
}

type overlayData struct {
	Kind      string              `json:"kind"`
	Visible   bool                `json:"visible"`
	Lines     []string            `json:"lines"`
	Events    []string            `json:"events,omitempty"`
	Seconds   int                 `json:"seconds,omitempty"`
	Style     config.OverlayStyle `json:"style"`
	LastEvent uint64              `json:"lastEvent"`
}

func (s *Server) getOverlayData(w http.ResponseWriter, r *http.Request) {
	o, ok := s.cfg.Get().Overlays[r.PathValue("name")]
	if !ok {
		http.Error(w, "no such overlay", http.StatusNotFound)
		return
	}
	d := overlayData{Kind: o.Kind, Lines: []string{}, Events: o.Events, Seconds: o.Seconds, Style: o.Style}
	if recent := s.hub.Recent(0); len(recent) > 0 {
		d.LastEvent = recent[len(recent)-1].ID
	}
	frame := s.tc.Latest()
	if o.Kind == "text" && frame != nil {
		d.Visible = true
		if o.ShowIf != "" {
			path, neg := strings.CutPrefix(o.ShowIf, "!")
			d.Visible = truthy(frame.ProtoReflect(), splitPath(path)) != neg
		}
		for _, line := range o.Lines {
			if tp, err := parseTemplate(line); err == nil {
				d.Lines = append(d.Lines, tp.exec(frame))
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, d)
}

// truthy: the field is present and not zero, false, empty or an *_UNSPECIFIED/IDLE/OFF state.
func truthy(m protoreflect.Message, path []string) bool {
	vals, err := resolve(m, path)
	if err != nil || len(vals) == 0 {
		return false
	}
	switch v := vals[0].(type) {
	case bool:
		return v
	case string:
		return v != ""
	case enumVal:
		name := render(v)
		return v.num != 0 && !strings.HasSuffix(name, "_IDLE") && !strings.HasSuffix(name, "_OFF")
	case listVal:
		return v.list.Len() > 0
	}
	if n, ok := num(vals[0]); ok {
		return n != 0
	}
	return true
}

var overlayKinds = map[string]bool{"text": true, "alerts": true}

func validateOverlay(name string, o config.Overlay) error {
	if !textName.MatchString(name) {
		return fmt.Errorf("overlay name %q: use 1-32 of a-z, 0-9, - and _", name)
	}
	if !overlayKinds[o.Kind] {
		return fmt.Errorf("overlay %s: kind must be text or alerts", name)
	}
	for _, l := range o.Lines {
		if _, err := parseTemplate(l); err != nil {
			return fmt.Errorf("overlay %s: %v", name, err)
		}
	}
	if o.ShowIf != "" {
		if err := checkPath(splitPath(strings.TrimPrefix(o.ShowIf, "!"))); err != nil {
			return fmt.Errorf("overlay %s show-if: %v", name, err)
		}
	}
	if o.Seconds < 0 || o.Seconds > 600 || o.Style.Size < 0 || o.Style.Size > 400 {
		return fmt.Errorf("overlay %s: seconds or size out of range", name)
	}
	return nil
}

type fieldInfo struct {
	Path  string `json:"path"`
	Type  string `json:"type"`
	Value string `json:"value,omitempty"`
}

// listFields walks the schema, with current values, so templates can be written without reading protos.
func (s *Server) listFields(w http.ResponseWriter, _ *http.Request) {
	var out []fieldInfo
	frame := s.tc.Latest()
	var walk func(md protoreflect.MessageDescriptor, prefix string)
	walk = func(md protoreflect.MessageDescriptor, prefix string) {
		for i := range md.Fields().Len() {
			fd := md.Fields().Get(i)
			path := prefix + string(fd.Name())
			typ := fd.Kind().String()
			if fd.Enum() != nil {
				typ = "enum"
			}
			if fd.Message() != nil {
				typ = string(fd.Message().Name())
			}
			if fd.IsList() {
				typ = "list of " + typ
			}
			fi := fieldInfo{Path: path, Type: typ}
			if frame != nil && fd.Message() == nil {
				if vals, err := resolve(frame.ProtoReflect(), splitPath(path)); err == nil && len(vals) == 1 {
					fi.Value = render(vals[0])
				}
			}
			out = append(out, fi)
			if fd.Message() != nil {
				sep := "."
				if fd.IsList() {
					sep = ".*."
				}
				walk(fd.Message(), path+sep)
			}
		}
	}
	walk(frameDesc, "")
	writeJSON(w, http.StatusOK, out)
}
