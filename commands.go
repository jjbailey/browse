// commands.go
// The command processor
// All user activity starts here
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
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

// ─── Command Groups ─────────────────────────────────────────────────

// Command key bindings.
const (
	// Navigation commands
	CMD_PAGE_DN        = 'f'
	CMD_PAGE_DN_1      = ' '
	CMD_PAGE_UP        = 'b'
	CMD_HALF_PAGE_DN   = '\006'
	CMD_HALF_PAGE_DN_1 = '\004'
	CMD_HALF_PAGE_DN_2 = 'z'
	CMD_HALF_PAGE_UP   = '\002'
	CMD_HALF_PAGE_UP_1 = '\025'
	CMD_HALF_PAGE_UP_2 = 'Z'
	CMD_SCROLL_DN      = '+'
	CMD_SCROLL_DN_1    = '\r'
	CMD_SCROLL_UP      = '-'
	CMD_MODE_DN        = 'd'
	CMD_MODE_UP        = 'u'
	CMD_MODE_TAIL      = 't'
	CMD_MODE_FOLLOW    = 'e'
	CMD_SOF            = '0'
	CMD_EOF            = 'G'

	// Search commands
	CMD_SEARCH_FWD      = '/'
	CMD_SEARCH_REV      = '?'
	CMD_SEARCH_NEXT     = 'n'
	CMD_SEARCH_NEXT_REV = 'N'
	CMD_SEARCH_IGN_CASE = 'i'
	CMD_SEARCH_FIXED    = 'I'
	CMD_INVERT_MATCH    = 'V'
	CMD_SEARCH_PRINT    = 'p'
	CMD_SEARCH_CLEAR    = 'P'

	// Horizontal scrolling commands
	CMD_SHIFT_LEFT    = '<'
	CMD_SHIFT_LEFT_1  = '\b'
	CMD_SHIFT_LEFT_2  = '\177'
	CMD_SHIFT_RIGHT   = '>'
	CMD_SHIFT_RIGHT_1 = '\011'
	CMD_SHIFT_ZERO    = '^'
	CMD_SHIFT_LONGEST = '$'

	// File operations
	CMD_PRINTDIR         = 'c'
	CMD_NEWDIR           = 'C'
	CMD_NEWFILE          = 'B'
	CMD_REREAD           = 'R'
	CMD_REWIND           = '\022'
	CMD_QUIT             = 'q'
	CMD_QUIT_NO_SAVE     = 'Q'
	CMD_EXIT             = 'x'
	CMD_EXIT_NO_SAVE     = 'X'
	CMD_EXIT_ALL         = '\030'
	CMD_EXIT_ALL_NO_SAVE = '\031'

	// Other commands
	CMD_ARGLIST   = 'a'
	CMD_STACK     = 'A'
	CMD_BASH      = '!'
	CMD_WRAP      = 'W'
	CMD_WRAP_1    = 'F'
	CMD_GREP      = '&'
	CMD_HELP      = 'h'
	CMD_MANPAGE   = 'H'
	CMD_JUMPLINE  = 'j'
	CMD_JUMPPOS   = 'J'
	CMD_MARK      = 'm'
	CMD_MARKS     = 'M'
	CMD_NUMBERS   = '#'
	CMD_FILEPOS   = '%'
	CMD_FILEPOS_1 = '='
	CMD_FILEPOS_2 = '\007'
)

// ─── Virtual Key Mappings ───────────────────────────────────────────

// Virtual key escape sequences.
const (
	VK_UP         = "\033[A"
	VK_DOWN       = "\033[B"
	VK_LEFT       = "\033[D"
	VK_RIGHT      = "\033[C"
	VK_CTRL_LEFT  = "\033[1;5D"
	VK_CTRL_RIGHT = "\033[1;5C"

	VK_HOME   = "\033[1~"
	VK_HOME_1 = "\033[H"
	VK_HOME_2 = "\033OH"
	VK_END    = "\033[4~"
	VK_END_1  = "\033[F"
	VK_END_2  = "\033OF"
	VK_PRIOR  = "\033[5~"
	VK_NEXT   = "\033[6~"
)

// ─── Search and Scroll Constants ────────────────────────────────────

