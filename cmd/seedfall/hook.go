package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/kunalgoesbyken/seedfall/engine"
)

const blockStop = 2

func cmdHook(args []string) error {
	fs := newFlags("hook")
	fs.Init("hook", flag.ContinueOnError)
	flagErr := fs.Parse(args)
	if errors.Is(flagErr, flag.ErrHelp) {
		return flagErr
	}
	if flagErr == nil {
		if err := rejectOperands(fs); err != nil {
			return err
		}
	}
	seeds := os.Getenv("SEEDFALL_HOOK_SEEDS")
	if seeds == "" {
		return nil
	}
	var in struct {
		StopHookActive bool   `json:"stop_hook_active"`
		Cwd            string `json:"cwd"`
	}
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		return fmt.Errorf("hook: read the Claude Code hook input from stdin: %w", err)
	}
	if in.StopHookActive {
		return nil
	}
	if flagErr != nil {
		return blocked(flagErr)
	}
	ref := engine.ConfigRef{Path: hookConfig(in.Cwd, os.Getenv("SEEDFALL_HOOK_CONFIG")), Profile: os.Getenv("SEEDFALL_HOOK_PROFILE")}
	if _, err := os.Stat(ref.Path); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return blocked(err)
	}
	config := ref.String()
	lo, hi, err := engine.ParseSeeds(seeds)
	if err != nil {
		return blocked(err)
	}
	r, cfg, err := load(ref)
	if err != nil {
		return blocked(err)
	}
	regs, err := replayRegressions(r, cfg, true, "", runtime.NumCPU())
	if err != nil {
		return blocked(err)
	}
	if bad := engine.FirstFailed(regs); bad != nil {
		fmt.Fprintf(os.Stderr, "seedfall: pinned regression %s fails again under %s: %s\nreplay: seedfall replay -c %s -seed %d -faults %s\n", bad.String(), config, bad.Result.Reason, config, bad.File.Seed, bad.Path)
		os.Exit(blockStop)
	}
	sum := engine.Sweep(r, lo, hi, engine.SweepOptions{Jobs: runtime.NumCPU()})
	if sum.First != nil {
		res := *sum.First
		fmt.Fprintf(os.Stderr, "seedfall: seed %d of %s fails under %s: %s\nreplay: seedfall replay -c %s -seed %d\nshrink: seedfall shrink -c %s -seed %d\n", res.Seed, seeds, config, res.Reason, config, res.Seed, config, res.Seed)
		os.Exit(blockStop)
	}
	if unmet := sum.Coverage.Unmet(); len(unmet) > 0 {
		fmt.Fprintf(os.Stderr, "seedfall: %d properties were never reached or never true in seeds %s of %s; run seedfall run -c %s -seeds %s for the table\n", len(unmet), seeds, config, config, seeds)
		os.Exit(blockStop)
	}
	return nil
}

func blocked(err error) error {
	fmt.Fprintf(os.Stderr, "seedfall: the stop hook could not run its sweep, so the stop is blocked: %v\n", err)
	return exitStatus(blockStop)
}

func hookConfig(cwd, configured string) string {
	configured = cmp.Or(configured, "seedfall.json")
	if filepath.IsAbs(configured) {
		return configured
	}
	return filepath.Join(cwd, configured)
}
