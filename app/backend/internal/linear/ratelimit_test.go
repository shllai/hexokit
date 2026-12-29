package linear

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRateLimitGovernor_HeadersLowBudgetStretchAndPause(t *testing.T) {
	gov := NewRateLimitGovernor()
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset := base.Add(15 * time.Minute)

	// Healthy quota (>= 20%): no stretch, not paused.
	h := http.Header{}
	h.Set("X-RateLimit-Requests-Limit", "2500")
	h.Set("X-RateLimit-Requests-Remaining", "1000")
	h.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.UnixMilli(), 10))
	gov.ObserveResponse(h, http.StatusOK, false, base)
	if gov.IsLowBudget(base) || gov.StretchFactor(base) != 1 {
		t.Fatalf("expected normal budget, got state=%+v", gov.State())
	}
	if paused, _ := gov.IsPaused(base); paused {
		t.Fatal("expected not paused on healthy response")
	}

	// Low budget (< 20%): stretch 2x, still not paused.
	h.Set("X-RateLimit-Requests-Remaining", "400")
	gov.ObserveResponse(h, http.StatusOK, false, base)
	if !gov.IsLowBudget(base) || gov.StretchFactor(base) != 2 {
		t.Fatalf("expected low budget 2x stretch, got state=%+v", gov.State())
	}
	// Past reset window: low budget clears automatically.
	if gov.IsLowBudget(reset) || gov.StretchFactor(reset) != 1 {
		t.Fatal("expected low budget to clear after reset")
	}

	// HTTP 429 with Unix-second reset pauses until reset.
	h429 := http.Header{}
	h429.Set("X-RateLimit-Requests-Limit", "2500")
	h429.Set("X-RateLimit-Requests-Remaining", "0")
	h429.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.Unix(), 10))
	gotReset := gov.ObserveResponse(h429, http.StatusTooManyRequests, false, base)
	if !gotReset.Equal(reset) {
		t.Fatalf("reset = %v, want %v", gotReset, reset)
	}
	if paused, until := gov.IsPaused(base.Add(time.Minute)); !paused || !until.Equal(reset) {
		t.Fatalf("IsPaused = (%v, %v), want (true, %v)", paused, until, reset)
	}
	if paused, _ := gov.IsPaused(reset); paused {
		t.Fatal("expected pause to expire at reset")
	}
}

func TestRateLimitGovernor_RetryAfterAndFallbackCooldown(t *testing.T) {
	gov := NewRateLimitGovernor()
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	h := http.Header{}
	h.Set("Retry-After", "90")
	until := gov.ObserveResponse(h, http.StatusTooManyRequests, false, base)
	if !until.Equal(base.Add(90 * time.Second)) {
		t.Fatalf("Retry-After delta = %v, want +90s", until)
	}

	gov2 := NewRateLimitGovernor()
	until2 := gov2.ObserveResponse(http.Header{}, http.StatusTooManyRequests, false, base)
	if !until2.Equal(base.Add(defaultRateLimitCooldown)) {
		t.Fatalf("fallback cooldown = %v, want +%s", until2, defaultRateLimitCooldown)
	}
}

func TestClient_RateLimitHTTP429AndGraphQLRATELIMITED(t *testing.T) {
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset := base.Add(3 * time.Minute)
	secret := "lin_api_secret_rate_limit_123456"

	t.Run("HTTP 429 JSON error updates governor and returns RateLimitError", func(t *testing.T) {
		gov := NewRateLimitGovernor()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Requests-Limit", "2500")
			w.Header().Set("X-RateLimit-Requests-Remaining", "0")
			w.Header().Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.UnixMilli(), 10))
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Rate limit exceeded for ` + secret + `","extensions":{"code":"RATELIMITED"}}]}`))
		}))
		defer srv.Close()

		c, err := NewClient(secret, WithEndpoint(srv.URL), WithRateLimitGovernor(gov), WithClientClock(func() time.Time { return base }))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Viewer(context.Background())
		var rlErr *RateLimitError
		if !errors.Is(err, ErrRateLimited) || !errors.As(err, &rlErr) {
			t.Fatalf("err = %v, want *RateLimitError", err)
		}
		if !rlErr.ResetAt.Equal(reset) {
			t.Fatalf("ResetAt = %v, want %v", rlErr.ResetAt, reset)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %s", err.Error())
		}
		if paused, until := gov.IsPaused(base.Add(time.Second)); !paused || !until.Equal(reset) {
			t.Fatalf("governor not paused: (%v, %v)", paused, until)
		}
	})

	t.Run("GraphQL RATELIMITED extension on HTTP 400 triggers cooldown", func(t *testing.T) {
		gov := NewRateLimitGovernor()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.UnixMilli(), 10))
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"errors":[{"message":"Too many requests","extensions":{"code":"RATELIMITED"}}]}`))
		}))
		defer srv.Close()

		c, err := NewClient(secret, WithEndpoint(srv.URL), WithRateLimitGovernor(gov), WithClientClock(func() time.Time { return base }))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Viewer(context.Background())
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("err = %v, want ErrRateLimited", err)
		}
		if paused, _ := gov.IsPaused(base.Add(time.Second)); !paused {
			t.Fatal("expected governor paused on GraphQL RATELIMITED")
		}
	})

	t.Run("HTTP 429 non-JSON body redacts secret", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("<html>429 for " + secret + "</html>"))
		}))
		defer srv.Close()

		c, err := NewClient(secret, WithEndpoint(srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Viewer(context.Background())
		if !errors.Is(err, ErrRateLimited) {
			t.Fatalf("err = %v, want ErrRateLimited", err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("429 HTML error leaked secret: %s", err.Error())
		}
	})
}
