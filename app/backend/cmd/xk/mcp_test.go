package main

import (
	"bytes"
	"fmt"
	"slices"
	"sort"
	"strings"
	"testing"

	"hexokit/api"
	"hexokit/internal/mcp"
)

// TestMCPTableResolves is the drift guard against the real Cobra tree: every
// policy row's path and flags resolve (docs/specs/mcp.md § Policy table rules
// — a renamed or re-flagged verb fails the build, never the model). Also pins
// the thirty-four allowlisted tool names, the timeout cap, and the never-tools exclusion.
func TestMCPTableResolves(t *testing.T) {
	root := newRootCmd()
	resolved, err := mcp.Resolve(root, mcp.Table)
	if err != nil {
		t.Fatalf("Resolve(newRootCmd(), Table): %v", err)
	}
	var names []string
	for _, res := range resolved {
		names = append(names, res.Row.Tool)
		if res.Row.Timeout > mcp.ToolTimeoutCap {
			t.Errorf("row %q timeout %s exceeds the cap", res.Row.Tool, res.Row.Timeout)
		}
	}
	sort.Strings(names)
	want := []string{"answer", "await", "capture", "code_exec", "cron_add", "cron_list", "cron_mute", "cron_rm", "gui_exec", "gui_shot", "gui_status", "inventory", "kill", "new_server", "new_window", "notify", "operator", "operator_request", "panes", "process", "riff", "send", "sessions", "skill_topic", "snapshot_list", "snapshot_offers", "snapshot_restore", "snapshot_show", "status", "tab_code", "tab_layout", "tab_show", "tab_web", "tab_web_ls"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Errorf("tool names = %v, want %v", names, want)
	}

	// The send description override carries the receipt caveat (the plan's
	// named risk: `delivered` is submission verification, not the agent
	// acting).
	for _, res := range resolved {
		if res.Row.Tool == "send" {
			if desc := res.Row.Description; !strings.Contains(desc, "covers submission to the pane only") {
				t.Errorf("send description missing the caveat: %q", desc)
			}
		}
	}

	// The answer/await schemas: answer's key enum is the closed set and both
	// payloads stay optional (the one-of is handler-enforced); await's timeout
	// is bounded 1–40 with the structural default 40.
	var answer, await *mcp.Resolved
	for i := range resolved {
		switch resolved[i].Row.Tool {
		case "answer":
			answer = &resolved[i]
		case "await":
			await = &resolved[i]
		}
	}
	if answer == nil || await == nil {
		t.Fatal("answer/await rows missing from the resolved table")
	}
	answerProps := mcp.InputSchema(*answer)["properties"].(map[string]any)
	if got := fmt.Sprint(answerProps["key"].(map[string]any)["enum"]); got != "[Enter Escape Tab Up Down Left Right Space BSpace y n 1 2 3 4 5 6 7 8 9]" {
		t.Errorf("answer key enum = %v, want the closed set", got)
	}
	if got := fmt.Sprint(mcp.InputSchema(*answer)["required"]); got != "[target]" {
		t.Errorf("answer required = %v, want [target] — the message/key one-of is handler-enforced", got)
	}
	awaitProps := mcp.InputSchema(*await)["properties"].(map[string]any)
	timeout := awaitProps["timeout"].(map[string]any)
	if timeout["minimum"] != 1 || timeout["maximum"] != 40 || timeout["default"] != 40 {
		t.Errorf("await timeout schema = %v, want min 1, max 40, default 40", timeout)
	}
}

// TestMCPVisibleInHelpDump: `rk mcp` is a visible root verb, present in the
// help-dump tree (cli-layering.md § Root).
func TestMCPVisibleInHelpDump(t *testing.T) {
	root := newRootCmd()
	mcpCmd := findSubcmd(t, root, "mcp")
	if mcpCmd.Hidden {
		t.Error("mcpCmd must be visible")
	}
	tree := buildDump(root, "test")
	found := false
	for _, child := range tree.Root.Commands {
		if child.Name == "mcp" {
			found = true
			if child.Path != "hexokit mcp" {
				t.Errorf("mcp node path = %q", child.Path)
			}
		}
	}
	if !found {
		t.Error("help-dump tree missing the mcp node")
	}
}

// TestMCPHelpNamesConnectorCommand: `rk mcp --help` names the connector
// command a chat client is configured with.
func TestMCPHelpNamesConnectorCommand(t *testing.T) {
	buf := new(bytes.Buffer)
	root := newRootCmd()
	root.SetOut(buf)
	root.SetErr(buf)
	root.SetArgs([]string{"mcp", "--help"})
	if err := root.Execute(); err != nil {
		t.Fatalf("mcp --help: %v", err)
	}
	if !strings.Contains(buf.String(), "ssh <box> xk mcp") {
		t.Errorf("mcp --help does not name the connector command:\n%s", buf.String())
	}
}

// TestOperatorRequestEnumMatchesRegistry pins the policy row's mirrored
// template enum to the daemon's closed registry: internal/mcp must not import
// rk/api (the /mcp route would close an import cycle), so this cmd/xk test is
// the drift guard — a registry edit that forgets the mirror fails the build.
func TestOperatorRequestEnumMatchesRegistry(t *testing.T) {
	var enum []string
	for _, row := range mcp.Table {
		if row.Tool != "operator_request" {
			continue
		}
		for _, arg := range row.Args {
			if arg.Name == "template" {
				enum = arg.Enum
			}
		}
	}
	if enum == nil {
		t.Fatal("operator_request row has no template arg")
	}
	if len(enum) != 9 || slices.Contains(enum, "conductor-plan") {
		t.Errorf("policy enum = %v, want nine ids excluding conductor-plan", enum)
	}
	var ids []string
	for _, info := range api.OperatorTemplateList() {
		ids = append(ids, info.ID)
	}
	if !slices.Equal(enum, ids) {
		t.Errorf("policy enum = %v, want the registry ids %v", enum, ids)
	}
}

// TestSkillTopicEnumMatchesTopics pins the skill_topic row's mirrored topic
// enum to the shipped topic pages: internal/mcp cannot import this main
// package, so this test is the drift guard: a topic added to skillTopics
// without the mirror (or the reverse) fails the build.
func TestSkillTopicEnumMatchesTopics(t *testing.T) {
	var enum []string
	for _, row := range mcp.Table {
		if row.Tool != "skill_topic" {
			continue
		}
		for _, arg := range row.Args {
			if arg.Name == "topic" {
				enum = arg.Enum
			}
		}
	}
	if enum == nil {
		t.Fatal("skill_topic row has no topic arg")
	}
	if !slices.Equal(enum, skillTopicNames()) {
		t.Errorf("skill_topic enum = %v, want the shipped topics %v", enum, skillTopicNames())
	}
}
