// Copyright 2025 The OpenRiti Authors
// SPDX-License-Identifier: Apache-2.0

package releasebinding

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/yaml"

	"github.com/openriti-platform/openriti/internal/occ/cmd/bindingrevision"
	"github.com/openriti-platform/openriti/internal/occ/cmd/config"
	"github.com/openriti-platform/openriti/internal/occ/cmd/pagination"
	"github.com/openriti-platform/openriti/internal/occ/cmd/utils"
	"github.com/openriti-platform/openriti/internal/occ/cmdutil"
	"github.com/openriti-platform/openriti/internal/occ/flags"
	"github.com/openriti-platform/openriti/internal/occ/fsmode"
	occonfig "github.com/openriti-platform/openriti/internal/occ/fsmode/config"
	"github.com/openriti-platform/openriti/internal/occ/fsmode/generator"
	"github.com/openriti-platform/openriti/internal/occ/fsmode/output"
	"github.com/openriti-platform/openriti/internal/occ/fsmode/pipeline"
	"github.com/openriti-platform/openriti/internal/occ/resources/client"
	"github.com/openriti-platform/openriti/internal/openriti-api/api/gen"
	"github.com/openriti-platform/openriti/pkg/fsindex/cache"
)

const (
	releaseConfigFileName = "release-config.yaml"
	actionCreated         = "Created"
	actionUpdated         = "Updated"
)

// ReleaseBinding implements release binding operations
type ReleaseBinding struct {
	client  client.Interface
	confirm bindingrevision.Confirmer
}

// New creates a new ReleaseBinding
func New(c client.Interface) *ReleaseBinding {
	return &ReleaseBinding{client: c, confirm: bindingrevision.ConfirmOnTerminal}
}

// List lists all release bindings for a component
func (r *ReleaseBinding) List(params ListParams) error {
	if err := cmdutil.RequireFields("list", "releasebinding", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()

	items, err := pagination.FetchAll(func(limit int, cursor string) ([]gen.ReleaseBinding, string, error) {
		p := &gen.ListReleaseBindingsParams{}
		if params.Component != "" {
			p.Component = &params.Component
		}
		p.Limit = &limit
		if cursor != "" {
			p.Cursor = &cursor
		}
		result, err := r.client.ListReleaseBindings(ctx, params.Namespace, p)
		if err != nil {
			return nil, "", err
		}
		next := ""
		if result.Pagination.NextCursor != nil {
			next = *result.Pagination.NextCursor
		}
		return result.Items, next, nil
	})
	if err != nil {
		return err
	}

	return printReleaseBindings(items)
}

// Generate implements the release-binding generate command
func (r *ReleaseBinding) Generate(params GenerateParams) error {
	// 1. Determine mode from params (default to api-server)
	mode := params.Mode
	if mode == "" {
		mode = flags.ModeAPIServer
	}

	if mode != flags.ModeFileSystem {
		return fmt.Errorf("releasebinding generate only supports file-system mode; use --mode file-system (got %q)", mode)
	}

	// 2. Load context for other defaults (namespace, etc.)
	cfg, err := config.LoadStoredConfig()
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if cfg.CurrentContext == "" {
		return fmt.Errorf("no current context set")
	}

	// Find current context
	var ctx *config.Context
	for _, c := range cfg.Contexts {
		if c.Name == cfg.CurrentContext {
			ctxCopy := c
			ctx = &ctxCopy
			break
		}
	}

	if ctx == nil {
		return fmt.Errorf("current context %q not found in config", cfg.CurrentContext)
	}

	repoPath := params.RootDir
	if repoPath == "" {
		var err error
		repoPath, err = os.Getwd()
		if err != nil {
			return fmt.Errorf("failed to get current directory: %w", err)
		}
	}

	// 2. Load or build index
	fmt.Println("Loading index...")
	persistentIndex, err := cache.LoadOrBuild(repoPath)
	if err != nil {
		return fmt.Errorf("failed to build index: %w", err)
	}

	fsIndex := fsmode.WrapIndex(persistentIndex.Index)

	// 3. Get namespace from context
	namespace := ctx.Namespace
	if namespace == "" {
		return fmt.Errorf("namespace is required in context")
	}

	// 4. Load release config (optional - when absent, output dirs are inferred from index)
	releaseConfig, err := r.loadReleaseConfig(repoPath, false)
	if err != nil {
		return err
	}

	// 5. Derive pipeline from project if not specified
	if err := deriveUsePipeline(fsIndex, namespace, &params); err != nil {
		return err
	}

	// Get and validate deployment pipeline
	pipelineEntry, ok := fsIndex.GetDeploymentPipeline(params.UsePipeline)
	if !ok {
		return fmt.Errorf("deployment pipeline %q not found", params.UsePipeline)
	}

	pipelineInfo, err := pipeline.ParsePipeline(pipelineEntry.Resource)
	if err != nil {
		return fmt.Errorf("failed to parse deployment pipeline: %w", err)
	}

	// 6. Derive target environment from pipeline root if not specified
	if params.TargetEnv == "" {
		if params.All {
			return fmt.Errorf("--target-env is required when using --all")
		}
		params.TargetEnv = pipelineInfo.RootEnvironment
		fmt.Printf("No --target-env specified, using root environment: %s\n", params.TargetEnv)
	}

	// Validate target environment exists in pipeline
	if err := pipelineInfo.ValidateEnvironment(params.TargetEnv); err != nil {
		return fmt.Errorf("invalid target environment: %w", err)
	}

	// 7. Create generator
	gen := generator.NewBindingGenerator(fsIndex)
	baseDir := repoPath

	// 8. Build output directory resolver for when no release-config.yaml exists
	resolver := buildBindingOutputDirResolver(fsIndex, namespace)

	// 9. Generate bindings based on scope
	if params.All {
		return r.generateAll(gen, namespace, params.TargetEnv, pipelineInfo, baseDir, params.OutputPath, params.DryRun, releaseConfig, resolver)
	}

	if params.ComponentName != "" {
		// Single component mode
		return r.generateForComponent(gen, params, namespace, pipelineInfo, baseDir, releaseConfig, resolver)
	}

	// Project-only scope
	if params.ProjectName != "" {
		return r.generateForProject(gen, params.ProjectName, namespace, params.TargetEnv, pipelineInfo, baseDir, params.OutputPath, params.DryRun, releaseConfig, resolver)
	}

	return nil
}

// Get retrieves a single release binding and outputs it as YAML
func (r *ReleaseBinding) Get(params GetParams) error {
	if err := cmdutil.RequireFields("get", "releasebinding", map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}

	ctx := context.Background()

	result, err := r.client.GetReleaseBinding(ctx, params.Namespace, params.ReleaseBindingName)
	if err != nil {
		return err
	}

	data, err := yaml.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal release binding to YAML: %w", err)
	}

	fmt.Print(string(data))
	return nil
}

