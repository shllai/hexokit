package buildid

import (
	"cmp"
	"strconv"
	"strings"
)

// MatchesPrereleaseTag reports whether tag is a valid prerelease tag for ch.
func MatchesPrereleaseTag(tag string, ch Channel) bool {
	//exhaustive:enforce
	switch ch {
	case ChannelStable:
		// Stable builds use /releases/latest and never filter by prerelease suffix.
		return false
	case ChannelGrid:
		if !strings.HasPrefix(tag, "v") {
			return false
		}
		core, suffix, ok := strings.Cut(tag[1:], gridProfile.PrereleaseMarker)
		if !ok || core == "" || suffix == "" {
			return false
		}
		if strings.ContainsAny(tag, " \t\r\n/") {
			return false
		}
		return true
	}
	return false
}

// ComparePrereleaseTags compares two prerelease tags (e.g. v4.1.0-grid.10 vs
// v4.1.0-grid.2), returning -1, 0, or +1. Semver core major.minor.patch is
// compared numerically, followed by numeric comparison of the -grid.<N>
// suffix when both suffixes are non-negative integers, with deterministic
// lexicographic fallback.
func ComparePrereleaseTags(a, b string) int {
	pa := parsePrereleaseTag(a)
	pb := parsePrereleaseTag(b)

	if pa.coreValid && pb.coreValid {
		if c := cmp.Compare(pa.major, pb.major); c != 0 {
			return c
		}
		if c := cmp.Compare(pa.minor, pb.minor); c != 0 {
			return c
		}
		if c := cmp.Compare(pa.patch, pb.patch); c != 0 {
			return c
		}
	} else if c := strings.Compare(pa.core, pb.core); c != 0 {
		return c
	}

	if pa.suffixNumValid && pb.suffixNumValid {
		return cmp.Compare(pa.suffixNum, pb.suffixNum)
	}
	if c := strings.Compare(pa.suffix, pb.suffix); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

type parsedTag struct {
	core           string
	coreValid      bool
	major          int
	minor          int
	patch          int
	suffix         string
	suffixNum      int
	suffixNumValid bool
}

func parsePrereleaseTag(tag string) parsedTag {
	trimmed := strings.TrimPrefix(tag, "v")
	core, suffix, ok := strings.Cut(trimmed, gridProfile.PrereleaseMarker)
	if !ok {
		core, suffix, _ = strings.Cut(trimmed, "-")
	}
	out := parsedTag{
		core:   core,
		suffix: suffix,
	}
	out.major, out.minor, out.patch, out.coreValid = parseSemverCore(core)
	if suffix != "" && isAllDigits(suffix) {
		if n, err := strconv.Atoi(suffix); err == nil {
			out.suffixNum = n
			out.suffixNumValid = true
		}
	}
	return out
}

func parseSemverCore(core string) (major, minor, patch int, ok bool) {
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return 0, 0, 0, false
	}
	for _, p := range parts {
		if p == "" || !isAllDigits(p) {
			return 0, 0, 0, false
		}
	}
	maj, err1 := strconv.Atoi(parts[0])
	minVal, err2 := strconv.Atoi(parts[1])
	pat, err3 := strconv.Atoi(parts[2])
	if err1 != nil || err2 != nil || err3 != nil {
		return 0, 0, 0, false
	}
	return maj, minVal, pat, true
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
