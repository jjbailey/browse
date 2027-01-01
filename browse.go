// browse.go
// file and rcfile handling functions
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// processPipeInput handles input piped on stdin into a temporary file for browsing.
// It returns false when the stream ends before producing any data.
func processPipeInput(br *browseObj) bool {
	// A file redirected to stdin (as the W command does) is wrapped and
	// followed like a named file, but as stdin saves no session or history.
	if br.modeWrap {
		if info, err := os.Stdin.Stat(); err == nil && info.Mode().IsRegular() {
			if info.Size() == 0 {
				return false
			}
			// the path at startup, to notice the file being replaced
			path, _ := os.Readlink("/proc/self/fd/0")
			br.currentList = []string{path}
			br.listAtStart = true
			fp := os.Stdin
			for {
				browseWrapped(br, fp, path, setTitle(br.title, "          "))
				if br.listAction != LIST_ACTION_REREAD {
					return true
				}
				br.listAction = LIST_ACTION_NONE
				var err error
				fp, err = openRegularFile(path)
				if err != nil {
					br.userAnyKey(fmt.Sprintf("%s Cannot re-open: %v ... [press any key] %s", MSG_RED, err, VIDOFF))
					return true
				}
			}
		}
	}

	var first [1]byte
	n, readErr := os.Stdin.Read(first[:])
	if n == 0 {
		if readErr != nil && readErr != io.EOF {
			fmt.Fprintf(os.Stderr, "browse: error reading standard input: %v\n", readErr)
			os.Exit(1)
		}
		return false
	}

	fpStdin, err := br.createBrowseTemp()
	if err != nil {
		br.errorExit(fmt.Errorf("error creating temporary file: %v", err))
		return false
	}
	defer br.removeBrowseTemp(fpStdin.Name())
	if !br.modeWrap {
		if _, err := fpStdin.Write(first[:n]); err != nil {
			fpStdin.Close()
			br.errorExit(fmt.Errorf("error writing temporary file: %v", err))
			return false
		}
	}

	done := make(chan struct{})
	var wake chan struct{}
	if br.modeWrap {
		wake = make(chan struct{}, 1)
	}

	// Goroutine owns fpStdin and closes it when stdin is exhausted
	width := br.wrapWidth()
	go func() {
		if br.modeWrap {
			br.wrapInto(io.MultiReader(bytes.NewReader(first[:n]), os.Stdin),
				fpStdin, width, "standard input", wake)
		} else {
			br.readStdin(os.Stdin, fpStdin)
		}
		fpStdin.Close()
		close(done)
	}()

	// Save arg list
	br.currentList = []string{fpStdin.Name()}
	br.listAtStart = true
	browseStream(br, fpStdin.Name(), "", "          ", done, wake)
	return true
}

// browseStream keeps a temporary stream alive across nested file lists. The
// producer owns done, so completion while another file is active is not lost
// or confused with a nested decompressor's completion. A producer that can
// say when it has written more passes wake (else nil) so the reader picks it
// up at once.
func browseStream(br *browseObj, fileName, absPath, title string, done, wake <-chan struct{}) {
	for {
		fp, err := os.Open(fileName)
		if err != nil {
			br.printMessage(fmt.Sprintf("Cannot open temporary browse file: %v", err), MSG_RED)
			return
		}
		browseFileStream(br, fp, fileName, absPath, title, true, done, wake)
		if br.listAction != LIST_ACTION_RESUME {
			return
		}
		br.listAction = LIST_ACTION_NONE
		restoreResumeState(br)
		title = br.title
	}
}

