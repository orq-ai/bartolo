package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/orq-ai/bartolo/internal/sdkcompat"
	"github.com/orq-ai/bartolo/internal/sdkgen"
	"github.com/orq-ai/bartolo/internal/sdkmodel"
	"github.com/orq-ai/bartolo/internal/spec"
	"github.com/spf13/cobra"
)

// sdkCommand groups standalone SDK generation and model inspection.
func sdkCommand() *cobra.Command {
	sdk := &cobra.Command{
		Use:   "sdk",
		Short: "Generate SDKs, inspect models and compare API versions",
	}

	var modelExtra, diffExtra string
	inspect := &cobra.Command{
		Use:   "model <api-spec>",
		Short: "Print the types and operations an SDK is generated from",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			model, err := readSDKModel(args[0], modelExtra, sdkmodel.Options{})
			if err != nil {
				return err
			}
			model.Dump(cmd.OutOrStdout())
			return nil
		},
	}
	inspect.Flags().StringVar(&modelExtra, "extra-spec", "", "SDK-only OpenAPI fragment")
	sdk.AddCommand(inspect)
	diff := &cobra.Command{
		Use:   "diff <old-api-spec> <new-api-spec>",
		Short: "List what changes for SDK users between two specs",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			old, err := readSDKModel(args[0], diffExtra, sdkmodel.Options{})
			if err != nil {
				return err
			}
			updated, err := readSDKModel(args[1], diffExtra, sdkmodel.Options{})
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
	diff.Flags().StringVar(&diffExtra, "extra-spec", "", "Apply this SDK-only OpenAPI fragment to both documents")
	diff.Flags().Bool("fail-on-breaking", false, "Exit with an error when a change is breaking")
	sdk.AddCommand(diff, sdkGenerateCommand(), sdkLockCommand(), sdkUpdateLockCommand())

	return sdk
}

func sdkUpdateLockCommand() *cobra.Command {
	var language, lock, output string
	var breaking bool
	cmd := &cobra.Command{
		Use:          "update-lock <old-api-spec> <new-api-spec>",
		Short:        "Adapt published SDK names to a new OpenAPI revision without a reference SDK",
		Args:         cobra.ExactArgs(2),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if language == "" || lock == "" || output == "" {
				return fmt.Errorf("sdk update-lock requires --language, --lock and --output")
			}
			opts := sdkmodel.Options{PreserveShapes: true}
			old, err := readSDKModel(args[0], "", opts)
			if err != nil {
				return err
			}
			next, err := readSDKModel(args[1], "", opts)
			if err != nil {
				return err
			}
			if err := sdkcompat.Update(cmd.OutOrStdout(), language, lock, output, old, next, breaking); err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Updated %s profile in %s\n", language, output)
			return err
		},
	}
	cmd.Flags().StringVar(&language, "language", "", "SDK language (typescript or python)")
	cmd.Flags().StringVar(&lock, "lock", "", "Existing SDK naming profile")
	cmd.Flags().StringVar(&output, "output", "", "New directory for the updated profile")
	cmd.Flags().BoolVar(&breaking, "allow-breaking", false, "Allow reviewed breaking model changes in the new profile")
	return cmd
}

func sdkLockCommand() *cobra.Command {
	var language, from, output string
	cmd := &cobra.Command{
		Use:          "lock <api-spec>",
		Short:        "Record public names and call layouts for a TypeScript or Python migration",
		Long:         "Match a trusted SDK release to its OpenAPI document and write a naming profile. The one-time import uses Python 3.11+ and, for TypeScript, Node with the TypeScript compiler. Bartolo generates models, validators and transport directly from OpenAPI.",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if language == "" || from == "" || output == "" {
				return fmt.Errorf("sdk lock requires --language, --from and --output")
			}
			model, err := readSDKModel(args[0], "", sdkmodel.Options{PreserveShapes: true})
			if err != nil {
				return err
			}
			count, err := sdkcompat.Import(cmd.Context(), language, from, output, model)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(cmd.OutOrStdout(), "Locked %d %s operations in %s\n", count, language, output)
			return err
		},
	}
	cmd.Flags().StringVar(&language, "language", "", "SDK language (typescript or python)")
	cmd.Flags().StringVar(&from, "from", "", "Trusted SDK checkout containing src/")
	cmd.Flags().StringVar(&output, "output", "", "New directory for contract.json")
	return cmd
}

func readSDKModel(path, extra string, options sdkmodel.Options) (*sdkmodel.Model, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := spec.LoadSDK(data, extra)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	model, err := sdkmodel.Build(doc, options)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return model, nil
}

