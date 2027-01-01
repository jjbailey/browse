// mark.go
// File mark functions.
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"fmt"
	"strconv"
	"strings"
)

// mark page
func (br *browseObj) markPage() {
	lbuf, cancelled := br.userInput("Mark: ")

	if !cancelled && len(lbuf) > 0 {
		m := getMark(lbuf)

		if m == 0 {
			br.printMessage("Invalid mark (use 1-9)", MSG_ORANGE)
		} else {
			br.marks[m] = br.firstRow
			br.markSet[m] = true
			br.printMessage(fmt.Sprintf("Mark %d at line %d", m, br.marks[m]), MSG_GREEN)
		}
	}
}

// printMarks shows marks 1-9 and their line numbers on the status line.
// An unset mark is shown as a dash.
func (br *browseObj) printMarks() {
	fields := make([]string, 0, MAXMARKS-1)

	for m := 1; m < MAXMARKS; m++ {
		line := "-"

		if br.markSet[m] {
			line = strconv.Itoa(br.marks[m])
		}

		fields = append(fields, fmt.Sprintf("%d:%s", m, line))
	}

	br.printMessage(strings.Join(fields, "  "), MSG_GREEN)
}

// vim: set ts=4 sw=4 noet:
