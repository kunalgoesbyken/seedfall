package report

import "strings"

func Code(s string) string {
	return "`" + strings.ReplaceAll(strings.Join(strings.Fields(s), " "), "`", "'") + "`"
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
