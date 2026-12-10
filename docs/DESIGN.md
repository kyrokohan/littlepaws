# Design

littlepaws starts your shell on a pseudo-terminal and copies every byte through unchanged, both ways. It also plays the shell's output onto a shadow copy of the screen, which tells it where text and the cursor are. Between the shell's writes it draws the pet, which may stand in front of text. Before the shell's next bytes go on, it writes the covered text back from the shadow.

```
keys:    real terminal -> littlepaws -> PTY -> zsh, vim, ...    (copied untouched)
output:  zsh, vim, ... -> PTY -> littlepaws -> real terminal    (copied untouched)
                                    |-> shadow screen: where text and the cursor are
                                    '-> pet frames, written only between the shell's writes
```

Text is ground. When the text under the pet goes away, after `clear` for example, the pet falls.

## Injection rules

`internal/overlay` owns these. Its writer goroutine is the only thing that writes to the terminal. The pump hands the child's output to the shadow and queues it; the writer sends it on in frames. The shadow catches up in batches, before each frame at the latest. In a flood of plain text it skips the lines that have already scrolled off.

1. Inject only where the child's output is between sequences, never inside an unfinished escape sequence or UTF-8 character. A frame ends at the last such point. An unfinished sequence waits for its end, for at most one frame interval, and then goes on with the pets put back.
2. Put every pet back before passing on any child byte. So no pet cell scrolls into scrollback, shifts with an insert, or is saved with the main screen when a full-screen app starts.
3. One frame is: synchronized update begin, `ESC 7` (save cursor), put back, `ESC 8` (restore), the child's bytes untouched, `ESC 7`, draw, `ESC 8`, end. The terminal restores the cursor and colours itself, so a wrong shadow cannot misplace the user's cursor. Ours never ends the child's own synchronized update: while the child's is open no end is sent, and when the child ends one inside a frame, ours begins again. When the child's bytes begin with a repeat (`CSI b`), the put-back ends by writing again the character before the cursor, so the terminal repeats the child's character and not ours.
4. A pet may cover any cell the shadow is sure of. When it draws, littlepaws takes from the shadow the bytes that put each covered cell back: a move, the cell's whole style from a reset, its link, and its character. A blank cell is erased, not typed as a space. A wide character is put back whole. The bytes are kept only until the pet is put back.

   A cell is sure when it, and everything left of it on its row, is one code point whose width terminals agree on: a narrow character of the basic plane, or a long-standing wide CJK character. Emoji, joined sequences and combining marks are not sure, nor is anything to their right. Pets pass behind those cells.
5. While pets show, at most one frame goes out per about 8 ms, and the first output after a pause goes out at once. With no pets, the child's bytes go on as they are.
6. Draw nothing new while any of these holds. Pets already drawn are still put back first.
   - the child has saved the cursor on this screen and not restored it (`ESC 7`, `CSI s`, `?1048`);
   - origin mode, insert mode, a line-drawing character set or an open hyperlink is in effect;
   - the cursor is at the right edge, where it may be waiting to wrap;
   - the shadow may not match this screen: the window was resized, or the child used a sequence the emulator does not follow (shift-out line drawing, insert mode, next line, soft reset, the old `?47` screen switch). This ends at the next full clear of that screen. Re-syncing a resize without a clear comes with #8.
7. A pet that is not moving, with no output, writes zero bytes.

Pets never use the last column, where a character leaves the cursor waiting to wrap. At start, littlepaws scrolls the terminal's old screen into scrollback, so the terminal and the blank shadow agree. Pets show on the alternate screen too (vim, less, htop). This relies on the terminal keeping a saved cursor per screen, as Ghostty and xterm do, so frames there leave the shell's alone.

Known limits:
- Where the shadow is wrong, the text put back is wrong until that text is drawn again. The damage stays in cells a pet crossed.
- Styles are written again from what the shadow kept. An attribute the emulator does not keep, such as overline, is lost from a cell a pet crossed.
- The shadow cannot see inline images. A pet crossing one erases the cells it crossed.
- A program that saves the cursor once and restores it several times gets its later restores in the wrong place if a pet drew in between.
- Selecting text under a pet copies the pet's blocks, and a moving pet can clear a selection.

## Extension points

| Boundary | What it keeps cheap |
|---|---|
| `screen.Screen`: only `internal/screen` imports the emulator. Pet code sees a read-only `Terrain` and events that carry no text. | Swapping the emulator; new screen queries |
| `overlay.Renderer`: put back what a pet covers, draw it. The overlay enforces rules 1, 2, 3, 5, 6 and 7 for every renderer. | Other renderers, such as kitty graphics |
| `skin.Skin`: size, feet anchor, an animation per pose, colour variants. Frames are pixels; the renderer makes cells. | More pets and colours, shipped in this repo |
| The brain is a pure step: elapsed time and `Senses` in, pose and motion out. | New behaviours, moods and reactions |
| Pets are a list of plain data, never a singleton. | More than one pet |
| One `Config` struct, filled in `main.go`. No other package reads flags, files or the environment. | A config file |
| `control.Command` values arrive on one channel in the main loop. | Commands from a signal, a hotkey or a socket |
| The relay's input direction is its own goroutine with one write call site. | An input filter for a hotkey and mouse play |

Time is passed in, never read, so the whole pipeline replays from recorded sessions in tests.

## What littlepaws reads

| | Keys you type | What programs print |
|---|---|---|
| Read as content | Never | The cells under a pet are copied, so they can be put back. Changed rows may be matched against triggers built into the binary, and the shell's command marks read (start, finish, exit status) |
| Recognised by shape | Only the hotkey and the one key after it, and mouse reports while play mode is on | Blank, text or unsure, per cell |
| Reaches pet code as | Counts and timing | Positions, trigger numbers and exit statuses, never text |
| Held in memory | At most an unfinished mouse report, for milliseconds | The visible screen, as the terminal holds it, and no scrollback of the main screen. Output on its way: up to 1 MB waiting for your terminal, and up to 64 KB waiting for the shadow, for at most one frame once output stops. The put-back bytes for the cells a pet covers, until the pet is put back. These buffers are reused, not wiped. The emulator library also keeps the window title and working directory last reported, the payload of the last string sequence (a clipboard write, for example, up to 4 MB), up to 4,096 distinct non-ASCII characters it has seen, and up to 10,000 lines scrolled off the alternate screen (#23). |
| Written | To your shell, unchanged | To your terminal, unchanged. Covered text is written again to your terminal, at the cell it came from, and nowhere else. |
| Stored, logged or sent | Never | Never. littlepaws has no network code. |

Tests hold this line:
- No package imports `net`.
- `internal/screen` and `internal/overlay`, the two packages that can see text, import neither `os` nor `log`. The overlay's only way out is the one writer it is handed.
- Nothing outside `internal/overlay` calls `AppendRestore`, which turns cells into put-back bytes.
- `-debug-grid` writes a mask (blank, text, unsure, cursor), never characters.

To come with the code they guard: pet and skin packages that import neither `screen` nor `overlay`, an input filter that imports neither `os` nor `log`, and event types with no string, byte or rune field.

Reactions to the screen can be turned off with `react = false`.
