package report

import (
	"strings"
	"unicode"
)

func Plain(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.Join(strings.Fields(s), " "))
}

func Cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func Code(s string) string {
	plain := Plain(s)
	if plain == "" {
		return ""
	}
	return "`" + strings.ReplaceAll(plain, "`", "'") + "`"
}

func Fenced(lines []string) string {
	body := strings.Join(lines, "\n")
	return fence(body) + "\n" + body + "\n" + fence(body)
}

func fence(body string) string {
	longest, run := 0, 0
	for _, r := range body {
		if r != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	return strings.Repeat("`", max(3, longest+1))
}
