package main

import (
	"fmt"
	"strings"
	"unicode"
)

const largePasteSize = 1000

type draftLine struct {
	start, end int
	text       string
}

func (s *screen) draftCell(r rune, limit int) string {
	if text, ok := s.pastes[r]; ok {
		return clip(fmt.Sprintf("[Pasted text · %d chars]", len(text)), limit)
	}
	if r == '\t' {
		return "    "
	}
	return string(r)
}

// Wrap at spaces when possible. Long words and paths can continue on the
// next row. Positions use offsets in the editable draft, including paste tokens.
func (s *screen) draftLines(limit int) []draftLine {
	var lines []draftLine
	var text strings.Builder
	start, lastSpace, afterSpace, used := 0, -1, 0, 0
	for i := 0; i < len(s.draft); {
		r := s.draft[i]
		if r == '\n' {
			lines = append(lines, draftLine{start, i, text.String()})
			i++
			start, lastSpace, used = i, -1, 0
			text.Reset()
			continue
		}
		cell := s.draftCell(r, limit)
		n := width(cell)
		if used+n > limit && i > start {
			end, show := i, text.String()
			if lastSpace > start {
				end, show = lastSpace, show[:afterSpace]
			}
			lines = append(lines, draftLine{start, end, show})
			i, start, lastSpace, used = end, end, -1, 0
			text.Reset()
			continue
		}
		text.WriteString(cell)
		used += n
		i++
		if unicode.IsSpace(r) {
			lastSpace, afterSpace = i, text.Len()
		}
	}
	return append(lines, draftLine{start, len(s.draft), text.String()})
}

func (s *screen) draftPosition(lines []draftLine, limit int) (int, int) {
	i := len(lines) - 1
	for i > 0 && lines[i].start > s.cursor {
		i--
	}
	col := 0
	for _, r := range s.draft[lines[i].start:min(s.cursor, lines[i].end)] {
		col += width(s.draftCell(r, limit))
	}
	return i, col
}

func (s *screen) moveDraft(direction int) int {
	limit := s.draftWidth()
	lines := s.draftLines(limit)
	line, col := s.draftPosition(lines, limit)
	index := line + direction
	if index < 0 || index >= len(lines) {
		return s.cursor
	}
	to := lines[index]
	caret, cells := to.start, 0
	for caret < to.end {
		n := width(s.draftCell(s.draft[caret], limit))
		if cells+n > col {
			break
		}
		cells += n
		caret++
	}
	if index+1 < len(lines) && caret == lines[index+1].start {
		// At a soft wrap, the shared boundary belongs to the next row.
		caret--
	}
	return caret
}

func (s *screen) draftWidth() int {
	margin := 2
	if s.width < 50 {
		margin = 1
	}
	return max(1, s.width-2*margin-3)
}

func (s *screen) expandDraft(value []rune) string {
	var out strings.Builder
	for _, r := range value {
		if paste, ok := s.pastes[r]; ok {
			out.WriteString(string(paste))
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
