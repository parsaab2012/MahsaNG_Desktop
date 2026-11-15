// Package hysteria turns hysteria2:// and hy2:// share links into a client
// configuration for the official Hysteria 2 CLI.
//
// The package is intentionally standalone (standard library only) so it can be
// reviewed and tested without touching the rest of the application.
package hysteria

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// DefaultPort is used when the link carries no port.
const DefaultPort = "443"

// Options is the subset of a Hysteria 2 share link that the client needs.
type Options struct {
	Name         string // display name (URI fragment), may be empty
	Host         string // hostname or IP, IPv6 without brackets
	PortSpec     string // "443" or a hopping spec such as "443,5000-6000"
	Auth         string // password, or "user:pass"; may be empty
	SNI          string
	Insecure     bool
	PinSHA256    string // passed through exactly as given in the link
	ObfsType     string // "" or "salamander"
	ObfsPassword string
}

// Server returns the value of the client's "server" field.
func (o Options) Server() string {
	host := o.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + o.PortSpec
}

// ParseURI parses a hysteria2:// or hy2:// link.
//
// net/url is not used for the authority part because it rejects port lists
// such as "443,5000-6000". The auth part is decoded with PathUnescape, never
// QueryUnescape: a literal "+" in a password must stay "+" (Hysteria itself
// fixed this exact bug in v2.9.3).
func ParseURI(link string) (Options, error) {
	rest, ok := cutScheme(strings.TrimSpace(link))
	if !ok {
		return Options{}, errors.New("hysteria: link must start with hysteria2:// or hy2://")
	}

	var o Options

	if i := strings.IndexByte(rest, '#'); i >= 0 {
		name := rest[i+1:]
		if dec, err := url.PathUnescape(name); err == nil {
			name = dec
		}
		o.Name = name
		rest = rest[:i]
	}

	var rawQuery string
	if i := strings.IndexByte(rest, '?'); i >= 0 {
		rawQuery = rest[i+1:]
		rest = rest[:i]
	}

	authority := rest
	if i := strings.IndexByte(authority, '/'); i >= 0 {
		authority = authority[:i]
	}

	hostPort := authority
	if i := strings.LastIndexByte(authority, '@'); i >= 0 {
		auth, err := url.PathUnescape(authority[:i])
		if err != nil {
			return Options{}, fmt.Errorf("hysteria: invalid auth encoding: %w", err)
		}
		o.Auth = auth
		hostPort = authority[i+1:]
	}

	host, ports, err := splitHostPorts(hostPort)
	if err != nil {
		return Options{}, err
	}
	if ports == "" {
		ports = DefaultPort
	}
	ports, err = normalizePortSpec(ports)
	if err != nil {
		return Options{}, err
	}
	o.Host = host
	o.PortSpec = ports

	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		return Options{}, fmt.Errorf("hysteria: invalid query: %w", err)
	}

	// "mport" is a third-party extension (v2rayN, sing-box and others) that
	// carries extra hopping ports next to the main one.
	if mp := q.Get("mport"); mp != "" {
		extra, err := normalizePortSpec(mp)
		if err != nil {
			return Options{}, err
		}
		o.PortSpec += "," + extra
	}

	o.SNI = q.Get("sni")

	o.Insecure, err = parseBoolParam(q.Get("insecure"))
	if err != nil {
		return Options{}, fmt.Errorf("hysteria: invalid insecure value: %w", err)
	}

	if pin := q.Get("pinSHA256"); pin != "" {
		if !validPin(pin) {
			return Options{}, errors.New("hysteria: pinSHA256 must be 64 hex characters (':' and '-' separators allowed)")
		}
		o.PinSHA256 = pin
	}

	switch strings.ToLower(q.Get("obfs")) {
	case "":
		// no obfuscation
	case "salamander":
		pw := q.Get("obfs-password")
		if pw == "" {
			return Options{}, errors.New("hysteria: obfs=salamander requires obfs-password")
		}
		o.ObfsType = "salamander"
		o.ObfsPassword = pw
	default:
		return Options{}, fmt.Errorf("hysteria: unsupported obfs type %q", q.Get("obfs"))
	}

	return o, nil
}

func cutScheme(link string) (string, bool) {
	for _, s := range []string{"hysteria2://", "hy2://"} {
		if len(link) >= len(s) && strings.EqualFold(link[:len(s)], s) {
			return link[len(s):], true
		}
	}
	return "", false
}

// splitHostPorts splits "host", "host:ports", "[v6]" or "[v6]:ports".
// ports is returned unvalidated and may be empty.
func splitHostPorts(hp string) (host, ports string, err error) {
	if hp == "" {
		return "", "", errors.New("hysteria: missing host")
	}

	if hp[0] == '[' {
		end := strings.IndexByte(hp, ']')
		if end < 0 {
			return "", "", errors.New("hysteria: unclosed '[' in host")
		}
		host = hp[1:end]
		if net.ParseIP(host) == nil {
			return "", "", fmt.Errorf("hysteria: invalid IP address %q", host)
		}
		rest := hp[end+1:]
		switch {
		case rest == "":
		case rest[0] == ':':
			ports = rest[1:]
		default:
			return "", "", errors.New("hysteria: unexpected text after IPv6 address")
		}
		return host, ports, nil
	}

	if strings.Count(hp, ":") > 1 {
		return "", "", errors.New("hysteria: IPv6 addresses must be written in [brackets]")
	}
	if i := strings.IndexByte(hp, ':'); i >= 0 {
		host, ports = hp[:i], hp[i+1:]
	} else {
		host = hp
	}
	if host == "" || strings.ContainsAny(host, " \t\r\n/\\@[]") {
		return "", "", fmt.Errorf("hysteria: invalid host %q", host)
	}
	return host, ports, nil
}

// normalizePortSpec validates "443", "5000-6000" or a comma separated mix.
func normalizePortSpec(spec string) (string, error) {
	parts := strings.Split(spec, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		loStr, hiStr, isRange := strings.Cut(p, "-")
		lo, err := parsePort(loStr)
		if err != nil {
			return "", err
		}
		if !isRange {
			out = append(out, strconv.Itoa(lo))
			continue
		}
		hi, err := parsePort(hiStr)
		if err != nil {
			return "", err
		}
		if lo > hi {
			return "", fmt.Errorf("hysteria: invalid port range %q", p)
		}
		out = append(out, strconv.Itoa(lo)+"-"+strconv.Itoa(hi))
	}
	return strings.Join(out, ","), nil
}

func parsePort(s string) (int, error) {
	n, err := strconv.ParseUint(strings.TrimSpace(s), 10, 16)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("hysteria: invalid port %q", s)
	}
	return int(n), nil
}

func parseBoolParam(v string) (bool, error) {
	switch strings.ToLower(v) {
	case "", "0", "false":
		return false, nil
	case "1", "true":
		return true, nil
	}
	return false, fmt.Errorf("%q", v)
}

func validPin(p string) bool {
	n := strings.NewReplacer(":", "", "-", "").Replace(p)
	if len(n) != 64 {
		return false
	}
	for _, c := range n {
		switch {
		case c >= '0' && c <= '9', c >= 'a' && c <= 'f', c >= 'A' && c <= 'F':
		default:
			return false
		}
	}
	return true
}
