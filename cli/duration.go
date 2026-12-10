package cli

import (
	"fmt"
	"math/big"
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

// ProtoDurationFormat is the parameter format generated code passes for a
// google.protobuf.Duration. It is bartolo's own marker, not OpenAPI's
// `format: duration` (ISO 8601), so a CLI generated before durations were
// normalized, which passes the spec's format through, keeps sending P7D as is.
const ProtoDurationFormat = "proto-duration"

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

	seconds, nanos, ok := parseUnitDuration(raw)
	if !ok {
		return "", notADuration(value)
	}

	return formatSeconds(negative, seconds, nanos), nil
}

var durationTerm = regexp.MustCompile(`^(\d+\.?\d*|\.\d+)(ns|us|µs|μs|ms|s|m|h|d|w)`)

var nanosPerUnit = map[string]int64{
	"ns": 1,
	"us": 1_000,
	"µs": 1_000,
	"μs": 1_000,
	"ms": 1_000_000,
	"s":  nanosPerSecond,
	"m":  60 * nanosPerSecond,
	"h":  3600 * nanosPerSecond,
	"d":  24 * 3600 * nanosPerSecond,
	"w":  7 * 24 * 3600 * nanosPerSecond,
}

// parseUnitDuration reads the unit forms the way time.ParseDuration does, plus
// d and w, but adds them up exactly instead of in a time.Duration, whose int64
// nanoseconds stop at about 292 years, far short of the protobuf range.
// Fractions finer than a nanosecond are dropped, as time.ParseDuration does.
func parseUnitDuration(raw string) (seconds, nanos int64, ok bool) {
	if raw == "" {
		return 0, 0, false
	}

	total := new(big.Rat)
	for raw != "" {
		match := durationTerm.FindStringSubmatch(raw)
		if match == nil {
			return 0, 0, false
		}
		amount, valid := new(big.Rat).SetString(match[1])
		if !valid {
			return 0, 0, false
		}
		total.Add(total, amount.Mul(amount, new(big.Rat).SetInt64(nanosPerUnit[match[2]])))
		raw = raw[len(match[0]):]
	}

	whole := new(big.Int).Quo(total.Num(), total.Denom())
	secs, rem := new(big.Int).QuoRem(whole, big.NewInt(nanosPerSecond), new(big.Int))
	if !secs.IsInt64() || secs.Int64() > maxDurationSeconds || (secs.Int64() == maxDurationSeconds && rem.Sign() != 0) {
		return 0, 0, false
	}

	return secs.Int64(), rem.Int64(), true
}

func formatBareSeconds(value string, negative bool, whole, fraction string) (string, error) {
	seconds, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || seconds > maxDurationSeconds || len(fraction) > maxNanoDigits {
		return "", notADuration(value)
	}

	nanos, _ := strconv.ParseInt(fraction+strings.Repeat("0", maxNanoDigits-len(fraction)), 10, 64)
	if seconds == maxDurationSeconds && nanos != 0 {
		return "", notADuration(value)
	}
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