// Delete deletes a single release binding
func (r *ReleaseBinding) Delete(params DeleteParams) error {
	if err := cmdutil.RequireFields("delete", "releasebinding", map[string]string{"namespace": params.Namespace, "name": params.ReleaseBindingName}); err != nil {
		return err
	}

	ctx := context.Background()

	if err := r.client.DeleteReleaseBinding(ctx, params.Namespace, params.ReleaseBindingName); err != nil {
		return err
	}

	fmt.Printf("ReleaseBinding '%s' deleted\n", params.ReleaseBindingName)
	return nil
}

// loadReleaseConfig loads the release-config.yaml file
func (r *ReleaseBinding) loadReleaseConfig(repoPath string, requireForBulk bool) (*occonfig.ReleaseConfig, error) {
	configPath := filepath.Join(repoPath, releaseConfigFileName)

	// Check if file exists
	if _, err := os.Stat(configPath); os.IsNotExist(err) {
		if requireForBulk {
			return nil, fmt.Errorf("release-config.yaml not found in %s (required for --all or --project operations)", repoPath)
		}
		return nil, nil
	}

	// Load the config
	releaseConfig, err := occonfig.LoadReleaseConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("failed to load release-config.yaml: %w", err)
	}

	return releaseConfig, nil
}

func (r *ReleaseBinding) generateAll(gen *generator.BindingGenerator, namespace, targetEnv string, pipelineInfo *pipeline.PipelineInfo, baseDir, customOutputPath string, dryRun bool, releaseConfig *occonfig.ReleaseConfig, resolver output.OutputDirResolverFunc) error {
	result, err := gen.GenerateBulkBindings(generator.BulkBindingOptions{
		All:          true,
		TargetEnv:    targetEnv,
		PipelineInfo: pipelineInfo,
		Namespace:    namespace,
	})
	if err != nil {
		return err
	}

	return r.writeResults(result, baseDir, customOutputPath, dryRun, releaseConfig, resolver)
}

