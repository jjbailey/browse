// runinpty.go
// Run a bash command in a pseudo tty
//
// Copyright (c) 2024-2026 jjb
// All rights reserved.
//
// This source code is licensed under the MIT license found
// in the root directory of this source tree.

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

// lookPathAbs finds name using only the absolute entries of $PATH. Relative
// entries ("." or empty) are skipped, so a binary in the current directory is
// never picked up by accident, yet bash is still found when the CWD is itself
// a PATH directory such as /usr/bin. If $PATH yields nothing, the
// standard system directories are tried as a fallback.
func lookPathAbs(name string) (string, error) {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	// Fall back to standard system directories in case $PATH has no
	// absolute entry containing name (e.g. PATH=/usr/local/bin:.).
	dirs = append(dirs, "/usr/bin", "/bin", "/usr/local/bin")
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		p := filepath.Join(dir, name)
		if err := unix.Access(p, unix.X_OK); err != nil {
			continue
		}
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() {
			return p, nil
		}
	}
	return "", &exec.Error{Name: name, Err: exec.ErrNotFound}
}

// previewAndRun shows cmd as if typed at a shell prompt, runs it in a
// PTY, then restores the display.
func (br *browseObj) previewAndRun(cmd string) {
	moveCursor(br.dispHeight, 1, true)
	fmt.Printf("---\n%s%s%s\n", LINEWRAPON, shellPrompt(), cmd)

	resetScrRegion()
	br.runInPty(cmd)
	br.resizeWindow()
}

// runInPty executes a command in a pseudo-terminal and restores state.
func (br *browseObj) runInPty(cmdbuf string) {
	var err error

	bashPath, err := lookPathAbs("bash")
	if err != nil {
		br.timedMessage("Cannot find bash", MSG_RED)
		return
	}

	cmd := exec.Command(bashPath, "-c", cmdbuf)

	// Set raw mode before starting the child, so a failure here leaves
	// no process to clean up.
	ptySave, err := term.MakeRaw(int(os.Stdout.Fd()))
	if err != nil {
		br.timedMessage(fmt.Sprintf("Failed to set raw mode: %v", err), MSG_RED)
		return
	}

	// Keep catchSignals active while starting the child: caught signals
	// (SIGHUP, SIGQUIT, SIGTERM, SIGWINCH) are reset to SIG_DFL in the
	// child across exec even if browse inherited SIGHUP as SIG_IGN, and
	// browse remains protected while stdout is in raw mode.
	ptmx, err := pty.Start(cmd)
	if err != nil {
		term.Restore(int(os.Stdout.Fd()), ptySave)
		br.timedMessage(fmt.Sprintf("Failed to start pty: %v", err), MSG_RED)
		return
	}

	// need CURSAVE and CURRESTORE before this point
	defer ptmx.Close()

	pty.InheritSize(os.Stdout, ptmx)

	// parent signals - pass ptmx and child to signal handler
	br.ptySignals(ptmx, cmd.Process)
	// If a fatal signal arrived while starting the child, hang it up now
	// that its process group exists.
	br.mutex.Lock()
	signalled := br.exitSignal != nil
	br.mutex.Unlock()
	if signalled {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGHUP)
	}

	inputStop := make(chan struct{})
	var wg sync.WaitGroup

	// Goroutine to copy from tty to ptmx
	wg.Go(func() {
		// Poll makes the forwarding loop cancellable. A blocking Read cannot be
		// interrupted reliably without closing br.tty, which the browser still
		// needs after the command exits.
		pollFds := []unix.PollFd{{
			Fd:     int32(br.tty.Fd()),
			Events: unix.POLLIN,
		}}
		buf := make([]byte, 1)

		for {
			select {
			case <-inputStop:
				return
			default:
			}

			pollFds[0].Revents = 0
			ready, err := unix.Poll(pollFds, 100)
			if err != nil {
				if errors.Is(err, syscall.EINTR) {
					continue
				}
				return
			}
			if ready == 0 {
				continue
			}

			select {
			case <-inputStop:
				return
			default:
			}

			n, err := br.tty.Read(buf)
			if err != nil || n == 0 {
				return
			}

			// Store the last pressed key
			br.lastKey = buf[0]

			// Write to ptmx
			if _, err := ptmx.Write(buf[:n]); err != nil {
				// ptmx may be closed, stop forwarding input
				return
			}
		}
	})

	// Copy from ptmx to stdout
	io.Copy(os.Stdout, ptmx)

	// Wait for command to finish
	cmd.Wait()

	// Stop the PTY input forwarder before changing terminal modes. This keeps
	// its completion separate from the continuation key read below.
	close(inputStop)
	wg.Wait()

	// Restore terminal and reset window size BEFORE waiting for input
	term.Restore(int(os.Stdout.Fd()), ptySave)
	pty.InheritSize(os.Stdout, ptmx)
	if h, w, err := pty.Getsize(ptmx); err == nil && h > 1 && w > 0 {
		br.dispHeight, br.dispWidth = h, w
		br.dispRows = br.dispHeight - 1
	}

	// a fatal signal during the command: exit now, not after a key press
	br.exitIfSignalled()

	// Discard input queued while the command was shutting down, then wait for
	// a key read that belongs only to the continuation prompt.
	_ = unix.IoctlSetInt(int(br.tty.Fd()), unix.TCFLSH, unix.TCIFLUSH)
	moveCursor(br.dispHeight, 1, true)
	fmt.Printf(MSG_GREEN + " Press any key to continue... " + VIDOFF)

	waitFds := []unix.PollFd{{
		Fd:     int32(br.tty.Fd()),
		Events: unix.POLLIN,
	}}
	buf := make([]byte, 1)
	for {
		// poll with a timeout, so a fatal signal is acted on promptly
		br.exitIfSignalled()
		waitFds[0].Revents = 0
		ready, err := unix.Poll(waitFds, 100)
		if errors.Is(err, syscall.EINTR) || err == nil && ready == 0 {
			continue
		}
		if err != nil || waitFds[0].Revents&unix.POLLIN == 0 {
			break
		}

		n, err := br.tty.Read(buf)
		if n > 0 {
			br.lastKey = buf[0]
			break
		}
		if err == nil || errors.Is(err, io.EOF) ||
			errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
			continue
		}
		break
	}

	fmt.Print(LINEWRAPOFF)
	br.catchSignals()
}

// ptySignals configures signal handling while child runs on ptmx.
func (br *browseObj) ptySignals(ptmx *os.File, child *os.Process) {
	if sigChan != nil {
		signal.Stop(sigChan)
		close(sigChan)
		sigChan = nil
	}

	sigChan = make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGWINCH, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	signal.Ignore(syscall.SIGALRM, syscall.SIGURG)

	sc := sigChan

	go func() {
		defer signal.Stop(sc)

		for sig := range sc {
			switch sig {

			case syscall.SIGWINCH:
				// Only handle SIGWINCH if we have a valid ptmx
				if ptmx != nil {
					pty.InheritSize(os.Stdout, ptmx)
				}

			case syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM:
				// The command's terminal is going away: hang it up, as
				// closing ptmx on exit would, so its output stops. The
				// main goroutine exits once the command has finished,
				// and nothing else writes the terminal meanwhile.
				if child != nil {
					// pty.Start makes the command a session and
					// process group leader; signal its whole group.
					syscall.Kill(-child.Pid, syscall.SIGHUP)
				}
				br.requestExit(sig)
			}
		}
	}()
}

// vim: set ts=4 sw=4 noet:
