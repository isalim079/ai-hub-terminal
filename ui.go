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
	screen      *screen
}

func terminal() *ui {
	tty := func(f *os.File) bool { st, err := f.Stat(); return err == nil && st.Mode()&os.ModeCharDevice != 0 }
	return &ui{bufio.NewReader(os.Stdin), os.Stdout, tty(os.Stdin) && tty(os.Stdout) && os.Getenv("TERM") != "dumb", false, nil}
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
func (u *ui) print(s string, args ...any) {
	if u.screen != nil {
		u.screen.append(clean(fmt.Sprintf(s, args...)))
		return
	}
	fmt.Fprintf(u.out, s, args...)
}
func (u *ui) ask(s string) string {
	if u.done {
		return ""
	}
	if u.screen != nil {
		return u.screen.edit(s, false)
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
	if u.screen != nil {
		return u.screen.selectRow(title, rows)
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
