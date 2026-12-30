# browse

**browse** is an interactive pager for navigating collections of files rather
than only a single file at a time.

In contrast to conventional pagers, **browse** allows the current file set to
be suspended temporarily while a different set of files is examined, and then
restored at the prior location. This recursive model supports investigation of
logs, search results, source trees, and related materials without discarding
context.

Conceptually, the program may be understood as combining the behavior of
`less` with a stack-based file navigation model similar to `pushd`/`popd`.

## Overview

- Supports examination of multiple files within a single workflow.
- Allows temporary transition to a new file set and later return to the prior
  position.
- Accepts command output from pipelines as browsable input.
- Provides keyboard-driven navigation, search, shell access, and history.
- Preserves context during analysis of logs, source code, and generated output.

## Features

### Navigation

- Forward and reverse paging.
- Continuous scrolling in both directions.
- Horizontal scrolling for wide lines.
- Jump to line numbers and character positions.
- Mark pages and return to them.
- Follow and tail modes for changing files.

### Search and Exploration

- Forward and reverse regex and fixed-string search.
- Case-sensitive and case-insensitive search.
- Pattern highlighting.
- Search pattern history.
- Run `grep` on the current file in a nested browse session.

### Multi-File Operation

- Browse multiple files from the command line.
- Browse standard input as a temporary file.
- Open nested file sets with `B`.
- Return from nested file sets with `x` or `X`.
- Rewind the active file list with `Ctrl+R`.
- Show the current remaining file list with `a`.
- Show the suspended browse stack with `A`.

### Additional Facilities

- File and directory completion.
- Shell escape with command completion.
- Persistent file, directory, search, and shell histories.
- Session saving and restoration.
- Transparent browsing of compressed files.
- Wrap long lines of the current file in a nested browse session.
- Built-in help screen.

## Continuous Scrolling and Following

**browse** supports continuous scrolling and file following:

- Continuous scrolling moves upward or downward until interrupted. Use `d` to
  scroll toward EOF and `u` to scroll toward SOF.
- When continuous scrolling reaches EOF, **browse** enters follow mode and
  displays lines appended to the file.
- The tail command jumps to EOF and follows subsequent output from that point.
- The cursor indicates whether follow mode is active. In follow mode, the
  cursor is in the lower-left corner; otherwise, it is in the upper-left
  corner.

## Usage

Browse one or more files:

```bash
browse file1.log file2.log file3.log
```

Browse shell-expanded globs:

```bash
browse *.go
```

Browse results from a pipeline:

```bash
grep -rl timeout /var/log | browse
```

Restore the last saved session:

```bash
browse
```

Start with an initial search pattern:

```bash
browse -p ERROR app.log
```

View files with long lines wrapped to the screen width, numbered by original
line:

```bash
browse -w -n notes.txt
```

## Command Line Options

```bash
browse [-fFiInvw?] [-p pattern] [-t title] [filename...]
```

| Option                 | Function                                      |
| ---------------------- | --------------------------------------------- |
| `-f`, `--follow`       | Follow file changes while still browsing      |
| `-F`, `--tail`         | Follow file changes like `tail -f`            |
| `-i`, `--ignore-case`  | Search ignores case                           |
| `-I`, `--fixed-string` | Search literal strings                        |
| `-n`, `--numbers`      | Start with line numbers turned on             |
| `-p`, `--pattern`      | Initial search pattern                        |
| `-t`, `--title`        | Page title, default filename, blank for stdin |
| `-v`, `--version`      | Print browse version number                   |
| `-w`, `--wrap`         | Wrap long lines to the screen width           |
| `-?`, `--help`         | Print browse command line options             |

## Keyboard Shortcuts

### Navigation Keys

