package config

import (
	"fmt"
	"strings"
)

// parseArgs reads --config, --set and --print-config (each also with one
// dash, and as NAME=VALUE or NAME VALUE) from l.args. Any other argument,
// or a flag without a value, is WEFT1003.
func (l *loader) parseArgs() error {
	for i := 0; i < len(l.args); i++ {
		name, _, _ := strings.Cut(l.args[i], "=")
		set := l.flagSetter(name)
		if set == nil {
			return fmt.Errorf("config: unknown argument %q; supported: --config, --set, --print-config (WEFT1003)", l.args[i])
		}
		v, err := flagValue(l.args, &i, name)
		if err != nil {
			return err
		}
		set(v)
	}
	return nil
}

// flagSetter returns what the flag name does with its value, or nil for an
// unknown flag.
func (l *loader) flagSetter(name string) func(string) {
	switch name {
	case "-c", "--config", "-config":
		return func(v string) { l.file, l.fileRequired = v, true }
	case "--set", "-set":
		return func(v string) { l.sets = append(l.sets, v) }
	case "--print-config", "-print-config":
		return func(v string) { l.print = v }
	}
	return nil
}

// flagValue returns the value of the flag at args[*i]: the part after "="
// or else the next argument, advancing *i past it.
func flagValue(args []string, i *int, name string) (string, error) {
	if _, v, ok := strings.Cut(args[*i], "="); ok {
		return v, nil
	}
	if *i+1 >= len(args) {
		return "", fmt.Errorf("config: flag %s needs a value (WEFT1003)", name)
	}
	*i++
	return args[*i], nil
}