// sdkGenerateCommand renders just the SDK without rewriting the project config.
func sdkGenerateCommand() *cobra.Command {
	var output, modulePath, pkg, language, clientName, namespace, lock, extra string
	cmd := &cobra.Command{
		Use:          "generate <api-spec>",
		Short:        "Generate standalone SDKs without changing CLI or MCP output",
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
			if extra != "" {
				project.SDK.ExtraSpec = extra
			}
			if language != "" {
				if err := project.SDK.Only(language); err != nil {
					return err
				}
			}
			if err := project.SDK.Check(); err != nil {
				return err
			}
			l := project.SDK.Languages
			targets := l.Enabled()
			if output != "" || modulePath != "" || pkg != "" || clientName != "" || namespace != "" || lock != "" {
				if len(targets) != 1 {
					return fmt.Errorf("select --language when overriding a target in a multi-language project")
				}
				var dir, name, client *string
				if g := l.Go; g != nil {
					if namespace != "" {
						return fmt.Errorf("--namespace does not apply to Go")
					}
					if lock != "" {
						return fmt.Errorf("--lock applies only to TypeScript or Python")
					}
					dir, name, client = &g.Output, &g.Package, &g.ClientName
					if modulePath != "" {
						g.Module = modulePath
					}
				} else {
					if modulePath != "" {
						return fmt.Errorf("--module applies only to Go")
					}
					p := l.PackageConfig(targets[0])
					if namespace != "" {
						p.Namespace = namespace
					}
					if lock != "" {
						p.Lock = lock
					}
					dir, name, client = &p.Output, &p.Package, &p.ClientName
					if pkg != "" {
						p.Crate, p.Gem = "", ""
					}
				}
				if output != "" {
					*dir = output
				}
				if pkg != "" {
					*name = pkg
				}
				if clientName != "" {
					*client = clientName
				}
			}
			data, err := os.ReadFile(args[0])
			if err != nil {
				return err
			}
			doc, err := spec.LoadSDK(data, project.SDK.ExtraSpec)
			if err != nil {
				return err
			}
			plans, err := project.SDK.Prepare(project.AppName, doc)
			if err != nil {
				return err
			}
			if err := writeSDKs(plans, withCLI); err != nil {
				return err
			}
			for _, plan := range plans {
				label := map[string]string{"go": "Go", "typescript": "TypeScript", "python": "Python", "rust": "Rust", "ruby": "Ruby", "php": "PHP", "java": "Java", "kotlin": "Kotlin", "csharp": "C#", "unity": "Unity", "swift": "Swift", "dart": "Dart", "elixir": "Elixir"}[plan.Language]
				if _, err := fmt.Fprintf(cmd.OutOrStdout(), "Generated %s SDK in %s\n", label, plan.Output); err != nil {
					return err
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&extra, "extra-spec", "", "SDK-only OpenAPI fragment adding operations and components")
	cmd.Flags().StringVar(&language, "language", "", "Generate one language ("+strings.Join(sdkmodel.Languages, ", ")+"). Defaults to configured languages or Go")
	cmd.Flags().StringVar(&output, "output", "", "SDK directory (default sdk/<language>)")
	cmd.Flags().StringVar(&modulePath, "module", "", "Go module path")
	cmd.Flags().StringVar(&pkg, "package", "", "Package name for the selected language")
	cmd.Flags().StringVar(&namespace, "namespace", "", "PHP or .NET namespace, Java or Kotlin package, Swift module, or Elixir namespace")
	cmd.Flags().StringVar(&clientName, "client-name", "", "Name of the generated client")
	cmd.Flags().StringVar(&lock, "lock", "", "Directory created by sdk lock for an existing SDK")
	return cmd
}

func writeSDKs(plans []*sdkgen.Plan, withCLI bool) error {
	var paths, locks []string
	for _, plan := range plans {
		if plan.Lock != "" {
			dir, err := physicalPath(plan.Lock)
			if err != nil {
				return err
			}
			locks = append(locks, dir)
		}
	}
	for _, plan := range plans {
		if withCLI {
			if err := checkSDKOutput(plan.Output); err != nil {
				return fmt.Errorf("sdk.languages.%s: %w", plan.Language, err)
			}
		}
		path, err := physicalPath(plan.Output)
		if err != nil {
			return err
		}
		for _, dir := range locks {
			if pathsOverlap(path, dir) {
				return fmt.Errorf("SDK output %q overlaps lock directory %q", path, dir)
			}
		}
		for _, other := range paths {
			if pathsOverlap(path, other) {
				return fmt.Errorf("SDK output directories overlap: %q and %q", other, path)
			}
		}
		paths = append(paths, path)
		for _, warning := range plan.Warnings {
			fmt.Fprintln(os.Stderr, "warning:", warning)
		}
	}
	return sdkgen.WriteAll(plans)
}

// pathsOverlap reports whether one path is the other or below it.
func pathsOverlap(a, b string) bool {
	return isInside(a, b) || isInside(b, a)
}

// isInside reports whether path is dir or below it. Comparing the paths alone
// would miss CLI/generated on a file system that ignores case, so existing
// files are also compared by identity. Pass paths from physicalPath; neither
// has to exist.
func isInside(path, dir string) bool {
	sep := string(filepath.Separator)
	if strings.HasPrefix(strings.TrimSuffix(path, sep)+sep, strings.TrimSuffix(dir, sep)+sep) {
		return true
	}
	for {
		if samePath(path, dir) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

// samePath reports whether two paths are equal or name one existing file.
func samePath(a, b string) bool {
	if a == b {
		return true
	}
	aInfo, aErr := os.Stat(a)
	bInfo, bErr := os.Stat(b)
	return aErr == nil && bErr == nil && os.SameFile(aInfo, bInfo)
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
	owned, err := ownedByCLI(path, root)
	if err != nil {
		return err
	}
	if owned {
		return fmt.Errorf("output %q conflicts with the CLI project, use a separate SDK directory", dir)
	}
	return nil
}

// ownedByCLI reports whether path is the project root, or in one of the
// directories the CLI writes. Pass paths from physicalPath.
func ownedByCLI(path, root string) (bool, error) {
	if samePath(path, root) {
		return true, nil
	}
	for _, name := range []string{"cli", "cmd"} {
		base, err := physicalPath(filepath.Join(root, name))
		if err != nil {
			return false, err
		}
		if isInside(path, base) {
			return true, nil
		}
	}
	return false, nil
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