// Search and scroll behavior constants.
const (
	SEARCH_FWD  = true
	SEARCH_REV  = false
	SCROLL_TAIL = 256
	SCROLL_CONT = 2
)

// keySequences are the escape sequences parseCommandInput recognizes as
// keys. A package variable, since the input loop parses every keystroke.
var keySequences = []string{VK_UP, VK_DOWN, VK_LEFT, VK_RIGHT, VK_CTRL_LEFT, VK_CTRL_RIGHT,
	VK_HOME, VK_HOME_1, VK_HOME_2, VK_END, VK_END_1, VK_END_2, VK_PRIOR, VK_NEXT}

// parseCommandInput extracts one complete key. A zero consumed count means
// an escape sequence needs more bytes; unknown sequences are discarded.
func parseCommandInput(input []byte) (key []byte, consumed int) {
	if len(input) == 0 {
		return nil, 0
	}
	if input[0] != '\x1b' {
		return input[:1], 1
	}
	for _, seq := range keySequences {
		if strings.HasPrefix(string(input), seq) {
			return input[:len(seq)], len(seq)
		}
		if strings.HasPrefix(seq, string(input)) {
			return nil, 0
		}
	}
	if len(input) > 1 && input[1] == '[' {
		for i := 2; i < len(input); i++ {
			if input[i] >= 0x40 && input[i] <= 0x7e {
				return nil, i + 1
			}
		}
		if len(input) < 32 {
			return nil, 0
		}
		return nil, len(input)
	}
	if len(input) > 1 && input[1] == 'O' {
		if len(input) < 3 {
			return nil, 0
		}
		return nil, 3
	}
	// An isolated escape must not consume the next ordinary command.
	return nil, 1
}

