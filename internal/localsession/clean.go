package localsession

// Adapted from DC v0.3.5 src/utils/process-detection.ts, cleanProcessOutput
// and helpers, d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b.
// MIT, © 2024-2025 Eduard Ruzga and Desktop Commander Contributors.
// See docs/evidence/rel016/LICENSE.

import (
	"regexp"
	"strings"
	"unicode"
)

var (
	replToken  = regexp.MustCompile("(?:>>> |\\.\\.\\. |>> |> |\\| |\\+ )")
	replRun    = regexp.MustCompile("^(?:>>> |\\.\\.\\. |>> |> |\\| |\\+ )+")
	replAlone  = regexp.MustCompile("^(?:>>> |\\.\\.\\. |>> |> |\\| |\\+ )+$")
	shellStart = regexp.MustCompile("^PS [^<>|\\n]*[\\\\/:][^<>|\\n]*>>? |^[A-Za-z]:\\\\[^<>|\"*?\\n]*>")
)

func trimJS(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
}

func trimRightJS(s string) string {
	return strings.TrimRightFunc(s, func(r rune) bool { return unicode.IsSpace(r) || r == '\ufeff' })
}

func inputLines(input string) []string {
	return strings.Split(strings.TrimSuffix(input, "\n"), "\n")
}

func promptsAtStart(line string) int {
	if run := replRun.FindString(line); run != "" {
		return len(replToken.FindAllString(run, -1))
	}
	if shellStart.MatchString(line) {
		return 1
	}
	return 0
}

func echoLine(lines []string, index int, echo string, alone bool) bool {
	if index >= len(lines)-1 {
		return false
	}
	line := trimRightJS(lines[index])
	if !strings.HasSuffix(line, echo) {
		return false
	}
	before := trimRightJS(strings.TrimSuffix(line, echo))
	if alone {
		return before == ""
	}
	return before != "" && (findPrompt(before) != "" || findPrompt(before+" ") != "")
}

func removeEcho(output, input string) (string, int) {
	if input == "" {
		return output, 0
	}
	lines := strings.Split(output, "\n")
	echoes := make(map[int]bool)
	next := 0
	for i, sent := range inputLines(input) {
		echo := trimJS(sent)
		if echo == "" {
			continue
		}
		at := -1
		if i == 0 {
			if echoLine(lines, 0, echo, true) {
				at = 0
			}
		} else {
			for j := next; j < len(lines); j++ {
				if echoLine(lines, j, echo, false) {
					at = j
					break
				}
			}
		}
		if at < 0 {
			read := 0
			for _, line := range lines {
				read += promptsAtStart(line)
			}
			if read > i {
				return output, 0
			}
			break
		}
		echoes[at] = true
		next = at + 1
	}
	kept := make([]string, 0, len(lines))
	count := 0
	for i, line := range lines {
		if echoes[i] {
			count += promptsAtStart(line)
		} else {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n"), count
}

func continuation(output string) bool {
	line := output[strings.LastIndexByte(output, '\n')+1:]
	if !replAlone.MatchString(line) {
		return false
	}
	tokens := replToken.FindAllString(line, -1)
	switch tokens[len(tokens)-1] {
	case "... ", "| ", ">> ", "+ ":
		return true
	}
	return false
}

func removePrompts(output string, printed int) string {
	lines := strings.Split(output, "\n")
	last := len(lines) - 1
	left := printed
	if findPrompt(lines[last]) != "" {
		left -= max(1, promptsAtStart(lines[last]))
		if replAlone.MatchString(lines[last]) {
			lines[last] = ""
		}
	}
	runs := make([]string, last)
	found := 0
	for i := range runs {
		runs[i] = replRun.FindString(lines[i])
		found += len(replToken.FindAllString(runs[i], -1))
	}
	if found <= left {
		for i, run := range runs {
			lines[i] = strings.TrimPrefix(lines[i], run)
		}
	}
	return trimJS(strings.Join(lines, "\n"))
}

// CleanProcessOutput removes only the echoes and prompts associated with
// the sent input. The raw output record remains unchanged.
func CleanProcessOutput(output, input string, readAtPrompt bool) string {
	printed := 0
	if readAtPrompt {
		printed = len(inputLines(input))
	}
	without, count := removeEcho(output, input)
	cleaned := removePrompts(without, printed-count)
	if cleaned == "" && without != output && !continuation(output) {
		return removePrompts(output, printed)
	}
	return cleaned
}
