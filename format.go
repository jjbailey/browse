// format.go
// pipe the current file to fmt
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
	"os/exec"
	"path/filepath"
	"unicode/utf8"
)

// runFormat pipes the current file through fmt and opens the results.
func (br *browseObj) runFormat() {
	// Snapshot fileName under the lock; the reader goroutine may rotate it.
	fileName := br.currentFileName()

	// Check if file exists before attempting to format
	_, err := os.Stat(fileName)
	if err != nil {
		br.printMessage("File does not exist", MSG_ORANGE)
		return
	}

	// with line numbers on, browse does the formatting itself
	var formatPath string
	if !br.modeNumbers {
		formatPath, err = exec.LookPath("fmt")
		if err != nil {
			br.printMessage("Cannot find 'fmt' in $PATH", MSG_ORANGE)
			return
		}
	}

	brPath, err := os.Executable()
	if err != nil {
		br.printMessage("Cannot find 'browse' executable", MSG_ORANGE)
		return
	}

	cmd := br.formatCommand(formatPath, brPath, fileName)

	// Display command preview
	moveCursor(br.dispHeight, 1, true)
	fmt.Printf("---\n%s%s%s\n", LINEWRAPON, shellPrompt(), cmd)

	// Run command in a PTY
	resetScrRegion()
	br.runInPty(cmd)
	br.resizeWindow()
}

// formatCommand builds the shell pipeline that formats fileName and browses
// the results. fmt has no option for line numbers, and fmt on cat -n output
// mistakes the number column for indentation, so with line numbers on browse
// numbers and wraps the file itself (--fmt-numbers).
func (br *browseObj) formatCommand(formatPath, brPath, fileName string) string {
	title := "fmt -s"
	if br.modeNumbers {
		title = "fmt -s -n"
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
	formatPathArg := shellEscapeSingle(formatPath)
	brPathArg := shellEscapeSingle(brPath)

	width := max(10, br.dispWidth-1)

	// the formatted output is piped to browse for display
	var cmd string
	if br.modeNumbers {
		cmd = fmt.Sprintf("%s --fmt-numbers=%d %s | %s -t %s",
			brPathArg, width, fileNameArg, brPathArg, titleArg)
	} else {
		formatOpts := fmt.Sprintf("-s -w %d", width)
		cmd = fmt.Sprintf("%s %s %s | %s -t %s",
			formatPathArg, formatOpts, fileNameArg, brPathArg, titleArg)
	}

	if br.pattern != "" {
		cmd += " -p " + shellEscapeSingle(br.pattern)
	}
	return cmd
}

// fmtNumbered writes the named file (or stdin) to stdout like cat -n | fmt -s
// would if fmt understood the number column: lines are numbered, long lines
// are split at whitespace to fit width, and continuation lines are left
// unnumbered, aligned under the text with the line's own indentation.
// It returns the process exit status.
func fmtNumbered(args []string, width int) int {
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
	textWidth := max(10, width-NUMCOLWIDTH)
	for n := 1; ; n++ {
		line, err := r.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			break
		}
		line = bytes.TrimRight(line, "\r\n")
		for i, seg := range wrapLine(line, textWidth) {
			if i == 0 {
				fmt.Fprintf(out, "%6d\t", n)
			} else {
				out.WriteByte('\t')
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
// indentation. Tabs expand to 8-column stops.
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
// column col, with tabs expanding to the next multiple of 8.
func advanceCols(col int, b []byte) int {
	for len(b) > 0 {
		r, size := utf8.DecodeRune(b)
		b = b[size:]
		if r == '\t' {
			col += 8 - col%8
		} else {
			col++
		}
	}
	return col
}

// vim: set ts=4 sw=4 noet:
