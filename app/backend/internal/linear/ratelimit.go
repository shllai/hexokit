package linear

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	headerRateLimitRequestsLimit     = "X-RateLimit-Requests-Limit"
	headerRateLimitRequestsRemaining = "X-RateLimit-Requests-Remaining"
	headerRateLimitRequestsReset     = "X-RateLimit-Requests-Reset"
	headerRetryAfter                 = "Retry-After"

	// initialRateLimitCooldown is the first bounded cooldown step when Linear
	// returns 429/RATELIMITED without a shorter Retry-After or reset window.
	initialRateLimitCooldown = 30 * time.Second

	// maxRateLimitCooldown caps any rate-limit pause because Linear's
	// X-RateLimit-Requests-Reset is a ~60m leaky-bucket full-refill timestamp,
	// not a retry-after deadline (quota refills continuously).
	maxRateLimitCooldown = 2 * time.Minute

	// lowBudgetThresholdPct stretches background polling when remaining quota
	// drops below 20% of the limit.
	lowBudgetThresholdPct = 20
)

// ErrRateLimited is the sentinel wrapped by RateLimitError.
var ErrRateLimited = errors.New("linear API rate-limited")

// RateLimitError reports an HTTP 429 or GraphQL RATELIMITED response from
// Linear alongside the timestamp when quota resets.
type RateLimitError struct {
	ResetAt time.Time
	Message string
}

func (e *RateLimitError) Error() string {
	msg := strings.TrimSpace(e.Message)
	if msg == "" {
		msg = "rate limit exceeded"
	}
	if !e.ResetAt.IsZero() {
		return fmt.Sprintf("linear API rate-limited (reset at %s): %s", e.ResetAt.UTC().Format(time.RFC3339), msg)
	}
	return fmt.Sprintf("linear API rate-limited: %s", msg)
}

func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// RateLimitState is a snapshot of the host's observed Linear request quota.
type RateLimitState struct {
	Limit       int       `json:"limit,omitempty"`
	Remaining   int       `json:"remaining,omitempty"`
	HasQuota    bool      `json:"has_quota,omitempty"`
	ResetAt     time.Time `json:"reset_at,omitempty"`
	PausedUntil time.Time `json:"paused_until,omitempty"`
	UpdatedAt   time.Time `json:"updated_at,omitempty"`
}

// RateLimitGovernor tracks Linear's rate-limit headers across all requests on
// a host, stretching background polling under low quota and applying a short
// bounded cooldown after 429 / RATELIMITED responses.
type RateLimitGovernor struct {
	mu                    sync.Mutex
	state                 RateLimitState
	consecutiveRateLimits int
}

// NewRateLimitGovernor constructs a fresh, unpaused RateLimitGovernor.
func NewRateLimitGovernor() *RateLimitGovernor {
	return &RateLimitGovernor{}
}

// ObserveResponse updates governor state from one Linear HTTP response and
// returns the effective reset timestamp if the response triggered a cooldown.
func (g *RateLimitGovernor) ObserveResponse(headers http.Header, statusCode int, gqlRateLimited bool, now time.Time) time.Time {
	if now.IsZero() {
		now = time.Now()
	}
	limit, hasLimit := parsePositiveIntHeader(headers, headerRateLimitRequestsLimit)
	remaining, hasRemaining := parseNonNegIntHeader(headers, headerRateLimitRequestsRemaining)
	resetAt, hasReset := parseResetHeader(headers, headerRateLimitRequestsReset)
	retryAfter, hasRetryAfter := parseRetryAfterHeader(headers, now)

	rateLimited := statusCode == http.StatusTooManyRequests || gqlRateLimited || (hasRemaining && remaining == 0)

	g.mu.Lock()
	defer g.mu.Unlock()

	if hasLimit {
		g.state.Limit = limit
	}
	if hasRemaining {
		g.state.Remaining = remaining
		g.state.HasQuota = true
	}
	if hasReset {
		g.state.ResetAt = resetAt
	}
	g.state.UpdatedAt = now

	if !rateLimited {
		// Any healthy response with positive or absent remaining quota clears
		// an active cooldown immediately so recovered quota is not trapped
		// behind a stale timer.
		if statusCode < 400 && (!hasRemaining || remaining > 0) {
			g.state.PausedUntil = time.Time{}
			g.consecutiveRateLimits = 0
		}
		return time.Time{}
	}

	g.consecutiveRateLimits++
	pauseUntil := choosePauseUntil(now, resetAt, hasReset, retryAfter, hasRetryAfter, g.consecutiveRateLimits)
	if pauseUntil.After(g.state.PausedUntil) {
		g.state.PausedUntil = pauseUntil
	}
	if g.state.ResetAt.IsZero() || pauseUntil.After(g.state.ResetAt) {
		g.state.ResetAt = pauseUntil
	}
	return g.state.PausedUntil
}

