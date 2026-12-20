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
		unsafe := r < 0x20 || r >= 0x7f && r <= 0x9f || r == utf8.RuneError && size == 1 && data[i] >= 0x80 && data[i] <= 0x9f
		if unsafe {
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

// expandTabs replaces tabs, carriage returns, and form feeds with spaces.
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

	for _, b := range data {
		switch b {

		case '\r', '\f':
			out = append(out, ' ')

		case '\t':
			spaces := TABWIDTH - (len(out) % TABWIDTH)
			out = append(out, tabSpaces[:spaces]...)

		default:
			out = append(out, b)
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
		fmt.Println(err)
		ttyRestore()
		br.mutex.Lock()
		for name := range br.browseTemps {
			os.Remove(name)
		}
		os.Exit(1)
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
	if utf8.RuneCountInString(dispName) <= availableWidth {
		return dispName
	}

	// Get parent directory and base name
	parentDir := filepath.Dir(dispName)
	baseName := filepath.Base(dispName)

	// Create abbreviated name with parent directory
	abbrevName := "..." + "/" + filepath.Base(parentDir) + "/" + baseName

	// If still too long, just use parent/base format without ellipsis
	if utf8.RuneCountInString(abbrevName) > availableWidth {
		abbrevName = filepath.Base(parentDir) + "/" + baseName
	}

	// still too long: keep the tail, which holds the file name
	if r := []rune(abbrevName); availableWidth > 1 && len(r) > availableWidth {
		abbrevName = "…" + string(r[len(r)-availableWidth+1:])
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
