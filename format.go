// format.go
// wrap the current file to the screen width
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// runFormat wraps the current file to the screen width and opens the
// results in a new browse session.
func (br *browseObj) runFormat() {
	// Snapshot fileName under the lock; the reader goroutine may rotate it.
	fileName := br.currentFileName()

	// Check if file exists before attempting to format
	_, err := os.Stat(fileName)
	if err != nil {
		br.printMessage("File does not exist", MSG_ORANGE)
		return
	}

	brPath, err := os.Executable()
	if err != nil {
		br.printMessage("Cannot find 'browse' executable", MSG_ORANGE)
		return
	}

	cmd := br.formatCommand(brPath, fileName)

	// Display command preview
	moveCursor(br.dispHeight, 1, true)
	fmt.Printf("---\n%s%s%s\n", LINEWRAPON, shellPrompt(), cmd)

	// Run command in a PTY
	resetScrRegion()
	br.runInPty(cmd)
	br.resizeWindow()
}

// formatCommand builds the command that browses fileName with long lines
// wrapped (-w), numbered when line numbers are on. The file is read on stdin
// so the nested session, like any piped one, saves no session or history.
func (br *browseObj) formatCommand(brPath, fileName string) string {
	title := "format"
	brOpts := "-w"
	if br.modeNumbers {
		brOpts += " -n"
	}
	if !br.fromStdin {
		// aesthetical
		if br.title == filepath.Base(fileName) {
			title += " " + filepath.Base(fileName)
		} else {
			title += " " + abbreviateFileName(fileName, br.dispWidth*3/4)
		}
	}

	cmd := fmt.Sprintf("%s %s -t %s",
		shellEscapeSingle(brPath), brOpts, shellEscapeSingle(title))

	if br.pattern != "" {
		cmd += " -p " + shellEscapeSingle(br.pattern)
	}
	return cmd + " < " + shellEscapeSingle(fileName)
}

// numColBlank fills the number column on continuation lines.
var numColBlank = strings.Repeat(" ", NUMCOLWIDTH)

// fmtStream copies in to dst with long lines split at whitespace to fit
// width, as fmt -s does. Continuation lines keep the line's own indentation.
// With numbers, lines are numbered like cat -n and continuation lines are
// left unnumbered, aligned under the text.
func fmtStream(in io.Reader, dst io.Writer, width int, numbers bool) error {
	out := bufio.NewWriter(dst)
	r := bufio.NewReader(in)
	textWidth := width
	if numbers {
		textWidth = max(10, width-NUMCOLWIDTH)
	}
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if err != nil && err != io.EOF {
			out.Flush()
			return err
		}
		if len(line) == 0 {
			break
		}
		line = bytes.TrimRight(line, "\r\n")
		for i, seg := range wrapLine(line, textWidth) {
			// spaces, not a tab, so continuation lines line up under
			// the text whatever the tab width
			switch {
			case !numbers:
			case i == 0:
				fmt.Fprintf(out, "%*d  ", NUMCOLWIDTH-2, n)
			default:
				out.WriteString(numColBlank)
			}
			out.Write(seg)
			out.WriteByte('\n')
		}
		if err != nil {
			break
		}
	}
	return out.Flush()
}

// wrapWidth is the width -w wraps to: the screen, less one column.
func (br *browseObj) wrapWidth() int {
	return max(10, br.dispWidth-1)
}

// wrapInto wraps src into dst for -w, reporting any failure on screen.
func (br *browseObj) wrapInto(src io.Reader, dst io.Writer, dispName string) {
	if err := fmtStream(src, dst, br.wrapWidth(), br.wrapNumbers); err != nil {
		br.postMessage(fmt.Sprintf("%s: wrap failed: %v", dispName, err), MSG_ORANGE)
	}
}

// wrapLine splits line at whitespace into pieces no wider than width
// columns, as fmt -s does. A word wider than width is left whole. Trailing
// whitespace is dropped, and continuation pieces carry the line's leading
// indentation. Tabs expand to TABWIDTH-column stops, as browse displays them.
func wrapLine(line []byte, width int) [][]byte {
	line = bytes.TrimRight(line, " \t")
	indentLen := len(line) - len(bytes.TrimLeft(line, " \t"))
	indent := line[:indentLen]
	indentCols := advanceCols(0, indent)

	var pieces [][]byte
	cur := append([]byte(nil), indent...)
	col := indentCols
	hasWord := false

	rest := line[indentLen:]
	for len(rest) > 0 {
		// split off the whitespace gap and the following word
		gapLen := len(rest) - len(bytes.TrimLeft(rest, " \t"))
		gap := rest[:gapLen]
		rest = rest[gapLen:]
		wordLen := bytes.IndexAny(rest, " \t")
		if wordLen < 0 {
			wordLen = len(rest)
		}
		word := rest[:wordLen]
		rest = rest[wordLen:]

		end := advanceCols(advanceCols(col, gap), word)
		if hasWord && end > width {
			pieces = append(pieces, cur)
			cur = append(append([]byte(nil), indent...), word...)
			col = advanceCols(indentCols, word)
		} else {
			cur = append(append(cur, gap...), word...)
			col = end
		}
		hasWord = true
	}
	return append(pieces, cur)
}

// advanceCols returns the display column reached after writing b starting at
// column col, with tabs expanding to the next multiple of TABWIDTH.
func advanceCols(col int, b []byte) int {
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		if r == '\t' {
			col += TABWIDTH - col%TABWIDTH
		} else {
			col++
		}
	}
	return col
}

// vim: set ts=4 sw=4 noet:
