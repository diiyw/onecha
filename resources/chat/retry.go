package chat

import (
	"context"
	"time"
)

const maxCompletionRetries = 5

type retryConfirmation struct {
	ctx   context.Context
	err   error
	reply chan bool
}

// Retry the current model request with the tool results from earlier rounds.
func (m *Mod) streamWithRetries(ctx context.Context, provider ProviderConfig, apiKey string, request chatRequest, delta func(string, string), report func(workerResult)) (chatMessage, error) {
	for retries := 0; ; {
		answer, err := m.llm.stream(ctx, provider, apiKey, request, delta)
		if err == nil || ctx.Err() != nil || answer.contextOverflow || answer.outputCapped && request.MaxOutputTokens > 0 {
			return answer, err
		}
		if retries == maxCompletionRetries {
			if !m.confirmRetry(ctx, err, report) {
				return answer, err
			}
			retries = 0
		}
		timer := time.NewTimer(time.Duration(2*retries+1) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return chatMessage{}, ctx.Err()
		case <-timer.C:
			if ctx.Err() != nil {
				return chatMessage{}, ctx.Err()
			}
		}
		retries++
		report(workerResult{kind: "retry-start"})
	}
}

func (m *Mod) confirmRetry(ctx context.Context, err error, report func(workerResult)) bool {
	r := &retryConfirmation{ctx: ctx, err: err, reply: make(chan bool, 1)}
	report(workerResult{kind: "retry-confirmation", retry: r})
	select {
	case retry := <-r.reply:
		return retry
	case <-ctx.Done():
		return false
	case <-m.closed:
		return false
	}
}

func (m *Mod) resolveRetry(chat *conversation, retry bool) {
	if r := chat.retry; r != nil {
		chat.retry = nil
		m.syncReplyStatus()
		r.reply <- retry
		m.updateComposer()
	}
}
