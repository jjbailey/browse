// readfile.go
// The go routine for reading files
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
	"io"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// readInit resets reader state for a new or truncated file. Callers hold
// br.mutex. Bumping mapGen invalidates the render read-ahead: this is the
// only path on which bytes already read can be replaced by different ones.
func readInit(br *browseObj, bytesRead *int64) {
	br.mapSiz = 1
	br.seekMap = []int64{0}
	br.sizeMap = []int32{0}
	br.mapGen++
	br.newFileSiz = 0
	br.savFileSiz = 0
	br.newInode = 0
	br.savInode = 0
	*bytesRead = 0
}

// readFile continuously reads a file and updates line maps.
func readFile(br *browseObj, ch chan bool) {
	var bytesRead int64
	var err error
	initialRead := true

	// entered is set once the main loop begins. The reader honors a pending
	// R (rereadPending) as the first thing in every loop iteration, so once
	// entered is true a fresh reader is guaranteed to consume the request.
	var entered bool

	br.mutex.Lock()
	br.readerAlive = true
	readInit(br, &bytesRead)
	sourceFp := br.fp
	savFileName := br.fileName
	savFileSeq := br.fileSeq
	br.mutex.Unlock()

	// Guarantee R is never dropped: if this reader exits (I/O error, lost
	// rescue fd, ...) while an R is still pending, hand off to a successor
	// so the re-read always happens. Gated on entered to avoid a tight
	// relaunch loop on pre-loop init failures, which surface their own error.
	defer func() {
		br.mutex.Lock()
		if br.fileSeq != savFileSeq {
			br.mutex.Unlock()
			return
		}
		br.readerAlive = false
		relaunch := entered && br.rereadPending && !br.fromStdin
		if relaunch {
			br.readerAlive = true
		}
		br.mutex.Unlock()
		if relaunch {
			go readFile(br, make(chan bool, 1))
		}
	}()

	dupFd, err := unix.Dup(int(sourceFp.Fd()))
	if err != nil {
		br.postMessage("Failed to duplicate file descriptor: "+err.Error(), MSG_RED)
		select {
		case ch <- false:
		default:
		}
		return
	}

	readerFp := os.NewFile(uintptr(dupFd), savFileName)
	if readerFp == nil {
		unix.Close(dupFd)
		br.postMessage("Failed to create file from descriptor", MSG_RED)
		select {
		case ch <- false:
		default:
		}
		return
	}
	defer func() {
		readerFp.Close()
	}()
	fd := int(readerFp.Fd())

	// Keep the reader buffer bounded: readLineLength consumes long lines in
	// fixed-size fragments instead of allocating a string as large as the line.
	bufReader := bufio.NewReaderSize(readerFp, READBUFSIZ)
	type lineMeta struct{ offset, length int64 }
	pendingLines := make([]lineMeta, 0, 1024)
	var postRereadRefresh bool
	var postSilentRefresh bool
	var rereadDetected bool
	var partialLinePublished bool
	var partialLineOffset int64
	var sawDone bool // the stream's done channel has been seen closed

	entered = true

	reopenReader := func(target string, manual bool) error {
		newFp, err := openRegularFile(target)
		if err != nil {
			return err
		}

		newDupFd, err := unix.Dup(int(newFp.Fd()))
		if err != nil {
			newFp.Close()
			return err
		}

		newReaderFp := os.NewFile(uintptr(newDupFd), target)
		if newReaderFp == nil {
			unix.Close(newDupFd)
			newFp.Close()
			return fmt.Errorf("failed to create file from descriptor")
		}

		br.mutex.Lock()
		if br.fileSeq != savFileSeq {
			br.mutex.Unlock()
			newReaderFp.Close()
			newFp.Close()
			return fmt.Errorf("file changed")
		}

		oldFp := br.fp
		oldReaderFp := readerFp
		br.fp = newFp
		br.fileName = target
		readInit(br, &bytesRead)
		// Only an explicit R (manual) owns rereadPending; an automatic
		// reopen (e.g. inode change) must not clear a user's pending
		// request, or the R would be treated as already satisfied.
		if manual {
			br.rereadPending = false
			br.silentReopen = false
		}
		if br.rescueFd > 0 {
			unix.Close(br.rescueFd)
			br.rescueFd = 0
			br.fdLink = ""
		}
		br.mutex.Unlock()

		oldFp.Close()
		oldReaderFp.Close()
		readerFp = newReaderFp
		fd = int(readerFp.Fd())
		bufReader.Reset(readerFp)
		initialRead = true
		savFileName = target
		rereadDetected = false
		partialLinePublished = false
		partialLineOffset = 0
		return nil
	}

	for {
		// Get current filename snapshot under lock
		br.mutex.Lock()
		currentFileName := br.fileName
		currentFileSeq := br.fileSeq
		br.mutex.Unlock()

		if currentFileSeq != savFileSeq || currentFileName != savFileName {
			// new file -- exit thread
			return
		}

		// Check for manual re-read request
		br.mutex.Lock()
		pendingReread := br.rereadPending
		targetReread := br.absFileName
		if targetReread == "" {
			targetReread = br.fileName
		}
		br.mutex.Unlock()

		if pendingReread && targetReread != "" {
			if err := reopenReader(targetReread, true); err != nil {
				br.mutex.Lock()
				if br.fileSeq != savFileSeq {
					br.mutex.Unlock()
					return
				}
				br.rereadPending = false
				br.pendingMsg = "Cannot re-open: " + err.Error()
				br.pendingMsgColor = MSG_RED
				br.mutex.Unlock()
				continue
			}

			postRereadRefresh = true
			continue
		}

		// Get file info using our filename snapshot.
		// If the file was deleted, fall back to the /proc fd link.
		newFileSiz, newInode, err := getFileInodeSize(currentFileName)
		if err != nil {
			br.mutex.Lock()
			if br.fileSeq != savFileSeq {
				br.mutex.Unlock()
				return
			}
			br.scrollCancelPending = true
			rescueWasSet := br.rescueFd > 0
			if !rescueWasSet {
				rescueFd, dupErr := unix.Dup(fd)
				if dupErr == nil {
					br.rescueFd = rescueFd
					br.fdLink = fdLinkPath(rescueFd)
				}
			}

			fdLink := br.fdLink
			br.mutex.Unlock()

			if fdLink != "" {
				newFileSiz, newInode, err = getFileInodeSize(fdLink)
			}

			if err != nil {
				br.postMessage("Rescue fd link no longer accessible", MSG_RED)
				select {
				case ch <- false:
				default:
				}
				return
			}

			if !rescueWasSet {
				br.postMessage(fmt.Sprintf("File removed: recover from %s", fdLink), MSG_ORANGE)
				br.mutex.Lock()
				br.fileName = fdLink
				br.mutex.Unlock()
				savFileName = fdLink
			}
		}

		br.mutex.Lock()
		reopenForNewInode := br.savInode > 0 && newInode != br.savInode && currentFileName == savFileName
		br.mutex.Unlock()

		if reopenForNewInode {
			if err := reopenReader(currentFileName, false); err == nil {
				br.mutex.Lock()
				silent := br.silentReopen
				br.silentReopen = false
				br.mutex.Unlock()
				if silent {
					postSilentRefresh = true
				} else {
					postRereadRefresh = true
				}
				continue
			}
		}

		// Check if original file reappeared while in rescue mode
		if !rereadDetected {
			br.mutex.Lock()
			rescueActive := br.rescueFd > 0
			absFile := br.absFileName
			br.mutex.Unlock()

			if rescueActive && absFile != "" {
				if _, _, absErr := getFileInodeSize(absFile); absErr == nil {
					rereadDetected = true
					br.postMessage("File removed: press R to re-read", MSG_ORANGE)
				}
			}
		}

		var shouldRead bool

		br.mutex.Lock()
		if br.fileSeq != savFileSeq || br.fileName != savFileName {
			br.mutex.Unlock()
			return
		}

		// Store the file info we just retrieved
		br.newFileSiz = newFileSiz
		br.newInode = newInode
		stdinFinalPending := br.fromStdin && br.streamComplete() && bytesRead < br.newFileSiz

		// handleFileReset runs with br.mutex held, so it posts
		// display work by writing the pending fields directly
		handleFileReset := func(msg string) {
			if msg != "" {
				br.pendingMsg = msg
				br.pendingMsgColor = MSG_RED
			}
			readInit(br, &bytesRead)
			br.scrollCancelPending = true
			shouldRead = true
			initialRead = true
			postRereadRefresh = true
			partialLinePublished = false
			partialLineOffset = 0
		}

		if br.savInode > 0 && br.newInode != br.savInode {
			handleFileReset("")
		} else if br.newFileSiz < br.savFileSiz {
			handleFileReset("File truncated")
		} else {
			shouldRead = initialRead || br.savFileSiz < br.newFileSiz || stdinFinalPending
		}

		br.mutex.Unlock()

		if shouldRead {
			// Seek to the last known end of file (or beginning if truncated).
			readStart := bytesRead
			replacePartialLine := partialLinePublished
			if replacePartialLine {
				readStart = partialLineOffset
			}

			if _, err := readerFp.Seek(readStart, io.SeekStart); err != nil {
				select {
				case ch <- false:
				default:
				}
				return
			}

			readOffset := readStart
			bufReader.Reset(readerFp)
			pendingLines = pendingLines[:0]
			nextPartialPublished := false
			nextPartialOffset := int64(0)

			for {
				lineLen, hasNewline, err := readLineLength(bufReader)
				if err != nil {
					if err != io.EOF {
						// Report and exit for unexpected error
						select {
						case ch <- false:
						default:
						}
						return
					}
				}

				if lineLen == 0 {
					break
				}

				// Publish unterminated lines, but remember their offset so later
				// growth can replace the provisional entry instead of splitting it.

				if err == io.EOF && !hasNewline {
					br.mutex.Lock()
					fromStdin := br.fromStdin
					stdinDone := fromStdin && br.streamComplete()
					br.mutex.Unlock()
					if fromStdin && !stdinDone {
						break
					}
					nextPartialPublished = true
					nextPartialOffset = readOffset
				}

				readLen := lineLen
				if hasNewline {
					readLen--
				}

				cappedLen := min(readLen, READBUFSIZ)
				pendingLines = append(pendingLines, lineMeta{offset: readOffset, length: cappedLen})
				readOffset += lineLen

				if err == io.EOF {
					break
				}
			}

			br.mutex.Lock()
			if br.fileSeq != savFileSeq || br.fileName != savFileName {
				br.mutex.Unlock()
				return
			}
			if replacePartialLine && br.mapSiz > 1 && br.seekMap[br.mapSiz-1] == partialLineOffset {
				br.seekMap = br.seekMap[:br.mapSiz-1]
				br.sizeMap = br.sizeMap[:br.mapSiz-1]
				br.mapSiz--
				// the partial text may already be on screen
				if br.partialRedrawFrom == 0 || br.mapSiz < br.partialRedrawFrom {
					br.partialRedrawFrom = br.mapSiz
				}
			}
			for _, info := range pendingLines {
				br.seekMap = append(br.seekMap, info.offset)
				br.sizeMap = append(br.sizeMap, int32(info.length))
				br.mapSiz++
			}
			if len(pendingLines) > 0 {
				br.hitEOF = false
			}
			br.savFileSiz = br.newFileSiz
			br.savInode = br.newInode
			br.mutex.Unlock()
			bytesRead = readOffset
			initialRead = false
			partialLinePublished = nextPartialPublished
			partialLineOffset = nextPartialOffset

			select {
			case ch <- true:
			default:
			}
		}

		if postRereadRefresh {
			postRereadRefresh = false
			br.mutex.Lock()
			// don't clobber a queued message, e.g. "File truncated"
			if br.pendingMsg == "" {
				br.pendingMsg = "Re-reading file"
				br.pendingMsgColor = MSG_GREEN
				br.pendingMsgTransient = true
			}
			br.refreshPending = true
			br.mutex.Unlock()
		} else if postSilentRefresh {
			postSilentRefresh = false
			br.mutex.Lock()
			br.refreshPending = true
			br.mutex.Unlock()
		}

		// Wait for the next check. A stream's producer cuts the wait short
		// when it ends or writes more; wake-ups are spaced out so a fast
		// producer does not keep the reader rescanning.
		br.mutex.Lock()
		done, wake := br.stdinDone, br.stdinWake
		br.mutex.Unlock()
		if sawDone {
			done = nil // closed: would wake every time
		}
		if done == nil && wake == nil {
			time.Sleep(time.Second)
			continue
		}
		timer := time.NewTimer(time.Second)
		select {
		case <-done:
			sawDone = true
		case <-wake:
			time.Sleep(readWakeSpacing)
		case <-timer.C:
		}
		timer.Stop()
	}
}