// commands is the main input loop for browsing and command handling.
func commands(br *browseObj) {
	var searchCompileErr error

	if err := br.reCompile(br.pattern); err != nil {
		searchCompileErr = err
		br.pattern = ""
		br.clearSearchRegex()
	}

	// wait for a full page
	waitForInput(br)

	// following a stream: start at its end, not part way through
	if br.inFollow() && br.fromStdin {
		waitForStreamEnd(br)
	}

	ttyBrowser()
	br.pageHeader()

	// gratuitous save cursor
	moveCursor(2, 1, false)
	fmt.Print(CURSAVE)

	if br.inMotion() {
		br.pageLast()
		fmt.Print(CURRESTORE)
	} else {
		br.pageCurrent()
	}

	if br.fromStdin && br.currentMapSize() < br.dispRows {
		// wait again for a full page
		waitForInput(br)
	}

	if searchCompileErr != nil {
		br.printMessage(fmt.Sprintf("Regex compilation error: %v", searchCompileErr), MSG_ORANGE)
	}

	// handle panic
	defer handlePanic(br)

	b := make([]byte, 6) // max length of a recognized key sequence
	var keyInput []byte
	var keyStarted time.Time

	for {
		// Read one byte at a time so commands that open a prompt do not
		// consume that prompt's input. Keep fragmented escape sequences.
		var one [1]byte
		var count int
		if len(br.pendingInput) > 0 {
			one[0] = br.pendingInput[0]
			br.pendingInput = br.pendingInput[1:]
			count = 1
		} else {
			count, _ = br.tty.Read(one[:])
		}
		if count > 0 {
			if len(keyInput) == 0 {
				keyStarted = time.Now()
			}
			keyInput = append(keyInput, one[0])
		} else if len(keyInput) > 0 && time.Since(keyStarted) > 500*time.Millisecond {
			keyInput = nil
		}
		key, used := parseCommandInput(keyInput)
		n := copy(b, key)
		keyInput = keyInput[used:]

		// apply display work posted by the reader goroutine
		br.drainDisplayEvents()

		// continuous modes

		if n == 0 {
			if count > 0 {
				// partial key sequence (e.g. ESC [ of an arrow key):
				// don't advance a continuous mode until the key is complete,
				// or toggling a mode off with an arrow overshoots
				continue
			}

			switch br.modeScroll {

			case MODE_SCROLL_UP:
				// in continuous scroll-up mode
				br.scrollUp(SCROLL_CONT)

			case MODE_SCROLL_DN:
				// in continuous scroll-down mode
				br.scrollDown(SCROLL_CONT)

			case MODE_SCROLL_TAIL:
				// in tail mode
				br.scrollDown(SCROLL_TAIL)

			case MODE_SCROLL_FOLLOW:
				// in follow mode
				br.scrollDown(SCROLL_CONT)
			}

			continue
		}

		// convert arrow and page keys to commands

		switch string(b[:n]) {

		case VK_UP:
			// up arrow -- lines move down
			b[0] = CMD_MODE_UP

		case VK_DOWN:
			// down arrow -- lines move up
			b[0] = CMD_MODE_DN

		case VK_RIGHT:
			// right arrow -- scroll up one
			b[0] = CMD_SCROLL_DN

		case VK_LEFT:
			// left arrow -- scroll down one
			b[0] = CMD_SCROLL_UP

		case VK_CTRL_LEFT:
			// ctrl-left -- horizontal scroll left
			b[0] = CMD_SHIFT_LEFT

		case VK_CTRL_RIGHT:
			// ctrl-right -- horizontal scroll right
			b[0] = CMD_SHIFT_RIGHT

		case VK_HOME, VK_HOME_1, VK_HOME_2:
			// home/SOF
			b[0] = CMD_SOF

		case VK_END, VK_END_1, VK_END_2:
			// end/EOF
			b[0] = CMD_MODE_FOLLOW

		case VK_PRIOR:
			// PG UP
			b[0] = CMD_PAGE_UP

		case VK_NEXT:
			// PG DN
			b[0] = CMD_PAGE_DN
		}

		// mode cancellations

		prevMotion := br.inMotion()

		if n > 0 {
			switch b[0] {

			case CMD_MODE_UP:
				// toggle scroll up mode
				br.toggleMode(MODE_SCROLL_UP)

			case CMD_MODE_DN:
				// toggle scroll down mode
				br.toggleMode(MODE_SCROLL_DN)

			case CMD_MODE_TAIL:
				// toggle tail mode
				br.toggleMode(MODE_SCROLL_TAIL)

			case CMD_MODE_FOLLOW:
				// toggle follow mode
				br.toggleMode(MODE_SCROLL_FOLLOW)

			default:
				br.modeScroll = MODE_SCROLL_NONE

				if prevMotion && b[0] == CMD_PAGE_DN_1 {
					// CMD_PAGE_DN_1 doubles as mode cancel
					moveCursor(2, 1, false)
					continue
				}
			}
		}

		// commands

		switch b[0] {

		case CMD_PAGE_DN, CMD_PAGE_DN_1:
			// page forward/down
			br.pageDown()

		case CMD_SCROLL_DN, CMD_SCROLL_DN_1:
			// scroll forward/down
			br.scrollDown(1)
			moveCursor(2, 1, false)

		case CMD_MODE_DN:
			// follow mode -- follow file leisurely
			if br.inMotion() {
				fmt.Print(CURRESTORE)
			} else {
				moveCursor(2, 1, false)
			}

		case CMD_MODE_UP:
			// continuous scroll-up mode
			moveCursor(2, 1, false)

		case CMD_PAGE_UP:
			// page backward/up
			if br.firstRow > 0 {
				br.pageUp()
			} else {
				moveCursor(2, 1, false)
			}

		case CMD_SCROLL_UP:
			// scroll backward/up
			br.scrollUp(1)

		case CMD_SHIFT_LEFT, CMD_SHIFT_LEFT_1, CMD_SHIFT_LEFT_2:
			// horizontal scroll left
			if br.shiftWidth >= TABWIDTH {
				br.shiftWidth -= TABWIDTH
				br.pageCurrent()
			}
			br.restoreLast()

		case CMD_SHIFT_RIGHT, CMD_SHIFT_RIGHT_1:
			// horizontal scroll right
			if br.shiftWidth < (READBUFSIZ - (TABWIDTH * 2)) {
				br.shiftWidth += TABWIDTH
				br.pageCurrent()
			}

		case CMD_SHIFT_ZERO:
			// horizontal scroll left to column 1
			if br.shiftWidth > 0 {
				br.shiftWidth = 0
				br.pageCurrent()
			}
			br.restoreLast()

		case CMD_SHIFT_LONGEST:
			// horizontal scroll longest
			br.shiftWidth = shiftLongest(br)
			br.pageCurrent()

		case CMD_SOF:
			// beginning of file at column 1
			br.shiftWidth = 0
			br.printPage(0)

		case CMD_EOF:
			// end of file
			br.pageLast()

		case CMD_NUMBERS:
			// show line numbers
			br.modeNumbers = !br.modeNumbers
			br.pageCurrent()

		case CMD_MODE_TAIL, CMD_MODE_FOLLOW:
			// tail or follow
			br.pageLast()
			if br.inMotion() {
				fmt.Print(CURRESTORE)
			}

		case CMD_JUMPLINE:
			// jump to line
			jumpLine(br)

		case CMD_JUMPPOS:
			// jump to position
			jumpPosition(br)

		case CMD_SEARCH_FWD:
			// search forward/down
			br.searchDir = br.doSearch(br.searchDir, SEARCH_FWD)

		case CMD_SEARCH_REV:
			// search backward/up
			br.searchDir = br.doSearch(br.searchDir, SEARCH_REV)

		case CMD_SEARCH_NEXT:
			br.searchFile(br.pattern, br.searchDir, true)

		case CMD_SEARCH_NEXT_REV:
			// vim compat
			br.searchFile(br.pattern, !br.searchDir, true)

		case CMD_SEARCH_IGN_CASE:
			if err := br.toggleSearchOption(&br.ignoreCase); err != nil {
				br.printMessage(fmt.Sprintf("Regex compilation error: %v", err), MSG_ORANGE)
			} else if br.ignoreCase {
				br.printMessage("Search ignores case", MSG_GREEN)
			} else {
				br.printMessage("Search considers case", MSG_GREEN)
			}

		case CMD_SEARCH_FIXED:
			if err := br.toggleSearchOption(&br.searchFixed); err != nil {
				br.printMessage(fmt.Sprintf("Regex compilation error: %v", err), MSG_ORANGE)
			} else if br.searchFixed {
				br.printMessage("Fixed-string search", MSG_GREEN)
			} else {
				br.printMessage("Regex search", MSG_GREEN)
			}

		case CMD_INVERT_MATCH:
			// only affects grep (&) for now
			br.invertMatch = !br.invertMatch
			if br.invertMatch {
				br.printMessage("grep shows non-matching lines (-v)", MSG_GREEN)
			} else {
				br.printMessage("grep shows matching lines", MSG_GREEN)
			}

		case CMD_SEARCH_PRINT:
			// print the search pattern
			if len(br.pattern) == 0 {
				br.printMessage("No search pattern", MSG_GREEN)
			} else {
				br.printMessage(br.pattern, MSG_GREEN)
			}

		case CMD_SEARCH_CLEAR:
			// clear the search pattern
			br.clearSearchRegex()
			br.pattern = ""
			br.printMessage("Search pattern cleared", MSG_GREEN)

		case CMD_MARK:
			// mark page
			br.markPage()

		case CMD_MARKS:
			// show marks
			br.printMarks()

		case CMD_BASH:
			// run a command in a PTY
			br.bashCommand()

		case CMD_WRAP, CMD_WRAP_1:
			br.runWrap()

		case CMD_GREP:
			// grep -P pattern
			br.runGrep()

		case CMD_HALF_PAGE_DN, CMD_HALF_PAGE_DN_1, CMD_HALF_PAGE_DN_2:
			// scroll half page forward/down
			br.scrollDown(br.dispRows >> 1)
			moveCursor(2, 1, false)

		case CMD_HALF_PAGE_UP, CMD_HALF_PAGE_UP_1, CMD_HALF_PAGE_UP_2:
			// scroll half page backward/up
			br.scrollUp(br.dispRows >> 1)

		case CMD_FILEPOS, CMD_FILEPOS_1, CMD_FILEPOS_2:
			// file position
			filePosition(br)

		case CMD_NEWDIR:
			_ = dirCommand(br)

		case CMD_PRINTDIR:
			dir, _ := os.Getwd()
			br.printMessage(dir, MSG_GREEN)

		case CMD_NEWFILE:
			resume := browseResumeState{
				fileName:    br.currentFileName(),
				absFileName: br.currentAbsFileName(),
				title:       br.title,
				fromStdin:   br.fromStdin,
				firstRow:    br.firstRow,
				lastRow:     br.lastRow,
				shiftWidth:  br.shiftWidth,
				marks:       br.marks,
				markSet:     br.markSet,
			}
			br.browseStack = append(br.browseStack, resume)
			opened := fileCommand(br)
			br.browseStack = br.browseStack[:len(br.browseStack)-1]
			if opened {
				if br.listAction == LIST_ACTION_EXIT_ALL {
					return
				}
				br.resume = resume
				restoreResumeState(br)
				br.saveRC = false
				br.listAction = LIST_ACTION_RESUME
				return
			}

		case CMD_REREAD:
			// Named wrapped and compressed files are streams backed by a
			// producer. Restart that producer to reread the original file.
			if br.fromStdin {
				absPath := br.currentAbsFileName()
				if absPath == "" {
					br.printMessage("Cannot re-read standard input", MSG_ORANGE)
					break
				}
				if fp, err := openRegularFile(absPath); err != nil {
					br.printMessage("Cannot re-open: "+err.Error(), MSG_RED)
					break
				} else {
					fp.Close()
				}
				br.saveRC = false
				br.listAction = LIST_ACTION_REREAD
				return
			}
			var relaunchReader bool
			br.mutex.Lock()
			if !br.fromStdin {
				br.rereadPending = true
				if !br.readerAlive {
					br.readerAlive = true
					relaunchReader = true
				}
			}
			br.mutex.Unlock()
			if relaunchReader {
				go readFile(br, make(chan bool, 1))
			}

		case CMD_REWIND:
			// Compressed files use a temporary stream but still belong to a
			// rewindable file list. Only piped stdin has no source file.
			if br.fromStdin && br.currentAbsFileName() == "" {
				br.printMessage("No browse list to rewind", MSG_ORANGE)
				break
			}
			if br.listAtStart {
				moveCursor(2, 1, false)
				break
			}
			br.saveRC = true
			br.exit = false
			br.listAction = LIST_ACTION_REWIND
			return

		case CMD_STACK:
			br.printBrowseStack()

		case CMD_ARGLIST:
			br.printCurrentList()

		case CMD_QUIT:
			br.saveRC = true
			br.exit = false
			return

		case CMD_QUIT_NO_SAVE:
			br.saveRC = false
			br.exit = false
			return

		case CMD_EXIT:
			br.saveRC = true
			br.exit = true
			return

		case CMD_EXIT_NO_SAVE:
			br.saveRC = false
			br.exit = true
			return

		case CMD_EXIT_ALL:
			br.saveRC = true
			br.exit = true
			br.listAction = LIST_ACTION_EXIT_ALL
			return

		case CMD_EXIT_ALL_NO_SAVE:
			br.saveRC = false
			br.exit = true
			br.listAction = LIST_ACTION_EXIT_ALL
			return

		case CMD_HELP:
			// help
			br.printHelp()

		case CMD_MANPAGE:
			br.manPage()

		default:
			// if digit, go to marked page
			if unicode.IsDigit(rune(b[0])) {
				m := getMark(string(b[:n]))
				if m == 0 {
					// Invalid mark - just move cursor
					moveCursor(2, 1, false)
				} else if !br.markSet[m] {
					br.printMessage(fmt.Sprintf("Mark %d not set", m), MSG_ORANGE)
				} else {
					br.pageMarked(m)
				}
			} else {
				// no modes active
				moveCursor(2, 1, false)
			}
		}
	}
}

