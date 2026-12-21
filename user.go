// user.go
// user input functions
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// userAnyKey waits for any key press with an optional prompt.
func (br *browseObj) userAnyKey(promptStr string) {
	const timeout = 500 * time.Millisecond

	signal.Ignore(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGWINCH)
	// Ignore/Reset also undo catchSignals' Notify registrations,
	// so re-arm them on the way out
	defer br.catchSignals()
	defer signal.Reset(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGWINCH)

	// reset tty
	ttyBrowser()

	// promptStr is optional

	if promptStr == "" {
		moveCursor(2, 1, false)
	} else {
		moveCursor(br.dispHeight, 1, true)
		fmt.Print(promptStr)
	}

	b := make([]byte, 1)

	for {
		br.exitIfSignalled()

		if n, err := br.tty.Read(b); err != nil {
			if err != io.EOF {
				br.errorExit(err)
			}
		} else if n > 0 {
			break
		}

		time.Sleep(timeout)
	}
}

// userInput reads a line of input with basic editing support.
func (br *browseObj) userInput(promptStr string) (string, bool) {
	const (
		NEWLINE   = '\n'
		CARRETURN = '\r'
		BACKSPACE = '\b'
		ERASEWORD = '\027'
		ERASELINE = '\025'
		ESCAPE    = '\033'
		DELETE    = '\177'
	)

	var (
		linebuf     string
		cancelled   bool
		done        bool
		winchCaught bool
	)

	signal.Ignore(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGWINCH)
	// Ignore/Reset also undo catchSignals' Notify registrations,
	// so re-arm them on the way out, after the deferred Reset
	defer br.catchSignals()
	defer signal.Reset(syscall.SIGINT, syscall.SIGQUIT, syscall.SIGWINCH)

	// promptStr

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGWINCH, syscall.SIGINT)
	defer func() {
		signal.Stop(sigChan)
		close(sigChan)
	}()

	ttyPrompter()
	fmt.Print(CURSAVE)
	moveCursor(br.dispHeight, 1, true)
	fmt.Print(promptStr)
	br.shownMsg = true

	b := make([]byte, 1)

	for {
	DrainSignals:
		for {
			select {
			case sig := <-sigChan:
				switch sig {

				case syscall.SIGWINCH:
					winchCaught = true

				case syscall.SIGINT:
					cancelled = true
				}

			default:
				break DrainSignals
			}
		}

		if cancelled {
			break
		}

		br.exitIfSignalled()

		n, err := br.tty.Read(b)

		if winchCaught {
			// restore and reset window size
			br.resizeWindow()
			moveCursor(br.dispHeight, 1, true)
			fmt.Print(promptStr, linebuf)
			winchCaught = false
		}

		if err != nil && err != io.EOF {
			br.errorExit(err)
			return "", false
		}

		if n == 0 {
			continue
		}

		inputChar := b[0]

		switch inputChar {

		case NEWLINE, CARRETURN:
			if len(linebuf) > 0 {
				done = true
			} else {
				cancelled = true
			}

		case ESCAPE:
			cancelled = true

		case BACKSPACE, DELETE:
			if len(linebuf) > 0 {
				_, size := utf8.DecodeLastRuneInString(linebuf)
				linebuf = linebuf[:len(linebuf)-size]
				moveCursor(br.dispHeight, 1, true)
				fmt.Print(promptStr, linebuf)
			} else {
				cancelled = true
			}

		case ERASEWORD:
			// drop trailing whitespace, then the word before it
			trimmed := strings.TrimRight(linebuf, " \t")
			if n := strings.LastIndexAny(trimmed, " \t"); n >= 0 {
				linebuf = trimmed[:n+1]
			} else {
				linebuf = ""
			}

			moveCursor(br.dispHeight, 1, true)
			fmt.Print(promptStr, linebuf)

		case ERASELINE:
			linebuf = ""
			moveCursor(br.dispHeight, 1, true)
			fmt.Print(promptStr, linebuf)

		default:
			// keep the raw byte: string(inputChar) would re-encode each
			// byte of a multibyte character as a separate rune
			linebuf += string(b[:1])
			os.Stdout.Write(b[:1])
		}

		if cancelled {
			br.restoreLast()
			moveCursor(2, 1, false)
			break
		}

		if done {
			break
		}
	}

	// reset tty
	ttyBrowser()

	return linebuf, cancelled
}

// vim: set ts=4 sw=4 noet:
