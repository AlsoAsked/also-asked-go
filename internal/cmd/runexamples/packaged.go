package main

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// packagedModule is the module path of the SDK.
	packagedModule = "github.com/AlsoAsked/also-asked-go"
	// packagedProxyPath is the module path as the module proxy protocol
	// escapes it.
	packagedProxyPath = "github.com/!also!asked/also-asked-go"
	// packagedVersion is the pseudo-version the packaged module is served as.
	packagedVersion = "v0.0.0-20260101000000-000000000000"
	// gitlinkMode is the mode git records for a submodule.
	gitlinkMode = "160000"
)

// buildPackaged is the packaging test (plan section 4.1): it builds the module
// zip the way the module proxy would serve it, from the tracked files that sit
// in the root module (no submodule and no nested module), serves it from a
// file proxy to a clean consumer module that holds a copy of the quick start,
// and builds that module into bin. The consumer sees only what a user of the
// module sees.
func buildPackaged(ctx context.Context, dir, bin string) error {
	proxy, err := filepath.Abs(filepath.Join(dir, "proxy"))
	if err != nil {
		return fmt.Errorf("resolve the file proxy: %w", err)
	}
	if serveErr := serveModule(ctx, filepath.Join(proxy, filepath.FromSlash(packagedProxyPath), "@v")); serveErr != nil {
		return serveErr
	}
	consumer := filepath.Join(dir, "consumer")
	if consumerErr := writeConsumer(consumer); consumerErr != nil {
		return consumerErr
	}
	if err = os.MkdirAll(bin, 0o750); err != nil {
		return fmt.Errorf("create %s: %w", bin, err)
	}
	command := exec.CommandContext(ctx, "go", "build", "-o", filepath.Join(bin, "quickstart"), ".") //nolint:gosec // G204: fixed arguments.
	command.Dir = consumer
	command.Env = append(os.Environ(),
		"GOPROXY=file://"+proxy, "GOSUMDB=off", "GOFLAGS=-mod=mod", "GOWORK=off")
	command.Stderr = os.Stderr
	if err = command.Run(); err != nil {
		return fmt.Errorf("build the quick start from the module zip: %w", err)
	}
	return nil
}

// serveModule writes the files of the module proxy protocol for the one
// version into versions.
func serveModule(ctx context.Context, versions string) error {
	if err := os.MkdirAll(versions, 0o750); err != nil {
		return fmt.Errorf("create the file proxy: %w", err)
	}
	if err := writeModuleZip(ctx, filepath.Join(versions, packagedVersion+".zip")); err != nil {
		return err
	}
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		return fmt.Errorf("read go.mod: %w", err)
	}
	for name, content := range map[string][]byte{
		packagedVersion + ".mod":  gomod,
		packagedVersion + ".info": []byte(`{"Version":"` + packagedVersion + `","Time":"2026-01-01T00:00:00Z"}`),
		"list":                    []byte(packagedVersion + "\n"),
	} {
		if err = os.WriteFile(filepath.Join(versions, name), content, 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

// writeConsumer writes the clean module that requires the SDK and holds a copy
// of the quick start.
func writeConsumer(consumer string) error {
	if err := os.MkdirAll(consumer, 0o750); err != nil {
		return fmt.Errorf("create the consumer module: %w", err)
	}
	source, err := os.ReadFile(filepath.Join("examples", "core", "quickstart", "main.go"))
	if err != nil {
		return fmt.Errorf("read the quick start: %w", err)
	}
	files := map[string]string{
		"main.go": string(source),
		"go.mod":  "module consumer\n\ngo 1.26.0\n\nrequire " + packagedModule + " " + packagedVersion + "\n",
	}
	for name, content := range files {
		if err = os.WriteFile(filepath.Join(consumer, name), []byte(content), 0o600); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}

// writeModuleZip writes the module zip: every tracked file of the root
// module, under module@version/, excluding submodules and nested modules.
func writeModuleZip(ctx context.Context, path string) error {
	listing, err := exec.CommandContext(ctx, "git", "ls-files", "-s", "-z").Output()
	if err != nil {
		return fmt.Errorf("list the tracked files: %w", err)
	}
	out, err := os.Create(path) //nolint:gosec // G304: a path under the run directory.
	if err != nil {
		return fmt.Errorf("create the module zip: %w", err)
	}
	defer out.Close()
	archive := zip.NewWriter(out)
	for entry := range strings.SplitSeq(string(listing), "\x00") {
		meta, name, found := strings.Cut(entry, "\t")
		if !found || strings.HasPrefix(meta, gitlinkMode) || inNestedModule(name) {
			continue
		}
		if addErr := addFile(archive, name); addErr != nil {
			return addErr
		}
	}
	if err = archive.Close(); err != nil {
		return fmt.Errorf("finish the module zip: %w", err)
	}
	return nil
}

// addFile copies a tracked file into the module zip.
func addFile(archive *zip.Writer, name string) error {
	writer, err := archive.Create(packagedModule + "@" + packagedVersion + "/" + name)
	if err != nil {
		return fmt.Errorf("add %s to the module zip: %w", name, err)
	}
	file, err := os.Open(name) //nolint:gosec // G304: a tracked file.
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer file.Close()
	if _, err = io.Copy(writer, file); err != nil {
		return fmt.Errorf("add %s to the module zip: %w", name, err)
	}
	return nil
}

// inNestedModule reports whether a tracked file belongs to a nested module,
// which the module zip leaves out.
func inNestedModule(name string) bool {
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return true
		}
	}
	return false
}
