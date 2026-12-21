// util.go
// various uncategorized functions
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

var tabSpaces = [TABWIDTH]byte{' ', ' ', ' ', ' '}

var urlRe = regexp.MustCompile(`https?://[^\s\x1b<>"` + "`" + `()\[\]{}]+`)

// oscClose ends an OSC 8 terminal hyperlink.
const oscClose = "\033]8;;\033\\"

// oscOpen starts an OSC 8 terminal hyperlink to url.
func oscOpen(url string) string {
	return "\033]8;;" + url + "\033\\"
}

// safeTerminalText replaces terminal control characters without changing byte
// offsets, which keeps search highlights aligned with the original text.
func safeTerminalText(data []byte) []byte {
	return sanitizeTerminalText(data, false)
}

// sgrEnd returns the end of an ANSI SGR sequence starting at i, or i if
// there is no complete sequence. SGR changes display attributes only.
func sgrEnd(data []byte, i int) int {
	if i+1 >= len(data) || data[i] != '\033' || data[i+1] != '[' {
		return i
	}
	for j := i + 2; j < len(data); j++ {
		switch c := data[j]; {
		case c == 'm':
			return j + 1
		case c >= '0' && c <= '9' || c == ';' || c == ':':
		default:
			return i
		}
	}
	return i
}

// sanitizeTerminalText preserves SGR sequences in file content when requested,
// while replacing other controls without changing search match offsets.
func sanitizeTerminalText(data []byte, allowSGR bool) []byte {
	var out []byte
	for i := 0; i < len(data); {
		if allowSGR && data[i] == '\033' {
			if end := sgrEnd(data, i); end != i {
				i = end
				continue
			}
		}
		r, size := utf8.DecodeRune(data[i:])
		if unsafeRune(r, size, data[i]) {
			if out == nil {
				out = bytes.Clone(data)
			}
			for j := i; j < i+size; j++ {
				out[j] = '?'
			}
		}
		i += size
	}
	if out != nil {
		return out
	}
	return data
}

// unsafeRune reports whether sanitizeTerminalText replaces the rune r, of
// size bytes starting with byte b, with one '?' per byte.
func unsafeRune(r rune, size int, b byte) bool {
	return r < 0x20 || r >= 0x7f && r <= 0x9f ||
		r == utf8.RuneError && size == 1 && b >= 0x80 && b <= 0x9f
}

// nextCell returns the end of the display cell starting at data[i] and the
// terminal columns it occupies once drawn: an SGR sequence takes none, a
// wide rune two, a combining mark none, and a control character or invalid
// byte one per byte, as sanitizeTerminalText draws it. Tabs are not
// special here; callers that see unexpanded tabs handle them first.
func nextCell(data []byte, i int) (int, int) {
	b := data[i]
	if b < utf8.RuneSelf {
		if b == '\033' {
			if end := sgrEnd(data, i); end != i {
				return end, 0
			}
		}
		return i + 1, 1
	}

	r, size := utf8.DecodeRune(data[i:])
	switch {
	case unsafeRune(r, size, b):
		return i + size, size
	case r == utf8.RuneError && size == 1:
		return i + 1, 1 // drawn as U+FFFD
	default:
		return i + size, runewidth.RuneWidth(r)
	}
}

// textCols returns the display columns s occupies, as nextCell measures
// them.
func textCols(s string) int {
	data := []byte(s)
	cols := 0
	for i := 0; i < len(data); {
		var w int
		i, w = nextCell(data, i)
		cols += w
	}
	return cols
}

// tailCols returns the longest tail of s that is at most cols columns wide.
// It never starts with a rune split from its character: a wide rune that
// would cross the limit, and any combining marks after the cut, are left out.
func tailCols(s string, cols int) string {
	total := textCols(s)
	if total <= cols {
		return s
	}
	data := []byte(s)
	i := colOffset(data, total-max(cols, 0))
	for i < len(data) {
		next, w := nextCell(data, i)
		if w != 0 {
			break
		}
		i = next
	}
	return s[i:]
}

// colOffset returns the byte offset in data of the first cell at or past
// display column col. A wide rune straddling col is skipped whole, so the
// result never splits a rune or an SGR sequence.
func colOffset(data []byte, col int) int {
	i, cols := 0, 0
	for i < len(data) && cols < col {
		var w int
		i, w = nextCell(data, i)
		cols += w
	}
	return i
}

// appendSGRState appends to buf the SGR sequences in data that still apply
// at its end: those after its last full reset. Drawing them before a line
// shifted past data keeps the colors the hidden part set.
func appendSGRState(buf *bytes.Buffer, data []byte) {
	if bytes.IndexByte(data, '\033') < 0 {
		return
	}

	start := 0
	for i := 0; i < len(data); i++ {
		if end := sgrEnd(data, i); end != i {
			if isSGRReset(data[i:end]) {
				start = end
			}
			i = end - 1
		}
	}

	for i := start; i < len(data); i++ {
		if end := sgrEnd(data, i); end != i {
			buf.Write(data[i:end])
			i = end - 1
		}
	}
}

