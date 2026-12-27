package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kunalgoesbyken/seedfall/engine"
	"github.com/kunalgoesbyken/seedfall/report"
)

const (
	fakeGHEnv        = "SEEDFALL_FAKE_GH"
	fakeGHCommentEnv = "SEEDFALL_FAKE_GH_COMMENT"
	fakeGHUserEnv    = "SEEDFALL_FAKE_GH_USER_ERROR"
	fakeCommentID    = 77
	fakeLogin        = "seedfall-bot"
)

func TestMain(m *testing.M) {
	if log := os.Getenv(fakeGHEnv); log != "" {
		os.Exit(fakeGH(log, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeGH(log string, args []string) int {
	switch strings.Join(args[:2], " ") {
	case "issue create":
		body, _ := io.ReadAll(os.Stdin)
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return 1
		}
		defer f.Close()
		fmt.Fprintf(f, "%s\n%s\n=====\n", strings.Join(args, " "), body)
		fmt.Println("https://github.com/o/r/issues/2")
	case "api --paginate":
		if !strings.Contains(args[2], "/comments") {
			fmt.Println(`{"title": "unrelated", "url": "https://github.com/o/r/issues/9"}`)
			fmt.Println(`{"title": "seedfall finding: crash · server", "url": "https://github.com/o/r/issues/1"}`)
		} else if body := os.Getenv(fakeGHCommentEnv); body != "" {
			line, _ := json.Marshal(map[string]any{"id": fakeCommentID, "body": body, "author": fakeLogin})
			fmt.Println(string(line))
		}
	case "api user":
		if msg := os.Getenv(fakeGHUserEnv); msg != "" {
			fmt.Fprintln(os.Stderr, msg)
			return 1
		}
		fmt.Println(fakeLogin)
	case "api --method":
		body, _ := io.ReadAll(os.Stdin)
		f, err := os.OpenFile(log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return 1
		}
		defer f.Close()
		fmt.Fprintf(f, "%s\n%s\n=====\n", strings.Join(args, " "), body)
	default:
		return 1
	}
	return 0
}

func writeTestReport(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "seedfall.json")
	lost := engine.Result{Seed: 3, Failed: true, Failure: engine.Failure{Class: engine.FailAssert, Node: "client"}, Reason: "client#1: acknowledged write lost", At: time.Second}
	crash := engine.Result{Seed: 5, Failed: true, Failure: engine.Failure{Class: engine.FailCrash, Node: "server"}, Reason: "server#1 crashed"}
	byseed := map[uint64]engine.Result{3: lost, 5: crash}
	in := report.Input{
		Config: config, Seeds: "1-20", Version: "v1.2.3", Summary: engine.Summary{Passed: 18, Failures: []engine.Result{lost, crash}},
		Replay: func(failed engine.Result) report.Replayed {
			return report.Replayed{Result: byseed[failed.Seed], Class: engine.Classification{Verdict: engine.VerdictBug}}
		},
	}
	path := filepath.Join(dir, "report.html")
	if _, err := report.Generate(in, path, filepath.Join(dir, ".seedfall", "history.jsonl")); err != nil {
		t.Fatal(err)
	}
	return path, filepath.Join(dir, ".seedfall", "history.jsonl")
}

func TestNotifyPostsNewFindingsOnce(t *testing.T) {
	path, history := writeTestReport(t)
	var posts atomic.Int32
	var body atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body.Store(string(b))
		posts.Add(1)
	}))
	defer server.Close()
	for range 2 {
		if err := cmdNotify([]string{"-report", path, "-webhook", server.URL, "-link", "https://ci.example/1"}); err != nil {
			t.Fatal(err)
		}
	}
	got, _ := body.Load().(string)
	if posts.Load() != 1 || !strings.Contains(got, "assert · client") || !strings.Contains(got, "crash · server") || !strings.Contains(got, "https://ci.example/1") {
		t.Fatalf("%d posts, last %s", posts.Load(), got)
	}
	rep, err := report.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	events, err := report.ReadEvents(history, rep.Config)
	if err != nil || len(events) != 2 {
		t.Fatalf("events %+v, %v", events, err)
	}
}

func TestNotifyTakesTheWebhookFromTheEnvironmentUnlessTheFlagIsGiven(t *testing.T) {
	path, _ := writeTestReport(t)
	var viaEnv, viaFlag atomic.Int32
	env := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { viaEnv.Add(1) }))
	defer env.Close()
	flagged := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { viaFlag.Add(1) }))
	defer flagged.Close()
	t.Setenv("SEEDFALL_WEBHOOK", env.URL+"/SECRET")
	t.Setenv("GITHUB_OUTPUT", "/runner/output")
	if err := cmdNotify([]string{"-report", path, "-history", filepath.Join(t.TempDir(), "a.jsonl")}); err != nil {
		t.Fatal(err)
	}
	if err := cmdNotify([]string{"-report", path, "-history", filepath.Join(t.TempDir(), "b.jsonl"), "-webhook", flagged.URL}); err != nil {
		t.Fatal(err)
	}
	if viaEnv.Load() != 1 || viaFlag.Load() != 1 {
		t.Fatalf("posts via the environment %d, via the flag %d, want 1 each", viaEnv.Load(), viaFlag.Load())
	}
	s, err := surface()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range s.Commands {
		for _, f := range c.Flags {
			if strings.Contains(f.Default, "SECRET") || strings.Contains(f.Default, "/runner/output") {
				t.Errorf("%s -%s shows an environment value as its default: %q", c.Command, f.Name, f.Default)
			}
		}
	}
}

func TestIssueFilesOnlyFindingsWithoutAnOpenIssue(t *testing.T) {
	path, _ := writeTestReport(t)
	log := filepath.Join(t.TempDir(), "gh.log")
	t.Setenv(fakeGHEnv, log)
	ghCommand = os.Args[0]
	t.Cleanup(func() { ghCommand = "gh" })
	if err := cmdIssue([]string{"-report", path, "-repo", "o/r"}); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	created := string(b)
	if strings.Count(created, "=====") != 1 || !strings.Contains(created, "--title seedfall finding: assert · client") || strings.Contains(created, "crash · server") {
		t.Fatalf("issues created:\n%s", created)
	}
	if !strings.Contains(created, "seedfall replay -c ") || !strings.Contains(created, "| seedfall | v1.2.3 |") {
		t.Fatalf("issue body lacks the replay command or version:\n%s", created)
	}
}

func TestReportHistoryIgnoresOverridesInTheConfigReference(t *testing.T) {
	ref := engine.ConfigRef{Path: "examples/upgrade/seedfall.json", Sets: []string{"nodes.ledger.disk=state/ledger"}}
	saved := report.Report{Config: ref.String(), History: "examples/upgrade/.seedfall/history.jsonl"}
	if got := reportHistory(saved, ""); got != saved.History {
		t.Errorf("history = %q, want the one the report recorded, %q", got, saved.History)
	}
	if got := reportHistory(saved, "other.jsonl"); got != "other.jsonl" {
		t.Errorf("history = %q, want the explicit path", got)
	}
}
