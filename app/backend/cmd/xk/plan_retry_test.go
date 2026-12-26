package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestPlanRetry_DaemonWithHintAndFallbackAndRefusals(t *testing.T) {
	t.Run("daemon-first with --hint", func(t *testing.T) {
		fake, _ := clearRig(t)
		fake.issues = append(fake.issues, &clearIssue{key: "SHL-13", kind: "build", state: "Needs Input"})

		var gotPath, gotBody string
		useDaemon(t, func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			gotPath, gotBody = r.URL.Path, string(raw)
			_, _ = w.Write([]byte(`{"issue":"SHL-13","state":"Ready","woke":[{"workspace":"work-ws","loop":true}],"unreadable":[]}`))
		})

		out, err := runPlanCLI(t, "", "retry", "shl-13", "--hint", "Rebase onto origin/main first", "--json")
		if err != nil {
			t.Fatalf("retry failed: %v (%s)", err, out)
		}
		if gotPath != "/api/plans/"+clearSlug+"/issues/SHL-13/state" || !strings.Contains(gotBody, `"Ready"`) {
			t.Fatalf("daemon request = %s %s", gotPath, gotBody)
		}
		comments := fake.find("SHL-13").comments
		if len(comments) != 1 || comments[0] != "Retry hint: Rebase onto origin/main first" {
			t.Fatalf("comments = %v", comments)
		}

		var doc struct {
			OK     bool             `json:"ok"`
			Result planRetryReceipt `json:"result"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil {
			t.Fatalf("unmarshal: %v\n%s", err, out)
		}
		if !doc.OK || doc.Result.Issue != "SHL-13" || doc.Result.State != "Ready" || doc.Result.HintCommentID != "cm" || doc.Result.Direct {
			t.Fatalf("unexpected receipt: %+v", doc)
		}
	})

	t.Run("direct fallback when no daemon is listening", func(t *testing.T) {
		fake, cronDir := clearRig(t)
		fake.issues = append(fake.issues, &clearIssue{key: "SHL-14", kind: "research", state: "Needs Input"})

		out, err := runPlanCLI(t, "Check edge case\n", "retry", "SHL-14", "--hint", "-", "--json")
		if err != nil {
			t.Fatalf("retry direct fallback failed: %v (%s)", err, out)
		}
		if fake.find("SHL-14").state != "Ready" {
			t.Fatalf("state = %q, want Ready", fake.find("SHL-14").state)
		}
		if got := woken(t, cronDir); !slices.Equal(got, []string{"other-ws", "work-ws"}) {
			t.Fatalf("woken = %v", got)
		}
		var doc struct {
			OK     bool             `json:"ok"`
			Result planRetryReceipt `json:"result"`
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || !doc.Result.Direct || doc.Result.HintCommentID == "" {
			t.Fatalf("unexpected direct receipt: %s (%v)", out, err)
		}
	})

	t.Run("refuses human-owned and terminal issues without writing", func(t *testing.T) {
		fake, _ := clearRig(t)
		fake.issues = append(fake.issues,
			&clearIssue{key: "SHL-20", kind: "build", state: "Done"},
			&clearIssue{key: "SHL-21", kind: "build", state: "Canceled"},
		)
		for _, tc := range []struct {
			name string
			key  string
		}{
			{"decision", "SHL-105"},
			{"gate", "SHL-106"},
			{"done build", "SHL-20"},
			{"canceled build", "SHL-21"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				before := len(fake.writes)
				if _, err := runPlanCLI(t, "", "retry", tc.key); err == nil {
					t.Fatalf("expected error retrying %s", tc.key)
				}
				if len(fake.writes) != before {
					t.Fatalf("refused retry wrote to Linear: %v", fake.writes[before:])
				}
			})
		}
	})
}
