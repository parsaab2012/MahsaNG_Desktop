package hysteria

import (
	"encoding/json"
	"errors"
	"net"
	"strconv"
)

// Field names follow the official Hysteria 2 client configuration.
type clientConfig struct {
	Server string       `json:"server"`
	Auth   string       `json:"auth,omitempty"`
	TLS    *tlsConfig   `json:"tls,omitempty"`
	Obfs   *obfsConfig  `json:"obfs,omitempty"`
	SOCKS5 listenConfig `json:"socks5"`
}

type tlsConfig struct {
	SNI       string `json:"sni,omitempty"`
	Insecure  bool   `json:"insecure,omitempty"`
	PinSHA256 string `json:"pinSHA256,omitempty"`
}

type obfsConfig struct {
	Type       string           `json:"type"`
	Salamander salamanderConfig `json:"salamander"`
}

type salamanderConfig struct {
	Password string `json:"password"`
}

type listenConfig struct {
	Listen string `json:"listen"`
}

// LoopbackAddr returns "127.0.0.1:<port>".
func LoopbackAddr(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// ClientConfigJSON renders the client configuration with a local SOCKS5
// listener on socksListen (for example LoopbackAddr(10808)).
//
// The result contains the auth secret: write it to a private file and never
// log it. Save it with a ".json" extension so the CLI picks the JSON decoder.
func (o Options) ClientConfigJSON(socksListen string) ([]byte, error) {
	if o.Host == "" || o.PortSpec == "" {
		return nil, errors.New("hysteria: options have no server")
	}
	if socksListen == "" {
		return nil, errors.New("hysteria: socks listen address is required")
	}

	cfg := clientConfig{
		Server: o.Server(),
		Auth:   o.Auth,
		SOCKS5: listenConfig{Listen: socksListen},
	}
	if o.SNI != "" || o.Insecure || o.PinSHA256 != "" {
		cfg.TLS = &tlsConfig{SNI: o.SNI, Insecure: o.Insecure, PinSHA256: o.PinSHA256}
	}
	if o.ObfsType != "" {
		cfg.Obfs = &obfsConfig{
			Type:       o.ObfsType,
			Salamander: salamanderConfig{Password: o.ObfsPassword},
		}
	}
	return json.Marshal(cfg)
}
