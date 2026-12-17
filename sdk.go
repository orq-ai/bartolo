package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkgen"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"github.com/spf13/cobra"
)

// sdkCommand groups standalone SDK generation and model inspection.
func sdkCommand() *cobra.Command {
	sdk := &cobra.Command{
		Use:   "sdk",
		Short: "Generate Go SDKs, inspect models and compare API versions",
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
	sdk.AddCommand(diff, sdkGenerateCommand())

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

// sdkGenerateCommand renders just the SDK without rewriting the project config.
func sdkGenerateCommand() *cobra.Command {
	var output, modulePath, pkg string
	cmd := &cobra.Command{
		Use:          "generate <api-spec>",
		Short:        "Generate a standalone Go SDK without changing CLI or MCP output",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := loadProjectConfig()
			if err != nil {
				return err
			}
			withCLI := project != nil && (project.TargetCLI() || project.TargetMCP())
			if project == nil {
				project = &ProjectConfig{AppName: getCommandName()}
			}
			if project.SDK == nil {
				project.SDK = &sdkgen.Config{}
			}
			if err := project.SDK.Check(); err != nil {
				return err
			}
			g := project.SDK.Languages.Go
			if output != "" {
				g.Output = output
			}
			if modulePath != "" {
				g.Module = modulePath
			}
			if pkg != "" {
				g.Package = pkg
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			doc, err := sdkmodel.Load(data)
			if err != nil {
				return err
			}
			plan, err := project.SDK.Prepare(project.AppName, doc)
			if err != nil {
				return err
			}
			if withCLI {
				if err := checkSDKOutput(plan.Output); err != nil {
					return err
				}
			}
			if err := writeSDK(plan); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Generated Go SDK in %s\n", plan.Output)
			return err
		},
	}
	cmd.Flags().StringVar(&output, "output", "", "Go SDK directory (default sdk/go)")
	cmd.Flags().StringVar(&modulePath, "module", "", "Go module path")
	cmd.Flags().StringVar(&pkg, "package", "", "Go package name")
	return cmd
}

func writeSDK(plan *sdkgen.Plan) error {
	for _, warning := range plan.Warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	return plan.Write()
}

// The CLI owns its project root and replaces cli/generated as a unit.
func checkSDKOutput(dir string) error {
	root, err := physicalPath(".")
	if err != nil {
		return err
	}
	path, err := physicalPath(dir)
	if err != nil {
		return err
	}
	conflict := fmt.Errorf("sdk.languages.go.output %q conflicts with the CLI project, use a separate SDK directory", dir)
	if path == root {
		return conflict
	}
	for _, owned := range []string{"cli", "cmd"} {
		base, err := physicalPath(owned)
		if err != nil {
			return err
		}
		if path == base || strings.HasPrefix(path, base+string(filepath.Separator)) {
			return conflict
		}
	}
	return nil
}

// Resolve existing ancestors too. A new output under a symlink to
// cli/generated would otherwise be erased by the next CLI generation.
func physicalPath(dir string) (string, error) {
	path, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	var missing string
	for {
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			return filepath.Join(resolved, missing), nil
		}
		parent := filepath.Dir(path)
		if !os.IsNotExist(err) || parent == path {
			return "", err
		}
		missing = filepath.Join(filepath.Base(path), missing)
		path = parent
	}
}
