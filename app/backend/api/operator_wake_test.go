package api

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hexokit/internal/operator"
)

// wakeServer builds a bare Server whose host.wake lives in a temp dir; the
// handler touches no tmux or sessions seam.
func wakeServer(t *testing.T) (*Server, string, *int) {
	t.Helper()
	wakePath := filepath.Join(t.TempDir(), "operator", "host.wake")
	notified := 0
	s := &Server{
		logger:         slog.New(slog.NewTextHandler(io.Discard, nil)),
		hostWakePathFn: func() (string, error) { return wakePath, nil },
		hostWakeNotify: func() { notified++ },
		nowFn:          func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
	return s, wakePath, &notified
}

func postWake(s *Server, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/operator/wake", strings.NewReader(body))
	s.buildRouter().ServeHTTP(rec, req)
	return rec
}

func TestOperatorWake_WritesMarkerBeforeAcknowledging(t *testing.T) {
	s, wakePath, notified := wakeServer(t)
	rec := postWake(s, `{"server":"work"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var got map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["server"] != "work" || got["reason"] != "manual" || len(got) != 2 {
		t.Errorf("receipt = %v, want {server:work, reason:manual}", got)
	}
	triggers, err := operator.ReadHostWake(wakePath)
	m := triggers["work"]
	if err != nil || m.Reason != "manual" || m.At != 1_700_000_000 {
		t.Fatalf("host.wake = %+v err=%v", triggers, err)
	}
	if fi, _ := os.Stat(wakePath); fi.Mode().Perm() != 0o600 {
		t.Errorf("marker mode = %v, want 0600", fi.Mode().Perm())
	}
	if *notified != 1 {
		t.Errorf("notify count = %d, want 1", *notified)
	}
}

func TestOperatorWake_EmptyServerTargetsHostScope(t *testing.T) {
	s, wakePath, notified := wakeServer(t)
	rec := postWake(s, `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	var got map[string]string
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got["server"] != operator.HostScope || got["reason"] != "manual" {
		t.Errorf("receipt = %v, want server=%s reason=manual", got, operator.HostScope)
	}
	triggers, err := operator.ReadHostWake(wakePath)
	if err != nil || triggers[operator.HostScope].Reason != "manual" {
		t.Fatalf("host.wake = %+v err=%v", triggers, err)
	}
	if *notified != 1 {
		t.Errorf("notify count = %d, want 1", *notified)
	}
}

func TestOperatorWake_CarriesReason(t *testing.T) {
	s, wakePath, _ := wakeServer(t)
	rec := postWake(s, `{"server":"work","reason":"  new note on pr-41 "}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d; body=%s", rec.Code, rec.Body.String())
	}
	if triggers, err := operator.ReadHostWake(wakePath); err != nil || triggers["work"].Reason != "new note on pr-41" {
		t.Errorf("host.wake = %+v err=%v", triggers, err)
	}
	if !strings.Contains(rec.Body.String(), `"reason":"new note on pr-41"`) {
		t.Errorf("receipt = %s", rec.Body.String())
	}
}

func TestOperatorWake_BadInputIs400AndWritesNothing(t *testing.T) {
	cases := map[string]string{
		"bad server name": `{"server":"bad name!"}`,
		"path server":     `{"server":"../x"}`,
		"newline reason":  `{"server":"work","reason":"a\nb"}`,
		"long reason":     `{"server":"work","reason":"` + strings.Repeat("x", operator.MaxWakeReasonRunes+1) + `"}`,
		"malformed json":  `{"server":`,
		"empty body":      ``,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			s, wakePath, notified := wakeServer(t)
			rec := postWake(s, body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body=%s", rec.Code, rec.Body.String())
			}
			var e map[string]string
			if err := json.NewDecoder(rec.Body).Decode(&e); err != nil || e["error"] == "" {
				t.Errorf("error body = %q (%v), want the repo's {error} shape", rec.Body.String(), err)
			}
			if _, err := os.Stat(wakePath); !os.IsNotExist(err) {
				t.Errorf("a rejected request created host.wake")
			}
			if *notified != 0 {
				t.Errorf("rejected request notified HostLoop")
			}
		})
	}
}

func TestOperatorWake_WriteFailureIs500(t *testing.T) {
	s, wakePath, _ := wakeServer(t)
	dir := filepath.Dir(wakePath)
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := postWake(s, `{"server":"work"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500; body=%s", rec.Code, rec.Body.String())
	}

	s.hostWakePathFn = func() (string, error) { return "", errors.New("no state home") }
	if rec := postWake(s, `{"server":"work"}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 for an unresolvable host.wake path", rec.Code)
	}
}

func TestOperatorWake_OnlyPostIsRouted(t *testing.T) {
	s, wakePath, _ := wakeServer(t)
	for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodDelete, http.MethodPatch} {
		rec := httptest.NewRecorder()
		s.buildRouter().ServeHTTP(rec, httptest.NewRequest(method, "/api/operator/wake?server=work", strings.NewReader(`{"server":"work"}`)))
		if rec.Code != http.StatusMethodNotAllowed && rec.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404/405", method, rec.Code)
		}
	}
	if _, err := os.Stat(wakePath); !os.IsNotExist(err) {
		t.Error("a non-POST request wrote host.wake")
	}
}
