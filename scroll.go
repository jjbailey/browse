// scroll.go
// scrolling functions
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"bytes"
	"os"
	"strconv"
)

// scrollRevCmd opens a blank row at the top of the display: cursor to row 2,
// column 1, then reverse-scroll.
const scrollRevCmd = "\033[2;1H" + SCROLLREV

// scrollDown advances the display by a number of lines toward EOF.
func (br *browseObj) scrollDown(count int) {
	br.restoreLast()

	mapSize := br.currentMapSize()

	if br.lastRow > mapSize || br.hitEOFState() {
		// nothing more to show
		return
	}

	// Keep the terminal update atomic from the user's perspective. In
	// continuous and tail modes this avoids several small writes per row.
	scrollBuf := lineBufPool.Get().(*bytes.Buffer)
	scrollBuf.Reset()
	scrollBuf.WriteString(LINEWRAPOFF)
	for i := 0; i < count && !br.hitEOFState(); i++ {
		// printLine finds EOF, sets hitEOF
		// add line -- +1 for header
		writeCursorPos(scrollBuf, min(br.lastRow+1, br.dispHeight), 1)

		if br.shownEOFState() {
			// print previous line before printing the current line
			scrollBuf.WriteString(CURRESTORE + LINEWRAPOFF + CURUP)
			br.appendLine(scrollBuf, br.lastRow-1, mapSize)
			scrollBuf.WriteString(CURSAVE)
		}

		br.appendLine(scrollBuf, br.lastRow, mapSize)

		if br.lastRow >= br.dispRows {
			br.firstRow++
		}

		br.lastRow++
	}

	if br.inMotion() {
		scrollBuf.WriteString(CURRESTORE + LINEWRAPOFF)
	} else {
		writeCursorPos(scrollBuf, 2, 1)
	}

	os.Stdout.Write(scrollBuf.Bytes())
	lineBufPool.Put(scrollBuf)
}

// scrollUp moves the display up by a number of lines toward SOF.
func (br *browseObj) scrollUp(count int) {
	br.restoreLast()

	if br.firstRow <= 0 {
		br.modeScroll = MODE_SCROLL_NONE
		return
	}

	rowsToScroll := min(count, br.firstRow)
	mapSize := br.currentMapSize()

	// Batch the whole scroll into one write instead of three per row.
	scrollBuf := lineBufPool.Get().(*bytes.Buffer)
	scrollBuf.Reset()
	scrollBuf.WriteString(LINEWRAPOFF)

	for range rowsToScroll {
		br.firstRow--
		br.lastRow--

		// add line
		scrollBuf.WriteString(scrollRevCmd)

		// appendLine starts with \n
		writeCursorPos(scrollBuf, 1, 1)
		br.appendLine(scrollBuf, br.firstRow, mapSize)
	}

	os.Stdout.Write(scrollBuf.Bytes())
	lineBufPool.Put(scrollBuf)

	if !br.inMotion() {
		moveCursor(2, 1, false)
	}
}

// tryScroll attempts a small scroll when the target is nearby. Scrolling
// needs a page already on screen; before the first page is drawn (lastRow 0)
// it would build the page a line at a time.
func (br *browseObj) tryScroll(sop int) bool {
	if br.lastRow == 0 {
		return false
	}

	if sop > br.firstRow {
		if diff := sop - br.firstRow; diff <= br.dispRows>>2 {
			br.scrollDown(diff)
			return true
		}
	} else if br.firstRow > sop {
		if diff := br.firstRow - sop; diff <= br.dispRows>>2 {
			br.scrollUp(diff)
			return true
		}
	}

	return false
}

// toggleMode updates the scrolling mode based on user actions.
// arrows and function keys toggle modes, with some
// exceptions required for modes to work as users expect.
func (br *browseObj) toggleMode(mode int) {
	needsScrollCancel := false

	switch mode {

	case MODE_SCROLL_UP:
		needsScrollCancel = br.modeScroll == mode

	case MODE_SCROLL_DN, MODE_SCROLL_TAIL, MODE_SCROLL_FOLLOW:
		needsScrollCancel = br.inFollow() && (mode == MODE_SCROLL_DN || br.shownEOFState())
	}

	if needsScrollCancel {
		br.modeScroll = MODE_SCROLL_NONE
	} else {
		br.modeScroll = mode
	}
}

// inMotion reports whether a scrolling mode is active.
func (br *browseObj) inMotion() bool {
	return br.modeScroll != MODE_SCROLL_NONE
}

// inFollow reports whether follow/tail mode is active.
func (br *browseObj) inFollow() bool {
	return (br.modeScroll == MODE_SCROLL_DN ||
		br.modeScroll == MODE_SCROLL_TAIL ||
		br.modeScroll == MODE_SCROLL_FOLLOW)
}

// restoreLast redraws the last lines after a prompt/message.
func (br *browseObj) restoreLast() {
	const promptLines = 2

	if !br.shownMsg {
		return
	}

	if br.lastRow < br.dispRows {
		// partial display
		os.Stdout.WriteString("\033[" + strconv.Itoa(br.dispRows) + ";1H" + CLEARSCREEN)
	}

	if br.lastRow >= (br.dispHeight - promptLines) {
		// full display
		moveCursor((br.dispHeight - promptLines), 1, false)

		for i := promptLines; i > 0; i-- {
			lineNum := br.lastRow - i
			if lineNum > 0 {
				br.printLine(lineNum)
			}
		}
	}

	if br.inMotion() {
		os.Stdout.WriteString(CURRESTORE)
	} else {
		moveCursor(2, 1, false)
	}

	br.shownMsg = false
}

// vim: set ts=4 sw=4 noet:
