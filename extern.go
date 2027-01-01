// extern.go
// various constants, the structure of a browser object
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"os"
	"regexp"
	"sync"
)

// ─── Build Information ──────────────────────────────────────────────

// BR_VERSION is the current application version.
const (
	BR_VERSION = "1.5.2"
)

// ─── Constants ──────────────────────────────────────────────────────

// Core limits and defaults.
const (
	MAXMARKS    = 10
	NUMCOLWIDTH = 8
	READBUFSIZ  = 4096
	TABWIDTH    = 4

	// Bytes read per system call when rendering lines. One block covers a
	// typical page, so a paint costs one read instead of one per line.
	READAHEADSIZ = 64 * 1024
)

// ─── Terminal Control Sequences ─────────────────────────────────────

// Terminal escape sequences.
const (
	CLEARLINE    = "\033[0K"
	CLEARSCREEN  = "\033[0J"
	CURPOS       = "\033[%d;%dH"
	CURRESTORE   = "\033\070"
	CURSAVE      = "\r\033\067"
	CURUP        = "\033[A"
	LINEWRAPOFF  = "\033[?7l"
	LINEWRAPON   = "\033[?7h"
	RESETREGION  = "\033[r"
	SCROLLREGION = "\033[%d;%dr"
	SCROLLREV    = "\033[1L"
	SGR0         = "\033[0m\017"
)

// ─── Graphic Line Drawing ───────────────────────────────────────────

// Line drawing sequences for terminal UI.
const (
	ENTERGRAPHICS = "\033(0"
	EXITGRAPHICS  = "\033(B"

	LEFTTEE    = "\033)0u"
	RIGHTTEE   = "\033)0t"
	HORIZLINE  = "\033)0q"
	VERTLINE   = "\033)0x"
	UPPERLEFT  = "\033)0l"
	UPPERRIGHT = "\033)0k"
	LOWERLEFT  = "\033)0m"
	LOWERRIGHT = "\033)0j"
)

// ─── Color Modes ────────────────────────────────────────────────────

// Color/attribute escape sequences.
const (
	_VID_BLINK = "\033[5m"
	_VID_BOLD  = "\033[1m"
	_VID_DIM   = "\033[2m"
	_VID_OFF   = "\033[0m"

	_VID_BLACK_FG = "\033[1;38;5;16m"
	_VID_GREEN_FG = "\033[1;38;5;46m"
	_VID_WHITE_FG = "\033[1;38;5;15m"

	_VID_BLUE_BG   = "\033[1;48;5;21m"
	_VID_ORANGE_BG = "\033[1;48;5;215m"
	_VID_GREEN_BG  = "\033[1;48;5;46m"
	_VID_RED_BG    = "\033[1;48;5;124m"
	_VID_YELLOW_BG = "\033[1;48;5;231m"
)

// ─── Meaningful Attribute Groupings ─────────────────────────────────

// Attribute groupings used for UI display and messages.
const (
	VIDOFF   = _VID_OFF
	VIDBLINK = _VID_BLINK
	VIDHELP  = _VID_WHITE_FG + _VID_BLUE_BG

	MSG_GREEN  = _VID_BOLD + _VID_BLACK_FG + _VID_GREEN_BG
	MSG_ORANGE = _VID_BOLD + _VID_BLACK_FG + _VID_ORANGE_BG
	MSG_RED    = _VID_BOLD + _VID_WHITE_FG + _VID_RED_BG

	TITLE_STD  = _VID_BOLD + _VID_BLACK_FG + _VID_YELLOW_BG
	TITLE_WRAP = _VID_BOLD + _VID_BLACK_FG + _VID_ORANGE_BG
)

// ─── Scrolling Modes ────────────────────────────────────────────────

// Scroll mode constants.
const (
	MODE_SCROLL_NONE   = 0
	MODE_SCROLL_UP     = 1
	MODE_SCROLL_DN     = 2
	MODE_SCROLL_TAIL   = 3
	MODE_SCROLL_FOLLOW = 4
)

// ─── Browse List Actions ────────────────────────────────────────────

// List action constants request control-flow changes from processFileList.
const (
	LIST_ACTION_NONE = iota
	LIST_ACTION_REWIND
	LIST_ACTION_REREAD
	LIST_ACTION_RESUME
	LIST_ACTION_EXIT_ALL
)