func (r *ReleaseBinding) generateForProject(gen *generator.BindingGenerator, project, namespace, targetEnv string, pipelineInfo *pipeline.PipelineInfo, baseDir, customOutputPath string, dryRun bool, releaseConfig *occonfig.ReleaseConfig, resolver output.OutputDirResolverFunc) error {
	result, err := gen.GenerateBulkBindings(generator.BulkBindingOptions{
		ProjectName:  project,
		TargetEnv:    targetEnv,
		PipelineInfo: pipelineInfo,
		Namespace:    namespace,
	})
	if err != nil {
		return err
	}

	return r.writeResults(result, baseDir, customOutputPath, dryRun, releaseConfig, resolver)
}

func (r *ReleaseBinding) generateForComponent(gen *generator.BindingGenerator, params GenerateParams, namespace string, pipelineInfo *pipeline.PipelineInfo, baseDir string, releaseConfig *occonfig.ReleaseConfig, resolver output.OutputDirResolverFunc) error {
	bindingInfo, err := gen.GenerateBindingWithInfo(generator.BindingOptions{
		ProjectName:      params.ProjectName,
		ComponentName:    params.ComponentName,
		ReleaseLine:      params.ReleaseLine,
		ComponentRelease: params.ComponentRelease,
		TargetEnv:        params.TargetEnv,
		PipelineInfo:     pipelineInfo,
		Namespace:        namespace,
	})
	if err != nil {
		return err
	}

	if params.DryRun {
		return r.printYAML(bindingInfo.Binding)
	}

	// Write to file
	writer := output.NewWriter(baseDir)

	// Determine output directory
	var componentOutputDir string

	if bindingInfo.IsUpdate && bindingInfo.ExistingFilePath != "" {
		// UPDATE: write back to the original file location
		componentOutputDir = filepath.Dir(bindingInfo.ExistingFilePath)
	} else {
		// CREATE: --output-path → release-config → resolver → default
		if params.OutputPath != "" {
			componentOutputDir = params.OutputPath
		} else if releaseConfig != nil {
			componentOutputDir = releaseConfig.GetBindingOutputDir(params.ProjectName, params.ComponentName)
		}
		if componentOutputDir == "" && resolver != nil {
			componentOutputDir = resolver(params.ProjectName, params.ComponentName)
		}
	}

	writeOpts := output.WriteOptions{
		DryRun:    false,
		OutputDir: componentOutputDir,
	}

	path, _, err := writer.WriteBinding(bindingInfo.Binding, writeOpts)
	if err != nil {
		return fmt.Errorf("failed to write binding: %w", err)
	}

	action := actionCreated
	if bindingInfo.IsUpdate {
		action = actionUpdated
	}
	fmt.Printf("%s: %s\n", action, path)
	return nil
}

func (r *ReleaseBinding) writeResults(result *generator.BulkBindingResult, baseDir, customOutputPath string, dryRun bool, releaseConfig *occonfig.ReleaseConfig, resolver output.OutputDirResolverFunc) error {
	// Print errors first
	for _, e := range result.Errors {
		fmt.Fprintf(os.Stderr, "Error generating binding for %s: %v\n", generator.DescribeLine(e.ProjectName, e.ComponentName, e.ReleaseLine), e.Error)
	}

	// Write or print bindings
	if dryRun {
		// Dry-run mode: print all bindings to stdout
		for _, info := range result.Bindings {
			action := actionCreated
			if info.IsUpdate {
				action = actionUpdated
			}
			fmt.Printf("# %s binding: %s (project: %s, component: %s, release: %s)\n",
				action, info.BindingName, info.ProjectName, info.ComponentName, info.ReleaseName)
			if err := r.printYAML(info.Binding); err != nil {
				return err
			}
			fmt.Println("---")
		}
	} else {
		// Use bulk write with config for proper output directory resolution
		bindings := make([]*unstructured.Unstructured, 0, len(result.Bindings))
		existingPaths := make(map[string]string)
		for _, info := range result.Bindings {
			bindings = append(bindings, info.Binding)
			if info.IsUpdate && info.ExistingFilePath != "" {
				existingPaths[info.BindingName] = info.ExistingFilePath
			}
		}

		writer := output.NewWriter(baseDir)
		writeResult, err := writer.WriteBulkBindings(bindings, output.BulkBindingWriteOptions{
			Config:        releaseConfig,
			OutputDir:     customOutputPath,
			Resolver:      resolver,
			ExistingPaths: existingPaths,
			DryRun:        false,
		})
		if err != nil {
			return fmt.Errorf("failed to write bindings: %w", err)
		}

		// Build lookup map from binding name to IsUpdate
		updateMap := make(map[string]bool, len(result.Bindings))
		for _, info := range result.Bindings {
			updateMap[info.BindingName] = info.IsUpdate
		}

		// Print results
		for _, path := range writeResult.OutputPaths {
			bindingName := strings.TrimSuffix(filepath.Base(path), ".yaml")
			action := actionCreated
			if updateMap[bindingName] {
				action = actionUpdated
			}
			fmt.Printf("%s: %s\n", action, path)
		}
		if len(writeResult.Errors) > 0 {
			fmt.Fprintf(os.Stderr, "\nWrite errors:\n")
			for _, err := range writeResult.Errors {
				fmt.Fprintf(os.Stderr, "  - %v\n", err)
			}
		}

		// Print summary
		fmt.Printf("\nSummary: %d bindings generated, %d errors\n",
			len(writeResult.OutputPaths), len(result.Errors)+len(writeResult.Errors))
		return nil
	}

	fmt.Printf("\nSummary: %d bindings generated, %d errors\n", len(result.Bindings), len(result.Errors))
	return nil
}

