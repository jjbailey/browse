// signals.go
// signal handling functions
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
	"os/signal"
	"syscall"
	"time"
)

// sigChan receives OS signals for the application.
var sigChan chan os.Signal

// resizeWindow handles terminal resize events.
func (br *browseObj) resizeWindow() {
	mapSize := br.currentMapSize()
	wasAtEOF := br.lastRow > mapSize

	br.screenInit(br.tty)
	topLine := resizedTopLine(br.firstRow, br.dispRows, mapSize, wasAtEOF)

	// pageHeader clears the terminal. Update firstRow before printPage so its
	// nearby-page optimization cannot choose an incremental scroll against the
	// now-empty screen.
	br.firstRow = topLine
	br.pageHeader()
	br.printPage(topLine)

	if br.inMotion() {
		fmt.Print(CURRESTORE)
	}
}

// resizedTopLine preserves an EOF-bottom anchor across terminal size changes.
func resizedTopLine(firstRow, dispRows, mapSize int, wasAtEOF bool) int {
	if wasAtEOF {
		return max(0, mapSize-dispRows+1)
	}

	return adjustLineNumber(firstRow, dispRows, mapSize)
}

// saneExit restores terminal state and exits cleanly.
func (br *browseObj) saneExit() {
	br.exitOnce.Do(br.restoreAndExit)
}

// restoreAndExit restores the terminal, removes temp files and exits. Only
// call it from within br.exitOnce.
func (br *browseObj) restoreAndExit() {
	ttyRestore()
	resetScrRegion()
	fmt.Print(LINEWRAPON + SGR0)
	moveCursor(br.dispHeight, 1, true)
	br.removeTemps()
	os.Exit(0)
}

// removeTemps removes the session's temp files. The names are collected
// under the mutex and removed after it is released, so file system calls
// never hold up other goroutines.
func (br *browseObj) removeTemps() {
	br.mutex.Lock()
	names := make([]string, 0, len(br.browseTemps))
	for name := range br.browseTemps {
		names = append(names, name)
	}
	br.mutex.Unlock()

	for _, name := range names {
		os.Remove(name)
	}
}

// fatalExitGrace is how long a fatal signal waits for the main goroutine to
// exit before the signal goroutine exits itself. A variable for tests.
var fatalExitGrace = 2 * time.Second

// requestExit asks the main goroutine, which owns the terminal, to exit on
// sig: it acts at its next display-event check, so the exit's output never
// interleaves with a page being drawn. If it has not exited within
// fatalExitGrace, because it is blocked (in the completion prompt, say),
// the process exits from a timer instead, so the signal is never ignored.
func (br *browseObj) requestExit(sig os.Signal) {
	br.mutex.Lock()
	first := br.exitSignal == nil
	if first {
		br.exitSignal = sig
	}
	br.mutex.Unlock()

	if first {
		time.AfterFunc(fatalExitGrace, func() { br.exitOnSignal(sig) })
	}
}

// exitIfSignalled exits if a fatal signal has been requested. It is called
// only on the main goroutine, at points where nothing is being drawn.
func (br *browseObj) exitIfSignalled() {
	br.mutex.Lock()
	sig := br.exitSignal
	br.mutex.Unlock()

	if sig != nil {
		br.exitOnSignal(sig)
	}
}

// exitOnSignal reports sig on the status line and exits. The newline is
// written while the scroll region is still set, so only the page scrolls:
// the message moves up a line, clear of restoreAndExit's final clear of
// the last line, and the title line is kept. It is written apart from the
// message, whose control characters drawStatus would replace.
func (br *browseObj) exitOnSignal(sig os.Signal) {
	br.exitOnce.Do(func() {
		br.drawStatus(fmt.Sprint(sig), MSG_RED)
		fmt.Print("\n")
		br.restoreAndExit()
	})
}

// catchSignals installs signal handlers for the browse session.
func (br *browseObj) catchSignals() {
	if sigChan != nil {
		signal.Stop(sigChan)
		close(sigChan)
	}

	sigChan = make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM, syscall.SIGWINCH)
	signal.Reset(syscall.SIGCHLD)
	signal.Ignore(syscall.SIGALRM, syscall.SIGURG)

	sc := sigChan
	go func() {
		for sig := range sc {
			switch sig {

			case syscall.SIGWINCH:
				// Rendering belongs to the main goroutine. The command loop
				// polls the tty, then drains this event on its next tick.
				br.mutex.Lock()
				br.resizePending = true
				br.mutex.Unlock()

			default:
				// Like a resize, the exit is left to the main goroutine.
				br.requestExit(sig)
			}
		}
	}()
}

// vim: set ts=4 sw=4 noet:
