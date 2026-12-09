package build

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestPluginBundlesHaveSingleRoot(t *testing.T) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(filepath.Join(dir, "webapp"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0755); err != nil {
		t.Fatal(err)
	}

	// Stub the expensive builds while exercising the actual packaging recipes.
	stubs := map[string]string{
		"go": `#!/bin/sh
while [ "$#" -gt 0 ]; do
    if [ "$1" = "-o" ]; then shift; mkdir -p "$(dirname "$1")"; : > "$1"; exit; fi
    shift
done
exit 1
`,
		"npm": `#!/bin/sh
for arg in "$@"; do
    case "$arg" in
        webpack.*.config.js)
            name="${arg#webpack.}"
            name="${name%.config.js}"
            mkdir -p "../plugins/$name/dist/webapp/dist"
            : > "../plugins/$name/dist/webapp/dist/main.js"
            exit
            ;;
    esac
done
exit 1
`,
	}
	for name, content := range stubs {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(content), 0755); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{"statistics", "google-groups", "team-channels", "identity", "translator", "message-utilities", "moderation", "admin-dashboard"} {
		t.Run(name, func(t *testing.T) {
			pluginDir := filepath.Join(dir, "plugins", name)
			if err := os.MkdirAll(pluginDir, 0755); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{"Makefile", "plugin.json"} {
				content, err := os.ReadFile(filepath.Join(root, "plugins", name, file))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(pluginDir, file), content, 0644); err != nil {
					t.Fatal(err)
				}
			}
			content, err := os.ReadFile(filepath.Join(pluginDir, "plugin.json"))
			if err != nil {
				t.Fatal(err)
			}
			var manifest struct {
				ID      string `json:"id"`
				Version string `json:"version"`
			}
			if err := json.Unmarshal(content, &manifest); err != nil {
				t.Fatal(err)
			}
			staging := filepath.Join(pluginDir, "dist", manifest.ID)
			if err := os.MkdirAll(staging, 0755); err != nil {
				t.Fatal(err)
			}
			if runtime.GOOS == "darwin" {
				if output, err := exec.Command("xattr", "-w", "com.example.bundle-test", "test", staging).CombinedOutput(); err != nil {
					t.Fatalf("set test attribute: %v: %s", err, output)
				}
			}
			cmd := exec.Command("make", "-C", pluginDir, "dist")
			cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("make dist: %v: %s", err, output)
			}

			bundle, err := os.Open(filepath.Join(pluginDir, "dist", manifest.ID+"-"+manifest.Version+".tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			defer bundle.Close()
			gz, err := gzip.NewReader(bundle)
			if err != nil {
				t.Fatal(err)
			}
			defer gz.Close()
			reader := tar.NewReader(gz)
			foundManifest := false
			for {
				header, err := reader.Next()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				path := strings.TrimSuffix(header.Name, "/")
				if path != manifest.ID && !strings.HasPrefix(path, manifest.ID+"/") {
					t.Errorf("entry outside plugin root: %s", header.Name)
				}
				if strings.HasPrefix(filepath.Base(path), "._") {
					t.Errorf("AppleDouble metadata in bundle: %s", header.Name)
				}
				if path == manifest.ID+"/plugin.json" {
					foundManifest = true
				}
			}
			if !foundManifest {
				t.Error("bundle has no plugin manifest")
			}
		})
	}
}
