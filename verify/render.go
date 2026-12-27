package verify

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/kunalgoesbyken/seedfall/engine"
	"github.com/kunalgoesbyken/seedfall/report"
)

const skipped = "skip"

type row struct {
	status string
	check  string
	result string
}

func (p Proof) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "verify %s (seedfall %s)\n", p.Config, p.Version)
	rows := p.rows(verbatim)
	width := 0
	for _, r := range rows {
		width = max(width, len(r.check))
	}
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-4s  %-*s  %s\n", r.status, width, r.check, r.result)
	}
	fmt.Fprintln(&b, verdict(p.Passed))
	return b.String()
}

func (p Proof) Markdown() string {
	var b strings.Builder
	fmt.Fprintf(&b, "### seedfall verify: %s\n\n", verdict(p.Passed))
	fmt.Fprintf(&b, "Config %s, seedfall %s, reproduce with %s\n\n", report.Code(p.Config), report.Code(p.Version), report.Code(p.Command))
	fmt.Fprintln(&b, "| | Check | Result |")
	fmt.Fprintln(&b, "|---|---|---|")
	for _, r := range p.rows(report.Code) {
		fmt.Fprintf(&b, "| %s | %s | %s |\n", r.status, cell(r.check), cell(r.result))
	}
	return b.String()
}

func verbatim(s string) string { return s }

func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func (p Proof) rows(quote func(string) string) []row {
	var out []row
	for _, rp := range p.Replays {
		out = append(out, row{mark(rp.Failure == nil), "replay " + quote(rp.Target), replayResult(rp, quote)})
	}
	out = append(out, sweepRow("fresh sweep", p.Sweep, quote, cleanSweep))
	out = append(out, sweepRow("determinism", p.Determinism, quote, func(*Sweep) string { return "every seed ran twice with identical host calls and traces" }))
	for _, m := range p.Mutants {
		out = append(out, row{mark(m.Outcome != engine.MutantSurvived), "mutant " + cmp.Or(string(m.Mutation), m.Location), mutantResult(m, quote)})
	}
	if p.MutantError != "" {
		out = append(out, row{mark(false), "source mutants", quote(p.MutantError)})
	}
	return out
}

func replayResult(rp Replay, quote func(string) string) string {
	if rp.Failure != nil {
		return failureText(rp.Failure, quote)
	}
	return "passes, twice, with identical host calls and traces"
}

func sweepRow(name string, s *Sweep, quote func(string) string, clean func(*Sweep) string) row {
	if s == nil {
		return row{skipped, name, "an earlier check failed"}
	}
	check := fmt.Sprintf("%s, seeds %s", name, s.Seeds)
	if s.Failure != nil {
		return row{mark(false), check, failureText(s.Failure, quote)}
	}
	if len(s.Unmet) > 0 {
		return row{mark(false), check, unmetText(s, quote)}
	}
	return row{mark(true), check, clean(s)}
}

func unmetText(s *Sweep, quote func(string) string) string {
	names := make([]string, len(s.Unmet))
	for i, msg := range s.Unmet {
		names[i] = quote(msg)
	}
	return fmt.Sprintf("%d of %d seeds pass, but %d properties were never reached or never true: %s", s.Passed, s.Count, len(s.Unmet), strings.Join(names, ", "))
}

func cleanSweep(s *Sweep) string {
	text := fmt.Sprintf("%d of %d pass: 95%% confidence that a failure with rate >= %s would have shown up", s.Passed, s.Count, report.Percent(s.Detectable))
	if s.Rate > 0 {
		text += fmt.Sprintf(" (historical rate %s)", report.Percent(s.Rate))
	}
	return text
}

func mutantResult(m Mutant, quote func(string) string) string {
	switch {
	case m.Outcome == engine.MutantKilled && m.Change != "":
		return fmt.Sprintf("killed by seed %d: %s", m.Seed, quote(m.Change))
	case m.Outcome == engine.MutantKilled:
		return fmt.Sprintf("killed by seed %d", m.Seed)
	case m.Outcome == engine.MutantSurvived && m.Change != "":
		return "SURVIVED: the checks still pass with " + quote(m.Change)
	case m.Outcome == engine.MutantSurvived:
		return "SURVIVED: the checks no longer notice this guarantee disappearing"
	case m.Change != "":
		return string(m.Outcome) + ": " + quote(m.Change)
	}
	return string(m.Outcome)
}

func failureText(f *Failure, quote func(string) string) string {
	return fmt.Sprintf("seed %d FAILS [%s]: %s", f.Seed, f.Classification, quote(f.Reason))
}

func mark(ok bool) string {
	if ok {
		return "pass"
	}
	return "FAIL"
}

func verdict(passed bool) string { return strings.ToUpper(mark(passed)) }