// processCompressedFile decompresses a file into a temp file and browses it as a
// growing stream, using the same pattern as processPipeInput.
func processCompressedFile(br *browseObj, format, absPath, title string) {
	prog, args, err := decompressCommand(format, absPath)
	if err != nil {
		return
	}

	tmp, err := br.createBrowseTemp()
	if err != nil {
		br.userAnyKey(fmt.Sprintf("%s %s: cannot create temp file ... [press any key] %s",
			MSG_RED, lastNChars(absPath, br.dispWidth), VIDOFF))
		return
	}
	defer br.removeBrowseTemp(tmp.Name())

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, prog, args...)
	cmd.Stdout = tmp

	// with -w the decompressed output is wrapped on its way to tmp
	var pr, pw *os.File
	var wake chan struct{}
	if br.modeWrap {
		wake = make(chan struct{}, 1)
		pr, pw, err = os.Pipe()
		if err != nil {
			tmp.Close()
			br.userAnyKey(fmt.Sprintf("%s %s: cannot create pipe ... [press any key] %s",
				MSG_RED, lastNChars(absPath, br.dispWidth), VIDOFF))
			return
		}
		cmd.Stdout = pw
	}

	err = cmd.Start()
	if pw != nil {
		pw.Close() // the child holds its own copy
	}
	if err != nil {
		if pr != nil {
			pr.Close()
		}
		tmp.Close()
		br.userAnyKey(fmt.Sprintf("%s %s: cannot run decompressor: %v ... [press any key] %s",
			MSG_RED, lastNChars(absPath, br.dispWidth), err, VIDOFF))
		return
	}

	done := make(chan struct{})

	dispName := lastNChars(absPath, br.dispWidth)
	width := br.wrapWidth()

	go func() {
		if pr != nil {
			br.wrapInto(pr, tmp, width, dispName, wake)
			pr.Close()
		}
		if err := cmd.Wait(); err != nil && ctx.Err() == nil {
			br.postMessage(fmt.Sprintf("%s: decompressor failed: %v",
				dispName, err), MSG_ORANGE)
		}
		tmp.Close()
		close(done)
	}()

	updateHistory(absPath, fileHistory)
	browseStream(br, tmp.Name(), absPath, title, done, wake)
	cancel()
	<-done

	if br.saveRC {
		br.saveStreamRcFile(tmp.Name(), absPath)
	}
}

// processWrappedFile browses fp with long lines wrapped (-w), following it
// for new lines until browsing it ends. It takes ownership of fp.
func processWrappedFile(br *browseObj, fp *os.File, absPath, title string) {
	updateHistory(absPath, fileHistory)
	tmpName := browseWrapped(br, fp, absPath, title)

	if tmpName != "" && br.saveRC {
		br.saveStreamRcFile(tmpName, absPath)
	}
}

// browseWrapped browses fp with long lines wrapped. The wrapped text is
// written to a temp file in the background and browsed as a stream, like a
// decompressed file; fp is followed for new lines, and path (if known) for
// rotation, until browsing ends. It takes ownership of fp and returns the
// temp file's name, or "" if browsing could not start.
func browseWrapped(br *browseObj, fp *os.File, path, title string) string {
	dispName := lastNChars(path, br.dispWidth)
	if path == "" {
		dispName = "standard input"
	}

	tmp, err := br.createBrowseTemp()
	if err != nil {
		fp.Close()
		br.userAnyKey(fmt.Sprintf("%s %s: cannot create temp file ... [press any key] %s",
			MSG_RED, dispName, VIDOFF))
		return ""
	}
	defer br.removeBrowseTemp(tmp.Name())

	done := make(chan struct{})
	wake := make(chan struct{}, 1)
	stop := make(chan struct{})

	finished := make(chan struct{})
	width := br.wrapWidth()

	go func() {
		br.wrapFile(fp, path, tmp, width, done, wake, stop, dispName)
		close(finished)
	}()

	browseStream(br, tmp.Name(), path, title, done, wake)

	// stop the wrapper before the temp file is removed, so a restart
	// cannot leave a new temp file behind
	close(stop)
	<-finished
	return tmp.Name()
}

func (br *browseObj) createBrowseTemp() (*os.File, error) {
	br.mutex.Lock()
	defer br.mutex.Unlock()
	fp, err := os.CreateTemp("", "browse")
	if err != nil {
		return nil, err
	}
	if br.browseTemps == nil {
		br.browseTemps = make(map[string]struct{})
	}
	br.browseTemps[fp.Name()] = struct{}{}
	return fp, nil
}

func (br *browseObj) trackBrowseTemp(name string) {
	br.mutex.Lock()
	defer br.mutex.Unlock()
	if br.browseTemps == nil {
		br.browseTemps = make(map[string]struct{})
	}
	br.browseTemps[name] = struct{}{}
}

func (br *browseObj) untrackBrowseTemp(name string) {
	br.mutex.Lock()
	defer br.mutex.Unlock()
	delete(br.browseTemps, name)
}

