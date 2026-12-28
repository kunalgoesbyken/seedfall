package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func inside(dir, root string) bool {
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func guestGoroot(dir string) (string, bool, error) {
	goroot, err := goEnv(dir, "GOROOT")
	if err != nil {
		return "", false, err
	}
	modcache, err := goEnv(dir, "GOMODCACHE")
	if err != nil {
		return "", false, err
	}
	if !inside(goroot, modcache) {
		return goroot, false, nil
	}
	mirror, err := mirrorGoroot(goroot)
	return mirror, true, err
}

func guestGo(dir string, overlaid bool, extra ...string) (string, []string, error) {
	env := append(append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm"), extra...)
	if !overlaid {
		return "go", env, nil
	}
	goroot, mirrored, err := guestGoroot(dir)
	if err != nil || !mirrored {
		return "go", env, err
	}
	bin, err := exec.LookPath(filepath.Join(goroot, "bin", "go"))
	if err != nil {
		return "", nil, err
	}
	return bin, append(env, "GOROOT="+goroot, "GOTOOLCHAIN=local"), nil
}

func mirrorGoroot(goroot string) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", fmt.Errorf("go runs from %s inside its module cache and refuses to build with patched files there, and seedfall has no cache folder for a copy (%w); set GOROOT to a copy of that folder", goroot, err)
	}
	root := filepath.Join(cache, "seedfall", "goroot")
	final := filepath.Join(root, filepath.Base(goroot))
	if _, err := os.Stat(final); err == nil {
		return final, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, filepath.Base(goroot)+".tmp-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	fmt.Fprintf(os.Stderr, "seedfall: copying %s to %s once, because go does not allow patched files inside its module cache\n", goroot, final)
	if err := copyModule(goroot, tmp); err != nil {
		return "", fmt.Errorf("copying %s: %w", goroot, err)
	}
	if err := os.Rename(tmp, final); err != nil {
		if _, statErr := os.Stat(final); statErr == nil {
			return final, nil
		}
		return "", err
	}
	return final, nil
}
