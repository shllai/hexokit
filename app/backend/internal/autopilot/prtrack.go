package autopilot

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"hexokit/internal/operator"
	"hexokit/internal/validate"
)

const (
	prTrackCheckEvery = "5m"
	prTrackThen       = "merge-auto: ready and merge this PR when its required checks are green"
	prWatchThen       = "watch: route conflicts and red checks to the authoring agent; merge only on the user's word"
	prTrackedMerged   = "merged"
	prTrackedClosed   = "closed"
)

func (e *engine) nameWithOwner(ctx context.Context, repo string) (string, error) {
	if m := e.meta[repo]; m != nil && m.nwo != "" {
		return m.nwo, nil
	}
	out, err := e.gh(ctx, repo, "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
	if err != nil {
		return "", errors.New(stderrOf(err))
	}
	nwo := strings.TrimSpace(out)
	if msg := validate.ValidateGitHubRepo(nwo); msg != "" {
		return "", fmt.Errorf("gh returned %q: %s", nwo, msg)
	}
	e.metaFor(repo).nwo = nwo
	return nwo, nil
}

// trackPR looks up the finished attempt's branch PR and populates inline
// Attempt.PR directly in state.yaml (zero separate pr-<n> watch projection).
func (e *engine) trackPR(ctx context.Context, d Decision) error {
	st, err := e.load(d.Item)
	if err != nil {
		return nil
	}
	i := operator.IndexOfAttempt(st.Attempts, d.Item)
	if i < 0 {
		e.escalate(d.Item, changedText(d.Item))
		return nil
	}
	a := st.Attempts[i]
	repo, branch, prURL := cleanRepo(a.Repo), itemBranch(st, a), itemPRURL(st, a)
	switch {
	case repo == "":
		e.escalatePRTracking(a, "cannot track PR: no repo recorded")
		return nil
	case branch == "" && prURL == "":
		e.escalatePRTracking(a, "cannot track PR: no branch recorded")
		return nil
	}
	var v prView
	viaURL := false
	if branch != "" {
		v, err = e.viewPR(ctx, repo, branch, "number,url,state,headRefName")
		if err != nil && noPRFound(err) && prURL != "" {
			v, err = e.viewPR(ctx, repo, prURL, "number,url,state,headRefName")
			viaURL = true
		}
	} else {
		v, err = e.viewPR(ctx, repo, prURL, "number,url,state,headRefName")
		viaURL = true
	}
	if err != nil {
		if !noPRFound(err) {
			e.escalatePRTracking(a, "PR lookup failed: "+stderrOf(err))
		}
		return nil
	}
	if !viaURL && v.HeadRefName != branch {
		e.escalatePRTracking(a, fmt.Sprintf("PR lookup failed: PR #%d has head branch %q, expected %q", v.Number, v.HeadRefName, branch))
		return nil
	}
	switch strings.ToUpper(v.State) {
	case "MERGED":
		return e.writeInlinePR(a.ID, &operator.AttemptPR{Number: v.Number, Terminal: prTrackedMerged})
	case "CLOSED":
		return e.writeInlinePR(a.ID, &operator.AttemptPR{Number: v.Number, Terminal: prTrackedClosed})
	case "OPEN":
		if v.Number <= 0 {
			e.escalatePRTracking(a, "PR lookup failed: no PR number")
			return nil
		}
		nwo, err := e.nameWithOwner(ctx, repo)
		if err != nil {
			e.escalatePRTracking(a, "PR repo lookup failed: "+err.Error())
			return nil
		}
		then := prWatchThen
		if a.EffectiveAutoMerge() {
			then = prTrackThen
		}
		pr := &operator.AttemptPR{
			Number:     v.Number,
			RepoNWO:    nwo,
			CheckEvery: prTrackCheckEvery,
			DoneWhen:   `state == "MERGED"`,
			Then:       then,
			Last:       map[string]interface{}{},
		}
		if err := e.writeInlinePR(a.ID, pr); err != nil {
			e.writeFailed(a.ID, "PR state not written", err)
			return err
		}
		e.act(ActPRTracked, a.ID, fmt.Sprintf("pr-%d", v.Number))
		return nil
	}
	return nil
}

func (e *engine) escalatePRTracking(a operator.Attempt, reason string) {
	key := escalationKey(reason)
	if !escalatedSeen(a, key) {
		e.escalateAs(a.ID, key, reason)
	}
}

func (e *engine) writeInlinePR(id string, pr *operator.AttemptPR) error {
	if e.env.DryRun {
		return nil
	}
	return operator.Mutate(e.env.StatePath, func(st *operator.State) error {
		idx := operator.IndexOfAttempt(st.Attempts, id)
		if idx < 0 {
			return fmt.Errorf("item %s is no longer in state", id)
		}
		now := operator.NowRFC3339()
		st.Attempts[idx].PR = pr
		if pr != nil && pr.Terminal != "" && !st.Attempts[idx].IsDone() {
			st.Attempts[idx].DoneAt = &now
		}
		st.Attempts[idx].UpdatedAt = now
		return nil
	})
}
