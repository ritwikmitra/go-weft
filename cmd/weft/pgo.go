package main

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

// pgoOpts are the flags of `weft pgo pull`.
type pgoOpts struct {
	from    []string // admin server base URLs
	seconds int
	cmdDir  string
}

// pgoCmd is `weft pgo` and its pull subcommand.
func pgoCmd(g *globals) *cobra.Command {
	c := &cobra.Command{
		Use:   "pgo",
		Short: "Profile-guided optimisation from running instances",
	}
	o := &pgoOpts{}
	pull := &cobra.Command{
		Use:   "pull --from URL [--from URL...]",
		Short: "Record CPU profiles from running instances into default.pgo",
		Long: `Records a CPU profile from each instance's admin server (/debug/pprof/profile),
merges them and writes default.pgo next to the service's main.go. go build and
ko build then optimise for that workload (usually 2-14% less CPU). Profile
under real traffic and commit default.pgo; refresh it now and then.

  kubectl port-forward -n orders deploy/orders 9091 &
  weft pgo pull --from http://localhost:9091 --seconds 60`,
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			path, size, err := o.pull(g)
			if err != nil {
				return err
			}
			return g.print(map[string]any{"path": path, "bytes": size, "profiles": len(o.from)},
				fmt.Sprintf("Wrote %s (%d bytes from %d profile(s)). Commit it; builds use it automatically.", path, size, len(o.from)))
		},
	}
	pull.Flags().StringArrayVar(&o.from, "from", nil, "admin server URL of an instance, e.g. http://localhost:9091 (repeat to merge several)")
	pull.Flags().IntVar(&o.seconds, "seconds", 30, "how long each profile records")
	pull.Flags().StringVar(&o.cmdDir, "cmd", "", "service main package (default: the only directory under ./cmd)")
	_ = pull.MarkFlagRequired("from")
	c.AddCommand(pull)
	return c
}

// pull records a profile from every --from URL, merges them (go tool
// pprof) and writes default.pgo into the main package. It returns the
// file's path and size. Failures are WEFT1709.
func (o *pgoOpts) pull(g *globals) (string, int, error) {
	main := o.cmdDir
	if main == "" {
		var err error
		if main, err = findMain("."); err != nil {
			return "", 0, err
		}
	}
	tmp, err := os.MkdirTemp("", "weft-pgo-")
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	var files []string
	for i, base := range o.from {
		g.progressf("==> recording %ds of CPU profile from %s\n", o.seconds, base)
		p, err := fetchProfile(base, o.seconds)
		if err != nil {
			return "", 0, err
		}
		files = append(files, filepath.Join(tmp, fmt.Sprintf("%d.pprof", i)))
		if err := os.WriteFile(files[i], p, 0o600); err != nil {
			return "", 0, err
		}
	}
	merged, err := output(command{Args: append([]string{"go", "tool", "pprof", "-proto"}, files...)})
	if err != nil {
		return "", 0, fmt.Errorf("merging profiles (WEFT1709): %w", err)
	}
	path := filepath.Join(main, "default.pgo")
	return path, len(merged), os.WriteFile(path, []byte(merged), 0o644)
}

// fetchProfile records a CPU profile of seconds from the admin server at
// base and returns it (gzipped pprof).
func fetchProfile(base string, seconds int) ([]byte, error) {
	url := strings.TrimSuffix(base, "/") + fmt.Sprintf("/debug/pprof/profile?seconds=%d", seconds)
	client := &http.Client{Timeout: time.Duration(seconds)*time.Second + 30*time.Second}
	res, err := client.Get(url) //nolint:gosec // the user's own instance
	if err != nil {
		return nil, fmt.Errorf("profiling %s (WEFT1709): %w", base, err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err == nil && (res.StatusCode != http.StatusOK || !bytes.HasPrefix(b, []byte{0x1f, 0x8b})) {
		err = fmt.Errorf("status %d, not a pprof profile (is admin.pprof on?)", res.StatusCode)
	}
	if err != nil {
		return nil, fmt.Errorf("profiling %s (WEFT1709): %w", url, err)
	}
	return b, nil
}