// dirCommand changes the current working directory based on user input.
func dirCommand(br *browseObj) bool {
	moveCursor(br.dispRows, 1, true)

	lbuf, cancelled := userDirComp()
	dirInput := strings.TrimSpace(lbuf)

	if cancelled || dirInput == "" {
		br.pageCurrent()
		return false
	}

	// Unquote/expand fields to one path
	fields := fieldsQuoted(dirInput)
	if len(fields) == 0 {
		br.pageCurrent()
		return false
	}

	newDir := expandHome(strings.Join(fields, " "))

	// on %, substitute the current file's parent
	if strings.Contains(dirInput, "%") {
		curFile := br.displayFileName()
		newDir = subPathChars(newDir, "%", filepath.Dir(curFile))
	}

	// Handle "cd -"
	if newDir == "-" || newDir == "~-" {
		pdir := prevDirectory()
		if pdir == "" {
			br.timedMessage("No previous directory", MSG_ORANGE)
			br.pageCurrent()
			return false
		}

		newDir = pdir
	}

	// Save original working directory
	savDir, err := os.Getwd()
	if err != nil {
		br.timedMessage("Cannot get current directory", MSG_ORANGE)
		br.pageCurrent()
		return false
	}

	// No-op if already in target directory
	if newDir == savDir {
		br.pageCurrent()
		br.printMessage(savDir, MSG_GREEN)
		return true
	}

	// Try to change directory
	if err := os.Chdir(newDir); err != nil {
		br.timedMessage(fmt.Sprintf("Cannot chdir to %s", newDir), MSG_ORANGE)
		br.pageCurrent()
		return false
	}

	// Save directory history (only if actually changed)
	curDir, _ := os.Getwd()
	if curDir != savDir {
		updateDirHistory(savDir, curDir)
	}

	br.pageCurrent()
	br.printMessage(curDir, MSG_GREEN)
	return true
}

