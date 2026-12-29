package webinspector

import (
	"context"
	"testing"
	"time"
)

func TestAcquireSessionMuForceEndsStuckHolder(t *testing.T) {
	s := &CDPServer{}
	s.sessionMu.Lock()

	ctx, cancel := context.WithCancel(context.Background())
	s.setActiveSession(cancel, nil)

	released := make(chan struct{})
	go func() {
		<-ctx.Done()
		s.sessionMu.Unlock()
		close(released)
	}()

	if !s.acquireSessionMu(2 * time.Second) {
		t.Fatal("acquireSessionMu should force-end the stuck holder")
	}
	s.sessionMu.Unlock()

	select {
	case <-released:
	case <-time.After(2 * time.Second):
		t.Fatal("expected active cancel to unlock the stuck holder")
	}
}

func TestForceReleaseSessionsCancelsActive(t *testing.T) {
	s := &CDPServer{}
	ctx, cancel := context.WithCancel(context.Background())
	s.setActiveSession(cancel, nil)
	s.ForceReleaseSessions()
	select {
	case <-ctx.Done():
	default:
		t.Fatal("ForceReleaseSessions should cancel the active session")
	}
}
