package service

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
)

type gatewayUpstreamAttemptBudgetKey struct{}

type gatewayUpstreamAttemptBudget struct {
	requestContext context.Context
	maxAttempts    int
	retryWindow    time.Duration

	mu       sync.Mutex
	attempts int
	deadline time.Time
}

const GatewayFailureReasonRetryBudget GatewayFailureReason = "upstream_retry_budget_exhausted"

func WithGatewayUpstreamAttemptBudget(ctx context.Context, cfg *config.Config) context.Context {
	if gatewayUpstreamAttemptBudgetFrom(ctx) != nil {
		return ctx
	}
	maxAttempts := config.DefaultGatewayMaxUpstreamAttempts
	retryWindow := config.DefaultGatewayUpstreamRetryWindowSeconds
	if cfg != nil {
		if cfg.Gateway.MaxUpstreamAttempts > 0 {
			maxAttempts = cfg.Gateway.MaxUpstreamAttempts
		}
		if cfg.Gateway.UpstreamRetryWindowSeconds > 0 {
			retryWindow = cfg.Gateway.UpstreamRetryWindowSeconds
		}
	}
	return context.WithValue(ctx, gatewayUpstreamAttemptBudgetKey{}, &gatewayUpstreamAttemptBudget{
		requestContext: ctx,
		maxAttempts:    maxAttempts,
		retryWindow:    time.Duration(retryWindow) * time.Second,
	})
}

func gatewayUpstreamAttemptBudgetFrom(ctx context.Context) *gatewayUpstreamAttemptBudget {
	if ctx == nil {
		return nil
	}
	budget, _ := ctx.Value(gatewayUpstreamAttemptBudgetKey{}).(*gatewayUpstreamAttemptBudget)
	return budget
}

func GatewayUpstreamAttemptBudgetEnabled(ctx context.Context) bool {
	return gatewayUpstreamAttemptBudgetFrom(ctx) != nil
}

// GatewayUpstreamRetryAvailable starts the retry window on the first
// retryable failure observed above the HTTP transport (for example an SSE
// error frame), and lets the caller keep the current upstream failure if
// another attempt cannot start.
func GatewayUpstreamRetryAvailable(ctx context.Context) bool {
	return GatewayUpstreamRetryFits(ctx, 0)
}

// GatewayUpstreamRetryFits prevents a backoff whose full delay would leave no
// time to dispatch another attempt.
func GatewayUpstreamRetryFits(ctx context.Context, delay time.Duration) bool {
	if ctx != nil && ctx.Err() != nil {
		return false
	}
	budget := gatewayUpstreamAttemptBudgetFrom(ctx)
	if budget == nil {
		return true
	}
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if budget.requestContext.Err() != nil {
		return false
	}
	now := time.Now()
	budget.noteFailure(now)
	return budget.canStart(now.Add(delay))
}

func (b *gatewayUpstreamAttemptBudget) noteFailure(now time.Time) {
	if b.attempts > 0 && b.deadline.IsZero() {
		b.deadline = now.Add(b.retryWindow)
	}
}

func (b *gatewayUpstreamAttemptBudget) canStart(now time.Time) bool {
	return b.attempts < b.maxAttempts && (b.deadline.IsZero() || now.Before(b.deadline))
}

// StartGatewayUpstreamAttempt runs immediately before each HTTP dispatch.
// The retained request context also prevents detached streaming requests from
// starting a fresh attempt after the client has disconnected.
func StartGatewayUpstreamAttempt(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	budget := gatewayUpstreamAttemptBudgetFrom(ctx)
	if budget == nil {
		return nil
	}
	if err := budget.requestContext.Err(); err != nil {
		return err
	}
	budget.mu.Lock()
	defer budget.mu.Unlock()
	if !budget.canStart(time.Now()) {
		return &UpstreamFailoverError{
			StatusCode:        http.StatusBadGateway,
			Stage:             GatewayFailureStageRequestCompatibility,
			Scope:             GatewayFailureScopeRequest,
			Reason:            GatewayFailureReasonRetryBudget,
			NextAccountAction: NextAccountStop,
		}
	}
	budget.attempts++
	return nil
}

// NoteGatewayUpstreamAttemptFailed records when retry time starts without
// imposing a timeout on an already running inference.
func NoteGatewayUpstreamAttemptFailed(ctx context.Context) {
	budget := gatewayUpstreamAttemptBudgetFrom(ctx)
	if budget == nil {
		return
	}
	budget.mu.Lock()
	defer budget.mu.Unlock()
	budget.noteFailure(time.Now())
}
