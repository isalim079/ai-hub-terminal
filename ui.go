package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"unicode"
)

type ui struct {
	in          *bufio.Reader
	out         io.Writer
	interactive bool
	done        bool
}

func terminal() *ui {
	tty := func(f *os.File) bool { st, err := f.Stat(); return err == nil && st.Mode()&os.ModeCharDevice != 0 }
	return &ui{bufio.NewReader(os.Stdin), os.Stdout, tty(os.Stdin) && tty(os.Stdout) && os.Getenv("TERM") != "dumb", false}
}
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}
func short(s string, limit int) string {
	s = strings.Join(strings.Fields(clean(s)), " ")
	if r := []rune(s); len(r) > limit {
		return string(r[:limit-1]) + "…"
	}
	return s
}
func (u *ui) print(s string, args ...any) { fmt.Fprintf(u.out, s, args...) }
func (u *ui) ask(s string) string {
	if u.done {
		return ""
	}
	u.print("%s", s)
	text, err := u.in.ReadString('\n')
	if err != nil {
		u.done = true
	}
	return strings.TrimSpace(text)
}
func (u *ui) confirm(prompt string) bool {
	s := strings.ToLower(u.ask(prompt + " [y/N] "))
	return s == "y" || s == "yes"
}
func (u *ui) pick(title string, rows []string) int {
	if len(rows) == 0 || u.done {
		return -1
	}
	if u.interactive {
		if restore := beginMenu(); restore != nil {
			defer restore()
			return u.arrows(title, rows)
		}
	}
	u.print("\n%s\n", title)
	for i, row := range rows {
		u.print("  %d  %s\n", i+1, clean(row))
	}
	for !u.done {
		s := u.ask("Choose a number or name · Enter to go back > ")
		if s == "" {
			break
		}
		if n, err := strconv.Atoi(s); err == nil && n > 0 && n <= len(rows) {
			return n - 1
		}
		for i, row := range rows {
			if strings.EqualFold(row, s) {
				return i
			}
		}
		u.print("Choose a number from 1 to %d.\n", len(rows))
	}
	return -1
}

func (u *ui) arrows(title string, rows []string) int {
	query := []rune{}
	pos, lines := 0, 0
	clear := func() {
		if lines > 0 {
			u.print("\r\x1b[%dA\x1b[J", lines)
		}
	}
	defer clear()
	for {
		clear()
		var matched []int
		needle := strings.ToLower(string(query))
		for i, row := range rows {
			if strings.Contains(strings.ToLower(row), needle) {
				matched = append(matched, i)
			}
		}
		if pos < 0 {
			pos = len(matched) - 1
		}
		if pos >= len(matched) || pos < 0 {
			pos = 0
		}
		u.print("\x1b[1m%s\x1b[0m  %s\n", short(title, 45), short(string(query), 20))
		lines = 1
		start := max(0, pos-7)
		for i := start; i < min(len(matched), start+8); i++ {
			label := short(rows[matched[i]], 66)
			if i == pos {
				u.print("\x1b[1;36m  › %s\x1b[0m\n", label)
			} else {
				u.print("    %s\n", label)
			}
			lines++
		}
		if len(matched) == 0 {
			u.print("    No matches\n")
			lines++
		}
		u.print("↑ ↓  Move   Type to filter   Enter  Choose   Esc  Back   %d/%d\n", min(pos+1, len(matched)), len(matched))
		lines++
		r, _, err := u.in.ReadRune()
		if err != nil {
			u.done = true
			return -1
		}
		switch r {
		case 3, 4:
			return -1
		case 27:
			if u.in.Buffered() < 2 {
				return -1
			}
			prefix, _ := u.in.ReadByte()
			key, _ := u.in.ReadByte()
			if prefix != '[' && prefix != 'O' {
				return -1
			}
			switch key {
			case 'A':
				pos--
			case 'B':
				pos++
			case 'D':
				return -1
			}
		case '\r', '\n':
			if len(matched) > 0 {
				return matched[pos]
			}
		case 8, 127:
			if len(query) > 0 {
				query = query[:len(query)-1]
				pos = 0
			}
		default:
			if unicode.IsPrint(r) {
				query = append(query, r)
				pos = 0
			}
		}
	}
}