// isSGRReset reports whether seq, an SGR sequence, resets all attributes.
func isSGRReset(seq []byte) bool {
	return string(seq) == "\033[m" || string(seq) == "\033[0m"
}

// sgrCarryMax bounds the SGR state carrySGR keeps, so a long line that
// never resets cannot make every continuation line restate a huge prefix.
const sgrCarryMax = 256

// carrySGR returns state, the SGR sequences in effect, updated by those in
// data: a full reset clears it, and any other sequence is appended. When the
// state outgrows sgrCarryMax its oldest sequences are dropped, since later
// ones usually override them.
func carrySGR(state, data []byte) []byte {
	if bytes.IndexByte(data, '\033') < 0 {
		return state
	}
	for i := 0; i < len(data); i++ {
		end := sgrEnd(data, i)
		if end == i {
			continue
		}
		seq := data[i:end]
		i = end - 1
		if isSGRReset(seq) {
			state = state[:0]
			continue
		}
		state = append(state, seq...)
		for len(state) > sgrCarryMax {
			// drop the oldest whole sequence
			next := sgrEnd(state, 0)
			if next == 0 {
				state = state[:0]
				break
			}
			state = state[:copy(state, state[next:])]
		}
	}
	return state
}

// expandTabs replaces tabs, carriage returns, and form feeds with spaces.
// Tab stops are display columns, as nextCell measures them, so text with SGR
// sequences or multibyte runes before a tab still aligns.
// dst is a caller-owned scratch slice that is grown and reused across calls;
// the returned slice aliases either data (no expansion needed) or dst, and is
// valid only until the caller's next expandTabs call with the same dst.
func expandTabs(data, dst []byte) ([]byte, []byte) {
	tabCount, other := 0, 0
	for _, b := range data {
		switch b {
		case '\t':
			tabCount++
		case '\r', '\f':
			other++
		}
	}
	if tabCount+other == 0 {
		return data, dst
	}

	need := len(data) + tabCount*(TABWIDTH-1)
	if cap(dst) < need {
		dst = make([]byte, 0, need)
	}
	out := dst[:0]
	col := 0

	for i := 0; i < len(data); {
		switch b := data[i]; b {

		case '\r', '\f':
			out = append(out, ' ')
			col++
			i++

		case '\t':
			spaces := TABWIDTH - col%TABWIDTH
			out = append(out, tabSpaces[:spaces]...)
			col += spaces
			i++

		default:
			next, w := nextCell(data, i)
			out = append(out, data[i:next]...)
			col += w
			i = next
		}
	}

	return out, out[:0]
}

// moveCursor positions the cursor and optionally clears the line. The escape
// is assembled in a stack buffer and emitted with a single write; this runs
// on nearly every command, so it avoids fmt's formatting and boxing.
func moveCursor(row, col int, clrflag bool) {
	buf := make([]byte, 0, 32)
	buf = append(buf, '\033', '[')
	buf = strconv.AppendInt(buf, int64(row), 10)
	buf = append(buf, ';')
	buf = strconv.AppendInt(buf, int64(col), 10)
	buf = append(buf, 'H')

	if clrflag {
		buf = append(buf, CLEARLINE...)
	}

	os.Stdout.Write(buf)
}

// appendSEOF appends SOF/EOF markers to the pending output buffer.
func appendSEOF(buf *bytes.Buffer, what string) {
	if what == "EOF" {
		// save for modeScroll
		buf.WriteString("\r" + CLEARSCREEN + CURSAVE + " " + VIDBLINK)
		buf.WriteString(what)
		buf.WriteString(VIDOFF + "\r")
		return
	}

	buf.WriteString("\r " + VIDBLINK)
	buf.WriteString(what)
	buf.WriteString(VIDOFF + "\r")
}

// windowAtEOF reports whether a line index is at EOF.
func windowAtEOF(lineno, mapsiz int) bool {
	return lineno == mapsiz
}

// resetScrRegion restores the terminal scroll region.
func resetScrRegion() {
	os.Stdout.WriteString(CURSAVE + RESETREGION + CURRESTORE)
}

// errorExit prints an error and exits after restoring the terminal and
// removing temp files, which deferred cleanup would miss on os.Exit.
func (br *browseObj) errorExit(err error) {
	if err != nil {
		br.exitOnce.Do(func() {
			fmt.Println(err)
			ttyRestore()
			br.removeTemps()
			os.Exit(1)
		})
	}
}

// isValidMark reports whether a rune is a valid mark digit.
func isValidMark(r rune) bool {
	return r >= '1' && r <= '9'
}

// getMark extracts a mark digit from a string.
func getMark(buf string) int {
	if len(buf) == 0 {
		return 0
	}

	idx := strings.IndexFunc(buf, isValidMark)

	if idx == -1 {
		return 0
	}

	return int(buf[idx] - '0')
}

