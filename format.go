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
	"strconv"
	"strings"
	"time"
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

// lineWrapper writes lines with long lines split at whitespace to fit width,
// as fmt -s does. Continuation lines keep the line's own indentation. With
// numbers, lines are numbered like cat -n and continuation lines are left
// unnumbered, aligned under the text.
type lineWrapper struct {
	out       *bufio.Writer
	textWidth int
	numbers   bool
	lineNo    int
	numBuf    []byte
	emit      func(cont bool, indent, text []byte)

	// notify, if set, is signalled (without blocking) after each flush
	notify chan<- struct{}
}

func newLineWrapper(dst io.Writer, width int, numbers bool) *lineWrapper {
	textWidth := width
	if numbers {
		textWidth = max(10, width-NUMCOLWIDTH)
	}
	w := &lineWrapper{
		out:       bufio.NewWriterSize(dst, 64*1024),
		textWidth: textWidth,
		numbers:   numbers,
	}
	w.emit = w.writePiece
	return w
}

// writeLine wraps and numbers one line; its line ending is dropped.
func (w *lineWrapper) writeLine(line []byte) {
	w.lineNo++
	wrapPieces(bytes.TrimRight(line, "\r\n"), w.textWidth, w.emit)
}

// writePiece writes one piece of a wrapped line. Number columns are spaces,
// not a tab, so continuation lines line up under the text whatever the tab
// width.
func (w *lineWrapper) writePiece(cont bool, indent, text []byte) {
	if w.numbers {
		if cont {
			w.out.WriteString(numColBlank)
		} else {
			w.numBuf = strconv.AppendInt(w.numBuf[:0], int64(w.lineNo), 10)
			for pad := NUMCOLWIDTH - 2 - len(w.numBuf); pad > 0; pad-- {
				w.out.WriteByte(' ')
			}
			w.out.Write(w.numBuf)
			w.out.WriteString("  ")
		}
	}
	if cont {
		w.out.Write(indent)
	}
	w.out.Write(text)
	w.out.WriteByte('\n')
}

// flush writes out buffered output and signals notify.
func (w *lineWrapper) flush() error {
	err := w.out.Flush()
	if w.notify != nil {
		select {
		case w.notify <- struct{}{}:
		default:
		}
	}
	return err
}

// copyLines wraps each complete line read from r until r has no more input.
// partial is the start of a line held from an earlier call; the unterminated
// end of the input is returned the same way, as more of it may still arrive.
// n counts the bytes read. Output is flushed whenever r's buffer runs dry,
// so lines from a slow producer show as they arrive.
func (w *lineWrapper) copyLines(r *bufio.Reader, partial []byte) (rest []byte, n int64, err error) {
	for {
		// ReadSlice avoids a copy per line; its result is only valid
		// until the next read, so it is written out (or saved) at once
		frag, err := r.ReadSlice('\n')
		n += int64(len(frag))
		if err == bufio.ErrBufferFull {
			partial = append(partial, frag...)
			continue
		}
		if err != nil {
			partial = append(partial, frag...)
			if err == io.EOF {
				err = nil
			}
			if ferr := w.flush(); err == nil {
				err = ferr
			}
			return partial, n, err
		}
		if len(partial) > 0 {
			partial = append(partial, frag...)
			w.writeLine(partial)
			partial = partial[:0]
		} else {
			w.writeLine(frag)
		}
		if r.Buffered() == 0 {
			if err := w.flush(); err != nil {
				return nil, n, err
			}
		}
	}
}

// fmtStream wraps all of in to dst, including an unterminated last line.
func fmtStream(in io.Reader, dst io.Writer, width int, numbers bool) error {
	return newLineWrapper(dst, width, numbers).wrapAll(in)
}

// wrapAll wraps all of in, including an unterminated last line.
func (w *lineWrapper) wrapAll(in io.Reader) error {
	rest, _, err := w.copyLines(bufio.NewReaderSize(in, 64*1024), nil)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		w.writeLine(rest)
	}
	return w.flush()
}

// wrapWidth is the width -w wraps to: the screen, less one column.
func (br *browseObj) wrapWidth() int {
	return max(10, br.dispWidth-1)
}

// wrapInto wraps src into dst for -w, reporting any failure on screen.
// notify, if not nil, is signalled whenever wrapped output is written.
func (br *browseObj) wrapInto(src io.Reader, dst io.Writer, dispName string, notify chan<- struct{}) {
	w := newLineWrapper(dst, br.wrapWidth(), br.wrapNumbers)
	w.notify = notify
	if err := w.wrapAll(src); err != nil {
		br.postMessage(fmt.Sprintf("%s: wrap failed: %v", dispName, err), MSG_ORANGE)
	}
}

// wrapFollowInterval is how often wrapFile checks a file for new lines.
const wrapFollowInterval = 500 * time.Millisecond

// wrapFile wraps fp into dst for -w and closes done once the file's current
// contents are written; notify is signalled whenever output is written. It then follows the file, as browse does for an
// unwrapped file: complete lines added later are wrapped onto dst, and a
// file that is truncated or replaced (log rotation) is followed from its
// start, numbered from 1. It returns when stop is closed. It takes ownership
// of fp.
func (br *browseObj) wrapFile(fp *os.File, path string, dst io.Writer,
	done chan<- struct{}, notify chan<- struct{}, stop <-chan struct{}, dispName string) {
	defer func() { fp.Close() }()

	w := newLineWrapper(dst, br.wrapWidth(), br.wrapNumbers)
	w.notify = notify
	r := bufio.NewReaderSize(fp, 64*1024)
	fail := func(err error) {
		br.postMessage(fmt.Sprintf("%s: wrap failed: %v", dispName, err), MSG_ORANGE)
	}

	partial, offset, err := w.copyLines(r, nil)
	if err == nil && len(partial) > 0 {
		// show an unterminated last line now; text added to it later
		// appears as a line of its own
		w.writeLine(partial)
		err = w.flush()
		partial = nil
	}
	close(done)
	if err != nil {
		fail(err)
		return
	}

	ticker := time.NewTicker(wrapFollowInterval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
		}

		fpInfo, err := fp.Stat()
		if err != nil {
			fail(err)
			return
		}

		restart := ""
		if pathInfo, err := os.Stat(path); err == nil && !os.SameFile(pathInfo, fpInfo) {
			// finish the old file, then follow its replacement
			if _, _, err := w.copyLines(r, partial); err != nil {
				fail(err)
				return
			}
			newFp, err := os.Open(path)
			if err != nil {
				continue
			}
			fp.Close()
			fp = newFp
			restart = "file replaced"
		} else if fpInfo.Size() < offset {
			if _, err := fp.Seek(0, io.SeekStart); err != nil {
				fail(err)
				return
			}
			restart = "file truncated"
		}
		if restart != "" {
			r.Reset(fp)
			offset = 0
			partial = nil
			w.lineNo = 0
			br.postMessage(fmt.Sprintf("%s: %s", dispName, restart), MSG_ORANGE)
		}

		var n int64
		partial, n, err = w.copyLines(r, partial)
		offset += n
		if err != nil {
			fail(err)
			return
		}
	}
}

// wrapPieces splits line at whitespace into pieces no wider than width
// columns, as fmt -s does, and passes each to emit without copying. A word
// wider than width is left whole. Trailing whitespace is dropped. The first
// piece's text includes the line's indentation; for continuation pieces
// (cont) that indentation is passed separately, to be written before the
// text. Tabs expand to TABWIDTH-column stops, as browse displays them.
func wrapPieces(line []byte, width int, emit func(cont bool, indent, text []byte)) {
	line = bytes.TrimRight(line, " \t")
	pos := 0
	for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
		pos++
	}
	indent := line[:pos]
	indentCols := advanceCols(0, indent)

	start := 0 // start of the current piece's text
	col := indentCols
	cont := false
	hasWord := false

	for pos < len(line) {
		// a whitespace gap, then a word
		gapStart := pos
		for pos < len(line) && (line[pos] == ' ' || line[pos] == '\t') {
			pos++
		}
		wordStart := pos
		for pos < len(line) && line[pos] != ' ' && line[pos] != '\t' {
			pos++
		}
		word := line[wordStart:pos]

		end := advanceCols(advanceCols(col, line[gapStart:wordStart]), word)
		if hasWord && end > width {
			emit(cont, indent, line[start:gapStart])
			cont = true
			start = wordStart
			col = advanceCols(indentCols, word)
		} else {
			col = end
		}
		hasWord = true
	}
	emit(cont, indent, line[start:])
}

// advanceCols returns the display column reached after writing b starting at
// column col, with tabs expanding to the next multiple of TABWIDTH.
func advanceCols(col int, b []byte) int {
	for len(b) > 0 {
		c := b[0]
		switch {
		case c == '\t':
			col += TABWIDTH - col%TABWIDTH
			b = b[1:]
		case c < utf8.RuneSelf:
			col++
			b = b[1:]
		default:
			_, size := utf8.DecodeRune(b)
			col++
			b = b[size:]
		}
	}
	return col
}

// vim: set ts=4 sw=4 noet:
