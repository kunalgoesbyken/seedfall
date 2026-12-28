package report

import (
	_ "embed"
	"strings"
	"text/template"
	"unicode"
)

//go:embed issue.md.tmpl
var issuePage string

var issueTmpl = template.Must(template.New("issue").Funcs(template.FuncMap{"percent": Percent, "code": Code, "fenced": Fenced}).Parse(issuePage))

const issueLabel = "seedfall finding"

func IssueTitle(f Finding) string { return issueLabel + ": " + noMentions(Plain(f.Key)) }

func chatText(s string) string { return strings.ReplaceAll(noMentions(Plain(s)), "<", fullwidthLess) }

func noMentions(s string) string {
	runes := []rune(s)
	for i, r := range runes {
		if r == '@' && i+1 < len(runes) && isMentionStart(runes[i+1]) && (i == 0 || !isWord(runes[i-1])) {
			runes[i] = fullwidthAt
		}
	}
	return string(runes)
}

const (
	fullwidthAt   = '\uff20'
	fullwidthLess = "\uff1c"
)

func isMentionStart(r rune) bool {
	return r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r))
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func (r Report) IssueMarkdown(f Finding) (string, error) {
	var b strings.Builder
	err := issueTmpl.Execute(&b, struct {
		Report  Report
		Finding Finding
	}{r, f})
	return b.String(), err
}