// isBinaryFileFp reports whether an open file appears to be binary.
func isBinaryFileFp(file *os.File) bool {
	const sampleSize = 4 * 1024
	var buffer [sampleSize]byte

	bytesRead, err := file.ReadAt(buffer[:], 0)
	if err != nil && err != io.EOF {
		return false
	}

	return bytes.IndexByte(buffer[:bytesRead], 0) >= 0
}

// isBinaryFile reports whether a file appears to be binary.
func isBinaryFile(filename string) bool {
	file, err := openRegularFile(filename)
	if err != nil {
		return false
	}
	defer file.Close()

	return isBinaryFileFp(file)
}

// subCommandChars replaces unescaped occurrences of a character, honoring
// shell backslash-escaping rules: a run of N backslashes followed by the
// target character collapses to N/2 literal backslashes, and substitutes
// only if N is even (i.e. the character itself is unescaped).
func subCommandChars(input, char, repl string) string {
	target := rune(char[0])
	var sb strings.Builder
	slashRun := 0

	for _, r := range input {
		switch {

		case r == '\\':
			slashRun++

		case r == target && slashRun%2 == 0:
			sb.WriteString(strings.Repeat(`\`, slashRun/2))
			slashRun = 0
			sb.WriteString(repl)

		default:
			sb.WriteString(strings.Repeat(`\`, slashRun))
			slashRun = 0
			sb.WriteRune(r)
		}
	}

	sb.WriteString(strings.Repeat(`\`, slashRun))
	return sb.String()
}

// subPathChars is subCommandChars for file and directory names, which no
// shell will unescape: an escaped char (\%) becomes the literal char, and
// each \\ before the char becomes one backslash. Other backslashes are kept.
func subPathChars(input, char, repl string) string {
	target := rune(char[0])
	var sb strings.Builder
	slashRun := 0

	for _, r := range input {
		switch {

		case r == '\\':
			slashRun++

		case r == target:
			sb.WriteString(strings.Repeat(`\`, slashRun/2))
			if slashRun%2 == 0 {
				sb.WriteString(repl)
			} else {
				sb.WriteRune(r)
			}
			slashRun = 0

		default:
			sb.WriteString(strings.Repeat(`\`, slashRun))
			slashRun = 0
			sb.WriteRune(r)
		}
	}

	sb.WriteString(strings.Repeat(`\`, slashRun))
	return sb.String()
}

// resolveSymlink resolves symlinks and returns a clean path.
func resolveSymlink(path string) (string, error) {
	if path == "" {
		return "", nil
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return path, err
	}

	realPath, err := filepath.EvalSymlinks(absPath)
	if err != nil {
		return "broken symlink", err
	}

	return filepath.Clean(realPath), nil
}

// lastNChars returns the tail of a string limited by display width.
func lastNChars(s string, dispWidth int) string {
	const padding = 45

	usable := max(dispWidth-padding, dispWidth>>1, 0)

	// Walk back from the end; only the tail is needed.
	start := len(s)
	for n := 0; n < usable && start > 0; n++ {
		_, w := utf8.DecodeLastRuneInString(s[:start])
		start -= w
	}

	return s[start:]
}

// shellEscapeSingle safely single-quotes a string for the shell.
func shellEscapeSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

// prevDirectory returns the previous directory from history.
func prevDirectory() string {
	history := loadHistory(dirHistory)
	if len(history) < 2 {
		return ""
	}

	entry := history[len(history)-2]
	if fields := fieldsQuoted(entry); len(fields) == 1 {
		return fields[0]
	}
	return unQuote(entry)
}

// unQuote removes surrounding single quotes from a string.
func unQuote(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'") {
		s = s[1 : len(s)-1]
	}

	return s
}

// fdLinkPath returns the /proc/<pid>/fd/<fd> link path for a file descriptor.
func fdLinkPath(fd int) string {
	return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), fd)
}

// abbreviateFileName abbreviates the file name if it's too long for display.
func abbreviateFileName(dispName string, availableWidth int) string {
	if textCols(dispName) <= availableWidth {
		return dispName
	}

	// Get parent directory and base name
	parentDir := filepath.Dir(dispName)
	baseName := filepath.Base(dispName)

	// Create abbreviated name with parent directory
	abbrevName := "..." + "/" + filepath.Base(parentDir) + "/" + baseName

	// If still too long, just use parent/base format without ellipsis
	if textCols(abbrevName) > availableWidth {
		abbrevName = filepath.Base(parentDir) + "/" + baseName
	}

	// still too long: keep the tail, which holds the file name
	const ellipsis = "…"
	if room := availableWidth - textCols(ellipsis); room > 0 && textCols(abbrevName) > availableWidth {
		abbrevName = ellipsis + tailCols(abbrevName, room)
	}

	return abbrevName
}

// shellPrompt returns the conventional shell prompt for the current uid.
func shellPrompt() string {
	if os.Geteuid() == 0 {
		return "# "
	}

	return "$ "
}

// vim: set ts=4 sw=4 noet:
