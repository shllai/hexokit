package planmachine

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"hexokit/internal/linear"
)

// answerFake is one issue and one project map. fail names the step that fails
// once.
type answerFake struct {
	issue    linear.Issue
	content  string
	comments []string
	writes   []string
	fail     string
	states   []linear.WorkflowState
}

func newAnswerFake(kind string) *answerFake {
	return &answerFake{
		issue:  planIssue("SHL-1", kind, linear.StateReady),
		states: []linear.WorkflowState{{ID: "st-done", Name: linear.StateDone, Type: "completed"}},
	}
}

func (f *answerFake) step(name string) error {
	if f.fail == name {
		f.fail = ""
		return errors.New(name + " failed")
	}
	return nil
}

func (f *answerFake) GetIssue(context.Context, string) (linear.Issue, error) {
	return f.issue, f.step("issue")
}

func (f *answerFake) GetProject(context.Context, string) (linear.Project, error) {
	return linear.Project{ID: "proj-1", Content: f.content}, f.step("project")
}

func (f *answerFake) CreateComment(_ context.Context, _, body string) (linear.Comment, error) {
	if err := f.step("comment"); err != nil {
		return linear.Comment{}, err
	}
	f.comments = append(f.comments, body)
	f.writes = append(f.writes, "comment")
	// Linear rewrites list markers when it stores a body.
	f.issue.Result = &linear.ResultRecord{Body: strings.ReplaceAll(body, "\n- ", "\n* ")}
	return linear.Comment{ID: "c1", Body: body}, nil
}

func (f *answerFake) UpdateProjectContent(_ context.Context, _, content string) error {
	if err := f.step("map"); err != nil {
		return err
	}
	f.content = content
	f.writes = append(f.writes, "map")
	return nil
}

func (f *answerFake) GetTeamSchema(context.Context, string) (linear.TeamSchema, error) {
	return linear.TeamSchema{States: f.states}, f.step("schema")
}

func (f *answerFake) UpdateIssueState(context.Context, string, string) (linear.Issue, error) {
	if err := f.step("state"); err != nil {
		return linear.Issue{}, err
	}
	f.writes = append(f.writes, "state")
	f.issue.CanonicalState = linear.StateDone
	return f.issue, nil
}

var testAnswer = Answer{Result: "- **Outcome:** Ship both\n- **Notes:** badges first"}

func TestRecordAnswerResumesAfterAFailureAtEachStep(t *testing.T) {
	for _, step := range []string{"issue", "comment", "project", "map", "schema", "state"} {
		t.Run(step, func(t *testing.T) {
			f := newAnswerFake(linear.KindDecision)
			f.fail = step
			if _, err := RecordAnswer(context.Background(), f, "abc", "SHL-1", testAnswer); err == nil {
				t.Fatal("want the step's error")
			}
			if f.issue.CanonicalState == linear.StateDone {
				t.Fatal("a failed answer closed the issue")
			}
			record, err := RecordAnswer(context.Background(), f, "abc", "SHL-1", testAnswer)
			if err != nil || record == nil {
				t.Fatalf("retry: %v %v", record, err)
			}
			if want := []string{"comment", "map", "state"}; !slices.Equal(f.writes, want) {
				t.Fatalf("writes = %v, want each once %v", f.writes, want)
			}
		})
	}
}

func TestRecordAnswerGateLeavesTheMapAlone(t *testing.T) {
	f := newAnswerFake(linear.KindGate)
	if _, err := RecordAnswer(context.Background(), f, "abc", "SHL-1", Answer{Result: "Approve"}); err != nil {
		t.Fatal(err)
	}
	if want := []string{"comment", "state"}; !slices.Equal(f.writes, want) {
		t.Fatalf("writes = %v, want %v", f.writes, want)
	}
}

