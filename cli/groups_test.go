package cli

import (
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

func TestGroupCommandFindsNestedGroups(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	insights := &cobra.Command{Use: "insights"}
	runs := &cobra.Command{Use: "runs"}
	root.AddCommand(insights)
	insights.AddCommand(runs)

	assert.Same(t, root, GroupCommand(root))
	assert.Same(t, insights, GroupCommand(root, "insights"))
	assert.Same(t, runs, GroupCommand(root, "insights", "runs"))
}

// An operation command is not a parent: a group nested under `insights` must
// not be attached to an `insights runs` operation.
func TestGroupCommandSkipsOperationCommands(t *testing.T) {
	root := &cobra.Command{Use: "root"}
	insights := &cobra.Command{Use: "insights"}
	root.AddCommand(insights)
	insights.AddCommand(&cobra.Command{Use: "runs", RunE: func(*cobra.Command, []string) error { return nil }})

	assert.PanicsWithValue(t, `bartolo: command group "insights runs" is not registered`, func() {
		GroupCommand(root, "insights", "runs")
	})
}

func TestGroupCommandPanicsOnMissingGroup(t *testing.T) {
	assert.Panics(t, func() { GroupCommand(&cobra.Command{Use: "root"}, "insights") })
}
