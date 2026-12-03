package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	airVersion = "v1.67.4"
	airModfile = "tools/air.mod"
	// watchBinary is where air builds the service, under the gitignored tmp/.
	watchBinary = "tmp/weft-dev/service"
)

// watch runs the service under air, which rebuilds and restarts it when
// a watched file changes. Each build runs `weft gen --code-only` first.
// app.drain_delay is zeroed so restarts are immediate.
func (r serviceRun) watch(g *globals) error {
	if err := ensureAir(g, "."); err != nil {
		return err
	}
	weftBin, err := os.Executable()
	if err != nil {
		return err
	}
	argv := append([]string{"go", "tool", "-modfile=" + airModfile, "air"}, r.airArgs(weftBin)...)
	r.env = append(r.env, "WEFT_APP_DRAIN_DELAY=0s")
	return r.foreground(argv)
}

// airArgs are air's flags: build the main package into watchBinary after
// generating code with weftBin, watch sources but not generated or tool
// files, and stop the service with an interrupt so it shuts down
// gracefully.
func (r serviceRun) airArgs(weftBin string) []string {
	build := fmt.Sprintf("%q gen --code-only && go build -o %s %s", weftBin, watchBinary, r.main)
	out := []string{
		"-build.cmd", build,
		"-build.entrypoint", watchBinary,
		"-build.include_ext", "go,proto,sql,yaml",
		"-build.exclude_dir", "gen,tmp,deploy,tools,vendor,.git",
		"-build.send_interrupt", "true",
		"-build.kill_delay", "10s",
		"-build.stop_on_error", "true",
		"-tmp_dir", "tmp/weft-dev",
		"-misc.clean_on_exit", "true",
	}
	if len(r.args) > 0 {
		out = append(out, "-build.args_bin", strings.Join(r.args, ","))
	}
	return out
}

// ensureAir pins air in tools/air.mod, a modfile of its own so its
// dependencies never move the code generators', unless it is there.
func ensureAir(g *globals, dir string) error {
	path := filepath.Join(dir, airModfile)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	module, err := modulePath(dir)
	if err != nil {
		return err
	}
	g.progressf("==> installing air %s into %s\n", airVersion, airModfile)
	mod := "// air, for `weft dev run --watch`, kept in its own modfile so its\n// dependencies never move the code generators in tools/go.mod.\nmodule " + module + "/tools/air\n\ngo 1.26.0\n"
	if err := os.WriteFile(path, []byte(mod), 0o644); err != nil {
		return err
	}
	_, err = run(dir, !g.json, "go", "get", "-modfile="+airModfile, "-tool", "github.com/air-verse/air@"+airVersion)
	return err
}

// modulePath returns the module path declared in dir/go.mod.
func modulePath(dir string) (string, error) {
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("no go.mod in %s; run from the service root", dir)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.TrimSpace(m), nil
		}
	}
	return "", fmt.Errorf("%s/go.mod declares no module", dir)
}