| Key                           | Function                                    |
| ----------------------------- | ------------------------------------------- |
| `f`, `Page Down`, `Space`     | Page down toward EOF                        |
| `b`, `Page Up`                | Page up toward SOF                          |
| `Ctrl+F`, `Ctrl+D`, `z`       | Scroll half page down toward EOF            |
| `Ctrl+B`, `Ctrl+U`, `Z`       | Scroll half page up toward SOF              |
| `+`, `Right`, `Enter`         | Scroll one line toward EOF                  |
| `-`, `Left`                   | Scroll one line toward SOF                  |
| `d`, `Down`                   | Continuous scroll toward EOF, follow at EOF |
| `u`, `Up`                     | Continuous scroll toward SOF, stop at SOF   |
| `>`, `Tab`, `Ctrl+Right`      | Scroll right                                |
| `<`, `Backspace`, `Ctrl+Left` | Scroll left                                 |
| `^`                           | Scroll to column 1                          |
| `$`                           | Scroll to end of line                       |
| `e`, `End`                    | Jump to EOF, follow at EOF                  |
| `t`                           | Jump to EOF, tail at EOF                    |
| `j`                           | Jump to line number                         |
| `J`                           | Jump to character position                  |
| `0`, `Home`                   | Jump to start of file, column 1             |
| `G`                           | Jump to end of file                         |
| `m`                           | Mark current page with number 1-9           |
| `M`                           | Show marks and their line numbers           |
| `1`-`9`                       | Jump to mark                                |

### Search

| Key | Function                                                          |
| --- | ----------------------------------------------------------------- |
| `/` | Regex search forward                                              |
| `?` | Regex search reverse                                              |
| `n` | Repeat search in current direction                                |
| `N` | Repeat search in opposite direction                               |
| `i` | Toggle case-sensitive or case-insensitive search                  |
| `I` | Toggle regex or fixed-string search                               |
| `V` | Toggle inverted matching (`grep -v`) for `&`                      |
| `p` | Print current search pattern                                      |
| `P` | Clear search pattern                                              |
| `&` | Run `grep -P` on current file for search pattern in a new session |

- When ignore-case search is enabled, `&` adds the `-i` flag to `grep`.
- When line numbering is enabled, `&` adds the `-n` flag to `grep`.
- When fixed-string search is enabled, `&` runs `grep -F` instead of `grep -P`.
- When inverted matching is enabled, `&` adds the `-v` flag to `grep` to show
  lines that do not match. It does not change `/`, `?`, `n`, or `N`.

Press `Ctrl-C` to cancel a search that is taking too long on a large file.

### External Commands

Some commands use external programs:

- `&` uses `grep -P` for regex searches, so the installed `grep` must support
  `-P` (commonly GNU grep built with PCRE support). Fixed-string mode uses
  `grep -F` instead.
- `!`, `&`, and `W` run commands through `bash`, which must be available in
  `PATH`.

