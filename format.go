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
)

// runWrap wraps the current file to the screen width and opens the
// results in a new browse session.
func (br *browseObj) runWrap() {
	// Snapshot fileName under the lock; the reader goroutine may rotate it.
	fileName := br.currentFileName()

	// Check if file exists before attempting to wrap it.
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

	cmd := br.wrapCommand(brPath, fileName)

	br.previewAndRun(cmd)
}

// wrapCommand builds the command that browses fileName with long lines
// wrapped (-w), numbered when line numbers are on. The file is read on stdin
// so the nested session, like any piped one, saves no session or history.
func (br *browseObj) wrapCommand(brPath, fileName string) string {
	title := br.title
	brOpts := "-w"
	if br.modeNumbers {
		brOpts += " -n"
	}
	if br.ignoreCase {
		brOpts += " -i"
	}
	if br.searchFixed {
		brOpts += " -I"
	}
	if !br.fromStdin {
		// aesthetical
		if br.title == filepath.Base(fileName) {
			title = filepath.Base(fileName)
		} else {
			title = abbreviateFileName(fileName, br.dispWidth*3/4)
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

	// sgr holds the SGR sequences in effect at the current piece's start,
	// restated on each continuation line: browse resets attributes after
	// every row it draws, so a continuation would otherwise lose its color.
	sgr []byte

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
	w.sgr = w.sgr[:0]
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
			if len(w.numBuf) <= NUMCOLWIDTH-2 {
				w.out.WriteString("  ")
			} else {
				w.out.WriteByte(' ')
			}
		}
	}
	if cont {
		w.out.Write(indent)
		w.out.Write(w.sgr)
	}
	w.out.Write(text)
	w.out.WriteByte('\n')
	// The whitespace dropped between pieces holds no SGR sequences, so the
	// pieces' texts alone carry the line's color state.
	w.sgr = carrySGR(w.sgr, text)
}

// signal wakes the reader without blocking if a notify channel is set.
func (w *lineWrapper) signal() {
	if w.notify != nil {
		select {
		case w.notify <- struct{}{}:
		default:
		}
	}
}

// flush writes out buffered output and signals notify.
func (w *lineWrapper) flush() error {
	err := w.out.Flush()
	w.signal()
	return err
}

// wrapLineMax is the most of one line the wrapper keeps; the rest of a longer
// line is skipped, so a file with a huge line (say, minified JSON) cannot use
// unbounded memory. Unwrapped browsing shows only READBUFSIZ of a line.
const wrapLineMax = 1 << 20

// keepPart appends frag to partial, keeping at most wrapLineMax bytes.
func keepPart(partial, frag []byte) []byte {
	room := wrapLineMax - len(partial)
	return append(partial, frag[:max(0, min(len(frag), room))]...)
}

