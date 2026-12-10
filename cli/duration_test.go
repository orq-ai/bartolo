package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeDuration(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"604800", "604800s"},
		{"007", "7s"},
		{"0", "0s"},
		{"-0", "0s"},
		{"-30", "-30s"},
		{"1.5", "1.5s"},
		{"1.50", "1.5s"},
		{"0.000000001", "0.000000001s"},
		{"007.250", "7.25s"},
		{"7d", "604800s"},
		{"2w", "1209600s"},
		{"24h", "86400s"},
		{"90m", "5400s"},
		{"1h30m", "5400s"},
		{"604800s", "604800s"},
		{"1.5s", "1.5s"},
		{" 7D ", "604800s"},
		{"-90m", "-5400s"},
		{"-0s", "0s"},
		{"300000d", "25920000000s"},
		{"315576000000", "315576000000s"},
		{"3652425d", "315569520000s"},
		{".5s", "0.5s"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := NormalizeDuration(tt.in)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNormalizeDurationRejects(t *testing.T) {
	for _, in := range []string{"", "  ", "banana", "P1D", "PT30M", "1.0000000001", "315576000001", "99999999999999999999", "--5", "+5", "5x", ".5", "315576000000.5", "3652501d", "1h 30m", "1e3", "1."} {
		t.Run(in, func(t *testing.T) {
			_, err := NormalizeDuration(in)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "is not a duration")
		})
	}
}

func TestNormalizeDurationFlagNamesTheFlag(t *testing.T) {
	_, err := NormalizeDurationFlag("window", "banana")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--window")
}

func TestNormalizeParamDuration(t *testing.T) {
	got, err := NormalizeParam("--window", "7d", ProtoDurationFormat, nil)
	require.NoError(t, err)
	assert.Equal(t, "604800s", got)

	_, err = NormalizeParam("--window", "banana", ProtoDurationFormat, nil)
	var usage *UsageError
	assert.ErrorAs(t, err, &usage)
}

func TestNormalizeParamLeavesISODurationAlone(t *testing.T) {
	got, err := NormalizeParam("--window", "P7D", "duration", nil)
	require.NoError(t, err)
	assert.Equal(t, "P7D", got)
}