Compressed-file decompressor requirements are listed in
[Browsing Compressed Files](#browsing-compressed-files).

### Files, Lists, and Session Control

| Key      | Function                                        |
| -------- | ----------------------------------------------- |
| `B`      | Browse another file or file set                 |
| `R`      | Re-read the current file from disk              |
| `Ctrl+R` | Rewind the current browse list                  |
| `a`      | Print filenames in the current browse list      |
| `A`      | Print the suspended browse stack                |
| `q`      | Quit current file, save session, continue list  |
| `Q`      | Quit current file without saving, continue list |
| `x`      | Exit current list, save session                 |
| `X`      | Exit current list without saving session        |
| `Ctrl+X` | Exit all nested lists and quit, save session    |
| `Ctrl+Y` | Exit all nested lists and quit, without saving  |

### Miscellaneous

| Key                | Function                                         |
| ------------------ | ------------------------------------------------ |
| `#`                | Toggle line numbers                              |
| `%`, `=`, `Ctrl+G` | Show file position                               |
| `!`                | Run a shell command                              |
| `W`                | Wrap long lines of current file in a new session |
| `c`                | Print current working directory                  |
| `C`                | Change working directory                         |
| `h`                | Show the help screen                             |
| `H`                | Show the man page                                |

## Working With Files

### Opening File Sets

Press `B` to open a new file or file set. The prompt accepts one or more file
names, shell globs such as `*.go`, quoted filenames containing spaces, and
history entries. Double-quoted names preserve apostrophes; use `\"` and `\\`
for literal double quotes and backslashes within double quotes. The prompt also
expands special symbols such as `%` for the current file and `~` for the home
directory.

When a file set is opened with `B`, **browse** temporarily suspends the current
list. After the nested list is finished, **browse** resumes the previous list
at the prior location.

Entering `-` or `#` at the `B` prompt reopens the previous file from file
history.

### Search Wraparound

Searches wrap automatically. If `/` reaches EOF without a match, **browse**
continues from SOF and reports `Resuming search from SOF`. If `?` reaches SOF
without a match, it continues from EOF and reports `Resuming search from EOF`.

### Showing the Current List

Press `a` to display the current file and any remaining files in the active
list. For example, if the session began with:

```bash
browse file1 file2 file3
```

and `file2` is currently displayed, pressing `a` shows `file2` and `file3`.

### Showing the Browse Stack

Press `A` to display the current file together with suspended parent files. The
most immediately resumable parent is listed first; for example, while viewing
`file3` after opening `file2` from `file1`, browse shows `[file3] file2 file1`.

### Wrapping Long Lines

Press `W` to view the current file with long lines wrapped to the screen
width in a new session. The file itself is not changed. Lines are split at
whitespace, and a word too long for the screen is left whole. Wrapped lines
keep the indentation of the line they came from, and spacing within a line
is left as it is. The current search pattern carries over to the new session.

When line numbering is enabled, each line keeps its line number from the
original file. Wrapped lines are not numbered and line up under the text.

To start with wrapped lines, use `-w` on the command line. It applies to every
file browsed in the session, including compressed files, standard input, and
files opened later with `B`. With `-n`, the original line numbers are part of
the wrapped text, so `#` is not needed.

Wrapped files are followed like any other file, so `-f -w` and `-F -w` work on
growing logs. New lines appended after opening are wrapped once complete. An
incomplete line already present when the file is opened is shown and updated
as it grows. If the file is truncated or replaced, as in log rotation, the
view starts over with the new contents, as it does without `-w`. Other changes,
such as edits to lines already shown, appear only when the file is opened again.

**browse** displays the title with an orange background when in wrap mode.

### Re-Reading Files

Press `R` to re-read the current file from disk. This is useful when a file
is rewritten in place, replaced, truncated, or otherwise modified in a way
not fully captured by automatic file tracking.

For example:

```bash
mv log log.old
app > log
```

When the current file is moved away or removed, **browse** continues reading
from the already open file descriptor and reports the rescue path in use. If a
new file appears at the original path, press `R` to return to that path and
rebuild the browse state from disk. If the original path is replaced with a
different file, **browse** detects the inode change and automatically reopens
the path. If the file is truncated, **browse** clears the old offsets, prints
`File truncated`, and begins reading the shortened file from the beginning.

### Recovering a Deleted File

Removing a file does not immediately destroy its contents while a process still
holds it open. When the file being browsed is removed, **browse** duplicates
its open descriptor and continues reading, so the file remains readable and can
still be followed.

**browse** reports the descriptor from which the file was rescued:

```text
File removed: recover from /proc/6620/fd/7
```

That path belongs to the **browse** process itself rather than to the invoking
shell, so it remains valid for shell escapes started with `!`. The displayed
filename also becomes the rescue path, which means `%` expands to it and the
contents can be written back to disk:

```bash
!cp % ~/recovered.log
```

Recovery must occur while the file is still open. **browse** closes the rescued
descriptor when you move to another file or leave the session, and the contents
are no longer recoverable after that. A saved session records the original
path, which can be restored if a file is later created there.

If a new file later appears at the original path, **browse** reports
`File removed: press R to re-read`, leaving the timing of the switch to the
user.

### Rewinding Lists

Press `Ctrl+R` to rewind the active browse list. This returns to the first file
in the current list, including a nested list opened with `B`, without
rewinding any parent list.

### Browsing Compressed Files

**browse** detects compressed files by their magic bytes and decompresses them
transparently. A compressed file may be opened in the same manner as any other
file, either from the command line or with `B` inside an existing session.

Supported formats:

| Format   | Requires     |
| -------- | ------------ |
| gzip     | `gzip`       |
| bzip2    | `bzip2`      |
| xz       | `xz`         |
| zstd     | `zstd`       |
| zip      | `funzip`     |
| lz4      | `lz4`        |
| 7z       | `7z`         |
| compress | `uncompress` |

If the required decompressor is not installed, **browse** displays an error and
skips the file rather than attempting to render raw binary data.

The original compressed filename is recorded in the file history and session
file, so it can be reopened later from the `B` prompt or during a subsequent
launch.

`Ctrl+R` rewinds the current file list, including when the current file is
compressed. `R` decompresses the current file again.

### Changing Directory

Press `C` to change the current working directory. The prompt accepts `~`, `-`,
and `~-`, quoted directory names, and `%` for the parent directory of the
current file. Directory completion includes entries from `CDPATH`.

## Symbol Expansions

Special symbols are expanded in specific prompts; not every symbol is available
in every context:

| Symbol | Expands To                                                |
| ------ | --------------------------------------------------------- |
| `!`    | Last shell command                                        |
| `%`    | Current file name; parent directory of file in `C` prompt |
| `&`    | Current search pattern                                    |
| `~`    | Home directory                                            |
| `-`    | Previous file or previous directory                       |

All listed symbols can be escaped with a preceding backslash to prevent
expansion.

## Configuration and History

**browse** stores configuration and history in:

```text
~/.browse/
```

The session file is:

```text
~/.browse/browserc
```

When installed, the same program is also available through the `br` command.

Launching `browse` with no filenames attempts to restore that saved session. If
no saved session is available, **browse** prints the usage message and exits.

Stored session data includes:

- Current file name.
- First line on the page.
- Search pattern.
- Marks.
- Page title.
- Search case-sensitivity mode.
- Fixed-string search mode.
- Search direction.
- Inverted matching for `grep` (`&`).

History files are maintained for common workflows, with behavior similar to
Bash history:

- **Shell commands** (`!` key): Every shell command is recorded and can be
  recalled, edited, and rerun.
- **Directory history** (`C` key): Recently visited directories are recorded
  for efficient navigation across large projects.
- **File history** (`B` prompt): Browsed files are saved as full pathnames and
  remain available in current and future sessions.
- **Search patterns** (`/` and `?` prompts): Regex and text search patterns are
  saved so they can be repeated or revisited without retyping them.

History files:

- `~/.browse/browse_dirs` - directory history.
- `~/.browse/browse_files` - file browsing history.
- `~/.browse/browse_search` - search pattern history.
- `~/.browse/browse_shell` - shell command history.

## Signals

**browse** exits on `SIGHUP`, `SIGQUIT`, or `SIGTERM`. Before the terminal is
restored, the signal name (for example `hangup`) is shown on the status line
and the page scrolls up one line, so the title line and the message stay on
screen above the shell prompt. Temporary files are removed; the session is not
saved.

If a `!` shell command is running when the signal arrives, the command is hung
up first and **browse** exits once it finishes. If **browse** cannot exit
promptly (for example, while waiting at a prompt), it exits on its own after
about two seconds.

A window resize (`SIGWINCH`) redraws the current page.

## Limitations

- Xterm-specific behavior.
- Displayed lines are clipped to screen width, with horizontal scrolling
  available for wider lines.
- Unwrapped lines are capped at 4 KiB. Wrapping reads at most 1 MiB of
  each original line; each resulting displayed line is also capped at 4 KiB.
- Tabs are converted to spaces.
- Non-printable characters may display poorly.
- Terminal title handling may vary by environment.

## License

MIT License - see LICENSE file for details.
