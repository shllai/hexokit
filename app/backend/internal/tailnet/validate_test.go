package tailnet

import (
	"strings"
	"testing"

	"hexokit/internal/buildid"
)

func TestParseState(t *testing.T) {
	all := []State{
		StateOff,
		StateStarting,
		StateNeedsLogin,
		StateNeedsApproval,
		StateTailnetLock,
		StateWaitingCert,
		StateReady,
		StateError,
	}
	for _, want := range all {
		got, err := ParseState(want.String())
		if err != nil {
			t.Fatalf("ParseState(%q) returned unexpected error: %v", want, err)
		}
		if got != want {
			t.Errorf("ParseState(%q) = %q, want %q", want, got, want)
		}
	}

	for _, bad := range []string{"", "OFF", "ready ", "unknown", "connected"} {
		if got, err := ParseState(bad); err == nil {
			t.Errorf("ParseState(%q) = %q, want error", bad, got)
		}
	}
}

func TestValidateHostname(t *testing.T) {
	valid := []string{
		"a",
		"hk-loom2",
		"box-1",
		"123",
		strings.Repeat("a", 63),
	}
	for _, h := range valid {
		if msg := ValidateHostname(h); msg != "" {
			t.Errorf("ValidateHostname(%q) = %q, want empty", h, msg)
		}
	}

	invalid := []string{
		"",
		"Bad.Name",
		"bad.label",
		"UpperCase",
		"-bad",
		"bad-",
		"bad_underscore",
		"has space",
		strings.Repeat("a", 64),
	}
	for _, h := range invalid {
		if msg := ValidateHostname(h); msg == "" {
			t.Errorf("ValidateHostname(%q) = \"\", want error message", h)
		}
	}
}

func TestDefaultHostname(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"Loom2.local", "hk-loom2"},
		{"macbook-pro", "hk-macbook-pro"},
		{"my_dev__box.corp.internal", "hk-my-dev-box"},
		{"---weird---.local", "hk-weird"},
		{"", "hk-host"},
		{"...", "hk-host"},
		{"___", "hk-host"},
		{strings.Repeat("a", 80) + ".local", "hk-" + strings.Repeat("a", 60)},
		{strings.Repeat("a", 59) + "-b.local", "hk-" + strings.Repeat("a", 59)},
	}
	for _, tc := range cases {
		got := DefaultHostname(tc.in)
		if got != tc.want {
			t.Errorf("DefaultHostname(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if msg := ValidateHostname(got); msg != "" {
			t.Errorf("DefaultHostname(%q) = %q failed ValidateHostname: %s", tc.in, got, msg)
		}
	}
}

func TestDefaultHostnameFrom(t *testing.T) {
	cases := []struct {
		instanceName string
		osHostname   string
		want         string
	}{
		{"ws-03", "dev-ws-sahil-03.local", "hk-ws-03"},
		{"ws.03", "dev-ws-sahil-03.local", "hk-ws-03"},
		{"My Dev Box (1)", "host.local", "hk-my-dev-box-1"},
		{"  Studio Mac  ", "macbook.local", "hk-studio-mac"},
		{"", "dev-box.local", "hk-dev-box"},
		{"   ", "dev-box.local", "hk-dev-box"},
		{"!!!", "dev-box.local", "hk-dev-box"},
		{"...", "dev-box.local", "hk-dev-box"},
		{"!!!", "!!!", "hk-host"},
		{strings.Repeat("a", 80), "dev-box.local", "hk-" + strings.Repeat("a", 60)},
		{strings.Repeat("a", 59) + "-b", "dev-box.local", "hk-" + strings.Repeat("a", 59)},
	}
	for _, tc := range cases {
		got := DefaultHostnameFrom(tc.instanceName, tc.osHostname)
		if got != tc.want {
			t.Errorf("DefaultHostnameFrom(%q, %q) = %q, want %q", tc.instanceName, tc.osHostname, got, tc.want)
		}
		if msg := ValidateHostname(got); msg != "" {
			t.Errorf("DefaultHostnameFrom(%q, %q) = %q failed ValidateHostname: %s", tc.instanceName, tc.osHostname, got, msg)
		}
	}
}

func TestValidateControlURL(t *testing.T) {
	valid := []string{
		"https://headscale.example.com",
		"http://headscale.internal:8080",
		"https://100.64.0.1:8443",
		"https://headscale.example.com/",
	}
	for _, u := range valid {
		if msg := ValidateControlURL(u); msg != "" {
			t.Errorf("ValidateControlURL(%q) = %q, want empty", u, msg)
		}
	}

	invalid := []string{
		"",
		"headscale.example.com",
		"ftp://headscale.example.com",
		"https://",
		"https://:8080",
		"https://user:pass@headscale.example.com",
		"https://user@headscale.example.com",
		"https://headscale.example.com?foo=bar",
		"https://headscale.example.com?",
		"https://headscale.example.com#frag",
		"https://headscale.example.com#",
		"https://headscale.example.com/with space",
	}
	for _, u := range invalid {
		if msg := ValidateControlURL(u); msg == "" {
			t.Errorf("ValidateControlURL(%q) = \"\", want error message", u)
		}
	}
}

func TestDefaultHostnameGridChannel(t *testing.T) {
	t.Cleanup(buildid.OverrideForTest(buildid.ChannelGrid))

	if got := DefaultHostname("devbox.local"); got != "hk-grid-devbox" {
		t.Errorf("DefaultHostname(devbox.local) = %q, want hk-grid-devbox", got)
	}
	if got := DefaultHostname("..."); got != "hk-grid-host" {
		t.Errorf("DefaultHostname(...) = %q, want hk-grid-host", got)
	}
	if got := DefaultHostnameFrom("My Box", "devbox.local"); got != "hk-grid-my-box" {
		t.Errorf("DefaultHostnameFrom = %q, want hk-grid-my-box", got)
	}
	if got := DefaultHostnameFrom("", "devbox.local"); got != "hk-grid-devbox" {
		t.Errorf("DefaultHostnameFrom empty = %q, want hk-grid-devbox", got)
	}
	long := DefaultHostname(strings.Repeat("a", 80))
	if msg := ValidateHostname(long); msg != "" || len(long) != maxDNSLabelLen || !strings.HasPrefix(long, "hk-grid-") {
		t.Errorf("long grid hostname = %q (len %d, validate=%q)", long, len(long), ValidateHostname(long))
	}
}
