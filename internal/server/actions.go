package server

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"sync"
	"time"

	"sc-telemetry-bridge/internal/config"
	"sc-telemetry-bridge/internal/pb"
)

type cooldowns struct {
	mu   sync.Mutex
	last map[string]time.Time
}

// reserve starts the cooldown now and returns a func that undoes it, or the time left when still cooling down.
func (c *cooldowns) reserve(name string, cooldown time.Duration) (undo func(), left time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	prev, had := c.last[name]
	if had {
		if left = cooldown - time.Since(prev); left > 0 {
			return nil, left
		}
	}
	c.last[name] = time.Now()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if had {
			c.last[name] = prev
		} else {
			delete(c.last, name)
		}
	}, 0
}

type actionInfo struct {
	Name      string `json:"name"`
	Category  string `json:"category,omitempty"`
	Holdable  bool   `json:"holdable"`
	Available bool   `json:"available"`
	config.ActionRule
}

func (s *Server) listActions(w http.ResponseWriter, r *http.Request) {
	cfg := s.cfg.Get()
	byName := map[string]*actionInfo{}
	if api, err := s.tc.API(); err == nil {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if resp, err := api.ListTriggerableActions(ctx, &pb.ListTriggerableActionsRequest{}); err == nil {
			for _, a := range resp.GetActions() {
				byName[a.GetActionName()] = &actionInfo{Name: a.GetActionName(), Category: a.GetCategory(), Holdable: a.GetHoldable(), Available: true}
			}
		}
	}
	for name, rule := range cfg.Actions {
		if byName[name] == nil {
			byName[name] = &actionInfo{Name: name}
		}
		byName[name].ActionRule = rule
	}
	list := make([]*actionInfo, 0, len(byName))
	for _, a := range byName {
		list = append(list, a)
	}
	slices.SortFunc(list, func(a, b *actionInfo) int {
		return cmp.Or(cmp.Compare(a.Category, b.Category), cmp.Compare(a.Name, b.Name))
	})
	writeJSON(w, http.StatusOK, map[string]any{"actionsEnabled": cfg.ActionsEnabled, "actions": list})
}

type actionResult struct {
	Action  string `json:"action"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

func (s *Server) triggerAction(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	code, res := s.trigger(r.Context(), name)
	res.Action = name
	if r.URL.Query().Get("format") == "text" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(res.Message))
		return
	}
	writeJSON(w, code, res)
}

func (s *Server) trigger(ctx context.Context, name string) (int, actionResult) {
	cfg := s.cfg.Get()
	rule, ok := cfg.Actions[name]
	label := cmp.Or(rule.Label, name)
	switch {
	case !cfg.ActionsEnabled:
		return http.StatusForbidden, actionResult{Status: "disabled", Message: "Viewer actions are turned off right now."}
	case !ok || !rule.Enabled:
		return http.StatusForbidden, actionResult{Status: "not_allowed", Message: "That action isn't available."}
	}

	api, err := s.tc.API()
	frame := s.tc.Latest()
	if err != nil || frame == nil {
		return http.StatusServiceUnavailable, actionResult{Status: "not_connected", Message: "Not connected to Star Citizen right now."}
	}
	if frame.GetGame().GetState() != pb.GameState_GAME_STATE_IN_GAME || frame.GetGame().GetMenuOpen() {
		return http.StatusConflict, actionResult{Status: "not_in_game", Message: "Can't do that right now, not in the 'verse."}
	}

	undo, left := s.cooldowns.reserve(name, time.Duration(rule.CooldownSec)*time.Second)
	if undo == nil {
		return http.StatusTooManyRequests, actionResult{Status: "cooldown", Message: fmt.Sprintf("%s is on cooldown for %ds.", label, int(math.Ceil(left.Seconds())))}
	}

	req := &pb.TriggerGameActionRequest{ActionName: name}
	if rule.HoldMs > 0 {
		req.HoldMs = &rule.HoldMs
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resp, err := api.TriggerGameAction(ctx, req)
	if err != nil {
		undo()
		return http.StatusBadGateway, actionResult{Status: "error", Message: "The game didn't answer: " + err.Error()}
	}

	switch resp.GetStatus() {
	case pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_OK:
		return http.StatusOK, actionResult{Status: "ok", Message: label + " triggered!"}
	case pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_RATE_LIMITED:
		undo()
		return http.StatusTooManyRequests, actionResult{Status: "rate_limited", Message: label + " was used too recently, try again in a moment."}
	case pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_FILTERED, pb.TriggerGameActionStatus_TRIGGER_GAME_ACTION_STATUS_MAP_INACTIVE:
		undo()
		return http.StatusConflict, actionResult{Status: "blocked", Message: "Can't do " + label + " right now."}
	default:
		undo()
		msg := cmp.Or(resp.GetMessage(), resp.GetStatus().String())
		return http.StatusBadGateway, actionResult{Status: "failed", Message: label + " failed: " + msg}
	}
}
