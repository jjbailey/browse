// rcfile.go
// write and read the browserc session file
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

var sessionWarningOnce sync.Once

// sessionFileName keeps the original path when the display uses a rescue fd.
// The descriptor disappears when this session ends and cannot be restored.
func (br *browseObj) sessionFileName() string {
	br.mutex.Lock()
	defer br.mutex.Unlock()
	if br.rescueFd > 0 && br.absFileName != "" {
		return br.absFileName
	}
	return br.fileName
}

func (br *browseObj) saveRcFile(fileName string) {
	if !br.writeRcFile(fileName) {
		sessionWarningOnce.Do(func() {
			fmt.Fprintln(os.Stderr, "browse: could not save session file")
		})
	}
}

// saveStreamRcFile saves the session for a file browsed through a temp file
// (decompressed or wrapped) under the file's real path: the temp file is
// removed when browsing ends, so a session naming it cannot be restored.
// If another file is current, a nested list exited all levels (Ctrl+X) and
// that file's session has already been saved, so this one is not.
func (br *browseObj) saveStreamRcFile(tmpName, realPath string) {
	if br.currentFileName() == tmpName {
		br.saveRcFile(realPath)
	}
}

func (br *browseObj) writeRcFile(fileName string) bool {
	var data strings.Builder

	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	rcFileName := filepath.Join(home, RCDIRNAME, RCFILENAME)

	// The file holds one value per line. A file name with a line break
	// cannot be stored; keep the previous session rather than corrupt it.
	if strings.ContainsAny(fileName, "\r\n") {
		return true
	}

	// fileName
	data.WriteString(fileName)
	data.WriteByte('\n')

	// firstRow
	data.WriteString(strconv.Itoa(br.firstRow))
	data.WriteByte('\n')

	// pattern
	data.WriteString(rcOneLine(br.pattern))
	data.WriteByte('\n')

	// marks
	for mark := 1; mark <= 9; mark++ {
		if br.markSet[mark] {
			data.WriteString(strconv.Itoa(br.marks[mark]))
		} else {
			data.WriteByte('0')
		}
		data.WriteByte(' ')
	}
	data.WriteByte('\n')

	// title
	data.WriteString(rcOneLine(br.title))
	data.WriteByte('\n')

	// ignoreCase
	data.WriteString(strconv.FormatBool(br.ignoreCase))
	data.WriteByte('\n')

	// searchFixed
	data.WriteString(strconv.FormatBool(br.searchFixed))
	data.WriteByte('\n')

	// searchDir
	data.WriteString(strconv.FormatBool(br.searchDir))
	data.WriteByte('\n')

	// invertMatch
	data.WriteString(strconv.FormatBool(br.invertMatch))
	data.WriteByte('\n')

	// save
	err = os.WriteFile(rcFileName, []byte(data.String()), 0600)

	return err == nil
}

// rcOneLine replaces line breaks so a value (from -t or -p) cannot spill
// onto the following lines of the session file. A pattern loses nothing:
// lines never contain a newline, so such a pattern could not match.
func rcOneLine(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func (br *browseObj) readRcFile() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	rcFileName := filepath.Join(home, RCDIRNAME, RCFILENAME)

	fp, err := os.Open(rcFileName)
	if err != nil {
		if !os.IsNotExist(err) {
			fmt.Fprintf(os.Stderr, "browse: cannot read session file %s: %v\n", rcFileName, err)
		}
		return false
	}
	defer fp.Close()

	// searchDir and invertMatch were added as lines 8 and 9; older 7- and
	// 8-line files remain valid
	const (
		rcLinesMin = 7
		rcLinesMax = 9
	)

	scanner := bufio.NewScanner(fp)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)

	linesRead := 0
	for i := range rcLinesMax {
		if !scanner.Scan() {
			break
		}

		linesRead++
		line := strings.TrimRight(scanner.Text(), "\r\n")

		if !br.handleRcFileLine(i, line) {
			return false
		}
	}

	if err := scanner.Err(); err != nil {
		return false
	}

	return linesRead >= rcLinesMin
}

func (br *browseObj) handleRcFileLine(i int, line string) bool {
	switch i {

	case 0:
		// fileName
		br.fileName = line

	case 1:
		// firstRow
		firstRow, err := strconv.Atoi(line)
		if err != nil {
			return false
		}
		br.firstRow = firstRow

	case 2:
		// pattern
		br.pattern = line

	case 3:
		// marks
		return br.parseMarks(line)

	case 4:
		// title
		br.title = line

	case 5:
		// ignoreCase
		ignoreCase, err := strconv.ParseBool(line)
		if err != nil {
			return false
		}
		br.ignoreCase = ignoreCase

	case 6:
		// searchFixed
		searchFixed, err := strconv.ParseBool(line)
		if err != nil {
			return false
		}
		br.searchFixed = searchFixed

	case 7:
		// searchDir
		searchDir, err := strconv.ParseBool(line)
		if err != nil {
			return false
		}
		br.searchDir = searchDir

	case 8:
		// invertMatch
		invertMatch, err := strconv.ParseBool(line)
		if err != nil {
			return false
		}
		br.invertMatch = invertMatch
	}

	return true
}

func (br *browseObj) parseMarks(line string) bool {
	markStrings := strings.Fields(line)
	if len(markStrings) != 9 {
		return false
	}

	for i, markString := range markStrings {
		mark, err := strconv.Atoi(markString)
		if err != nil {
			return false
		}
		br.marks[i+1] = mark
		br.markSet[i+1] = mark > 0
	}

	return true
}

// vim: set ts=4 sw=4 noet:
