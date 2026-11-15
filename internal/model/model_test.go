package model

import "testing"

func TestConfigBackend(t *testing.T) {
	tests := []struct {
		name    string
		config  Config
		backend Backend
	}{
		{
			name: "VLESS",
			config: Config{
				Protocol: "VLESS",
			},
			backend: BackendXray,
		},
		{
			name: "VMESS",
			config: Config{
				Protocol: "VMESS",
			},
			backend: BackendXray,
		},
		{
			name: "Hysteria2",
			config: Config{
				Protocol:      "HYSTERIA2",
				Hysteria2Host: "example.com",
			},
			backend: BackendHysteria2,
		},
		{
			name: "Hysteria2 host fallback",
			config: Config{
				Hysteria2Host: "example.com",
			},
			backend: BackendHysteria2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.config.Backend()

			if got != tt.backend {
				t.Fatalf(
					"Backend() = %q, want %q",
					got,
					tt.backend,
				)
			}
		})
	}
}



func TestConfigIsServerless(t *testing.T) {
	tests := []struct {
		name       string
		rawConfig  []byte
		want       bool
	}{
		{
			name:      "empty config",
			rawConfig: nil,
			want:      false,
		},
		{
			name:      "empty byte slice",
			rawConfig: []byte{},
			want:      false,
		},
		{
			name:      "valid raw config",
			rawConfig: []byte(`{"outbounds":[]}`),
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			config := Config{
				RawConfig: tt.rawConfig,
			}

			if got := config.IsServerless(); got != tt.want {
				t.Errorf("IsServerless() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestVerdictString(t *testing.T) {
	tests := []struct {
		name    string
		verdict Verdict
		want    string
	}{
		{"OK", VerdictOK, "ok"},
		{"Reset", VerdictReset, "reset"},
		{"Timeout", VerdictTimeout, "timeout"},
		{"BlockPage", VerdictBlockPage, "blockpage"},
		{"ProxyError", VerdictProxyError, "proxyerror"},
		{"Throttled", VerdictThrottled, "throttled"},
		{"Unknown", Verdict(127), "untested"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.verdict.String()

			if got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}