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

// formatCommand builds the shell pipeline that formats fileName and browses
// the results. browse does the wrapping itself (--fmt), numbering the lines
// when line numbers are on.
func (br *browseObj) formatCommand(brPath, fileName string) string {
	title := "format"
	fmtOpts := fmt.Sprintf("--fmt=%d", max(10, br.dispWidth-1))
	if br.modeNumbers {
		title += " -n"
		fmtOpts += " -n"
	}
	if !br.fromStdin {
		// aesthetical
		if br.title == filepath.Base(fileName) {
			title += " " + filepath.Base(fileName)
		} else {
			title += " " + abbreviateFileName(fileName, br.dispWidth*3/4)
		}
	}
	titleArg := shellEscapeSingle(title)
	fileNameArg := shellEscapeSingle(fileName)
	brPathArg := shellEscapeSingle(brPath)

	// the formatted output is piped to browse for display
	cmd := fmt.Sprintf("%s %s %s | %s -t %s",
		brPathArg, fmtOpts, fileNameArg, brPathArg, titleArg)

	if br.pattern != "" {
		cmd += " -p " + shellEscapeSingle(br.pattern)
	}
	return cmd
}

// numColBlank fills the number column on continuation lines.
var numColBlank = strings.Repeat(" ", NUMCOLWIDTH)

// fmtFile writes the named file (or stdin) to stdout with long lines split
// at whitespace to fit width, as fmt -s does. Continuation lines keep the
// line's own indentation. With numbers, lines are numbered like cat -n and
// continuation lines are left unnumbered, aligned under the text.
// It returns the process exit status.
func fmtFile(args []string, width int, numbers bool) int {
	in := os.Stdin
	if len(args) > 0 {
		f, err := os.Open(args[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "browse: %v\n", err)
			return 1
		}
		defer f.Close()
		in = f
	}

	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()

	r := bufio.NewReader(in)
	textWidth := width
	if numbers {
		textWidth = max(10, width-NUMCOLWIDTH)
	}
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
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
	return 0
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