// ─── Default and Browse History Files ───────────────────────────────

// History and configuration file names.
const (
	RCDIRNAME      = ".browse"
	RCFILENAME     = "browserc"
	fileHistory    = "browse_files"
	commHistory    = "browse_shell"
	searchHistory  = "browse_search"
	dirHistory     = "browse_dirs"
	maxHistorySize = 500
)

// ─── browseObj Definition ───────────────────────────────────────────

// browseObj contains state for the current browsing session.
type browseObj struct {
	// Terminal configuration
	tty        *os.File
	initTitle  string
	title      string
	dispWidth  int
	dispHeight int
	dispRows   int
	firstRow   int
	lastRow    int

	// File handling and structure
	fp          *os.File
	fdLink      string
	rescueFd    int
	fileSeq     uint64
	fileName    string
	absFileName string
	fromStdin   bool
	currentList []string
	mapSiz      int
	seekMap     []int64
	sizeMap     []int32 // line lengths, capped at READBUFSIZ

	// mapGen counts resets of the line maps. Appends leave earlier entries
	// valid, so only readInit bumps it; the render read-ahead uses it to
	// discard a block whose file bytes may have been rewritten underneath.
	mapGen     uint64
	shiftWidth int
	lastKey    byte

	// Search and match
	pattern      string
	re           *regexp.Regexp
	ignoreCase   bool
	searchFixed  bool
	invertMatch  bool
	searchDir    bool
	matchLiteral []byte
	matchFold    bool

	// Keys typed during a search, replayed by the command loop.
	pendingInput []byte

	// Per-session scratch buffers for the main goroutine's render and
	// search paths. See readFromMap and loadSearchBlock.
	readScratch      []byte
	readTabScratch   []byte
	searchBuf        []byte
	searchRaw        []byte // bytes read by the last loadSearchBlock
	searchLines      [][]byte
	matchTabScratch  []byte
	matchFoldScratch []byte

	// Render read-ahead: one block of file bytes serving consecutive
	// readFromMap calls. See readFromMap and fillReadAhead.
	readAheadBuf []byte
	readAheadOff int64
	readAheadEnd int64
	readAheadLen int
	readAheadSeq uint64
	readAheadGen uint64

	// State flags
	hitEOF      bool
	shownEOF    bool
	shownMsg    bool
	saveRC      bool
	exit        bool
	listAction  int
	listAtStart bool
	resume      browseResumeState
	browseStack []browseResumeState

	// File size tracking
	newFileSiz int64
	savFileSiz int64
	newInode   uint64
	savInode   uint64

	// Marks (bookmarks within the file)
	marks   [MAXMARKS]int
	markSet [MAXMARKS]bool

	// Display settings
	modeNumbers bool
	modeScroll  int

	// Wrap mode (-w): files are viewed with long lines wrapped to the
	// screen width. With -n the line numbers are part of the wrapped text.
	modeWrap    bool
	wrapNumbers bool

	// Synchronization
	mutex         sync.Mutex
	browseTemps   map[string]struct{}
	rereadPending bool
	readerAlive   bool
	silentReopen  bool
	stdinDone     <-chan struct{}
	stdinWake     <-chan struct{}

	// Display work posted by non-display goroutines (file reader,
	// decompressor waiter) and applied by the main goroutine each
	// commands-loop tick. Guarded by mutex; only main draws.
	pendingMsg          string
	pendingMsgColor     string
	pendingMsgTransient bool
	refreshPending      bool
	scrollCancelPending bool
	resizePending       bool
	exitSignal          os.Signal // fatal signal to exit on

	// Lowest line index whose provisional (unterminated) entry the reader
	// replaced since the last drain; 0 means none. The main goroutine may
	// already have drawn the partial text, so it must redraw that row.
	partialRedrawFrom int

	// exitOnce serializes every exit path (saneExit, errorExit, a fatal
	// signal), so terminal restore and cleanup never run twice at once.
	exitOnce sync.Once
}

// browseResumeState preserves the visible position when a nested list returns.
type browseResumeState struct {
	fileName    string
	absFileName string
	title       string
	fromStdin   bool
	firstRow    int
	lastRow     int
	shiftWidth  int
	marks       [MAXMARKS]int
	markSet     [MAXMARKS]bool
}

// vim: set ts=4 sw=4 noet:
