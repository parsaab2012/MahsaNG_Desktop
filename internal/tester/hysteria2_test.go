package tester

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"mahsang/internal/model"
)

func hy2TestConfig(i int) model.Config {
	return model.Config{
		Link:          fmt.Sprintf("hy2://k@example.com:%d/", 1000+i),
		Protocol:      "HYSTERIA2",
		Hysteria2Host: "example.com",
		PingMs:        model.PingUntested,
	}
}

func TestProbeConfig_RoutesByBackend(t *testing.T) {
	oldProbe, oldHy2 := probe, probeHysteria2
	defer func() { probe, probeHysteria2 = oldProbe, oldHy2 }()

	var xrayCalls, hy2Calls int
	probe = func(context.Context, []byte, bool) model.ProbeResult {
		xrayCalls++
		return model.ProbeResult{Verdict: model.VerdictOK, PingMs: 10}
	}
	probeHysteria2 = func(context.Context, string) model.ProbeResult {
		hy2Calls++
		return model.ProbeResult{Verdict: model.VerdictOK, PingMs: 20}
	}

	if r := probeConfig(context.Background(), model.Config{Outbound: []byte(`{}`)}, false); r.PingMs != 10 {
		t.Errorf("xray config result = %+v", r)
	}
	if r := probeConfig(context.Background(), hy2TestConfig(0), false); r.PingMs != 20 {
		t.Errorf("hysteria2 config result = %+v", r)
	}
	if xrayCalls != 1 || hy2Calls != 1 {
		t.Errorf("calls: xray %d, hysteria2 %d, want 1 and 1", xrayCalls, hy2Calls)
	}
}

func TestTestAll_Hysteria2HasNoFragmentRetry(t *testing.T) {
	oldProbe, oldHy2 := probe, probeHysteria2
	defer func() { probe, probeHysteria2 = oldProbe, oldHy2 }()

	var xrayCalls, hy2Calls atomic.Int32
	probe = func(context.Context, []byte, bool) model.ProbeResult {
		xrayCalls.Add(1)
		return model.ProbeResult{Verdict: model.VerdictOK, PingMs: 10}
	}
	probeHysteria2 = func(context.Context, string) model.ProbeResult {
		hy2Calls.Add(1)
		return model.ProbeResult{Verdict: model.VerdictReset, PingMs: model.PingFailed}
	}

	configs := []model.Config{
		{Link: "vless://x", Outbound: []byte(`{}`), PingMs: model.PingUntested},
		hy2TestConfig(1),
	}
	TestAll(context.Background(), configs, 0, nil)

	if xrayCalls.Load() != 1 {
		t.Errorf("xray probe calls = %d, want 1", xrayCalls.Load())
	}
	if hy2Calls.Load() != 1 {
		t.Errorf("hysteria2 probe calls = %d, want 1 (no retry)", hy2Calls.Load())
	}
	if configs[1].Fragment || configs[1].LastVerdict != model.VerdictReset {
		t.Errorf("hysteria2 config after test = %+v", configs[1])
	}
	if configs[0].PingMs != 10 {
		t.Errorf("xray config ping = %d, want 10", configs[0].PingMs)
	}
}

func TestFilterAlive_Hysteria2PassThroughWithCap(t *testing.T) {
	var configs []model.Config
	for i := 0; i < maxHysteria2PerFetch+10; i++ {
		configs = append(configs, hy2TestConfig(i))
	}
	configs = append(configs, model.Config{Link: "serverless", RawConfig: []byte("{}")})

	got := FilterAlive(context.Background(), configs)
	if len(got) != maxHysteria2PerFetch+1 {
		t.Fatalf("kept %d configs, want %d", len(got), maxHysteria2PerFetch+1)
	}
	if got[0].Link != configs[0].Link {
		t.Errorf("order changed: first kept link = %q", got[0].Link)
	}
}
