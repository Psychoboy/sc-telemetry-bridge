package server

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"sc-telemetry-bridge/internal/config"
	"sc-telemetry-bridge/internal/demo"
	"sc-telemetry-bridge/internal/events"
	"sc-telemetry-bridge/internal/telemetry"
)

func setup(t *testing.T, pass string) (*telemetry.Client, *config.Store, http.Handler) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	addr, err := demo.Start(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = cfg.Update(func(c *config.Config) { c.GameAddress = addr; c.Passphrase = pass })
	tc := telemetry.New(cfg.Get)
	hub := events.NewHub()
	tc.OnFrame = hub.OnFrame
	go tc.Run(ctx)
	return tc, cfg, New(cfg, tc, hub)
}

func waitFor(t *testing.T, tc *telemetry.Client, want telemetry.State) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for tc.Status().State != want {
		if time.Now().After(deadline) {
			t.Fatalf("state %q, want %q", tc.Status().State, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func get(h http.Handler, path, remote, token string) (int, string) {
	return do(h, http.MethodGet, path, remote, token)
}

func do(h http.Handler, method, path, remote, token string) (int, string) {
	req := httptest.NewRequest(method, path, nil)
	req.RemoteAddr = remote
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	body, _ := io.ReadAll(rec.Body)
	return rec.Code, string(body)
}

const local, lan = "127.0.0.1:5000", "192.168.1.20:5000"

func TestStateAndTexts(t *testing.T) {
	tc, _, h := setup(t, demo.Passphrase)
	waitFor(t, tc, telemetry.StateConnected)

	cases := map[string]string{
		"/api/text/location": "Lorville, Hurston, Stanton (armistice zone)",
		"/api/text/ship":     "RSI Aurora Mk I MR",
		"/api/text/qt":       "Not in quantum travel.",
	}
	for path, want := range cases {
		if code, body := get(h, path, local, ""); code != 200 || body != want {
			t.Errorf("%s = %d %q, want %q", path, code, body, want)
		}
	}
	if code, body := get(h, "/api/state/vehicle", local, ""); code != 200 || !strings.Contains(body, `"name":"RSI Aurora Mk I MR"`) {
		t.Errorf("vehicle state = %d %s", code, body)
	}
	if code, _ := get(h, "/api/state/turret", local, ""); code != 404 {
		t.Errorf("absent part = %d, want 404", code)
	}
	if code, _ := get(h, "/api/state/nope", local, ""); code != 404 {
		t.Errorf("unknown part = %d, want 404", code)
	}
}

func TestAuth(t *testing.T) {
	_, cfg, h := setup(t, demo.Passphrase)
	token := cfg.Get().APIToken

	if code, _ := get(h, "/api/status", lan, ""); code != 401 {
		t.Errorf("no token = %d, want 401", code)
	}
	if code, _ := get(h, "/api/status", lan, "wrong"); code != 401 {
		t.Errorf("wrong token = %d, want 401", code)
	}
	if code, _ := get(h, "/api/status", lan, token); code != 200 {
		t.Errorf("token = %d, want 200", code)
	}
	if code, _ := get(h, "/api/text/ship?token="+token, lan, ""); code != 200 {
		t.Errorf("token in URL = %d, want 200", code)
	}
	if code, _ := get(h, "/api/text/ship?token=wrong", lan, ""); code != 401 {
		t.Errorf("wrong token in URL = %d, want 401", code)
	}
	if code, _ := get(h, "/api/config?token="+token, lan, ""); code != 403 {
		t.Errorf("token in URL opened settings: %d, want 403", code)
	}
	if own := lanAddresses(); len(own) > 0 {
		if code, _ := get(h, "/api/status", net.JoinHostPort(own[0], "5000"), ""); code != 200 {
			t.Errorf("own address %s without token = %d, want 200", own[0], code)
		}
	}
	_ = cfg.Update(func(c *config.Config) { c.AllowedIPs = []string{"192.168.1.10"} })
	if code, _ := get(h, "/api/status", lan, token); code != 403 {
		t.Errorf("ip not allowed = %d, want 403", code)
	}
}

func TestBadPassphrase(t *testing.T) {
	tc, cfg, h := setup(t, "wrong")
	waitFor(t, tc, telemetry.StateAuthFailed)
	if _, body := get(h, "/api/text/location", local, ""); body != "Not connected to Star Citizen right now." {
		t.Errorf("disconnected text = %q", body)
	}

	_ = cfg.Update(func(c *config.Config) { c.Passphrase = demo.Passphrase })
	tc.Reconnect()
	waitFor(t, tc, telemetry.StateConnected)
}

func TestActions(t *testing.T) {
	tc, cfg, h := setup(t, demo.Passphrase)
	waitFor(t, tc, telemetry.StateConnected)
	post := func(name string) (int, string) {
		return do(h, http.MethodPost, "/api/actions/"+name+"?format=text", local, "")
	}

	if code, body := post("v_toggle_landing_system"); code != 403 || body != "That action isn't available." {
		t.Errorf("not allowlisted = %d %q", code, body)
	}

	_ = cfg.Update(func(c *config.Config) {
		c.Actions["v_toggle_landing_system"] = config.ActionRule{Enabled: true, CooldownSec: 30, Label: "Landing gear"}
		c.Actions["v_master_mode_set_scm"] = config.ActionRule{Enabled: true}
		c.Actions["v_invoke_ping"] = config.ActionRule{Enabled: true, HoldMs: 500}
		c.Actions["v_ifcs_reset_gmeter_max"] = config.ActionRule{Enabled: true, HoldMs: 500}
	})
	if code, body := post("v_toggle_landing_system"); code != 200 || body != "Landing gear triggered!" {
		t.Errorf("allowed = %d %q", code, body)
	}
	if code, body := post("v_toggle_landing_system"); code != 429 || body != "Landing gear is on cooldown for 30s." {
		t.Errorf("cooldown = %d %q", code, body)
	}
	if code, _ := post("v_invoke_ping"); code != 200 {
		t.Errorf("holdable with hold = %d", code)
	}
	if code, body := post("v_ifcs_reset_gmeter_max"); code != 502 || !strings.Contains(body, "HOLD_NOT_ALLOWED") {
		t.Errorf("hold on non-holdable = %d %q", code, body)
	}

	if code, _ := post("v_master_mode_set_scm"); code != 200 {
		t.Errorf("no cooldown first = %d", code)
	}
	code, body := do(h, http.MethodPost, "/api/actions/v_master_mode_set_scm", local, "")
	if code != 429 || !strings.Contains(body, `"status":"rate_limited"`) {
		t.Errorf("game rate limit = %d %s", code, body)
	}

	_ = cfg.Update(func(c *config.Config) { c.ActionsEnabled = false })
	if code, body := post("v_invoke_ping"); code != 403 || body != "Viewer actions are turned off right now." {
		t.Errorf("kill switch = %d %q", code, body)
	}

	code, body = get(h, "/api/actions", local, "")
	if code != 200 || !strings.Contains(body, `"name":"v_invoke_ping","category":"spaceship_radar","holdable":true,"available":true,"enabled":true`) {
		t.Errorf("list = %d %s", code, body)
	}
}

func patch(h http.Handler, body, remote string) (int, string) {
	req := httptest.NewRequest(http.MethodPatch, "/api/config", strings.NewReader(body))
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestSettings(t *testing.T) {
	tc, cfg, h := setup(t, "wrong")
	waitFor(t, tc, telemetry.StateAuthFailed)
	token := cfg.Get().APIToken

	if code, body := get(h, "/", lan, ""); code != 200 || !strings.Contains(body, "<title>SC Telemetry Bridge</title>") {
		t.Errorf("page without token = %d", code)
	}
	if code, _ := get(h, "/api/config", lan, token); code != 403 {
		t.Errorf("remote config read = %d, want 403", code)
	}
	if code, _ := patch(h, `{"actionsEnabled":false}`, lan); code != 401 {
		t.Errorf("remote config write without token = %d, want 401", code)
	}

	code, body := patch(h, `{"passphrase":"`+demo.Passphrase+`","apiToken":"mine","actions":{"v_invoke_ping":{"enabled":true,"cooldownSec":10}}}`, local)
	if code != 200 || !strings.Contains(body, `"v_invoke_ping":{"enabled":true,"cooldownSec":10}`) {
		t.Fatalf("patch = %d %s", code, body)
	}
	waitFor(t, tc, telemetry.StateConnected)
	if c := cfg.Get(); c.APIToken != token || c.Port != 8742 {
		t.Errorf("patch changed token or untouched fields: %+v", c)
	}

	if code, _ := patch(h, `{"actions":{"v_invoke_ping":null}}`, local); code != 200 || len(cfg.Get().Actions) != 0 {
		t.Errorf("rule removal = %d, %v", code, cfg.Get().Actions)
	}
	for _, bad := range []string{`{"port":0}`, `{"allowedIps":["nope"]}`, `{"gameAddress":"x"}`, `{"bogus":1}`, `{"actions":{"a/b":{"enabled":true}}}`} {
		if code, _ := patch(h, bad, local); code != 400 {
			t.Errorf("%s = %d, want 400", bad, code)
		}
	}
	if code, body := patch(h, `{"port":9000}`, local); code != 200 || !strings.Contains(body, `"restartNeeded":true`) {
		t.Errorf("port change = %d %s", code, body)
	}

	if code, _ := do(h, http.MethodPost, "/api/config/token", local, ""); code != 200 || cfg.Get().APIToken == token {
		t.Errorf("new token = %d", code)
	}
}

func TestEventStream(t *testing.T) {
	cfg, err := config.Load(filepath.Join(t.TempDir(), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	hub := events.NewHub()
	srv := httptest.NewServer(New(cfg, telemetry.New(cfg.Get), hub))
	defer srv.Close()
	hub.Publish(events.Event{Type: "dead", Text: "Pilot died!"})
	hub.Publish(events.Event{Type: "respawn", Text: "Pilot respawned."})

	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	req.Header.Set("Last-Event-ID", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content type %q", ct)
	}
	r := bufio.NewReader(resp.Body)
	next := func() string {
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "data: ") {
				return line
			}
		}
	}
	if l := next(); !strings.Contains(l, `"id":2,`) || !strings.Contains(l, `"type":"respawn"`) {
		t.Errorf("backlog after id 1: %s", l)
	}
	hub.Publish(events.Event{Type: "crimestat", Text: "CrimeStat 1!"})
	if l := next(); !strings.Contains(l, `"id":3,`) || !strings.Contains(l, `"text":"CrimeStat 1!"`) {
		t.Errorf("live: %s", l)
	}

	if code, body := get(New(cfg, telemetry.New(cfg.Get), hub), "/api/events/recent?since=2", local, ""); code != 200 || !strings.HasPrefix(body, `[{"id":3,`) {
		t.Errorf("recent = %d %s", code, body)
	}
}

func TestOverlays(t *testing.T) {
	tc, cfg, h := setup(t, demo.Passphrase)
	waitFor(t, tc, telemetry.StateConnected)
	key := cfg.Get().OverlayKey
	if len(key) != 16 {
		t.Fatalf("overlay key %q", key)
	}

	code, _ := patch(h, `{"overlays":{
		"loc":{"kind":"text","lines":["📍 {actor.state.location.hierarchy.-1.display_name}","{actor.state.player_name}"],"style":{"size":30}},
		"qt":{"kind":"text","lines":["{vehicle.state.quantum_travel.eta_seconds|dur}"],"showIf":"vehicle.state.quantum_travel.eta_seconds"},
		"ship":{"kind":"text","lines":["{vehicle.state.name}"],"showIf":"!vehicle.state.flight.state.is_landed"},
		"pop":{"kind":"alerts","events":["qt_start"],"seconds":5}}}`, local)
	if code != 200 {
		t.Fatalf("save overlays = %d", code)
	}

	if code, body := get(h, "/overlay/loc", lan, ""); code != 200 || !strings.Contains(body, "<title>Overlay</title>") {
		t.Errorf("overlay page = %d", code)
	}
	if code, _ := get(h, "/studio", lan, ""); code != 200 {
		t.Errorf("studio page = %d", code)
	}
	if code, _ := get(h, "/overlay/loc/data", lan, ""); code != 401 {
		t.Errorf("data without key = %d, want 401", code)
	}
	code, body := get(h, "/overlay/loc/data?key="+key, lan, "")
	if code != 200 || !strings.Contains(body, `"visible":true,"lines":["📍 Lorville","DemoPilot"]`) || !strings.Contains(body, `"size":30`) {
		t.Errorf("data = %d %s", code, body)
	}
	if _, body := get(h, "/overlay/qt/data?key="+key, lan, ""); !strings.Contains(body, `"visible":false`) {
		t.Errorf("qt overlay shown while parked: %s", body)
	}
	if _, body := get(h, "/overlay/ship/data?key="+key, lan, ""); !strings.Contains(body, `"visible":false`) {
		t.Errorf("!is_landed overlay shown while landed: %s", body)
	}
	if code, _ := get(h, "/overlay/nope/data?key="+key, lan, ""); code != 404 {
		t.Errorf("missing overlay = %d", code)
	}

	for _, path := range []string{"/api/state", "/api/text/location", "/api/config", "/api/actions"} {
		if code, _ := get(h, path+"?key="+key, lan, ""); code != 401 {
			t.Errorf("overlay key opened %s: %d", path, code)
		}
	}
	if code, _ := do(h, http.MethodPost, "/api/actions/v_invoke_ping?key="+key, lan, ""); code != 401 {
		t.Errorf("overlay key triggered an action: %d", code)
	}

	for _, bad := range []string{`{"overlays":{"x":{"kind":"video"}}}`, `{"overlays":{"Bad Name":{"kind":"text"}}}`,
		`{"overlays":{"x":{"kind":"text","lines":["{nope}"]}}}`, `{"overlays":{"x":{"kind":"text","showIf":"vehicle.nope"}}}`} {
		if code, _ := patch(h, bad, local); code != 400 {
			t.Errorf("%s = %d, want 400", bad, code)
		}
	}
	if code, _ := patch(h, `{"overlayKey":"mine"}`, local); code != 200 || cfg.Get().OverlayKey != key {
		t.Errorf("overlay key changed through PATCH")
	}
	if code, body := get(h, "/api/fields", local, ""); code != 200 || !strings.Contains(body, `{"path":"actor.state.player_name","type":"string","value":"DemoPilot"}`) {
		t.Errorf("fields = %d", code)
	}
}