// fileCommand opens new files or globs based on user input.
func fileCommand(br *browseObj) bool {
	moveCursor(br.dispRows, 1, true)

	lbuf, cancelled := userFileComp()
	newFile := strings.TrimSpace(lbuf)

	if cancelled || newFile == "" {
		br.pageCurrent()
		return false
	}

	// Split first so a substituted filename with spaces stays one token.
	tokens := fieldsQuoted(newFile)
	currentFile := br.displayFileName()
	for i, tok := range tokens {
		tokens[i] = subPathChars(tok, "%", currentFile)
	}
	if len(tokens) == 0 {
		br.pageCurrent()
		return false
	}

	// Pre-allocate with estimated capacity
	allFiles := make([]string, 0, len(tokens))

	for _, tok := range tokens {
		tok = expandHome(tok)

		if tok == "-" || tok == "#" {
			history := loadHistory(fileHistory)

			if len(history) < 2 {
				br.userAnyKey(fmt.Sprintf("%s No previous file ... [press any key] %s",
					MSG_RED, VIDOFF))
				br.pageCurrent()
				return false
			}

			previous := history[len(history)-2]
			if fields := fieldsQuoted(previous); len(fields) == 1 {
				tok = fields[0]
			} else {
				tok = unQuote(previous)
			}
		}

		// Expand globs for each token
		if strings.ContainsAny(tok, "*?[") {
			files, err := filepath.Glob(tok)
			if err != nil || len(files) == 0 {
				if err != nil {
					br.timedMessage("Invalid glob pattern", MSG_ORANGE)
				} else {
					br.timedMessage(fmt.Sprintf("No files match pattern: %s", tok), MSG_ORANGE)
				}
				continue
			}
			allFiles = append(allFiles, files...)
		} else {
			allFiles = append(allFiles, tok)
		}
	}

	if len(allFiles) > 0 {
		if processFileList(br, allFiles, false) {
			return true
		}

		br.pageCurrent()
		return false
	}

	br.pageCurrent()
	return false
}

