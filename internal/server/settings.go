package server

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"sc-telemetry-bridge/internal/config"
)

//go:embed ui/index.html
var indexHTML []byte

// localOnly keeps settings on the game PC: the bot's token must not be able to widen what it may do.
func localOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isLocal(r) {
			http.Error(w, "settings can only be changed on the game PC", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

// isLocal: the request comes from this PC, through localhost or one of its own addresses (a LAN host can't
// fake those and still get a reply).
func isLocal(r *http.Request) bool {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || slices.ContainsFunc(ownIPs(), ip.Equal))
}

var ownCache struct {
	sync.Mutex
	ips []net.IP
	at  time.Time
}

// ownIPs lists this PC's addresses, refreshed every 30s (looking them up is slow on Windows).
func ownIPs() []net.IP {
	ownCache.Lock()
	defer ownCache.Unlock()
	if time.Since(ownCache.at) > 30*time.Second {
		ownCache.ips = ownCache.ips[:0]
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				ownCache.ips = append(ownCache.ips, n.IP)
			}
		}
		ownCache.at = time.Now()
	}
	return ownCache.ips
}

type configView struct {
	config.Config
	LANAddresses  []string `json:"lanAddresses"`
	RestartNeeded bool     `json:"restartNeeded"`
}

func (s *Server) view() configView {
	c := s.cfg.Get()
	v := configView{Config: c, LANAddresses: lanAddresses(), RestartNeeded: c.Bind != s.listen.Bind || c.Port != s.listen.Port}
	if v.AllowedIPs == nil {
		v.AllowedIPs = []string{}
	}
	return v
}

func (s *Server) getConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.view())
}

// patchConfig applies the fields present in the body; a rule set to null is removed.
func (s *Server) patchConfig(w http.ResponseWriter, r *http.Request) {
	old := s.cfg.Get()
	c := s.cfg.Get()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		http.Error(w, "bad settings: "+err.Error(), http.StatusBadRequest)
		return
	}
	c.APIToken, c.OverlayKey = old.APIToken, old.OverlayKey
	if err := validate(&c); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.cfg.Update(func(x *config.Config) { *x = c }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if c.GameAddress != old.GameAddress || c.Passphrase != old.Passphrase {
		s.tc.Reconnect()
	}
	writeJSON(w, http.StatusOK, s.view())
}

func (s *Server) newToken(w http.ResponseWriter, _ *http.Request) {
	if err := s.cfg.Update(func(c *config.Config) { c.APIToken = config.NewToken() }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.view())
}

func (s *Server) newOverlayKey(w http.ResponseWriter, _ *http.Request) {
	if err := s.cfg.Update(func(c *config.Config) { c.OverlayKey = config.NewToken()[:16] }); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, s.view())
}

func validate(c *config.Config) error {
	for name, o := range c.Overlays {
		if o.Kind == "" {
			delete(c.Overlays, name)
		} else if err := validateOverlay(name, o); err != nil {
			return err
		}
	}
	if c.Port < 1 || c.Port > 65535 {
		return fmt.Errorf("port must be 1-65535")
	}
	if net.ParseIP(c.Bind) == nil {
		return fmt.Errorf("bind must be an IP address, e.g. 0.0.0.0")
	}
	if _, _, err := net.SplitHostPort(c.GameAddress); err != nil {
		return fmt.Errorf("game address must be host:port")
	}
	for _, ip := range c.AllowedIPs {
		if net.ParseIP(ip) == nil {
			return fmt.Errorf("allowed IP %q is not an IP address", ip)
		}
	}
	for name, t := range c.Texts {
		switch {
		case t == "":
			delete(c.Texts, name)
		case !textName.MatchString(name):
			return fmt.Errorf("text name %q: use 1-32 of a-z, 0-9, - and _", name)
		default:
			if _, err := parseTemplate(t); err != nil {
				return fmt.Errorf("text %s: %v", name, err)
			}
		}
	}
	for name, rule := range c.Actions {
		switch {
		case rule == (config.ActionRule{}):
			delete(c.Actions, name)
		case name == "" || strings.ContainsAny(name, "/?#% "):
			return fmt.Errorf("%q is not an action name", name)
		case rule.CooldownSec < 0:
			return fmt.Errorf("%s: cooldown can't be negative", name)
		}
	}
	return nil
}

var textName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// lanAddresses lists this PC's IPv4 addresses, home-network ones (192.168.x) first.
func lanAddresses() []string {
	addrs, _ := net.InterfaceAddrs()
	var out []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() && n.IP.String() != "10.255.255.254" {
			out = append(out, n.IP.String())
		}
	}
	rank := func(ip string) int {
		switch {
		case strings.HasPrefix(ip, "192.168."):
			return 0
		case strings.HasPrefix(ip, "10."):
			return 1
		case net.ParseIP(ip).IsPrivate():
			return 2
		}
		return 3
	}
	slices.SortStableFunc(out, func(a, b string) int { return rank(a) - rank(b) })
	return out
}
