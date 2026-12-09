package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/danube-messaging/loadtest_danube/internal/config"
	"github.com/danube-messaging/loadtest_danube/internal/report"
	"github.com/danube-messaging/loadtest_danube/internal/runner"
)

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}

var rootCmd = &cobra.Command{
	Use:   "loadtest",
	Short: "Danube Messaging benchmark and load-testing suite",
}

func init() {
	rootCmd.AddCommand(runCmd)
	rootCmd.AddCommand(suiteCmd)
	rootCmd.AddCommand(compareCmd)
	rootCmd.AddCommand(validateCmd)

	addCommonFlags(runCmd)
	runCmd.Flags().String("config", "", "Path to scenario YAML file")
	runCmd.Flags().String("export", "", "Directory to export JSON result")
	runCmd.Flags().Bool("unique-topics", false, "Append a unique timestamp suffix to topic names")
	_ = runCmd.MarkFlagRequired("config")

	addCommonFlags(suiteCmd)
	suiteCmd.Flags().String("dir", "scenarios", "Directory containing scenario YAML files")
	suiteCmd.Flags().String("out", "results", "Output directory for suite JSON and Markdown summary")
	suiteCmd.Flags().Bool("unique-topics", true, "Append a unique suffix to topic names for isolated suite runs")
}

func addCommonFlags(cmd *cobra.Command) {
	cmd.Flags().String("broker", "", "Override Danube service URL (e.g. 127.0.0.1:6650)")
	cmd.Flags().String("token", "", "Override JWT bearer token (or set DANUBE_TOKEN)")
	cmd.Flags().String("tls-ca", "", "Path to TLS CA certificate PEM")
	cmd.Flags().String("duration", "", "Override measurement duration (e.g. 30s)")
	cmd.Flags().String("warmup", "", "Override warmup duration (e.g. 5s)")
	cmd.Flags().String("drain", "", "Override drain duration (e.g. 5s)")
	cmd.Flags().String("label", "", "Label to attach to benchmark report metadata")
	cmd.Flags().String("danube-version", "", "Danube broker version/image to record in report metadata (e.g. v0.19.0)")
	cmd.Flags().String("topology", "", "Execution topology description (e.g. 'Local laptop (WSL2) — single-node Docker broker')")
}

func runOptionsFromCmd(cmd *cobra.Command) runner.RunOptions {
	label, _ := cmd.Flags().GetString("label")
	danubeVer, _ := cmd.Flags().GetString("danube-version")
	topology, _ := cmd.Flags().GetString("topology")
	return runner.RunOptions{
		Label:         label,
		DanubeVersion: danubeVer,
		Topology:      topology,
	}
}

var runCmd = &cobra.Command{
	Use:   "run",
	Short: "Run a single benchmark scenario",
	RunE: func(cmd *cobra.Command, args []string) error {
		cfgPath, _ := cmd.Flags().GetString("config")
		exportDir, _ := cmd.Flags().GetString("export")
		uniqueTopics, _ := cmd.Flags().GetBool("unique-topics")

		cfg, err := loadAndPrepare(cmd, cfgPath, uniqueTopics, fmt.Sprintf("%d", time.Now().UnixMilli()))
		if err != nil {
			return err
		}

		res, err := runner.Run(cfg, runOptionsFromCmd(cmd))
		if err != nil {
			return err
		}

		fmt.Println(report.FormatSummary(res))
		if exportDir != "" {
			p, err := report.WriteResultJSON(exportDir, res)
			if err != nil {
				return fmt.Errorf("export result: %w", err)
			}
			fmt.Printf("Exported result to %s\n", p)
		}

		if !res.Assertions.Passed {
			return fmt.Errorf("benchmark SLA assertions failed: %s", strings.Join(res.Assertions.Failures, "; "))
		}
		return nil
	},
}

var suiteCmd = &cobra.Command{
	Use:   "suite",
	Short: "Run all scenarios in a directory and generate summary.json + summary.md",
	RunE: func(cmd *cobra.Command, args []string) error {
		dir, _ := cmd.Flags().GetString("dir")
		outDir, _ := cmd.Flags().GetString("out")
		opts := runOptionsFromCmd(cmd)
		uniqueTopics, _ := cmd.Flags().GetBool("unique-topics")

		files, err := discoverYAMLFiles(dir)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			return fmt.Errorf("no YAML scenario files found in %s", dir)
		}

		runID := time.Now().UnixMilli()
		results := make([]report.Result, 0, len(files))
		var anyFailed bool

		for idx, file := range files {
			suffix := fmt.Sprintf("%d-%d", runID, idx)
			cfg, err := loadAndPrepare(cmd, file, uniqueTopics, suffix)
			if err != nil {
				return err
			}

			fmt.Printf("\n>>> Running scenario [%d/%d]: %s (%s)\n", idx+1, len(files), cfg.Name, filepath.Base(file))
			res, err := runner.Run(cfg, opts)
			if err != nil {
				return fmt.Errorf("scenario %s failed: %w", cfg.Name, err)
			}
			fmt.Println(report.FormatSummary(res))
			results = append(results, *res)
			if !res.Assertions.Passed {
				anyFailed = true
			}
		}

		if err := report.WriteSuiteFiles(outDir, opts.Label, results); err != nil {
			return fmt.Errorf("write suite files: %w", err)
		}

		fmt.Println()
		fmt.Println(report.RenderSuiteMarkdown(opts.Label, results))
		fmt.Printf("Suite results written to %s/summary.json and %s/summary.md\n", outDir, outDir)

		if anyFailed {
			return fmt.Errorf("one or more suite scenarios failed SLA assertions")
		}
		return nil
	},
}

var compareCmd = &cobra.Command{
	Use:   "compare <baseline.json> <candidate.json>",
	Short: "Compare two benchmark JSON result or suite summary files",
	Args:  cobra.ExactArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		md, err := report.CompareFiles(args[0], args[1])
		if err != nil {
			return err
		}
		fmt.Println(md)
		return nil
	},
}

var validateCmd = &cobra.Command{
	Use:   "validate <file-or-dir>...",
	Short: "Validate one or more scenario YAML files",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		var files []string
		for _, target := range args {
			info, err := os.Stat(target)
			if err != nil {
				return err
			}
			if info.IsDir() {
				discovered, err := discoverYAMLFiles(target)
				if err != nil {
					return err
				}
				files = append(files, discovered...)
			} else {
				files = append(files, target)
			}
		}

		for _, f := range files {
			cfg, err := config.LoadFile(f)
			if err != nil {
				return err
			}
			if errs := config.Validate(cfg); len(errs) > 0 {
				for _, e := range errs {
					fmt.Fprintf(os.Stderr, "%s: %v\n", f, e)
				}
				return fmt.Errorf("validation failed for %s", f)
			}
			fmt.Printf("OK  %s (%s)\n", f, cfg.Name)
		}
		return nil
	},
}

func loadAndPrepare(cmd *cobra.Command, path string, uniqueTopics bool, suffix string) (*config.Config, error) {
	cfg, err := config.LoadFile(path)
	if err != nil {
		return nil, err
	}

	if v, _ := cmd.Flags().GetString("broker"); v != "" {
		cfg.Danube.ServiceURL = v
	}
	if v, _ := cmd.Flags().GetString("token"); v != "" {
		cfg.Danube.Token = v
	}
	if v, _ := cmd.Flags().GetString("tls-ca"); v != "" {
		cfg.Danube.TLSCA = v
	}
	if v, _ := cmd.Flags().GetString("duration"); v != "" {
		cfg.Execution.Duration = v
	}
	if v, _ := cmd.Flags().GetString("warmup"); v != "" {
		cfg.Execution.Warmup = v
	}
	if v, _ := cmd.Flags().GetString("drain"); v != "" {
		cfg.Execution.Drain = v
	}

	if uniqueTopics || cfg.Execution.UniqueTopics {
		cfg.ApplyUniqueSuffix(suffix)
	}

	if errs := config.Validate(cfg); len(errs) > 0 {
		msgs := make([]string, len(errs))
		for i, e := range errs {
			msgs[i] = e.Error()
		}
		return nil, fmt.Errorf("invalid config %s: %s", path, strings.Join(msgs, "; "))
	}
	return cfg, nil
}

func discoverYAMLFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if ext == ".yaml" || ext == ".yml" {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}
