package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var bareSeconds = regexp.MustCompile(`^(-?)(\d+)(?:\.(\d+))?$`)

const (
	nanosPerSecond = 1_000_000_000
	maxNanoDigits  = 9
	// The range of google.protobuf.Duration, in seconds.
	maxDurationSeconds = 315_576_000_000
)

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
//   - A bare number, read as seconds: "604800", "007" (sent as "7s"), "1.5", with
//     at most nine fractional digits.
//   - Go-style units plus "d" (24h) and "w" (168h), as NormalizeDateTime reads
//     them: "90m", "7d", "2w", "1h30m", "604800s", "1.5s".
//   - A leading "-" for a negative duration, which protobuf allows.
//
// The result stays within the protobuf range of about 10000 years.
func NormalizeDuration(value string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(value))
	if raw == "" {
		return "", notADuration(value)
	}

	if match := bareSeconds.FindStringSubmatch(raw); match != nil {
		return formatBareSeconds(value, match[1] == "-", match[2], match[3])
	}

	negative := false
	if rest, ok := strings.CutPrefix(raw, "-"); ok {
		negative, raw = true, rest
	}

	d, err := parseUnsignedDuration(raw)
	if err != nil {
		return "", notADuration(value)
	}

	return formatSeconds(negative, int64(d)/nanosPerSecond, int64(d)%nanosPerSecond), nil
}

func formatBareSeconds(value string, negative bool, whole, fraction string) (string, error) {
	seconds, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || seconds > maxDurationSeconds || len(fraction) > maxNanoDigits {
		return "", notADuration(value)
	}

	nanos, _ := strconv.ParseInt(fraction+strings.Repeat("0", maxNanoDigits-len(fraction)), 10, 64)
	return formatSeconds(negative, seconds, nanos), nil
}

// formatSeconds writes seconds and nanoseconds in the canonical protobuf form:
// no leading zeros, no trailing fractional zeros, and no sign on zero.
func formatSeconds(negative bool, seconds, nanos int64) string {
	out := strconv.FormatInt(seconds, 10)
	if nanos != 0 {
		out += "." + strings.TrimRight(fmt.Sprintf("%09d", nanos), "0")
	}
	if negative && (seconds != 0 || nanos != 0) {
		out = "-" + out
	}
	return out + "s"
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