// deriveUsePipeline resolves params.UsePipeline from the project's deploymentPipelineRef
// when UsePipeline is not explicitly set.
func deriveUsePipeline(fsIndex *fsmode.Index, namespace string, params *GenerateParams) error {
	if params.UsePipeline == "" && params.All {
		return fmt.Errorf("--use-pipeline is required when using --all")
	}

	if params.UsePipeline == "" && params.ProjectName != "" {
		projectEntry, ok := fsIndex.GetProject(namespace, params.ProjectName)
		if !ok {
			return fmt.Errorf("project %q not found in namespace %q", params.ProjectName, namespace)
		}
		pipelineRef := projectEntry.GetNestedString("spec", "deploymentPipelineRef", "name")
		if pipelineRef == "" {
			return fmt.Errorf("project %q has no deploymentPipelineRef set", params.ProjectName)
		}
		params.UsePipeline = pipelineRef
		fmt.Printf("No --use-pipeline specified, using project's deploymentPipelineRef: %s\n", pipelineRef)
	}

	if params.UsePipeline == "" {
		return fmt.Errorf("--use-pipeline is required (could not derive from project)")
	}

	return nil
}

func (r *ReleaseBinding) printYAML(resource interface{}) error {
	data, err := yaml.Marshal(resource)
	if err != nil {
		return fmt.Errorf("failed to marshal to YAML: %w", err)
	}
	fmt.Print(string(data))
	return nil
}

func printReleaseBindings(items []gen.ReleaseBinding) error {
	if len(items) == 0 {
		fmt.Println("No release bindings found")
		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
	fmt.Fprintln(w, "NAME\tENVIRONMENT\tRELEASE\tSTATUS\tAGE")

	for _, binding := range items {
		status := ""
		if binding.Status != nil && binding.Status.Conditions != nil {
			for _, c := range *binding.Status.Conditions {
				if c.Type == "Ready" {
					status = c.Reason
					break
				}
			}
		}
		releaseName := ""
		if binding.Spec != nil && binding.Spec.ReleaseName != nil {
			releaseName = *binding.Spec.ReleaseName
		}
		environment := ""
		if binding.Spec != nil {
			environment = binding.Spec.Environment
		}
		age := ""
		if binding.Metadata.CreationTimestamp != nil {
			age = utils.FormatAge(*binding.Metadata.CreationTimestamp)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n",
			binding.Metadata.Name,
			environment,
			releaseName,
			status,
			age)
	}

	return w.Flush()
}

// Rollback restores the binding spec recorded by one of the binding's
// revisions: it previews the rollback, asks for confirmation unless Yes is set,
// and applies it. See occ releasebindingrevision list for the revisions.
func (r *ReleaseBinding) Rollback(params RollbackParams) error {
	if err := cmdutil.RequireFields("rollback", "releasebinding",
		map[string]string{"namespace": params.Namespace}); err != nil {
		return err
	}
	if err := bindingrevision.CheckMessage(params.Message); err != nil {
		return err
	}
	return bindingrevision.RunRollback(context.Background(), bindingrevision.RollbackOptions{
		Kind:     "release binding",
		Binding:  params.ReleaseBindingName,
		Revision: params.Revision,
		DryRun:   params.DryRun,
		Yes:      params.Yes,
		Out:      os.Stdout,
		Confirm:  r.confirm,
	}, func(ctx context.Context, revision *int64, dryRun bool, expectedGeneration int64) (*gen.RollbackResponse, error) {
		return r.client.RollbackReleaseBinding(ctx, params.Namespace, params.ReleaseBindingName,
			bindingrevision.RollbackRequest(revision, dryRun, params.Message, expectedGeneration))
	})
}