// readWakeSpacing is the least time between reader passes woken by a
// stream producer.
const readWakeSpacing = 50 * time.Millisecond

// streamComplete reports producer completion for the active stream. Callers
// hold br.mutex so stdinDone cannot change underneath the reader.
func (br *browseObj) streamComplete() bool {
	select {
	case <-br.stdinDone:
		return true
	default:
		return false
	}
}

// readLineLength consumes one line without retaining its contents. Long lines
// are read in bufio-sized fragments, keeping memory use bounded by the reader
// buffer rather than by the line length.
func readLineLength(reader *bufio.Reader) (length int64, hasNewline bool, err error) {
	for {
		fragment, readErr := reader.ReadSlice('\n')
		length += int64(len(fragment))

		switch readErr {

		case nil:
			return length, true, nil

		case bufio.ErrBufferFull:
			continue

		case io.EOF:
			return length, false, io.EOF

		default:
			return length, false, readErr
		}
	}
}

// getFileInodeSize returns the size and inode for a filename.
func getFileInodeSize(filename string) (int64, uint64, error) {
	var stat unix.Stat_t

	err := unix.Stat(filename, &stat)
	if err != nil {
		return 0, 0, err
	}

	return stat.Size, stat.Ino, nil
}

// readStdin copies the rest of stdin into a temp file. The caller has
// already read its first byte, so it knows the stream is not empty.
func (br *browseObj) readStdin(fin, fout *os.File) {
	const copyBufSize = 64 * 1024

	buf := make([]byte, copyBufSize)
	if _, err := io.CopyBuffer(fout, fin, buf); err != nil {
		// Surface a truncated stream rather than presenting it as complete.
		br.postMessage("Error reading standard input: "+err.Error(), MSG_RED)
	}
}

