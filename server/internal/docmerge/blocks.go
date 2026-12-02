package docmerge

import "strings"

// Blocks partitions the original bytes, including all line separators.
func Blocks(source string) []string {
	var chunks []string
	start, seen, gap := 0, false, false
	var marker byte
	width := 0
	for offset := 0; offset < len(source); {
		line, _, terminated := strings.Cut(source[offset:], "\n")
		next := offset + len(line)
		if terminated {
			next++
		}
		line = strings.TrimSuffix(line, "\r")
		blank := strings.Trim(line, " \t") == ""
		if width == 0 && blank {
			gap = seen
		} else {
			if gap {
				chunks = append(chunks, source[start:offset])
				start = offset
			}
			seen, gap = true, false
			tail := strings.TrimLeft(line, " ")
			if len(line)-len(tail) <= 3 && len(tail) > 0 && (tail[0] == '~' || tail[0] == 0x60) {
				run := 1
				for run < len(tail) && tail[run] == tail[0] {
					run++
				}
				if width == 0 && run >= 3 {
					marker, width = tail[0], run
				} else if width > 0 && marker == tail[0] && run >= width && strings.Trim(tail[run:], " \t") == "" {
					width = 0
				}
			}
		}
		offset = next
	}
	if start < len(source) {
		chunks = append(chunks, source[start:])
	}
	return chunks
}
