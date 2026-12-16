package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The release workflow stamps the version into buildinfo; the linker ignores
// a stamp of a variable that does not exist, so a wrong path goes unnoticed.
func TestVersionPrintsStamp(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "skit")
	const stamp = "-X github.com/assanoff/skit/buildinfo.version=v9.8.7"
	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags", stamp, "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	out, err := exec.CommandContext(t.Context(), bin, "version").CombinedOutput()
	if err != nil {
		t.Fatalf("skit version: %v\n%s", err, out)
	}
	if !strings.HasPrefix(string(out), "skit v9.8.7 ") {
		t.Errorf("skit version = %q, want the stamped version v9.8.7", out)
	}
}