// readFromMap reads a line by index using the seek and size maps. Like
// the search scan it reuses per-session scratch buffers rather than allocating
// per line, so it is only safe to call from the main goroutine and the
// returned bytes are valid only until the next call.
//
// Consecutive lines are served from one read-ahead block, so painting a page
// costs a single read rather than one per line.
func (br *browseObj) readFromMap(lineno int) []byte {
	br.mutex.Lock()
	if lineno < 0 || lineno >= br.mapSiz || br.fp == nil {
		br.mutex.Unlock()
		return nil
	}

	seek, size := br.seekMap[lineno], int64(br.sizeMap[lineno])

	// Reader metadata is capped at READBUFSIZ; reject corrupted metadata before
	// using it as a slice length or allocation size.
	if size < 0 || size > READBUFSIZ {
		br.mutex.Unlock()
		return nil
	}

	data, ok := br.readLineBytes(lineno, seek, size)
	br.mutex.Unlock()
	if !ok {
		return nil
	}

	expanded, scratch := expandTabs(data, br.readTabScratch)
	br.readTabScratch = scratch
	return expanded
}

// readLineBytes returns the raw bytes of one line, from the read-ahead block
// when it holds them and from a single-line read otherwise. Callers hold
// br.mutex. The returned bytes alias a scratch buffer and stay valid only
// until the next call.
func (br *browseObj) readLineBytes(lineno int, seek, size int64) ([]byte, bool) {
	if br.readAheadHolds(seek, size) {
		off := seek - br.readAheadOff
		return br.readAheadBuf[off : off+size], true
	}

	// Refill unless this line sits inside a block that already came up
	// short, which means the file is shrinking under us. Re-reading the
	// block for every line would then cost two reads per line instead of
	// falling back to one.
	shortBlock := br.readAheadEnd > br.readAheadOff &&
		br.readAheadSeq == br.fileSeq && br.readAheadGen == br.mapGen &&
		seek >= br.readAheadOff && seek < br.readAheadEnd

	if !shortBlock && br.fillReadAhead(lineno) && br.readAheadHolds(seek, size) {
		off := seek - br.readAheadOff
		return br.readAheadBuf[off : off+size], true
	}

	// Single-line fallback: a short read or an unreadable block.
	if int64(cap(br.readScratch)) < size {
		br.readScratch = make([]byte, size)
	}
	data := br.readScratch[:size]

	n, err := br.fp.ReadAt(data, seek)
	if err != nil && err != io.EOF {
		return nil, false
	}

	return data[:n], true
}

