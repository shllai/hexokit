package tmux

import (
	"context"
	"reflect"
	"testing"
	"time"
)

func TestParsePlanIssueWindows(t *testing.T) {
	got := parsePlanIssueWindows([]string{
		"@1\t_rk-pin-1\tSHL-8\tpinned first",
		"@1\tdev\tSHL-8\tplan-shl-8",
		"@1\tdev-grouped\tSHL-8\tplan-shl-8",
		"@2\tdev\t\tunstamped",
		"@3\t_rk-ctl\tSHL-9\tanchor",
		"@4\t_rk-operator\tSHL-9\toperator",
		"@5\t_rk-iso-5\tSHL-9\tiso only",
		"@6\tdev\tSHL-9\tname\twith tab",
		"@7\t_rk-later\tSHL-9\tunknown reserved session",
		"short line",
	})
	want := []PlanIssueWindow{
		{WindowID: "@1", Session: "dev", Name: "plan-shl-8", IssueKey: "SHL-8"},
		{WindowID: "@6", Session: "dev", Name: "name\twith tab", IssueKey: "SHL-9"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parsePlanIssueWindows = %+v, want %+v", got, want)
	}
}

func TestListPlanIssueWindowsLive(t *testing.T) {
	server := withBoardTmux(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stamped := createHomeWindow(t, server, "home", "plan-shl-8")
	createHomeWindow(t, server, "home", "other")
	if err := SetWindowPlanIssue(ctx, server, stamped, "SHL-8"); err != nil {
		t.Fatalf("stamp: %v", err)
	}
	// Link the stamped window into a hidden session, as a board pin does.
	iso, ok := IsoSessionName(stamped)
	if !ok {
		t.Fatalf("iso name for %s", stamped)
	}
	if _, err := tmuxExecServer(ctx, server, "new-session", "-d", "-s", iso); err != nil {
		t.Fatalf("new iso session: %v", err)
	}
	if _, err := tmuxExecServer(ctx, server, "link-window", "-s", stamped, "-t", iso+":"); err != nil {
		t.Fatalf("link-window: %v", err)
	}

	got, err := ListPlanIssueWindows(ctx, server)
	if err != nil {
		t.Fatalf("ListPlanIssueWindows: %v", err)
	}
	want := []PlanIssueWindow{{WindowID: stamped, Session: "home", Name: "plan-shl-8", IssueKey: "SHL-8"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListPlanIssueWindows = %+v, want %+v", got, want)
	}

	gone, err := ListPlanIssueWindows(ctx, testSocketName("gone"))
	if err != nil || len(gone) != 0 {
		t.Fatalf("gone server: windows=%v err=%v, want empty and nil", gone, err)
	}
}
