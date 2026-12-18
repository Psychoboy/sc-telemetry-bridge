package server

import (
	"cmp"
	"errors"
	"net/http"
	"slices"
	"strings"

	"sc-telemetry-bridge/internal/pb"
)

const notConnected = "Not connected to Star Citizen right now."

func writeText(w http.ResponseWriter, code int, s string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(code)
	_, _ = w.Write([]byte(s))
}

// textFunc finds a named text: a custom template from the config first, then a built-in.
func (s *Server) textFunc(name string) (func(*pb.TelemetryStreamResponse) string, error) {
	if t, ok := s.cfg.Get().Texts[name]; ok {
		tp, err := parseTemplate(t)
		if err != nil {
			return nil, err
		}
		return tp.exec, nil
	}
	if fn, ok := texts[name]; ok {
		return fn, nil
	}
	return nil, errors.New("Unknown text: " + name)
}

func (s *Server) getText(w http.ResponseWriter, r *http.Request) {
	fn, err := s.textFunc(r.PathValue("name"))
	if err != nil {
		writeText(w, http.StatusNotFound, err.Error())
		return
	}
	s.reply(w, fn)
}

// getTemplateText fills the template in ?t=, e.g. ?t=Wallet: {actor.state.uec_balance|num} aUEC
func (s *Server) getTemplateText(w http.ResponseWriter, r *http.Request) {
	tp, err := parseTemplate(r.URL.Query().Get("t"))
	if err != nil {
		writeText(w, http.StatusBadRequest, err.Error())
		return
	}
	s.reply(w, tp.exec)
}

func (s *Server) reply(w http.ResponseWriter, fn func(*pb.TelemetryStreamResponse) string) {
	frame := s.tc.Latest()
	if frame == nil {
		writeText(w, http.StatusOK, notConnected)
		return
	}
	writeText(w, http.StatusOK, fn(frame))
}

type textInfo struct {
	Name     string `json:"name"`
	Custom   bool   `json:"custom"`
	Template string `json:"template,omitempty"`
	Text     string `json:"text"`
}

func (s *Server) listTexts(w http.ResponseWriter, _ *http.Request) {
	frame := s.tc.Latest()
	run := func(fn func(*pb.TelemetryStreamResponse) string) string {
		if frame == nil {
			return notConnected
		}
		return fn(frame)
	}
	custom := s.cfg.Get().Texts
	var list []textInfo
	for name, t := range custom {
		info := textInfo{Name: name, Custom: true, Template: t}
		if tp, err := parseTemplate(t); err != nil {
			info.Text = err.Error()
		} else {
			info.Text = run(tp.exec)
		}
		list = append(list, info)
	}
	for name, fn := range texts {
		if _, ok := custom[name]; !ok {
			list = append(list, textInfo{Name: name, Text: run(fn)})
		}
	}
	slices.SortFunc(list, func(a, b textInfo) int { return cmp.Compare(a.Name, b.Name) })
	writeJSON(w, http.StatusOK, list)
}

// getValue returns one field as plain text, e.g. /api/value/actor/state/uec_balance. Messages and lists come
// back as JSON. ?default= is returned (200) when the field is not available.
func (s *Server) getValue(w http.ResponseWriter, r *http.Request) {
	segs := splitPath(r.PathValue("path"))
	if err := checkPath(segs); err != nil {
		writeText(w, http.StatusNotFound, err.Error())
		return
	}
	frame := s.tc.Latest()
	def, hasDef := r.URL.Query()["default"]
	if frame == nil {
		writeText(w, http.StatusServiceUnavailable, notConnected)
		return
	}
	vals, err := resolve(frame.ProtoReflect(), segs)
	if err != nil {
		if hasDef {
			writeText(w, http.StatusOK, def[0])
			return
		}
		writeText(w, http.StatusNotFound, strings.Join(segs, ".")+" is "+err.Error())
		return
	}
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = render(v)
	}
	writeText(w, http.StatusOK, strings.Join(parts, "\n"))
}
