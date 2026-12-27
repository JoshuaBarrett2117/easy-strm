package service

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestPlaybackLinksMergesAndCachesByAccountPickUA(t *testing.T) {
	links := NewPlaybackLinks()
	var calls atomic.Int32
	link := fmt.Sprintf("https://cdn.example/v?t=%d", time.Now().Add(time.Hour).Unix())
	fetch := func(context.Context) (string, error) { calls.Add(1); return link, nil }
	for i := 0; i < 3; i++ {
		got, err := links.DirectLink(context.Background(), 2, "cookie", "pick", "Yamby/2", fetch)
		if err != nil || got != link {
			t.Fatalf("%v %q", err, got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("calls %d", calls.Load())
	}
	if _, err := links.DirectLink(context.Background(), 2, "cookie", "pick", "Lavf/60", fetch); err != nil || calls.Load() != 2 {
		t.Fatalf("different UA must fetch again: %v %d", err, calls.Load())
	}
	if _, err := links.DirectLink(context.Background(), 3, "cookie", "pick", "Yamby/2", fetch); err != nil || calls.Load() != 3 {
		t.Fatalf("different account must fetch again: %v %d", err, calls.Load())
	}
}

func TestPlaybackLinksGraceKeepsFlightForReconnect(t *testing.T) {
	links := NewPlaybackLinks()
	links.cache.abandonGrace = time.Second
	var calls atomic.Int32
	release := make(chan struct{})
	link := fmt.Sprintf("https://cdn.example/v?t=%d", time.Now().Add(time.Hour).Unix())
	fetch := func(ctx context.Context) (string, error) {
		calls.Add(1)
		select {
		case <-release:
			return link, nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	short, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := links.DirectLink(short, 2, "c", "p", "Lavf/60", fetch); err == nil {
		t.Fatal("short caller should time out")
	}
	done := make(chan error, 1)
	go func() {
		_, err := links.DirectLink(context.Background(), 2, "c", "p", "Lavf/60", fetch)
		done <- err
	}()
	time.Sleep(30 * time.Millisecond)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("reconnect should join the same flight, calls=%d", calls.Load())
	}
}
