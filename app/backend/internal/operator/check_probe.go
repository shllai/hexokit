package operator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"hexokit/internal/ghprobe"
)

var checkEveryDefault, _ = time.ParseDuration(checkEveryDefaultText)

// GitHub PR fields shared by probes and transition rules.
const (
	PRFieldState            = "state"
	PRFieldMergedAt         = "mergedAt"
	PRFieldMergeable        = "mergeable"
	PRFieldIsDraft          = "isDraft"
	PRFieldMergeStateStatus = "mergeStateStatus"
)

const prMergeabilityUnknown = "UNKNOWN"

var attemptPRProbeFields = []string{
	PRFieldState, PRFieldMergedAt, PRFieldMergeable, PRFieldIsDraft, PRFieldMergeStateStatus,
}

func attemptPRArgv(pr *AttemptPR) []string {
	return []string{
		"gh", "pr", "view", strconv.Itoa(pr.Number),
		"--repo", pr.RepoNWO,
		"--json", strings.Join(attemptPRProbeFields, ","),
	}
}

type probeOutcome struct {
	argv      []string
	checkedAt *string
	at        string
	stdout    string
	err       error
}

func (o probeOutcome) matchesWatch(w Watch) bool {
	return slices.Equal(o.argv, w.Probe.Argv) && equalStrPtr(o.checkedAt, w.CheckedAt)
}

func (o probeOutcome) matchesAttemptPR(pr *AttemptPR) bool {
	return pr != nil && slices.Equal(o.argv, attemptPRArgv(pr)) && equalStrPtr(o.checkedAt, pr.CheckedAt)
}

func shellDue(checkedAt, checkEvery *string, now time.Time) bool {
	if checkedAt == nil || *checkedAt == "" {
		return true
	}
	ce, ok := parseCheckEvery(checkEvery)
	if !ok {
		ce = checkEveryDefault
	}
	t, err := time.Parse(time.RFC3339, *checkedAt)
	if err != nil {
		return true
	}
	return !now.Before(t.Add(ce))
}

func attemptPRDue(pr *AttemptPR, now time.Time) bool {
	var ce *string
	if pr.CheckEvery != "" {
		ce = &pr.CheckEvery
	}
	return shellDue(pr.CheckedAt, ce, now)
}

func runDueProbes(ctx context.Context, st *State, targetServers map[string]bool, includeHostWide bool, obs *observation, budget time.Duration) {
	deadline := time.Now().Add(budget)

	for _, a := range st.Attempts {
		if !targetServers[a.Workspace] {
			continue
		}
		if a.Paused || a.PR == nil || a.PR.Terminal != "" || a.PR.Number <= 0 || a.PR.RepoNWO == "" {
			continue
		}
		if !attemptPRDue(a.PR, obs.now) {
			continue
		}
		if time.Now().After(deadline) {
			obs.skips[a.ID] = CheckNotice{ID: a.ID, Kind: NoticeSkipped, Error: skipBudgetText, Failures: a.PR.Failures}
			continue
		}
		if !ghAvailableFn(ctx) {
			obs.skips[a.ID] = CheckNotice{ID: a.ID, Kind: NoticeGHUnavailable, Error: skipGHText, Failures: a.PR.Failures}
			continue
		}
		argv := attemptPRArgv(a.PR)
		stdout, err := probeRunnerFn(ctx, argv)
		obs.probes[a.ID] = probeOutcome{
			argv:      argv,
			checkedAt: a.PR.CheckedAt,
			at:        nowRFC3339(),
			stdout:    stdout,
			err:       err,
		}
	}

	for _, w := range st.Watches {
		if w.Workspace == "" {
			if !includeHostWide {
				continue
			}
		} else if !targetServers[w.Workspace] {
			continue
		}
		if w.Probe.Mode != probeShell || w.Paused || watchDone(w) || !shellDue(w.CheckedAt, w.CheckEvery, obs.now) {
			continue
		}
		if time.Now().After(deadline) {
			obs.skips[w.ID] = CheckNotice{ID: w.ID, Kind: NoticeSkipped, Error: skipBudgetText, Failures: w.Failures}
			continue
		}
		if w.Kind == WatchKindGitHubPR && !ghAvailableFn(ctx) {
			obs.skips[w.ID] = CheckNotice{ID: w.ID, Kind: NoticeGHUnavailable, Error: skipGHText, Failures: w.Failures}
			continue
		}
		stdout, err := probeRunnerFn(ctx, w.Probe.Argv)
		obs.probes[w.ID] = probeOutcome{
			argv:      slices.Clone(w.Probe.Argv),
			checkedAt: w.CheckedAt,
			at:        nowRFC3339(),
			stdout:    stdout,
			err:       err,
		}
	}
}

func defaultGHAvailable(ctx context.Context) bool {
	return ghprobe.Available(ctx, probeTimeout)
}

func defaultProbeRunner(ctx context.Context, argv []string) (string, error) {
	if len(argv) == 0 {
		return "", errors.New("empty probe argv")
	}
	if _, err := exec.LookPath(argv[0]); err != nil {
		return "", err
	}
	cctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	out, err := exec.CommandContext(cctx, argv[0], argv[1:]...).Output()
	if err == nil {
		return string(out), nil
	}
	if errors.Is(cctx.Err(), context.DeadlineExceeded) {
		return "", fmt.Errorf("timeout after %s", probeTimeout)
	}
	msg := err.Error()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		msg = fmt.Sprintf("exit %d", ee.ExitCode())
		if first, _, _ := strings.Cut(strings.TrimSpace(string(ee.Stderr)), "\n"); first != "" {
			msg += ": " + first
		}
	}
	return "", errors.New(msg)
}

func applyAttemptPRProbe(a *Attempt, obs observation) ([]CheckDelta, *CheckNotice) {
	out, ok := obs.probes[a.ID]
	if !ok || a.Paused || a.PR == nil || a.PR.Terminal != "" || !out.matchesAttemptPR(a.PR) {
		return nil, nil
	}
	a.PR.CheckedAt = &out.at
	a.CheckedAt = &out.at
	obj, failure := parseProbeOutput(out)
	if failure != "" {
		a.PR.Failures++
		a.Failures = a.PR.Failures
		if a.PR.Failures >= failurePauseCap {
			a.Paused = true
		}
		return nil, &CheckNotice{ID: a.ID, Kind: NoticeProbeError, Error: failure, Failures: a.PR.Failures}
	}
	a.PR.Failures = 0
	a.Failures = 0
	newLast := extractProbeFields(obj, attemptPRProbeFields)
	normalizeJSONNumbers(newLast)
	retainUnknownMergeability(a.PR.Last, newLast)

	var deltas []CheckDelta
	if reflect.DeepEqual(newLast, a.PR.Last) {
		a.PR.Unchanged++
		a.Unchanged = a.PR.Unchanged
	} else {
		deltas = append(deltas, CheckDelta{
			Kind:   DeltaChanged,
			ID:     a.ID,
			Fields: fieldChanges(a.PR.Last, newLast, attemptPRProbeFields),
			First:  len(a.PR.Last) == 0,
		})
		a.PR.Unchanged = 0
		a.Unchanged = 0
		a.PR.Last = newLast
		a.UpdatedAt = out.at
	}

	doneWhen := a.PR.DoneWhen
	if doneWhen == "" {
		doneWhen = watchKinds[WatchKindGitHubPR].doneWhen
	}
	if evalDoneWhen(doneWhen, a.PR.Last) {
		if s, _ := a.PR.Last[PRFieldState].(string); strings.EqualFold(s, "CLOSED") {
			a.PR.Terminal = "closed"
		} else {
			a.PR.Terminal = "merged"
		}
		if !a.IsDone() {
			doneAt := out.at
			a.DoneAt = &doneAt
		}
		a.UpdatedAt = out.at
	}
	return deltas, nil
}

func applyWatchProbeOutcome(w *Watch, obs observation) ([]CheckDelta, *CheckNotice) {
	out, ok := obs.probes[w.ID]
	if !ok || !out.matchesWatch(*w) || w.Paused || watchDone(*w) {
		return nil, nil
	}
	w.CheckedAt = &out.at
	obj, failure := parseProbeOutput(out)
	if failure != "" {
		w.Failures++
		if w.Failures >= failurePauseCap {
			w.Paused = true
		}
		return nil, &CheckNotice{ID: w.ID, Kind: NoticeProbeError, Error: failure, Failures: w.Failures}
	}
	w.Failures = 0
	newLast := obj
	if len(w.Probe.Fields) > 0 {
		newLast = extractProbeFields(obj, w.Probe.Fields)
	}
	normalizeJSONNumbers(newLast)
	retainUnknownMergeability(w.Last, newLast)
	if reflect.DeepEqual(newLast, w.Last) {
		w.Unchanged++
		return nil, nil
	}
	delta := CheckDelta{
		Kind: DeltaChanged, ID: w.ID, Fields: fieldChanges(w.Last, newLast, w.Probe.Fields),
		First: len(w.Last) == 0,
	}
	w.Unchanged = 0
	w.Last = newLast
	w.UpdatedAt = out.at
	return []CheckDelta{delta}, nil
}

func retainUnknownMergeability(oldLast, newLast map[string]interface{}) bool {
	retained := false
	for _, field := range [...]string{PRFieldMergeable, PRFieldMergeStateStatus} {
		if previous := oldLast[field]; previous != nil && newLast[field] == prMergeabilityUnknown {
			newLast[field] = previous
			retained = true
		}
	}
	return retained
}

func parseProbeOutput(out probeOutcome) (map[string]interface{}, string) {
	if out.err != nil {
		return nil, out.err.Error()
	}
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(out.stdout), &obj); err != nil || obj == nil {
		return nil, "stdout is not a JSON object"
	}
	return obj, ""
}

func fieldChanges(oldLast, newLast map[string]interface{}, fields []string) map[string]FieldChange {
	if len(fields) == 0 {
		for k := range newLast {
			fields = append(fields, k)
		}
		for k := range oldLast {
			if _, ok := newLast[k]; !ok {
				fields = append(fields, k)
			}
		}
		sort.Strings(fields)
	}
	changes := map[string]FieldChange{}
	for _, f := range fields {
		segs := strings.Split(f, ".")
		from, to := getPathValue(oldLast, segs), getPathValue(newLast, segs)
		if !reflect.DeepEqual(from, to) {
			changes[f] = FieldChange{From: from, To: to}
		}
	}
	return changes
}
