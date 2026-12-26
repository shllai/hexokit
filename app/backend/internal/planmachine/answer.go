package planmachine

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"hexokit/internal/linear"
	"hexokit/internal/textclip"
)

// MaxGistBytes bounds the one-line bullet an answer adds to the plan map.
const MaxGistBytes = 300

// ErrEmptyAnswer rejects an answer with no content line.
var ErrEmptyAnswer = errors.New("result must not be empty")

// ErrEmptyReason rejects a rejection with no content line.
var ErrEmptyReason = errors.New("rejection reason must not be empty")

// NotAnswerableError says why an issue takes no answer. State is empty when the
// issue's kind is the reason.
type NotAnswerableError struct {
	Key   string
	State string
}

func (e *NotAnswerableError) Error() string {
	if e.State == "" {
		return e.Key + " is not a decision or gate"
	}
	return e.Key + " is already " + e.State
}

// MissingStateError is a team without one of the workflow states a plan uses.
type MissingStateError struct {
	TeamKey string
	State   string
}

func (e *MissingStateError) Error() string {
	return fmt.Sprintf("team %s has no %q state; run `xk plan init`", e.TeamKey, e.State)
}

// IssueMover is the Linear surface that moves an issue between workflow states.
type IssueMover interface {
	GetTeamSchema(ctx context.Context, teamID string) (linear.TeamSchema, error)
	UpdateIssueState(ctx context.Context, issueID, stateID string) (linear.Issue, error)
}

// AnswerClient is the Linear surface RecordAnswer uses. *linear.Client
// satisfies it.
type AnswerClient interface {
	IssueMover
	GetIssue(ctx context.Context, keyOrID string) (linear.Issue, error)
	GetProject(ctx context.Context, idOrSlug string) (linear.Project, error)
	CreateComment(ctx context.Context, issueID, body string) (linear.Comment, error)
	UpdateProjectContent(ctx context.Context, projectID, content string) error
}

// Answer is a human's answer to a decision or gate. An empty Gist takes the
// result's first content line.
type Answer struct {
	Result string
	Gist   string
}

// Validate reports ErrEmptyAnswer for a result with no content line.
func (a Answer) Validate() error {
	if firstContentLine(a.Result) == "" {
		return ErrEmptyAnswer
	}
	return nil
}

// RecordAnswer writes an answer in an order where any failure leaves the issue
// open and a retry finishes it: the `## Result` comment, the map bullet
// (decisions only), then Done. The issue is read from Linear, never a cache.
// The caller checks that the issue belongs to the plan projectRef names, and
// serializes answers to one plan: the map is written back whole.
func RecordAnswer(ctx context.Context, client AnswerClient, projectRef, key string, answer Answer) (*linear.ResultRecord, error) {
	if err := answer.Validate(); err != nil {
		return nil, err
	}
	issue, err := client.GetIssue(ctx, key)
	if err != nil {
		return nil, err
	}
	if err := checkAnswerable(issue); err != nil {
		return nil, err
	}
	record, err := postResult(ctx, client, issue, linear.FormatResultComment(answer.Result))
	if err != nil {
		return nil, err
	}
	if issue.Kind == linear.KindDecision {
		if err := recordDecision(ctx, client, projectRef, issue, answerGist(answer)); err != nil {
			return nil, err
		}
	}
	if err := MoveIssue(ctx, client, issue, linear.StateDone); err != nil {
		return nil, err
	}
	return record, nil
}

// ValidateRejectReason reports ErrEmptyReason when reason has no content line.
func ValidateRejectReason(reason string) error {
	if firstContentLine(reason) == "" {
		return ErrEmptyReason
	}
	return nil
}

func formatRejectResult(reason string) string {
	trimmed := strings.TrimSpace(reason)
	if !strings.Contains(trimmed, "\n") {
		trimmed = "- **Rejected:** " + trimmed
	}
	return linear.FormatResultComment(trimmed)
}

// RecordReject denies an open gate or drops an open decision in crash-safe
// order: write the canonical `## Result` denial comment first, then transition
// the issue to Canceled (never Done).
func RecordReject(ctx context.Context, client AnswerClient, projectRef, key, reason string) (*linear.ResultRecord, error) {
	_ = projectRef
	if err := ValidateRejectReason(reason); err != nil {
		return nil, err
	}
	issue, err := client.GetIssue(ctx, key)
	if err != nil {
		return nil, err
	}
	if err := checkAnswerable(issue); err != nil {
		return nil, err
	}
	record, err := postResult(ctx, client, issue, formatRejectResult(reason))
	if err != nil {
		return nil, err
	}
	if err := MoveIssue(ctx, client, issue, linear.StateCanceled); err != nil {
		return nil, err
	}
	return record, nil
}

// MoveIssue moves issue to its team's workflow state named state.
func MoveIssue(ctx context.Context, client IssueMover, issue linear.Issue, state string) error {
	schema, err := client.GetTeamSchema(ctx, issue.TeamID)
	if err != nil {
		return err
	}
	stateID, ok := schema.FindStateID(state)
	if !ok {
		return &MissingStateError{TeamKey: issue.TeamKey, State: state}
	}
	_, err = client.UpdateIssueState(ctx, issue.ID, stateID)
	return err
}

// checkAnswerable limits answers to human-owned kinds: an AI kind completes
// only on its own evidence, such as a merged PR.
func checkAnswerable(issue linear.Issue) error {
	if issue.Kind != linear.KindDecision && issue.Kind != linear.KindGate {
		return &NotAnswerableError{Key: issue.Identifier}
	}
	switch issue.CanonicalState {
	case linear.StateDone, linear.StateCanceled, linear.StateDuplicate:
		return &NotAnswerableError{Key: issue.Identifier, State: issue.CanonicalState}
	}
	return nil
}

func postResult(ctx context.Context, client AnswerClient, issue linear.Issue, comment string) (*linear.ResultRecord, error) {
	if issue.Result != nil && sameMarkdown(issue.Result.Body, comment) {
		return issue.Result, nil
	}
	c, err := client.CreateComment(ctx, issue.ID, comment)
	if err != nil {
		return nil, err
	}
	c.Body = comment
	return linear.ExtractResult([]linear.Comment{c}), nil
}

// sameMarkdown compares ignoring whitespace runs and the list marker, which
// Linear rewrites when it stores a body.
func sameMarkdown(a, b string) bool {
	canonical := func(s string) string {
		lines := strings.Split(s, "\n")
		out := []string{}
		for _, line := range lines {
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			if fields[0] == "-" || fields[0] == "+" {
				fields[0] = "*"
			}
			out = append(out, strings.Join(fields, " "))
		}
		return strings.Join(out, "\n")
	}
	return canonical(a) == canonical(b)
}

// firstContentLine is the first line that is neither blank nor a heading,
// without its list marker.
func firstContentLine(markdown string) string {
	for _, line := range strings.Split(markdown, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, marker := range []string{"- ", "* ", "+ "} {
			line = strings.TrimPrefix(line, marker)
		}
		return strings.TrimSpace(line)
	}
	return ""
}

// answerGist is the single bounded line the map records for an answer.
func answerGist(a Answer) string {
	gist := strings.Join(strings.Fields(a.Gist), " ")
	if gist == "" {
		gist = firstContentLine(a.Result)
	}
	return textclip.Truncate(gist, MaxGistBytes)
}

func recordDecision(ctx context.Context, client AnswerClient, projectRef string, issue linear.Issue, gist string) error {
	project, err := client.GetProject(ctx, projectRef)
	if err != nil {
		return err
	}
	content := linear.AppendDecisionToMap(project.Content, issue.Identifier, issue.Title, issue.URL, gist)
	if content == project.Content {
		return nil
	}
	return client.UpdateProjectContent(ctx, project.ID, content)
}
