package memlimit

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFromCgroup(t *testing.T) {
	for name, c := range map[string]struct {
		file, content string
		want          int64
		ok            bool
	}{
		"v2 limit":     {"memory.max", "268435456\n", 268435456, true},
		"v2 unlimited": {"memory.max", "max\n", 0, false},
		"v1 limit":     {"memory/memory.limit_in_bytes", "536870912\n", 536870912, true},
		"v1 unlimited": {"memory/memory.limit_in_bytes", "9223372036854771712\n", 0, false},
		"none":         {"", "", 0, false},
	} {
		root := t.TempDir()
		if c.file != "" {
			p := filepath.Join(root, c.file)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(c.content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, ok := FromCgroup(root); got != c.want || ok != c.ok {
			t.Errorf("%s: %d %v", name, got, ok)
		}
	}
}