// copyLines wraps each complete line read from r until r has no more input.
// partial is the start of a line held from an earlier call; the unterminated
// end of the input is returned the same way, as more of it may still arrive.
// Lines are cut at wrapLineMax. n counts the bytes read. Output is flushed
// whenever r's buffer runs dry, so lines from a slow producer show as they
// arrive.
func (w *lineWrapper) copyLines(r *bufio.Reader, partial []byte) (rest []byte, n int64, err error) {
	for {
		// ReadSlice avoids a copy per line; its result is only valid
		// until the next read, so it is written out (or saved) at once
		frag, err := r.ReadSlice('\n')
		n += int64(len(frag))
		if err == bufio.ErrBufferFull {
			partial = keepPart(partial, frag)
			continue
		}
		if err != nil {
			partial = keepPart(partial, frag)
			if err == io.EOF {
				err = nil
			}
			if ferr := w.flush(); err == nil {
				err = ferr
			}
			return partial, n, err
		}
		if len(partial) > 0 {
			partial = keepPart(partial, frag)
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

// wrapInto wraps src into dst for -w at width, reporting any failure on
// screen. notify, if not nil, is signalled whenever wrapped output is written.
// It runs on a background goroutine, so the caller passes width (from
// wrapWidth) rather than this reading dispWidth, which a resize can change.
func (br *browseObj) wrapInto(src io.Reader, dst io.Writer, width int, dispName string, notify chan<- struct{}) {
	w := newLineWrapper(dst, width, br.wrapNumbers)
	w.notify = notify
	if err := w.wrapAll(src); err != nil {
		br.postMessage(fmt.Sprintf("%s: wrap failed: %v", dispName, err), MSG_ORANGE)
	}
}

// wrapFollowInterval is how often wrapFile checks a file for new lines.
const wrapFollowInterval = 500 * time.Millisecond

// wrapFile wraps fp into dst for -w and closes done once the file's current
// contents are written; notify is signalled whenever output is written. It
// then follows the file, as browse does for an unwrapped file: complete
// lines added later are wrapped onto dst. When the file is truncated or
// replaced (log rotation), the view starts over like an unwrapped one: the
// file is wrapped from its start into a new temp file renamed over dst, which
// the reader sees as a replaced file and re-reads. It returns when stop is
// closed. It takes ownership of fp and dst. Lines are wrapped at width, which
// the caller takes from wrapWidth before starting this goroutine.
func (br *browseObj) wrapFile(fp *os.File, path string, dst *os.File, width int,
	done chan<- struct{}, notify chan<- struct{}, stop <-chan struct{}, dispName string) {
	defer func() {
		fp.Close()
		dst.Close()
	}()

	dstName := dst.Name() // replacements are renamed to this name
	w := newLineWrapper(dst, width, br.wrapNumbers)
	w.notify = notify
	r := bufio.NewReaderSize(fp, 64*1024)
	fail := func(err error) {
		br.postMessage(fmt.Sprintf("%s: wrap failed: %v", dispName, err), MSG_ORANGE)
	}

	partial, offset, err := w.copyLines(r, nil)
	var provisional bool
	var provisionalStart int64
	if err == nil && len(partial) > 0 {
		// Show the initial partial line, retaining it so later bytes replace it.
		provisionalStart, err = dst.Seek(0, io.SeekCurrent)
		if err == nil {
			w.writeLine(partial)
			err = w.flush()
			provisional = true
		}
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

		restart := false
		if pathInfo, err := os.Stat(path); err == nil && !os.SameFile(pathInfo, fpInfo) {
			newFp, err := openRegularFile(path)
			if err != nil {
				continue
			}
			fp.Close()
			fp = newFp
			restart = true
		} else if fpInfo.Size() < offset {
			if _, err := fp.Seek(0, io.SeekStart); err != nil {
				fail(err)
				return
			}
			restart = true
		}
		if restart {
			newDst, err := br.replaceTemp(dstName)
			if err != nil {
				fail(err)
				return
			}
			dst.Close()
			dst = newDst
			w.out.Reset(dst)
			r.Reset(fp)
			offset = 0
			partial = nil
			provisional = false
			w.lineNo = 0
		}

		// Rebuild the provisional tail in a replacement file. Replacing the
		// inode makes the browsing reader invalidate its line map and cache.
		// Suppress wake notifications until the rename publishes the new file.
		var replacement *os.File
		savedNotify := w.notify
		if provisional && fpInfo.Size() > offset {
			replacement, err = os.CreateTemp(filepath.Dir(dstName), filepath.Base(dstName)+".*")
			if err == nil {
				br.trackBrowseTemp(replacement.Name())
				_, err = io.CopyN(replacement, io.NewSectionReader(dst, 0, provisionalStart), provisionalStart)
			}
			if err != nil {
				if replacement != nil {
					br.removeBrowseTemp(replacement.Name())
					replacement.Close()
				}
				fail(err)
				return
			}
			w.out.Reset(replacement)
			w.notify = nil
			w.lineNo--
		}

		before := w.lineNo
		var n int64
		partial, n, err = w.copyLines(r, partial)
		offset += n
		if restart && err == nil && len(partial) > 0 {
			// Treat a restarted file's partial tail like an initial one.
			provisionalStart, err = dst.Seek(0, io.SeekCurrent)
			if err == nil {
				w.writeLine(partial)
				err = w.flush()
				provisional = true
			}
		}
		if replacement != nil && err == nil {
			provisional = w.lineNo == before
			if provisional {
				w.writeLine(partial)
			}
			err = w.flush()
			if err == nil {
				// Signal the reader to reopen quietly without a "Re-reading file"
				// pause: the source file only grew its incomplete last line.
				br.mutex.Lock()
				br.silentReopen = true
				br.mutex.Unlock()
				err = os.Rename(replacement.Name(), dstName)
				if err != nil {
					br.mutex.Lock()
					br.silentReopen = false
					br.mutex.Unlock()
				}
			}
		}
		if replacement != nil {
			w.notify = savedNotify
			if err != nil {
				br.removeBrowseTemp(replacement.Name())
				replacement.Close()
			} else {
				br.untrackBrowseTemp(replacement.Name())
				dst.Close()
				dst = replacement
				w.signal()
			}
		}
		if err != nil {
			fail(err)
			return
		}
	}
}

// replaceTemp creates an empty temp file and renames it to name, so a reader
// of name sees a new file rather than the old file's contents changing.
func (br *browseObj) replaceTemp(name string) (*os.File, error) {
	f, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".*")
	if err != nil {
		return nil, err
	}
	br.trackBrowseTemp(f.Name())
	if err := os.Rename(f.Name(), name); err != nil {
		f.Close()
		br.removeBrowseTemp(f.Name())
		return nil, err
	}
	br.untrackBrowseTemp(f.Name())
	return f, nil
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
// column col, with tabs expanding to the next multiple of TABWIDTH and other
// cells measured as nextCell does, so wrapping agrees with expandTabs.
func advanceCols(col int, b []byte) int {
	for i := 0; i < len(b); {
		if b[i] == '\t' {
			col += TABWIDTH - col%TABWIDTH
			i++
			continue
		}
		var w int
		i, w = nextCell(b, i)
		col += w
	}
	return col
}

// vim: set ts=4 sw=4 noet:
