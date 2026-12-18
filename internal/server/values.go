package server

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/reflect/protoreflect"

	"sc-telemetry-bridge/internal/pb"
)

// Field paths name proto fields (as in /api/state) separated by dots or slashes. A list takes an index
// (negative counts from the end) or * for every element.

var (
	frameDesc       = (&pb.TelemetryStreamResponse{}).ProtoReflect().Descriptor()
	errNotAvailable = errors.New("not available right now")
)

type enumVal struct {
	num  protoreflect.EnumNumber
	desc protoreflect.EnumDescriptor
}

type listVal struct {
	list protoreflect.List
	fd   protoreflect.FieldDescriptor
}

func splitPath(p string) []string {
	return strings.FieldsFunc(p, func(r rune) bool { return r == '.' || r == '/' })
}

// checkPath validates a path against the schema, so a typo is caught when a template is saved.
func checkPath(segs []string) error {
	md := frameDesc
	for i := 0; i < len(segs); i++ {
		if md == nil {
			return fmt.Errorf("%s has no field %q", strings.Join(segs[:i], "."), segs[i])
		}
		fd := md.Fields().ByName(protoreflect.Name(segs[i]))
		if fd == nil {
			return fmt.Errorf("unknown field %q in %s", segs[i], strings.Join(segs[:i+1], "."))
		}
		if fd.IsList() && i+1 < len(segs) {
			i++
			if _, err := strconv.Atoi(segs[i]); err != nil && segs[i] != "*" {
				return fmt.Errorf("%s is a list: use an index or *", strings.Join(segs[:i], "."))
			}
		}
		md = fd.Message()
	}
	return nil
}

// resolve returns the values at path: one, or several through *.
func resolve(m protoreflect.Message, segs []string) ([]any, error) {
	if len(segs) == 0 {
		return []any{m}, nil
	}
	fd := m.Descriptor().Fields().ByName(protoreflect.Name(segs[0]))
	if fd == nil {
		return nil, fmt.Errorf("unknown field %q", segs[0])
	}
	if (fd.Message() != nil || fd.HasPresence()) && !fd.IsList() && !m.Has(fd) {
		return nil, errNotAvailable
	}
	v := m.Get(fd)
	switch {
	case fd.IsList():
		list := v.List()
		if len(segs) == 1 {
			return []any{listVal{list, fd}}, nil
		}
		var idx []int
		if segs[1] == "*" {
			for i := range list.Len() {
				idx = append(idx, i)
			}
		} else {
			i, err := strconv.Atoi(segs[1])
			if err != nil {
				return nil, fmt.Errorf("%s is a list: use an index or *", fd.Name())
			}
			if i < 0 {
				i += list.Len()
			}
			if i < 0 || i >= list.Len() {
				return nil, errNotAvailable
			}
			idx = []int{i}
		}
		var out []any
		for _, i := range idx {
			if fd.Message() == nil {
				if len(segs) > 2 {
					return nil, fmt.Errorf("%s has no fields", fd.Name())
				}
				out = append(out, scalar(fd, list.Get(i)))
				continue
			}
			sub, err := resolve(list.Get(i).Message(), segs[2:])
			if errors.Is(err, errNotAvailable) {
				continue
			}
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		if len(out) == 0 {
			return nil, errNotAvailable
		}
		return out, nil
	case fd.Message() != nil:
		return resolve(v.Message(), segs[1:])
	case len(segs) > 1:
		return nil, fmt.Errorf("%s has no fields", fd.Name())
	default:
		return []any{scalar(fd, v)}, nil
	}
}

func scalar(fd protoreflect.FieldDescriptor, v protoreflect.Value) any {
	switch fd.Kind() {
	case protoreflect.EnumKind:
		return enumVal{v.Enum(), fd.Enum()}
	case protoreflect.FloatKind:
		return float32(v.Float())
	case protoreflect.DoubleKind:
		return v.Float()
	}
	return v.Interface()
}

func render(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float32:
		return strconv.FormatFloat(float64(v), 'f', -1, 32)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case enumVal:
		if ev := v.desc.Values().ByNumber(v.num); ev != nil {
			return string(ev.Name())
		}
		return strconv.Itoa(int(v.num))
	case protoreflect.Message:
		b, _ := protojson.MarshalOptions{UseProtoNames: true}.Marshal(v.Interface())
		return string(b)
	case listVal:
		parts := make([]string, v.list.Len())
		for i := range parts {
			if v.fd.Message() != nil {
				parts[i] = render(v.list.Get(i).Message())
			} else if s := scalar(v.fd, v.list.Get(i)); isNum(s) || isBool(s) {
				parts[i] = render(s)
			} else {
				parts[i] = strconv.Quote(render(s))
			}
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	return fmt.Sprint(v)
}

func isNum(v any) bool {
	_, ok := num(v)
	return ok
}

func isBool(v any) bool { _, ok := v.(bool); return ok }

func num(v any) (float64, bool) {
	switch v := v.(type) {
	case float32:
		return float64(v), true
	case float64:
		return v, true
	case int32:
		return float64(v), true
	case int64:
		return float64(v), true
	case uint32:
		return float64(v), true
	case uint64:
		return float64(v), true
	}
	return 0, false
}

// gauge reads a Gauge message (current/max) as a 0-1 ratio.
func gauge(v any) (float64, bool) {
	m, ok := v.(protoreflect.Message)
	if !ok {
		return 0, false
	}
	cur, max := m.Descriptor().Fields().ByName("current"), m.Descriptor().Fields().ByName("max")
	if cur == nil || max == nil || m.Get(max).Float() == 0 {
		return 0, false
	}
	return m.Get(cur).Float() / m.Get(max).Float(), true
}

// prettyEnum turns VEHICLE_MASTER_MODE_SCM into "SCM" and ACTOR_LOCOMOTION_STATE_ON_FOOT into "On foot".
func prettyEnum(v enumVal) string {
	ev := v.desc.Values().ByNumber(v.num)
	if ev == nil {
		return ""
	}
	prefix := string(v.desc.Values().Get(0).Name())
	prefix = prefix[:strings.LastIndex(prefix, "_")+1] // ..._UNSPECIFIED
	s := strings.TrimPrefix(string(ev.Name()), prefix)
	if len(s) <= 4 && !strings.Contains(s, "_") {
		return s
	}
	s = strings.ToLower(strings.ReplaceAll(s, "_", " "))
	return strings.ToUpper(s[:1]) + s[1:]
}

func thousands(n int64) string {
	s := strconv.FormatInt(max(n, -n), 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if n < 0 {
		return "-" + s
	}
	return s
}

func distance(m float64) string {
	switch {
	case m < 1000:
		return fmt.Sprintf("%d m", int(math.Round(m)))
	case m < 100_000:
		return fmt.Sprintf("%.1f km", m/1000)
	default:
		return thousands(int64(math.Round(m/1000))) + " km"
	}
}

var filters = map[string]func(vals []any, arg string) []any{
	"pretty": each(func(v any) any {
		switch v := v.(type) {
		case enumVal:
			return prettyEnum(v)
		case bool:
			return map[bool]string{true: "yes", false: "no"}[v]
		}
		return v
	}),
	"onoff": each(func(v any) any {
		if b, ok := v.(bool); ok {
			return map[bool]string{true: "on", false: "off"}[b]
		}
		return v
	}),
	"pct": each(func(v any) any {
		r, ok := gauge(v)
		if !ok {
			if r, ok = num(v); !ok {
				return v
			}
		}
		return fmt.Sprintf("%d%%", int(math.Round(r*100)))
	}),
	"round": func(vals []any, arg string) []any {
		places, _ := strconv.Atoi(arg)
		return each(func(v any) any {
			if f, ok := num(v); ok {
				return strconv.FormatFloat(f, 'f', places, 64)
			}
			return v
		})(vals, "")
	},
	"num": each(func(v any) any {
		if f, ok := num(v); ok {
			return thousands(int64(math.Round(f)))
		}
		return v
	}),
	"dur": each(func(v any) any {
		if f, ok := num(v); ok {
			return duration(float32(f))
		}
		return v
	}),
	"dist": each(func(v any) any {
		if f, ok := num(v); ok {
			return distance(f)
		}
		return v
	}),
	"upper": each(func(v any) any { return strings.ToUpper(render(v)) }),
	"lower": each(func(v any) any { return strings.ToLower(render(v)) }),
	"first": func(vals []any, _ string) []any { return vals[:min(1, len(vals))] },
	"last":  func(vals []any, _ string) []any { return vals[max(0, len(vals)-1):] },
	"reverse": func(vals []any, _ string) []any {
		out := slices.Clone(vals)
		slices.Reverse(out)
		return out
	},
	"count": func(vals []any, _ string) []any {
		if len(vals) == 1 {
			if l, ok := vals[0].(listVal); ok {
				return []any{int64(l.list.Len())}
			}
		}
		return []any{int64(len(vals))}
	},
	"join": func(vals []any, arg string) []any {
		parts := make([]string, len(vals))
		for i, v := range vals {
			parts[i] = render(v)
		}
		return []any{strings.Join(parts, arg)}
	},
}

func each(fn func(any) any) func([]any, string) []any {
	return func(vals []any, _ string) []any {
		out := make([]any, len(vals))
		for i, v := range vals {
			out[i] = fn(v)
		}
		return out
	}
}

// A template is text with {path|filter|filter:arg} placeholders. "or:text" gives the text when the value is
// missing or empty; without it a missing value is left blank.
type template struct {
	text  []string // len(holes)+1 pieces around the holes
	holes []hole
}

type hole struct {
	path    []string
	filters [][2]string
	or      string
}

var holeRE = regexp.MustCompile(`\{([^{}]*)\}`)

func parseTemplate(t string) (*template, error) {
	tp := &template{}
	last := 0
	for _, m := range holeRE.FindAllStringSubmatchIndex(t, -1) {
		tp.text = append(tp.text, t[last:m[0]])
		last = m[1]
		parts := strings.Split(t[m[2]:m[3]], "|")
		h := hole{path: splitPath(strings.TrimSpace(parts[0]))}
		if len(h.path) == 0 {
			return nil, fmt.Errorf("empty placeholder {}")
		}
		if err := checkPath(h.path); err != nil {
			return nil, err
		}
		for _, f := range parts[1:] {
			name, arg, _ := strings.Cut(f, ":")
			name = strings.TrimSpace(name)
			if name == "or" {
				h.or = arg
				continue
			}
			if filters[name] == nil {
				return nil, fmt.Errorf("unknown filter %q (have: or, %s)", name, filterNames())
			}
			h.filters = append(h.filters, [2]string{name, arg})
		}
		tp.holes = append(tp.holes, h)
	}
	tp.text = append(tp.text, t[last:])
	return tp, nil
}

func filterNames() string {
	var names []string
	for n := range filters {
		names = append(names, n)
	}
	slices.Sort(names)
	return strings.Join(names, ", ")
}

func (tp *template) exec(f *pb.TelemetryStreamResponse) string {
	var b strings.Builder
	for i, h := range tp.holes {
		b.WriteString(tp.text[i])
		var s string
		if vals, err := resolve(f.ProtoReflect(), h.path); err == nil {
			for _, fl := range h.filters {
				vals = filters[fl[0]](vals, fl[1])
			}
			parts := make([]string, len(vals))
			for i, v := range vals {
				parts[i] = render(v)
			}
			s = strings.Join(parts, ", ")
		}
		if s == "" {
			s = h.or
		}
		b.WriteString(s)
	}
	b.WriteString(tp.text[len(tp.holes)])
	return b.String()
}
