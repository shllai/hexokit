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
	reset := base.Add(60 * time.Minute)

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

	// HTTP 429 with 60-minute X-RateLimit-Requests-Reset caps pause to <= maxRateLimitCooldown
	// (30s -> 60s -> 2m backoff) while preserving the full 60m ResetAt window for IsLowBudget.
	h429 := http.Header{}
	h429.Set("X-RateLimit-Requests-Limit", "2500")
	h429.Set("X-RateLimit-Requests-Remaining", "0")
	h429.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.Unix(), 10))

	wantSteps := []time.Duration{
		initialRateLimitCooldown,
		2 * initialRateLimitCooldown,
		maxRateLimitCooldown,
		maxRateLimitCooldown,
	}
	now := base
	for i, step := range wantSteps {
		gotUntil := gov.ObserveResponse(h429, http.StatusTooManyRequests, false, now)
		wantUntil := now.Add(step)
		if !gotUntil.Equal(wantUntil) {
			t.Fatalf("429 #%d pauseUntil = %v, want %v (step %s)", i+1, gotUntil, wantUntil, step)
		}
		if gotUntil.Sub(now) > maxRateLimitCooldown {
			t.Fatalf("429 #%d pause %s exceeded maxRateLimitCooldown %s", i+1, gotUntil.Sub(now), maxRateLimitCooldown)
		}
		if !gov.State().ResetAt.Equal(reset) {
			t.Fatalf("429 #%d State().ResetAt = %v, want full window %v", i+1, gov.State().ResetAt, reset)
		}
		if paused, until := gov.IsPaused(now.Add(time.Second)); !paused || !until.Equal(wantUntil) {
			t.Fatalf("429 #%d IsPaused = (%v, %v), want (true, %v)", i+1, paused, until, wantUntil)
		}
		if paused, _ := gov.IsPaused(wantUntil); paused {
			t.Fatalf("429 #%d expected pause to expire at %v", i+1, wantUntil)
		}
		// After short cooldown expires, ResetAt is still 60m out so IsLowBudget stays true.
		if !gov.IsLowBudget(wantUntil) {
			t.Fatalf("429 #%d expected IsLowBudget to remain true while ResetAt (%v) is in future", i+1, reset)
		}
		now = wantUntil
	}
}

func TestRateLimitGovernor_RetryAfterShorterResetAndFallbackCooldown(t *testing.T) {
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	// Retry-After preferred over 60m X-RateLimit-Requests-Reset.
	gov := NewRateLimitGovernor()
	h := http.Header{}
	h.Set("Retry-After", "90")
	h.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(base.Add(60*time.Minute).UnixMilli(), 10))
	until := gov.ObserveResponse(h, http.StatusTooManyRequests, false, base)
	if !until.Equal(base.Add(90 * time.Second)) {
		t.Fatalf("Retry-After 90 = %v, want +90s", until)
	}
	if !gov.State().ResetAt.Equal(base.Add(60 * time.Minute)) {
		t.Fatalf("State().ResetAt = %v, want +60m", gov.State().ResetAt)
	}

	// Retry-After exceeding maxRateLimitCooldown is capped at maxRateLimitCooldown.
	govCap := NewRateLimitGovernor()
	hCap := http.Header{}
	hCap.Set("Retry-After", "3600")
	untilCap := govCap.ObserveResponse(hCap, http.StatusTooManyRequests, false, base)
	if !untilCap.Equal(base.Add(maxRateLimitCooldown)) {
		t.Fatalf("capped Retry-After = %v, want +%s", untilCap, maxRateLimitCooldown)
	}

	// X-RateLimit-Requests-Reset shorter than backoff is honored verbatim.
	govShort := NewRateLimitGovernor()
	hShort := http.Header{}
	shortReset := base.Add(10 * time.Second)
	hShort.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(shortReset.UnixMilli(), 10))
	untilShort := govShort.ObserveResponse(hShort, http.StatusTooManyRequests, false, base)
	if !untilShort.Equal(shortReset) {
		t.Fatalf("short reset = %v, want %v", untilShort, shortReset)
	}

	// Missing headers fall back to bounded initial cooldown.
	govFallback := NewRateLimitGovernor()
	untilFallback := govFallback.ObserveResponse(http.Header{}, http.StatusTooManyRequests, false, base)
	if !untilFallback.Equal(base.Add(initialRateLimitCooldown)) {
		t.Fatalf("fallback cooldown = %v, want +%s", untilFallback, initialRateLimitCooldown)
	}
}

func TestRateLimitGovernor_HealthyResponseClearsPauseImmediately(t *testing.T) {
	gov := NewRateLimitGovernor()
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset60m := base.Add(60 * time.Minute)

	// Escalate backoff to maxRateLimitCooldown (3 consecutive 429s).
	h429 := http.Header{}
	h429.Set("X-RateLimit-Requests-Limit", "2500")
	h429.Set("X-RateLimit-Requests-Remaining", "0")
	h429.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset60m.UnixMilli(), 10))
	now := base
	for range 3 {
		until := gov.ObserveResponse(h429, http.StatusTooManyRequests, false, now)
		now = until
	}
	// Trigger one more at `now` so PausedUntil = now + 2m.
	pausedUntil := gov.ObserveResponse(h429, http.StatusTooManyRequests, false, now)
	if !pausedUntil.Equal(now.Add(maxRateLimitCooldown)) {
		t.Fatalf("pausedUntil = %v, want +2m", pausedUntil)
	}

	probeAt := now.Add(5 * time.Second) // Well before pausedUntil.

	// Non-healthy 500 response MUST NOT clear the active pause.
	gov.ObserveResponse(http.Header{}, http.StatusInternalServerError, false, probeAt)
	if paused, _ := gov.IsPaused(probeAt); !paused {
		t.Fatal("500 response must not clear active pause")
	}

	// HTTP 200 with remaining == 0 MUST NOT clear the active pause.
	hZero := http.Header{}
	hZero.Set("X-RateLimit-Requests-Limit", "2500")
	hZero.Set("X-RateLimit-Requests-Remaining", "0")
	hZero.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset60m.UnixMilli(), 10))
	gov.ObserveResponse(hZero, http.StatusOK, false, probeAt)
	if paused, _ := gov.IsPaused(probeAt); !paused {
		t.Fatal("200 with remaining=0 must not clear active pause")
	}

	// Healthy 200 with remaining > 0 clears PausedUntil immediately even while now < PausedUntil.
	hOK := http.Header{}
	hOK.Set("X-RateLimit-Requests-Limit", "2500")
	hOK.Set("X-RateLimit-Requests-Remaining", "500")
	hOK.Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset60m.UnixMilli(), 10))
	gov.ObserveResponse(hOK, http.StatusOK, false, probeAt)
	if paused, until := gov.IsPaused(probeAt); paused || !until.IsZero() {
		t.Fatalf("expected healthy 200 with remaining>0 to clear pause immediately, got (%v, %v)", paused, until)
	}
	if !gov.State().PausedUntil.IsZero() {
		t.Fatalf("State().PausedUntil = %v, want zero", gov.State().PausedUntil)
	}

	// Consecutive backoff counter was reset, so a subsequent 429 starts back at initialRateLimitCooldown (30s).
	afterResetUntil := gov.ObserveResponse(h429, http.StatusTooManyRequests, false, probeAt.Add(time.Second))
	if !afterResetUntil.Equal(probeAt.Add(time.Second + initialRateLimitCooldown)) {
		t.Fatalf("after-reset 429 pauseUntil = %v, want +%s", afterResetUntil, initialRateLimitCooldown)
	}

	// Healthy 200 without remaining header also clears active pause immediately.
	gov.ObserveResponse(http.Header{}, http.StatusOK, false, probeAt.Add(2*time.Second))
	if paused, _ := gov.IsPaused(probeAt.Add(2 * time.Second)); paused {
		t.Fatal("expected healthy 200 without remaining header to clear pause immediately")
	}
}

func TestClient_RateLimitHTTP429AndGraphQLRATELIMITED(t *testing.T) {
	base := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	reset := base.Add(60 * time.Minute)
	secret := "lin_api_secret_rate_limit_123456"

	t.Run("HTTP 429 JSON error updates governor with bounded cooldown and returns RateLimitError", func(t *testing.T) {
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
		wantCooldown := base.Add(initialRateLimitCooldown)
		if !rlErr.ResetAt.Equal(wantCooldown) {
			t.Fatalf("ResetAt = %v, want bounded %v", rlErr.ResetAt, wantCooldown)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("error leaked secret: %s", err.Error())
		}
		if paused, until := gov.IsPaused(base.Add(time.Second)); !paused || !until.Equal(wantCooldown) {
			t.Fatalf("governor pause = (%v, %v), want (true, %v)", paused, until, wantCooldown)
		}
		if !gov.State().ResetAt.Equal(reset) {
			t.Fatalf("State().ResetAt = %v, want full window %v", gov.State().ResetAt, reset)
		}
	})

	t.Run("GraphQL RATELIMITED extension on HTTP 400 triggers bounded cooldown", func(t *testing.T) {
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
		if paused, until := gov.IsPaused(base.Add(time.Second)); !paused || until.Sub(base) > maxRateLimitCooldown {
			t.Fatalf("governor pause = (%v, %v), want bounded <= %s", paused, until, maxRateLimitCooldown)
		}
	})

	t.Run("HTTP 429 non-JSON body redacts secret and bounds nil-governor cooldown", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("X-RateLimit-Requests-Reset", strconv.FormatInt(reset.UnixMilli(), 10))
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("<html>429 for " + secret + "</html>"))
		}))
		defer srv.Close()

		c, err := NewClient(secret, WithEndpoint(srv.URL), WithClientClock(func() time.Time { return base }))
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Viewer(context.Background())
		var rlErr *RateLimitError
		if !errors.Is(err, ErrRateLimited) || !errors.As(err, &rlErr) {
			t.Fatalf("err = %v, want *RateLimitError", err)
		}
		if rlErr.ResetAt.Sub(base) > maxRateLimitCooldown {
			t.Fatalf("nil-governor ResetAt = %v, exceeds maxRateLimitCooldown %s", rlErr.ResetAt, maxRateLimitCooldown)
		}
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("429 HTML error leaked secret: %s", err.Error())
		}
	})
}