// readAheadHolds reports whether the cached block was read from the current
// file and generation and actually covers [seek, seek+size). Bytes already in
// the file never change except across a readInit, which bumps mapGen, so a
// covered range is still the file's current content.
func (br *browseObj) readAheadHolds(seek, size int64) bool {
	return br.readAheadLen > 0 &&
		br.readAheadSeq == br.fileSeq &&
		br.readAheadGen == br.mapGen &&
		seek >= br.readAheadOff &&
		seek+size <= br.readAheadOff+int64(br.readAheadLen)
}

// fillReadAhead reads a block starting at lineno and covering as many
// following lines as fit in READAHEADSIZ. Callers hold br.mutex.
func (br *browseObj) fillReadAhead(lineno int) bool {
	start := br.seekMap[lineno]
	end := start + int64(br.sizeMap[lineno])

	// Grow the block over following lines. Lines ascend through the file
	// without overlap; stop at anything else rather than cache garbage.
	for next := lineno + 1; next < br.mapSiz; next++ {
		size := int64(br.sizeMap[next])
		if size < 0 || size > READBUFSIZ {
			break
		}

		nextEnd := br.seekMap[next] + size
		if br.seekMap[next] < end || nextEnd-start > READAHEADSIZ {
			break
		}

		end = nextEnd
	}

	// The first line is capped at READBUFSIZ and the run stops at
	// READAHEADSIZ, so one full-size buffer always suffices.
	if cap(br.readAheadBuf) < READAHEADSIZ {
		br.readAheadBuf = make([]byte, READAHEADSIZ)
	}

	// Record the attempt before reading, so a block that comes up short or
	// unreadable is not retried for each of its lines.
	br.readAheadOff = start
	br.readAheadEnd = end
	br.readAheadSeq = br.fileSeq
	br.readAheadGen = br.mapGen
	br.readAheadLen = 0

	n, err := br.fp.ReadAt(br.readAheadBuf[:end-start], start)
	if err != nil && err != io.EOF {
		return false
	}

	br.readAheadLen = n
	return true
}

// vim: set ts=4 sw=4 noet:
