package storage

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sofmon/farcast/farsight/cli/internal/config"
)

// A test's provider is in the table until it is removed, a record of it is
// answered with its storage provider, and no provider that has one can be
// given another.
func TestAddProviderForTest(t *testing.T) {
	meta := &config.InstanceMetadata{Name: "atlas", Provider: "compute-of-this-test"}
	remove := AddProviderForTest(meta.Provider, "storage-of-this-test")
	if got, err := ProviderFor(meta); err != nil || got != "storage-of-this-test" {
		t.Errorf("ProviderFor = %q, %v", got, err)
	}
	for _, taken := range []string{meta.Provider, "gke"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s was given a second storage provider", taken)
				}
			}()
			AddProviderForTest(taken, "elsewhere")
		}()
	}
	remove()
	if got, err := ProviderFor(meta); err == nil {
		t.Errorf("ProviderFor = %q after the provider was removed", got)
	}
	if got := storageProviders["gke"]; got != "gcs" {
		t.Errorf("gke's storage provider is %q", got)
	}
}

// Only tests add a provider: no file farcast is built from calls
// AddProviderForTest.
func TestOnlyTestsAddAProvider(t *testing.T) {
	root := filepath.Join("..", "..", "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("the repository's root is not %s: %v", root, err)
	}
	declared := filepath.Join(root, "farsight", "cli", "internal", "storage", "storage.go")
	seen := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && path != root && (d.Name() == "vendor" || strings.HasPrefix(d.Name(), ".")):
			return fs.SkipDir
		case d.IsDir(), !strings.HasSuffix(path, ".go"), strings.HasSuffix(path, "_test.go"):
			return nil
		}
		seen++
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		calls := strings.Count(string(src), "AddProviderForTest(")
		if path == declared {
			calls--
		}
		if calls != 0 {
			t.Errorf("%s calls AddProviderForTest", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen < 100 {
		t.Errorf("%d files were read; the walk missed the repository", seen)
	}
}
