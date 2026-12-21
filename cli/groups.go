package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

// GroupCommand returns the group command at path below root. Generated code
// registers a parent group before the groups nested under it, so a miss means
// the generator emitted them in the wrong order. Only group commands match: an
// operation command of the same name is not a parent.
func GroupCommand(root *cobra.Command, path ...string) *cobra.Command {
	cmd := root
	for _, name := range path {
		var next *cobra.Command
		for _, child := range cmd.Commands() {
			if child.Name() == name && !child.Runnable() {
				next = child
				break
			}
		}
		if next == nil {
			panic(fmt.Sprintf("bartolo: command group %q is not registered", strings.Join(path, " ")))
		}
		cmd = next
	}
	return cmd
}
