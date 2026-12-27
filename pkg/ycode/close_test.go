package ycode

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qiangli/ycode/internal/api"
)

// blockingProvider holds a model call until its context ends, and then takes
// a moment to give up, as a real connection does.
type blockingProvider struct {
	*stubProvider
	started chan struct{}
}

func (p *blockingProvider) Send(ctx context.Context, _ *api.Request) (<-chan *api.StreamEvent, <-chan error) {
	events, failures := make(chan *api.StreamEvent), make(chan error, 1)
	close(p.started)
	go func() {
		<-ctx.Done()
		time.Sleep(100 * time.Millisecond)
		failures <- ctx.Err()
		close(failures)
		close(events)
	}()
	return events, failures
}

// Close ends a running turn and returns only when its last event is stored:
// the caller may remove the folder right after.
func TestCloseWaitsForARunningTurn(t *testing.T) {
	isolateHarnessStores(t)
	backend := &blockingProvider{newStubProvider(api.ProviderOpenAI), make(chan struct{})}
	harness, err := Load(filepath.Join("..", "..", "examples", "agent.yaml"), WithHarnessProvider("openai", backend))
	if err != nil {
		t.Fatal(err)
	}
	request := RunRequest{SessionID: "close-session", RunID: "close-run", TriggerRef: "interactive-input", FrontendRef: "embed", Principal: "tester", IdempotencyKey: "close", Body: []byte(`{"request":"wait"}`)}
	stream, err := harness.Run(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for range stream {
		}
	}()
	select {
	case <-backend.started:
	case <-time.After(20 * time.Second):
		t.Fatal("the turn never reached the model")
	}
	if err := harness.Close(); err != nil {
		t.Fatal(err)
	}
	if harness.Busy() {
		t.Error("a turn still runs after Close")
	}
	before, err := os.ReadFile(harness.eventPath)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	after, err := os.ReadFile(harness.eventPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Errorf("%d bytes were written after Close", len(after)-len(before))
	}
	request.RunID, request.IdempotencyKey = "late-run", "late"
	if _, err := harness.Run(context.Background(), request); err == nil {
		t.Error("a closed harness accepted a new turn")
	}
	if err := harness.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
}