// fieldsQuoted splits on whitespace outside quotes, removes quote delimiters,
// and decodes escaped quotes and backslashes inside double quotes.
func fieldsQuoted(s string) []string {
	var (
		fields  []string
		inQuote rune
		field   strings.Builder
	)

	runes := []rune(s)
	for i := 0; i < len(runes); i++ {
		r := runes[i]

		// Within double quotes, allow escaped double quotes and backslashes.
		if inQuote == '"' && r == '\\' && i+1 < len(runes) &&
			(runes[i+1] == '"' || runes[i+1] == '\\') {
			i++
			field.WriteRune(runes[i])
			continue
		}

		switch {

		case r == '\'' || r == '"':
			switch inQuote {

			case 0:
				inQuote = r

			case r:
				inQuote = 0

			default:
				field.WriteRune(r)
			}

		case unicode.IsSpace(r):
			if inQuote == 0 {
				if field.Len() > 0 {
					fields = append(fields, field.String())
					field.Reset()
				}
				continue
			}
			fallthrough

		default:
			field.WriteRune(r)
		}
	}

	// Add the last field if not empty
	if field.Len() > 0 {
		fields = append(fields, field.String())
	}

	return fields
}

// waitForStreamEnd waits for the reader to map a snapshot of the stream.
// A live producer need not become quiet before the user can interact.
func waitForStreamEnd(br *browseObj) {
	name := br.currentFileName()
	info, err := os.Stat(name)
	if err != nil {
		return
	}
	target := info.Size()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		br.mutex.Lock()
		read := br.savFileSiz
		br.mutex.Unlock()
		if read >= target {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitForInput waits for enough file data to render a page.
// strike a balance between waiting for a page and small files.
func waitForInput(br *browseObj) {
	const (
		maxAttempts      = 20
		stableThreshold  = 10
		waitInterval     = 100 * time.Millisecond
		modTimeThreshold = 3 * time.Second
	)

	// a page shows dispRows rows from firstRow; mapSiz counts the SOF line
	targetSize := br.firstRow + br.dispRows

	br.mutex.Lock()
	lastMapSize := br.mapSiz
	br.mutex.Unlock()

	stableCount := 0

	for range maxAttempts {
		br.mutex.Lock()
		curMapSiz := br.mapSiz
		statName := br.fileName
		streamDone := br.fromStdin && br.streamComplete()
		readSiz := br.savFileSiz
		br.mutex.Unlock()

		if curMapSiz >= targetSize {
			break
		}

		info, err := os.Stat(statName)
		if err == nil && time.Since(info.ModTime()) > modTimeThreshold {
			// don't wait for unchanged files
			break
		}

		if err == nil && streamDone && readSiz >= info.Size() {
			// the stream has ended and the reader has mapped all of it
			break
		}

		if curMapSiz == lastMapSize {
			stableCount++
		} else {
			stableCount = 0
			lastMapSize = curMapSiz
		}

		if stableCount > stableThreshold {
			break
		}

		br.exitIfSignalled()
		time.Sleep(waitInterval)
	}

	br.mutex.Lock()
	curMapSiz := br.mapSiz
	br.mutex.Unlock()

	// did not get a full page: show the last one, with EOF at the bottom
	br.firstRow = adjustLineNumber(br.firstRow, br.dispRows, curMapSiz)
}

// shiftLongest returns the horizontal shift needed to view the longest line.
func shiftLongest(br *browseObj) int {
	if TABWIDTH == 0 {
		return 0
	}

	longest := 0

	mapSize := br.currentMapSize()
	lastRow := min(br.firstRow+br.dispRows, mapSize)

	for i := br.firstRow; i < lastRow; i++ {
		line := br.readFromMap(i)
		if line == nil {
			continue
		}
		lineLength := advanceCols(0, line)

		if lineLength > longest {
			longest = lineLength
		}
	}

	if br.modeNumbers {
		longest += NUMCOLWIDTH
	}

	if longest <= br.dispWidth {
		return 0
	}

	return ((longest - br.dispWidth + TABWIDTH) / TABWIDTH) * TABWIDTH
}

// handlePanic recovers from panics and exits cleanly.
func handlePanic(br *browseObj) {
	if r := recover(); r != nil {
		moveCursor(br.dispRows, 1, true)
		fmt.Printf("%s%s panic: %v %s\n", CLEARSCREEN, MSG_RED, r, VIDOFF)
		br.saneExit()
	}
}

// Print file position
func filePosition(br *browseObj) {
	mapSize := br.currentMapSize()

	var t float32
	lineCount := 0

	if mapSize <= 1 {
		t = 0.0
	} else {
		lineCount = mapSize - 1
		t = float32(br.firstRow) / float32(lineCount) * 100.0
	}

	suffix := fmt.Sprintf("\" %d lines --%1.1f%%--", lineCount, t)
	// printMessage adds a space on either side of the message.
	nameWidth := min(br.dispWidth*3/4, br.dispWidth-len(suffix)-3)
	dispName := abbreviateFileName(br.displayFileName(), nameWidth)
	br.printMessage("\""+dispName+suffix, MSG_GREEN)
}

// vim: set ts=4 sw=4 noet:
