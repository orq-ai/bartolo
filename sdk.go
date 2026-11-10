package main

import (
	"fmt"
	"os"

	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"github.com/spf13/cobra"
)

// sdkCommand groups the SDK tooling. SDK generation is being built in the
// phases docs/sdk-generation.md lays out; these commands expose what exists.
func sdkCommand() *cobra.Command {
	sdk := &cobra.Command{
		Use:   "sdk",
		Short: "Inspect the SDK a spec would generate (experimental)",
	}

	sdk.AddCommand(&cobra.Command{
		Use:   "model <api-spec>",
		Short: "Print the types and operations an SDK is generated from",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, err := loadSDKModel(args[0])
			if err != nil {
				return err
			}
			model.Dump(cmd.OutOrStdout())
			return nil
		},
	})

	diff := &cobra.Command{
		Use:   "diff <old-api-spec> <new-api-spec>",
		Short: "List what changes for SDK users between two specs",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			old, err := loadSDKModel(args[0])
			if err != nil {
				return err
			}
			updated, err := loadSDKModel(args[1])
			if err != nil {
				return err
			}
			changes := sdkmodel.Diff(old, updated)
			for _, change := range changes {
				fmt.Fprintln(cmd.OutOrStdout(), change)
			}
			bump := sdkmodel.Bump(changes)
			fmt.Fprintf(cmd.OutOrStdout(), "version bump: %s\n", bump)
			if failOnBreaking, _ := cmd.Flags().GetBool("fail-on-breaking"); failOnBreaking && bump == "major" {
				cmd.SilenceUsage = true
				return fmt.Errorf("the new spec has breaking changes")
			}
			return nil
		},
	}
	diff.Flags().Bool("fail-on-breaking", false, "Exit with an error when a change is breaking")
	sdk.AddCommand(diff)

	return sdk
}

func loadSDKModel(path string) (*sdkmodel.Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := sdkmodel.Load(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	model, err := sdkmodel.Build(doc, sdkmodel.Options{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return model, nil
}