func (br *browseObj) removeBrowseTemp(name string) {
	br.mutex.Lock()
	defer br.mutex.Unlock()
	os.Remove(name)
	delete(br.browseTemps, name)
}

// processFileList iterates through a list of files and opens them for browsing.
func processFileList(br *browseObj, args []string, toplevel bool) bool {
	if len(args) == 0 {
		abs, err := filepath.Abs(br.fileName)
		if err != nil {
			abs = br.fileName
		}

		for {
			fp, err := validateAndOpenFile(br, abs)
			if err != nil {
				return false
			}

			br.currentList = []string{abs}
			br.listAtStart = true

			if format, _ := detectCompFile(fp); format != "" {
				fp.Close()
				if _, ok := decompressCommands[format]; !ok {
					br.userAnyKey(fmt.Sprintf("%s %s: no decompressor for %s ... [press any key] %s",
						MSG_RED, lastNChars(abs, br.dispWidth), format, VIDOFF))
					return false
				}
				processCompressedFile(br, format, abs, setTitle(br.title, abs))
			} else if br.modeWrap {
				processWrappedFile(br, fp, abs, setTitle(br.title, abs))
			} else {
				browseFile(br, fp, abs, setTitle(br.title, abs), false)
			}

			switch br.listAction {

			case LIST_ACTION_REWIND:
				br.listAction = LIST_ACTION_NONE
				resetState(br)

			case LIST_ACTION_REREAD:
				br.listAction = LIST_ACTION_NONE

			case LIST_ACTION_RESUME:
				br.listAction = LIST_ACTION_NONE
				restoreResumeState(br)

			case LIST_ACTION_EXIT_ALL:
				return true

			default:
				return true
			}
		}
	}

	savedList := br.currentList
	savedListAtStart := br.listAtStart
	defer func() {
		br.currentList = savedList
		br.listAtStart = savedListAtStart
	}()

	// Build absolute and symlink-resolved paths against the starting cwd
	absArgs := make([]string, len(args))
	for i, fileName := range args {
		abs, err := filepath.Abs(fileName)
		if err != nil {
			abs = fileName
		}
		if resolved, err := resolveSymlink(abs); err == nil {
			abs = resolved
		}
		absArgs[i] = abs
	}

	br.currentList = args
	br.listAtStart = true
	lastIdx := len(args) - 1
	openedAny := false
	keepTitle := false

	for i := 0; i < len(args); i++ {
		fileName := args[i]
		title := fileName
		if keepTitle && br.title != "" {
			title = br.title
		}
		keepTitle = false

		fp, err := validateAndOpenFile(br, absArgs[i])
		if err != nil {
			continue
		}

		if !toplevel && !openedAny {
			resetState(br)
		}

		br.currentList = args[i:]
		br.listAtStart = i == 0
		openedAny = true

		if format, _ := detectCompFile(fp); format != "" {
			fp.Close()
			if _, ok := decompressCommands[format]; !ok {
				br.userAnyKey(fmt.Sprintf("%s %s: no decompressor for %s ... [press any key] %s",
					MSG_RED, lastNChars(absArgs[i], br.dispWidth), format, VIDOFF))
			} else {
				processCompressedFile(br, format, absArgs[i], title)
			}
		} else if br.modeWrap {
			processWrappedFile(br, fp, absArgs[i], title)
		} else {
			browseFile(br, fp, absArgs[i], title, false)
		}

		if br.listAction == LIST_ACTION_REWIND {
			br.listAction = LIST_ACTION_NONE
			resetState(br)
			i = -1
			continue
		}

		if br.listAction == LIST_ACTION_REREAD {
			br.listAction = LIST_ACTION_NONE
			keepTitle = true
			i--
			continue
		}

		if br.listAction == LIST_ACTION_RESUME {
			br.listAction = LIST_ACTION_NONE
			restoreResumeState(br)
			keepTitle = true
			i--
			continue
		}

		if br.listAction == LIST_ACTION_EXIT_ALL {
			break
		}

		if i != lastIdx {
			resetState(br)
		}

		if br.exit {
			if !toplevel {
				br.exit = false
			}

			break
		}
	}

	return openedAny
}

