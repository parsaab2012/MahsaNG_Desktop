package provider

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestExtractLinksHysteria2(t *testing.T) {
	links := []string{
		"hy2://secret@example.com:443#node1",
		"hysteria2://secret@example.org:8443#node2",
		"vless://uuid@example.net:443?security=tls#node3",
	}

	got := ExtractLinks([]byte(strings.Join(links, "\n")))

	if len(got) != len(links) {
		t.Fatalf("got %d links, want %d: %v", len(got), len(links), got)
	}

	for i, want := range links {
		if got[i] != want {
			t.Errorf("link[%d] = %q, want %q", i, got[i], want)
		}
	}
}

func TestExtractLinksBase64Hysteria2(t *testing.T) {
	input := strings.Join([]string{
		"hy2://secret@example.com:443#node1",
		"hysteria2://secret@example.org:8443#node2",
	}, "\n")

	encoded := base64.StdEncoding.EncodeToString([]byte(input))
	got := ExtractLinks([]byte(encoded))

	if len(got) != 2 {
		t.Fatalf("got %d links, want 2: %v", len(got), got)
	}

	if !strings.HasPrefix(got[0], "hy2://") {
		t.Errorf("first link = %q, want hy2 scheme", got[0])
	}

	if !strings.HasPrefix(got[1], "hysteria2://") {
		t.Errorf("second link = %q, want hysteria2 scheme", got[1])
	}
}
