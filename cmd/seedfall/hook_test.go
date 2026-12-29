package main

import (
	"os"
	"path/filepath"
	"testing"
)

func hookStdin(t *testing.T, input string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stdin")
	if err := os.WriteFile(path, []byte(input), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stdin
	os.Stdin = f
	t.Cleanup(func() {
		os.Stdin = saved
		f.Close()
	})
}

func TestHookDoesNothingWhenSeedsAreUnsetEvenWithEmptyInput(t *testing.T) {
	t.Setenv("SEEDFALL_HOOK_SEEDS", "")
	hookStdin(t, "")
	if err := cmdHook(nil); err != nil {
		t.Fatal(err)
	}
}

func TestHookRejectsUnreadableInputWhenSeedsAreSet(t *testing.T) {
	t.Setenv("SEEDFALL_HOOK_SEEDS", "1-2")
	hookStdin(t, "")
	if err := cmdHook(nil); err == nil || err == error(exitStatus(blockStop)) {
		t.Fatalf("empty input must fail without blocking, which would loop: %v", err)
	}
}

func TestHookConfigPath(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "elsewhere", "seedfall.json")
	if got := hookConfig("work", abs); got != abs {
		t.Errorf("absolute config = %q, want %q", got, abs)
	}
	if got, want := hookConfig("work", "conf.json"), filepath.Join("work", "conf.json"); got != want {
		t.Errorf("relative config = %q, want %q", got, want)
	}
	if got, want := hookConfig("work", ""), filepath.Join("work", "seedfall.json"); got != want {
		t.Errorf("default config = %q, want %q", got, want)
	}
}

func TestHookSkipsAMissingConfigButReportsOtherErrors(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SEEDFALL_HOOK_SEEDS", "1-2")
	t.Setenv("SEEDFALL_HOOK_CONFIG", filepath.Join(dir, "missing.json"))
	hookStdin(t, `{"cwd": "`+filepath.ToSlash(dir)+`"}`)
	if err := cmdHook(nil); err != nil {
		t.Fatalf("missing config: %v", err)
	}
	broken := filepath.Join(dir, "broken.json")
	if err := os.WriteFile(broken, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SEEDFALL_HOOK_CONFIG", broken)
	hookStdin(t, `{"cwd": "elsewhere"}`)
	if err := cmdHook(nil); err != exitStatus(blockStop) {
		t.Fatalf("a broken config must block the stop: %v", err)
	}
	t.Setenv("SEEDFALL_HOOK_CONFIG", "")
	hookStdin(t, `{"cwd": "bad\u0000dir"}`)
	if err := cmdHook(nil); err != exitStatus(blockStop) {
		t.Fatalf("a stat error must block the stop: %v", err)
	}
	t.Setenv("SEEDFALL_HOOK_SEEDS", "x")
	t.Setenv("SEEDFALL_HOOK_CONFIG", broken)
	hookStdin(t, `{"cwd": "elsewhere"}`)
	if err := cmdHook(nil); err != exitStatus(blockStop) {
		t.Fatalf("a bad seed range must block the stop: %v", err)
	}
	hookStdin(t, `{"cwd": "elsewhere", "stop_hook_active": true}`)
	if err := cmdHook(nil); err != nil {
		t.Fatalf("an active stop hook must not block again: %v", err)
	}
}

func TestHookReadsStopHookActiveBeforeItActsOnABadFlag(t *testing.T) {
	bad := []string{"-bogus"}
	t.Setenv("SEEDFALL_HOOK_SEEDS", "1-2")
	hookStdin(t, `{"stop_hook_active": true}`)
	if err := cmdHook(bad); err != nil {
		t.Fatalf("an active stop hook must not block again, even with a bad flag: %v", err)
	}
	hookStdin(t, `{"stop_hook_active": false}`)
	if err := cmdHook(bad); err != exitStatus(blockStop) {
		t.Fatalf("a bad flag must block the first stop: %v", err)
	}
	hookStdin(t, `{"stop_hook_active": true}`)
	if err := cmdHook([]string{"stray"}); err == nil || err == error(exitStatus(blockStop)) {
		t.Fatalf("a stray argument must fail without blocking: %v", err)
	}
	hookStdin(t, "")
	if err := cmdHook(bad); err == nil || err == error(exitStatus(blockStop)) {
		t.Fatalf("a bad flag with unreadable input must fail without blocking: %v", err)
	}
	t.Setenv("SEEDFALL_HOOK_SEEDS", "")
	hookStdin(t, "")
	if err := cmdHook(bad); err != nil {
		t.Fatalf("a hook that is switched off does nothing: %v", err)
	}
}
