package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var bareSeconds = regexp.MustCompile(`^\d+$`)

// Named once so the flag help and the rejection message cannot drift apart.
const durationForms = "7d, 24h, 90m, 2w, 1h30m, 604800s, or a bare number of seconds"

// DurationFlagHelp is referenced by generated code, so every flag reads alike.
const DurationFlagHelp = "(accepts " + durationForms + ")"

// WithDurationHelp appends DurationFlagHelp to a description; parameters often
// have none.
func WithDurationHelp(description string) string {
	if description == "" {
		return DurationFlagHelp
	}
	return description + " " + DurationFlagHelp
}

func notADuration(value string) error {
	return fmt.Errorf("%q is not a duration: use %s", value, durationForms)
}

// NormalizeDuration converts a user-supplied duration into the protobuf
// `google.protobuf.Duration` JSON form, `<seconds>s`.
//
//   - A bare integer, read as seconds.
//   - Go-style units plus "d" (24h) and "w" (168h), as NormalizeDateTime reads
//     them: "90m", "7d", "2w", "1h30m", "604800s", "1.5s".
//   - A leading "-" for a negative duration, which protobuf allows.
func NormalizeDuration(value string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(value))
	if raw == "" {
		return "", notADuration(value)
	}

	if bareSeconds.MatchString(raw) {
		return raw + "s", nil
	}

	sign := ""
	if rest, ok := strings.CutPrefix(raw, "-"); ok {
		sign, raw = "-", rest
	}

	d, err := parseUnsignedDuration(raw)
	if err != nil {
		return "", notADuration(value)
	}

	const nanosPerSecond = 1_000_000_000
	seconds, nanos := int64(d)/nanosPerSecond, int64(d)%nanosPerSecond
	out := sign + strconv.FormatInt(seconds, 10)
	if nanos != 0 {
		out += "." + strings.TrimRight(fmt.Sprintf("%09d", nanos), "0")
	}
	return out + "s", nil
}

// NormalizeDurationFlag is NormalizeDuration with the error attributed to the
// flag the value came from. Used for body fields; parameters go through
// NormalizeParam, which already has a label.
func NormalizeDurationFlag(flagName, value string) (string, error) {
	normalized, err := NormalizeDuration(value)
	if err != nil {
		return "", fmt.Errorf("--%s: %w", flagName, err)
	}
	return normalized, nil
}