func TestRecordAnswerRefusals(t *testing.T) {
	ctx := context.Background()
	if _, err := RecordAnswer(ctx, newAnswerFake(linear.KindGate), "abc", "SHL-1", Answer{Result: "## Result\n\n"}); !errors.Is(err, ErrEmptyAnswer) {
		t.Errorf("empty: %v", err)
	}
	var refused *NotAnswerableError
	build := newAnswerFake(linear.KindBuild)
	if _, err := RecordAnswer(ctx, build, "abc", "SHL-1", testAnswer); !errors.As(err, &refused) || err.Error() != "SHL-1 is not a decision or gate" {
		t.Errorf("build: %v", err)
	}
	done := newAnswerFake(linear.KindGate)
	done.issue.CanonicalState = linear.StateDone
	if _, err := RecordAnswer(ctx, done, "abc", "SHL-1", testAnswer); !errors.As(err, &refused) || err.Error() != "SHL-1 is already Done" {
		t.Errorf("done: %v", err)
	}
	if len(build.writes)+len(done.writes) != 0 {
		t.Errorf("a refused answer wrote: %v %v", build.writes, done.writes)
	}
	noDone := newAnswerFake(linear.KindGate)
	noDone.states = nil
	var missing *MissingStateError
	if _, err := RecordAnswer(ctx, noDone, "abc", "SHL-1", testAnswer); !errors.As(err, &missing) || missing.State != linear.StateDone {
		t.Errorf("missing state: %v", err)
	}
}

func TestAnswerGist(t *testing.T) {
	if got := answerGist(Answer{Result: "## Result\n\n- Ship both\nmore"}); got != "Ship both" {
		t.Errorf("gist = %q", got)
	}
	if got := answerGist(Answer{Result: "x", Gist: " two\n words "}); got != "two words" {
		t.Errorf("gist = %q", got)
	}
	long := answerGist(Answer{Result: strings.Repeat("é", MaxGistBytes)})
	if len(long) > MaxGistBytes || !utf8.ValidString(long) || !strings.HasSuffix(long, "…") {
		t.Errorf("long gist = %d bytes %q", len(long), long)
	}
}

func TestRecordReject_CrashSafeOrderAndRefusals(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{linear.KindGate, linear.KindDecision} {
		t.Run("accepts_"+kind, func(t *testing.T) {
			f := newAnswerFake(kind)
			f.states = append(f.states, linear.WorkflowState{ID: "st-cancel", Name: linear.StateCanceled, Type: "canceled"})
			f.fail = "state"
			if _, err := RecordReject(ctx, f, "abc", "SHL-1", "Scope exceeds Q1 budget"); err == nil {
				t.Fatal("expected state step failure")
			}
			if f.issue.CanonicalState == linear.StateCanceled {
				t.Fatal("issue moved despite state failure")
			}
			// Retry completes idempotently without duplicate comments or touching the map.
			rec, err := RecordReject(ctx, f, "abc", "SHL-1", "Scope exceeds Q1 budget")
			if err != nil || rec == nil {
				t.Fatalf("retry RecordReject: %v %v", rec, err)
			}
			if want := []string{"comment", "state"}; !slices.Equal(f.writes, want) {
				t.Fatalf("writes = %v, want %v", f.writes, want)
			}
			if len(f.comments) != 1 || !strings.Contains(f.comments[0], "- **Rejected:** Scope exceeds Q1 budget") {
				t.Fatalf("comments = %v", f.comments)
			}
		})
	}

	t.Run("refuses empty reason, AI-owned, and terminal", func(t *testing.T) {
		f := newAnswerFake(linear.KindGate)
		if _, err := RecordReject(ctx, f, "abc", "SHL-1", "  \n## Result\n"); !errors.Is(err, ErrEmptyReason) {
			t.Errorf("empty reason = %v, want ErrEmptyReason", err)
		}
		var refused *NotAnswerableError
		build := newAnswerFake(linear.KindBuild)
		if _, err := RecordReject(ctx, build, "abc", "SHL-1", "nope"); !errors.As(err, &refused) {
			t.Errorf("build = %v, want NotAnswerableError", err)
		}
		done := newAnswerFake(linear.KindGate)
		done.issue.CanonicalState = linear.StateDone
		if _, err := RecordReject(ctx, done, "abc", "SHL-1", "nope"); !errors.As(err, &refused) {
			t.Errorf("done = %v, want NotAnswerableError", err)
		}
		if len(build.writes)+len(done.writes) != 0 {
			t.Fatalf("refused writes: %v %v", build.writes, done.writes)
		}
	})
}