func choosePauseUntil(now, resetAt time.Time, hasReset bool, retryAfter time.Time, hasRetryAfter bool, consecutive int) time.Time {
	if hasRetryAfter && retryAfter.After(now) {
		delta := retryAfter.Sub(now)
		if delta > maxRateLimitCooldown {
			delta = maxRateLimitCooldown
		}
		return now.Add(delta)
	}
	cooldown := rateLimitBackoff(consecutive)
	if hasReset && resetAt.After(now) {
		if delta := resetAt.Sub(now); delta < cooldown {
			return resetAt
		}
	}
	return now.Add(cooldown)
}

func rateLimitBackoff(consecutive int) time.Duration {
	if consecutive <= 1 {
		return initialRateLimitCooldown
	}
	cooldown := initialRateLimitCooldown
	for i := 1; i < consecutive && cooldown < maxRateLimitCooldown; i++ {
		cooldown *= 2
	}
	if cooldown > maxRateLimitCooldown {
		return maxRateLimitCooldown
	}
	return cooldown
}

// IsPaused reports whether background Linear polling should pause and the time
// the pause expires.
func (g *RateLimitGovernor) IsPaused(now time.Time) (bool, time.Time) {
	if g == nil {
		return false, time.Time{}
	}
	if now.IsZero() {
		now = time.Now()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.state.PausedUntil.IsZero() && now.Before(g.state.PausedUntil) {
		return true, g.state.PausedUntil
	}
	return false, time.Time{}
}

// IsLowBudget reports whether observed remaining request quota is below 20% of
// the window limit and the window has not yet reset.
func (g *RateLimitGovernor) IsLowBudget(now time.Time) bool {
	if g == nil {
		return false
	}
	if now.IsZero() {
		now = time.Now()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.state.HasQuota || g.state.Limit <= 0 {
		return false
	}
	if !g.state.ResetAt.IsZero() && !now.Before(g.state.ResetAt) {
		return false
	}
	return g.state.Remaining*100 < g.state.Limit*lowBudgetThresholdPct
}

// StretchFactor returns 2 when remaining quota is below 20%, otherwise 1.
func (g *RateLimitGovernor) StretchFactor(now time.Time) int {
	if g.IsLowBudget(now) {
		return 2
	}
	return 1
}

// State returns a snapshot of the governor's current rate-limit observations.
func (g *RateLimitGovernor) State() RateLimitState {
	if g == nil {
		return RateLimitState{}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

func parsePositiveIntHeader(h http.Header, key string) (int, bool) {
	if h == nil {
		return 0, false
	}
	raw := strings.TrimSpace(h.Get(key))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

func parseNonNegIntHeader(h http.Header, key string) (int, bool) {
	if h == nil {
		return 0, false
	}
	raw := strings.TrimSpace(h.Get(key))
	if raw == "" {
		return 0, false
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// parseResetHeader parses X-RateLimit-Requests-Reset, accepting both Unix
// milliseconds (Linear's standard format, >= 1e11) and Unix seconds (< 1e11).
func parseResetHeader(h http.Header, key string) (time.Time, bool) {
	if h == nil {
		return time.Time{}, false
	}
	raw := strings.TrimSpace(h.Get(key))
	if raw == "" {
		return time.Time{}, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v <= 0 {
		return time.Time{}, false
	}
	if v >= 1e11 {
		return time.UnixMilli(v).UTC(), true
	}
	return time.Unix(v, 0).UTC(), true
}

func parseRetryAfterHeader(h http.Header, now time.Time) (time.Time, bool) {
	if h == nil {
		return time.Time{}, false
	}
	raw := strings.TrimSpace(h.Get(headerRetryAfter))
	if raw == "" {
		return time.Time{}, false
	}
	if secs, err := strconv.Atoi(raw); err == nil && secs > 0 {
		return now.Add(time.Duration(secs) * time.Second).UTC(), true
	}
	if t, err := http.ParseTime(raw); err == nil {
		return t.UTC(), true
	}
	return time.Time{}, false
}

func isGraphQLRateLimitError(errs []gqlError) bool {
	for _, e := range errs {
		if strings.EqualFold(strings.TrimSpace(e.Extensions.Code), "RATELIMITED") {
			return true
		}
		lower := strings.ToLower(e.Message)
		if strings.Contains(lower, "rate limit") || strings.Contains(lower, "too many requests") {
			return true
		}
	}
	return false
}
