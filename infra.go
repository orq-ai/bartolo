package main

import (
	"fmt"
	"os"

	"github.com/orq-ai/bartolo/internal/infra"
	"github.com/orq-ai/bartolo/internal/sdkgen"
	"github.com/orq-ai/bartolo/internal/spec"
	"github.com/spf13/cobra"
)

func infraCommand(target string) *cobra.Command {
	label := "Terraform and OpenTofu providers"
	if target == targetOperator {
		label = "Kubernetes operators"
	}
	root := &cobra.Command{Use: target, Short: "Generate " + label}
	var name, output, module string
	cmd := &cobra.Command{
		Use: "generate <api-spec>", Short: "Generate standalone " + label + " using resource mappings", Args: cobra.ExactArgs(1), SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			project, err := loadProjectConfig()
			if err != nil {
				return err
			}
			cli := project != nil && (project.TargetCLI() || project.TargetMCP())
			if project == nil {
				project = &ProjectConfig{AppName: getCommandName()}
			}
			if name != "" {
				project.AppName = name
			}
			cfg := project.Config
			var dir, mod *string
			if target == targetTerraform {
				cfg.Operator = nil
				if cfg.Terraform == nil {
					cfg.Terraform = &infra.Terraform{}
				}
				dir, mod = &cfg.Terraform.Output, &cfg.Terraform.Module
			} else {
				cfg.Terraform = nil
				if cfg.Operator == nil {
					cfg.Operator = &infra.Operator{}
				}
				dir, mod = &cfg.Operator.Output, &cfg.Operator.Module
			}
			if output != "" {
				*dir = output
			}
			if module != "" {
				*mod = module
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			doc, err := spec.Load(data, true)
			if err != nil {
				return err
			}
			modules, err := cfg.Render(doc, project.AppName, project.EnvPrefix, project.APIKeyEnvVar)
			if err != nil {
				return err
			}
			p := sdkgen.ModulePlan(modules[0])
			if err := writeSDKs([]*sdkgen.Plan{p}, cli); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Generated %s in %s\n", target, p.Output)
			return err
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "App name used for default module and environment settings")
	cmd.Flags().StringVar(&output, "output", "", "Standalone output directory (default "+target+")")
	cmd.Flags().StringVar(&module, "module", "", "Go module path")
	root.AddCommand(cmd)
	return root
}
