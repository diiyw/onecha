package chat

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type retryTransport func(*http.Request) (*http.Response, error)

func (f retryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	defer request.Body.Close()
	return f(request)
}

func TestCompletionRetriesWaitForConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		var attempts []time.Duration
		client := &llmClient{http: &http.Client{Transport: retryTransport(func(*http.Request) (*http.Response, error) {
			attempts = append(attempts, time.Since(start))
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       io.NopCloser(strings.NewReader(fmt.Sprintf("failure %d", len(attempts)))),
			}, nil
		})}}
		m := &Mod{llm: client, results: make(chan workerResult, 16), closed: make(chan struct{})}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			provider := ProviderConfig{Protocol: protocolOpenAI, BaseURL: "https://model.test"}
			_, err := m.streamWithRetries(ctx, &conversation{}, provider, "test-key", chatRequest{Model: "local"}, func(string, string) {})
			done <- err
		}()
		confirmation := func() *retryConfirmation {
			t.Helper()
			for {
				select {
				case result := <-m.results:
					if result.kind == "retry-confirmation" {
						return result.retry
					}
				case err := <-done:
					t.Fatalf("request finished without confirmation: %v", err)
				}
			}
		}

		first := confirmation()
		if !strings.Contains(first.err.Error(), "failure 6") {
			t.Fatalf("first confirmation error = %v", first.err)
		}
		time.Sleep(30 * time.Second)
		first.reply <- true
		second := confirmation()
		wantTimes := []time.Duration{0, 1, 4, 9, 16, 25, 56, 59, 64, 71, 80}
		for i := range wantTimes {
			wantTimes[i] *= time.Second
		}
		if !slices.Equal(attempts, wantTimes) {
			t.Fatalf("attempt times = %v, want %v", attempts, wantTimes)
		}
		second.reply <- false
		if err := <-done; err != second.err || !strings.Contains(err.Error(), "failure 11") {
			t.Fatalf("declining retry returned %v, want the last failure", err)
		}
	})
}
