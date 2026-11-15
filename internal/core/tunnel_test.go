package core

import (
	"errors"
	"testing"
)

type mockCloser struct {
	called bool
	err    error
}

func (m *mockCloser) Close() error {
	m.called = true
	return m.err
}

func TestTunnelClose(t *testing.T) {
	expectedErr := errors.New("close failed")

	mock := &mockCloser{err: expectedErr}

	tunnel := &Tunnel{
		closer: mock,
	}

	err := tunnel.Close()

	if !mock.called {
		t.Fatal("Close was not called")
	}

	if !errors.Is(err, expectedErr) {
		t.Fatalf("got error %v, want %v", err, expectedErr)
	}
}

func TestTunnelCloseNil(t *testing.T) {
	var tunnel *Tunnel

	if err := tunnel.Close(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