// browseFile takes ownership of fp, initializes browsing state, and begins
// processing. initBrowseFile closes a suspended parent's handle; closeBrowseFile
// closes this session's active handle, even if the reader replaced fp.
func browseFile(br *browseObj, fp *os.File, fileName, title string, fromStdin bool) {
	browseFileStream(br, fp, fileName, strings.TrimSuffix(fileName, "/"), title, fromStdin, nil, nil)
}

func browseFileStream(br *browseObj, fp *os.File, fileName, absFileName, title string,
	fromStdin bool, done, wake <-chan struct{}) {
	targetFile := strings.TrimSuffix(fileName, "/")

	checkBinaryFile(br, fp, targetFile)
	br.initBrowseFile(fp, targetFile, absFileName, title, fromStdin, done, wake)
	br.mutex.Lock()
	seq := br.fileSeq
	br.mutex.Unlock()
	defer br.closeBrowseFile(seq)

	if !br.fromStdin {
		updateHistory(targetFile, fileHistory)
	}

	processFileBrowsing(br)
}

// validateAndOpenFile opens a file and validates it is suitable for browsing.
func validateAndOpenFile(br *browseObj, targetFile string) (*os.File, error) {
	fp, err := openRegularFile(targetFile)
	if err != nil {
		br.userAnyKey(fmt.Sprintf("%s %s: %v ... [press any key] %s",
			MSG_RED, lastNChars(targetFile, br.dispWidth), err, VIDOFF))
		return nil, err
	}
	return fp, nil
}

// Open without waiting for a FIFO writer. Check the opened descriptor so a
// path replaced during lookup is still rejected if it is no longer regular.
func openRegularFile(name string) (*os.File, error) {
	fp, err := os.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("cannot open: %w", err)
	}
	stat, err := fp.Stat()
	if err != nil {
		fp.Close()
		return nil, err
	}

	if stat.IsDir() {
		fp.Close()
		return nil, errors.New("is a directory")
	}

	if !stat.Mode().IsRegular() {
		fp.Close()
		return nil, errors.New("not a regular file")
	}

	return fp, nil
}

// checkBinaryFile warns if the target file appears to be binary.
func checkBinaryFile(br *browseObj, fp *os.File, targetFile string) {
	if isBinaryFileFp(fp) {
		br.timedMessage(fmt.Sprintf("%s: is a binary file", filepath.Base(targetFile)), MSG_ORANGE)
	}
}

// processFileBrowsing runs the read loop and command processing for a file.
func processFileBrowsing(br *browseObj) {
	syncOK := make(chan bool, 1)
	go readFile(br, syncOK)

	// Wait for reader to be ready and process commands
	readerOK := <-syncOK
	if !readerOK {
		// Initialization failures are posted by the reader so that only this
		// goroutine draws. Display the queued error before leaving the file.
		br.drainDisplayEvents()
		return
	}

	commands(br)

	// Save session state if requested
	if !br.fromStdin && br.saveRC {
		br.saveRcFile(br.sessionFileName())
	}
}

// resetState clears browsing state between file switches.
func resetState(br *browseObj) {
	br.firstRow = 0
	br.lastRow = 0
	br.shiftWidth = 0
	br.modeScroll = MODE_SCROLL_NONE
	br.marks = [MAXMARKS]int{}
	br.markSet = [MAXMARKS]bool{}
}

// restoreResumeState restores the parent file's viewport after a nested list.
func restoreResumeState(br *browseObj) {
	br.mutex.Lock()
	br.fileName = br.resume.fileName
	br.absFileName = br.resume.absFileName
	br.title = br.resume.title
	br.fromStdin = br.resume.fromStdin
	br.firstRow = br.resume.firstRow
	br.lastRow = br.resume.lastRow
	br.shiftWidth = br.resume.shiftWidth
	br.marks = br.resume.marks
	br.markSet = br.resume.markSet
	br.modeScroll = MODE_SCROLL_NONE
	br.mutex.Unlock()
}

// preInitialization performs startup setup before browsing begins.
func preInitialization() {
	if err := setupBrDir(); err != nil {
		fmt.Fprintf(os.Stderr, "browse: history and session persistence unavailable: %v\n", err)
	}
	ttySaveTerm()
	syscall.Umask(077)
}

// setTitle returns the primary title when set, otherwise the fallback.
func setTitle(primary, fallback string) string {
	if primary != "" {
		return primary
	}

	return fallback
}

// vim: set ts=4 sw=4 noet:
