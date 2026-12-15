package cli

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateEnum(t *testing.T) {
	allowed := []string{"active", "archived"}

	assert.NoError(t, ValidateEnum("--status", "active", allowed))

	// An unconstrained schema must not reject anything.
	assert.NoError(t, ValidateEnum("--status", "anything", nil))

	// Enums are case-sensitive, as JSON Schema defines them.
	for _, value := range []string{"Active", "deleted", ""} {
		assert.Errorf(t, ValidateEnum("--status", value, allowed), "ValidateEnum(%q)", value)
	}
}

func TestValidateFormat(t *testing.T) {
	valid := []struct{ value, format string }{
		{"550e8400-e29b-41d4-a716-446655440000", "uuid"},
		{"00000000-0000-0000-0000-000000000000", "uuid"},
		{"https://example.com/hook", "uri"},
		{"s3://bucket/key", "uri"},

		// An unrecognized format is not evidence the value is wrong.
		{"anything at all", "byte"},
		{"anything at all", ""},
	}
	for _, c := range valid {
		assert.NoErrorf(t, ValidateFormat("--id", c.value, c.format), "ValidateFormat(%q, %q)", c.value, c.format)
	}

	invalid := []struct{ value, format string }{
		{"cus_1a2b3c", "uuid"},
		{"550e8400e29b41d4a716446655440000", "uuid"},
		{"", "uuid"},
		{"/relative/path", "uri"},
		{"example.com", "uri"},
	}
	for _, c := range invalid {
		assert.Errorf(t, ValidateFormat("--id", c.value, c.format), "ValidateFormat(%q, %q)", c.value, c.format)
	}
}

func TestCheckParamChecksBoth(t *testing.T) {
	err := CheckParam("--id", "cus_1", "uuid", []string{"cus_1"})
	assert.Error(t, err, "CheckParam should report a format error even when the enum matches")
}

// A schema mismatch is the user's mistake, so it exits 2 like any other bad
// input rather than 1, which means the request failed.
func TestCheckParamIsUsageError(t *testing.T) {
	var usage *UsageError
	assert.ErrorAs(t, CheckParam("--kind", "external", "", []string{"internal", "a2a"}), &usage)
	assert.NoError(t, CheckParam("--kind", "internal", "", []string{"internal", "a2a"}))
}

func TestNormalizeParamDateTime(t *testing.T) {
	pinTime(t)

	got, err := NormalizeParam("--from", "24h", "date-time", nil)
	assert.NoError(t, err)
	assert.Equal(t, "2026-08-31T12:00:00Z", got)

	_, err = NormalizeParam("--from", "-P1D", "date-time", nil)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "--from")
	assert.Contains(t, err.Error(), "now-24h")
	// A usage error, so the CLI exits 2 rather than 1.
	var usageErr *UsageError
	assert.True(t, errors.As(err, &usageErr), "a bad timestamp should be a usage error")
}

// NormalizeParam replaced CheckParam at every call site, so it still has to do
// CheckParam's job.
func TestNormalizeParamPassesThroughOtherFormats(t *testing.T) {
	got, err := NormalizeParam("--id", "550e8400-e29b-41d4-a716-446655440000", "uuid", nil)
	assert.NoError(t, err)
	assert.Equal(t, "550e8400-e29b-41d4-a716-446655440000", got)

	_, err = NormalizeParam("--id", "not-a-uuid", "uuid", nil)
	assert.Error(t, err)

	_, err = NormalizeParam("--status", "banana", "", []string{"active", "archived"})
	assert.Error(t, err)

	got, err = NormalizeParam("--cursor", "opaque", "", nil)
	assert.NoError(t, err)
	assert.Equal(t, "opaque", got)
}

var runStatuses = []string{
	"INSIGHT_RUN_STATUS_UNSPECIFIED",
	"INSIGHT_RUN_STATUS_RUNNING",
	"INSIGHT_RUN_STATUS_COMPLETED",
	"INSIGHT_RUN_STATUS_FAILED",
}

func TestResolveEnum(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		allowed []string
		want    string
		wantErr string
	}{
		{"exact", "INSIGHT_RUN_STATUS_COMPLETED", runStatuses, "INSIGHT_RUN_STATUS_COMPLETED", ""},
		{"case-insensitive full value", "insight_run_status_failed", runStatuses, "INSIGHT_RUN_STATUS_FAILED", ""},
		{"prefix left off, lowercase", "completed", runStatuses, "INSIGHT_RUN_STATUS_COMPLETED", ""},
		{"prefix left off, uppercase", "RUNNING", runStatuses, "INSIGHT_RUN_STATUS_RUNNING", ""},
		{"unspecified is still accepted", "unspecified", runStatuses, "INSIGHT_RUN_STATUS_UNSPECIFIED", ""},
		{"unknown value lists display values", "banana", runStatuses, "", "not one of [running, completed, failed]"},
		{"partial prefix is not enough", "status_completed", runStatuses, "", "not one of"},
		{"unconstrained", "anything", nil, "anything", ""},
		{"single value is not shortened", "only", []string{"ONLY_ONE"}, "", "not one of [ONLY_ONE]"},
		{"single value matches case-insensitively", "only_one", []string{"ONLY_ONE"}, "ONLY_ONE", ""},
		{"lowercase enum exact", "active", []string{"active", "archived"}, "active", ""},
		{"lowercase enum case-insensitive", "ACTIVE", []string{"active", "archived"}, "active", ""},
		{"lowercase snake enum keeps its prefix", "b", []string{"kind_a", "kind_b"}, "", "not one of [kind_a, kind_b]"},
		{"mixed case enum is not shortened", "b", []string{"Kind_A", "KIND_B"}, "", "not one of [Kind_A, KIND_B]"},
		{"ambiguous case-insensitive match", "ab", []string{"Ab", "aB"}, "", `"ab" is ambiguous, it matches [Ab, aB]`},
		{"exact beats a looser match", "Ab", []string{"Ab", "aB"}, "Ab", ""},
		{"short form wins over the full value", "foo_bar", []string{"FOO_BAR", "FOO_FOO_BAR", "FOO_BAZ"}, "FOO_FOO_BAR", ""},
		{"listed short form of the shorter value", "bar", []string{"FOO_BAR", "FOO_FOO_BAR", "FOO_BAZ"}, "FOO_BAR", ""},
		{"listed short form of a value named like another", "sort_asc", []string{"SORT_ASC", "SORT_DESC", "SORT_SORT_ASC"}, "SORT_SORT_ASC", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ResolveEnum("--status", tt.value, tt.allowed)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.Contains(t, err.Error(), "--status")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestEnumDisplayValues(t *testing.T) {
	tests := []struct {
		name    string
		allowed []string
		want    []string
	}{
		{"shared prefix is left off and unspecified hidden", runStatuses, []string{"running", "completed", "failed"}},
		{"prefix that stops partway", []string{"A_B_ONE", "A_B_TWO", "A_C"}, []string{"b_one", "b_two", "c"}},
		{"no shared prefix", []string{"ONE", "TWO"}, []string{"ONE", "TWO"}},
		{"single value untouched", []string{"ONLY_ONE"}, []string{"ONLY_ONE"}},
		{"lowercase values untouched", []string{"kind_a", "kind_b"}, []string{"kind_a", "kind_b"}},
		{"mixed case values untouched", []string{"KIND_A", "kind_b"}, []string{"KIND_A", "kind_b"}},
		{"unspecified without a prefix is shown", []string{"UNSPECIFIED", "ACTIVE"}, []string{"UNSPECIFIED", "ACTIVE"}},
		{"empty", nil, nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, EnumDisplayValues(tt.allowed))
		})
	}
}

// Older generated CLIs call CheckParam and send the raw value, so it must not
// accept anything ResolveEnum would have rewritten.
func TestCheckParamAndValidateEnumStayExact(t *testing.T) {
	assert.NoError(t, ValidateEnum("--status", "INSIGHT_RUN_STATUS_FAILED", runStatuses))
	assert.Error(t, ValidateEnum("--status", "failed", runStatuses))
	assert.Error(t, CheckParam("--status", "failed", "", runStatuses))
	assert.NoError(t, CheckParam("--status", "INSIGHT_RUN_STATUS_FAILED", "", runStatuses))
}

func TestNormalizeParamResolvesEnums(t *testing.T) {
	got, err := NormalizeParam("--status", "completed", "", runStatuses)
	require.NoError(t, err)
	assert.Equal(t, "INSIGHT_RUN_STATUS_COMPLETED", got)

	_, err = NormalizeParam("--status", "banana", "", runStatuses)
	var usage *UsageError
	assert.ErrorAs(t, err, &usage)
}
