package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/spf13/cobra"
)

func configCmd(*globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "config defaults|effective|schema [-- service flags]",
		Short: "Print the service's config defaults, effective values or JSON Schema",
		Long: `Runs the service binary with --print-config. "effective" includes
service.yaml, WEFT_* environment variables and any --set flags passed after --.`,
		Args:      cobra.MinimumNArgs(1),
		ValidArgs: []string{"defaults", "effective", "schema"},
		RunE: func(_ *cobra.Command, args []string) error {
			main, err := findMain(".")
			if err != nil {
				return err
			}
			cmd := exec.Command("go", append([]string{"run", main, "--print-config", args[0]}, args[1:]...)...)
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			return cmd.Run()
		},
	}
	return c
}

// findMain returns the single ./cmd/<name> package of the service in dir,
// relative to dir.
func findMain(dir string) (string, error) {
	matches, _ := filepath.Glob(filepath.Join(dir, "cmd/*/main.go"))
	if len(matches) != 1 {
		return "", fmt.Errorf("expected exactly one cmd/<name>/main.go in %s, found %d; run from the service root or use -C", dir, len(matches))
	}
	rel, err := filepath.Rel(dir, filepath.Dir(matches[0]))
	return "./" + filepath.ToSlash(rel), err
}
