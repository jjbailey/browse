// page.go
// Paging and some support functions
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"fmt"
	"os"
	"strings"
)

// pageUp moves up by one screen of content.
func (br *browseObj) pageUp() {
	br.printPage(br.firstRow - br.dispRows)
}

// pageCurrent redraws the current screen.
func (br *browseObj) pageCurrent() {
	br.printPage(br.firstRow)
}

// pageDown advances by one screen of content.
func (br *browseObj) pageDown() {
	br.printPage(br.firstRow + br.dispRows)
}

// pageHeader renders the header bar with the current title.
func (br *browseObj) pageHeader() {
	const minHeaderWidth = 10

	// Validate display width
	if br.dispWidth < minHeaderWidth {
		return
	}

	// Calculate available width for title (account for tees and spaces)
	availableWidth := br.dispWidth - 4

	// Prepare title with ellipsis if needed
	// Widths are counted in runes, not bytes, so a non-ASCII title is
	// neither cut mid-character nor given a short header line.
	titleRunes := []rune(string(safeTerminalText([]byte(br.title))))
	if len(titleRunes) > availableWidth {
		// Calculate start index for the title substring
		// Leave room for ellipsis (3 chars) and some title text
		startIndex := min(max(len(titleRunes)-(availableWidth-7), 0), len(titleRunes))
		titleRunes = append([]rune("..."), titleRunes[startIndex:]...)
	}
	dispTitle := string(titleRunes)
	titleWidth := len(titleRunes)

	// Calculate padding for centering
	padding := (availableWidth - titleWidth) >> 1

	// build header
	// ─────┤ title ├─────

	var sb strings.Builder

	sb.Grow(br.dispWidth + 20)

	// left side
	sb.WriteString(ENTERGRAPHICS)
	sb.WriteString(strings.Repeat(HORIZLINE, padding))
	sb.WriteString(LEFTTEE)
	sb.WriteString(EXITGRAPHICS)

	// title
	if br.modeWrap {
		sb.WriteString(TITLE_WRAP)
	} else {
		sb.WriteString(TITLE_STD)
	}
	sb.WriteString(" ")
	sb.WriteString(dispTitle)
	sb.WriteString(" ")
	sb.WriteString(VIDOFF)

	// right side
	sb.WriteString(ENTERGRAPHICS)
	sb.WriteString(RIGHTTEE)
	sb.WriteString(strings.Repeat(HORIZLINE, availableWidth-padding-titleWidth))
	sb.WriteString(EXITGRAPHICS)

	// display header
	header := sb.String()
	sb.Reset()

	sb.WriteString(fmt.Sprintf(CURPOS, 1, 1))
	sb.WriteString(CLEARSCREEN)
	sb.WriteString(LINEWRAPOFF)
	sb.WriteString(fmt.Sprintf(SCROLLREGION, 2, br.dispHeight))
	sb.WriteString(header)
	os.Stdout.WriteString(sb.String())
}

// pageLast jumps to the end of the file.
func (br *browseObj) pageLast() {
	br.printPage(br.currentMapSize())
}

// pageMarked jumps to a previously marked line.
func (br *browseObj) pageMarked(lineno int) {
	br.printPage(br.marks[lineno])
}

// vim: set ts=4 sw=4 noet:
