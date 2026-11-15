package hysteria

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseURI_Valid(t *testing.T) {
	pinPlain := strings.Repeat("ab", 32)
	pinColon := strings.Repeat("AB:", 31) + "AB"

	tests := []struct {
		name string
		link string
		want Options
	}{
		{
			name: "full link with fragment",
			link: "hysteria2://letmein@example.com:8443/?sni=real.example.com&insecure=1#My%20Node",
			want: Options{Name: "My Node", Host: "example.com", PortSpec: "8443", Auth: "letmein", SNI: "real.example.com", Insecure: true},
		},
		{
			name: "hy2 scheme and default port",
			link: "hy2://secret@example.com",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "secret"},
		},
		{
			name: "uppercase scheme",
			link: "HY2://secret@example.com:1",
			want: Options{Host: "example.com", PortSpec: "1", Auth: "secret"},
		},
		{
			name: "no auth",
			link: "hy2://example.com:443/",
			want: Options{Host: "example.com", PortSpec: "443"},
		},
		{
			name: "plus in auth stays plus",
			link: "hy2://a+b@example.com:443/",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "a+b"},
		},
		{
			name: "percent-encoded plus and at sign",
			link: "hy2://a%2Bb%40c@example.com:443/",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "a+b@c"},
		},
		{
			name: "user and password",
			link: "hy2://user:pa%24s@example.com:443/",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "user:pa$s"},
		},
		{
			name: "ipv6 with port",
			link: "hy2://k@[2001:db8::1]:8443/",
			want: Options{Host: "2001:db8::1", PortSpec: "8443", Auth: "k"},
		},
		{
			name: "ipv6 default port",
			link: "hy2://k@[2001:db8::1]/",
			want: Options{Host: "2001:db8::1", PortSpec: "443", Auth: "k"},
		},
		{
			name: "port list and range",
			link: "hysteria2://k@example.com:443,5000-6000/",
			want: Options{Host: "example.com", PortSpec: "443,5000-6000", Auth: "k"},
		},
		{
			name: "mport extension",
			link: "hy2://k@example.com:443/?mport=20000-30000",
			want: Options{Host: "example.com", PortSpec: "443,20000-30000", Auth: "k"},
		},
		{
			name: "salamander obfs",
			link: "hy2://k@example.com:443/?obfs=salamander&obfs-password=gawrgura",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "k", ObfsType: "salamander", ObfsPassword: "gawrgura"},
		},
		{
			name: "pin without separators",
			link: "hy2://k@example.com:443/?pinSHA256=" + pinPlain,
			want: Options{Host: "example.com", PortSpec: "443", Auth: "k", PinSHA256: pinPlain},
		},
		{
			name: "pin with colons",
			link: "hy2://k@example.com:443/?pinSHA256=" + pinColon,
			want: Options{Host: "example.com", PortSpec: "443", Auth: "k", PinSHA256: pinColon},
		},
		{
			name: "query without slash",
			link: "hy2://k@example.com:443?sni=x",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "k", SNI: "x"},
		},
		{
			name: "insecure explicitly off",
			link: "hy2://k@example.com:443/?insecure=0",
			want: Options{Host: "example.com", PortSpec: "443", Auth: "k"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseURI(tt.link)
			if err != nil {
				t.Fatalf("ParseURI(%q) error: %v", tt.link, err)
			}
			if got != tt.want {
				t.Errorf("ParseURI(%q)\n got  %+v\n want %+v", tt.link, got, tt.want)
			}
		})
	}
}

func TestParseURI_Invalid(t *testing.T) {
	tests := []struct {
		name string
		link string
	}{
		{"wrong scheme", "vless://x@example.com:443"},
		{"empty after scheme", "hy2://"},
		{"empty host", "hy2://k@:443/"},
		{"port zero", "hy2://k@example.com:0/"},
		{"port too large", "hy2://k@example.com:65536/"},
		{"port not a number", "hy2://k@example.com:abc/"},
		{"reversed range", "hy2://k@example.com:6000-5000/"},
		{"unbracketed ipv6", "hy2://k@2001:db8::1:443/"},
		{"invalid ipv6", "hy2://k@[zzz]:443/"},
		{"unclosed bracket", "hy2://k@[::1:443/"},
		{"junk after bracket", "hy2://k@[::1]x/"},
		{"bad insecure value", "hy2://k@example.com:443/?insecure=maybe"},
		{"unknown obfs", "hy2://k@example.com:443/?obfs=foo&obfs-password=x"},
		{"obfs without password", "hy2://k@example.com:443/?obfs=salamander"},
		{"bad pin", "hy2://k@example.com:443/?pinSHA256=xyz"},
		{"bad mport", "hy2://k@example.com:443/?mport=9-1"},
		{"bad auth escape", "hy2://%zz@example.com:443/"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := ParseURI(tt.link); err == nil {
				t.Errorf("ParseURI(%q) = %+v, want error", tt.link, got)
			}
		})
	}
}

func TestOptionsServer(t *testing.T) {
	tests := []struct {
		o    Options
		want string
	}{
		{Options{Host: "example.com", PortSpec: "443"}, "example.com:443"},
		{Options{Host: "example.com", PortSpec: "443,5000-6000"}, "example.com:443,5000-6000"},
		{Options{Host: "2001:db8::1", PortSpec: "8443"}, "[2001:db8::1]:8443"},
	}
	for _, tt := range tests {
		if got := tt.o.Server(); got != tt.want {
			t.Errorf("Server() = %q, want %q", got, tt.want)
		}
	}
}

func dig(t *testing.T, m map[string]any, path ...string) any {
	t.Helper()
	var cur any = m
	for _, p := range path {
		obj, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("path %v: %T is not an object", path, cur)
		}
		cur, ok = obj[p]
		if !ok {
			t.Fatalf("path %v: missing key %q", path, p)
		}
	}
	return cur
}

func TestClientConfigJSON_Full(t *testing.T) {
	pin := strings.Repeat("ab", 32)
	link := "hy2://pa+ss@example.com:443,5000-6000/?sni=real.example.com&insecure=1" +
		"&obfs=salamander&obfs-password=gawrgura&pinSHA256=" + pin
	o, err := ParseURI(link)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := o.ClientConfigJSON(LoopbackAddr(10808))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("output is not valid JSON: %v\n%s", err, raw)
	}

	checks := []struct {
		path []string
		want any
	}{
		{[]string{"server"}, "example.com:443,5000-6000"},
		{[]string{"auth"}, "pa+ss"},
		{[]string{"tls", "sni"}, "real.example.com"},
		{[]string{"tls", "insecure"}, true},
		{[]string{"tls", "pinSHA256"}, pin},
		{[]string{"obfs", "type"}, "salamander"},
		{[]string{"obfs", "salamander", "password"}, "gawrgura"},
		{[]string{"socks5", "listen"}, "127.0.0.1:10808"},
	}
	for _, c := range checks {
		if got := dig(t, m, c.path...); got != c.want {
			t.Errorf("%v = %v, want %v", c.path, got, c.want)
		}
	}
}

func TestClientConfigJSON_Minimal(t *testing.T) {
	o, err := ParseURI("hy2://k@[2001:db8::1]:8443/")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := o.ClientConfigJSON("127.0.0.1:1080")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if got := dig(t, m, "server"); got != "[2001:db8::1]:8443" {
		t.Errorf("server = %v", got)
	}
	for _, key := range []string{"tls", "obfs"} {
		if _, ok := m[key]; ok {
			t.Errorf("key %q should be omitted when unused", key)
		}
	}
}

func TestClientConfigJSON_Errors(t *testing.T) {
	if _, err := (Options{}).ClientConfigJSON("127.0.0.1:1080"); err == nil {
		t.Error("empty Options: want error")
	}
	o := Options{Host: "example.com", PortSpec: "443"}
	if _, err := o.ClientConfigJSON(""); err == nil {
		t.Error("empty listen address: want error")
	}
}

func TestLoopbackAddr(t *testing.T) {
	if got := LoopbackAddr(10808); got != "127.0.0.1:10808" {
		t.Errorf("LoopbackAddr = %q", got)
	}
}
