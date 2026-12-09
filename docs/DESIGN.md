# Design

littlepaws starts your shell on a pseudo-terminal and copies every byte through unchanged, both ways. It also plays the shell's output onto a shadow copy of the screen, which tells it where text and the cursor are. Between the shell's writes, it draws the pet into blank cells of the real screen.

```
keys:    real terminal -> littlepaws -> PTY -> zsh, vim, ...    (copied untouched)
output:  zsh, vim, ... -> PTY -> littlepaws -> real terminal    (copied untouched)
                                    |-> shadow screen: where text and the cursor are
                                    '-> pet frames, written only between the shell's writes
```

Text is ground. When the text under the pet goes away, after `clear` for example, the pet falls.

## Injection rules

`internal/overlay` owns these. No other package writes to the terminal.

1. Inject only when the child's output is at ground state, never inside an unfinished escape sequence or UTF-8 character.
2. Erase every pet before forwarding any child byte, so a scroll never carries pet cells into scrollback.
3. One frame is: synchronized update begin, `ESC 7` (save cursor), move, draw, `ESC 8` (restore), end. The terminal restores the cursor and colours itself, so a wrong shadow cannot misplace the user's cursor.
4. The cells renderer draws only into cells the shadow says are blank with the default background. It erases by writing spaces. Where a sprite and text overlap, the text wins.
5. Draw nothing when any of these holds:
   - the alternate screen is on;
   - the child has its own saved cursor outstanding;
   - a scroll region, origin mode or insert mode is set;
   - the child's own synchronized update is open;
   - the cursor is in the last column;
   - output arrived in the last ~50 ms;
   - the row holds anything but ASCII, since wide, combining and ambiguous-width characters are where the shadow and the terminal disagree;
   - the screen has not been fully cleared since littlepaws started or the window was resized. Re-syncing without a clear comes with #8.
6. A pet that is not moving writes zero bytes.

Pets never use the last column, where a character leaves the cursor waiting to wrap.

## Extension points

| Boundary | What it keeps cheap |
|---|---|
| `screen.Screen`: only `internal/screen` imports the emulator. Pet code sees a read-only `Terrain` and events that carry no text. | Swapping the emulator; new screen queries |
| `overlay.Renderer`: draw placements, erase them. The overlay enforces rules 1, 2, 3, 5 and 6 for every renderer. | Other renderers, such as kitty graphics |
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
| Read as content | Never | Changed rows may be matched against triggers built into the binary, and the shell's command marks read (start, finish, exit status) |
| Recognised by shape | Only the hotkey and the one key after it, and mouse reports while play mode is on | Blank or text, per cell |
| Reaches pet code as | Counts and timing | Positions, trigger numbers and exit statuses, never text |
| Held in memory | At most an unfinished mouse report, for milliseconds | The visible screen, as the terminal holds it; no scrollback |
| Stored, logged or sent | Never | Never. littlepaws has no network code. |

Tests hold this line:
- No package imports `net`.
- `internal/screen`, `internal/pet`, `internal/skin` and `internal/input` import neither `os` nor `log`.
- Event and senses types hold no string, byte or rune field.
- `-debug-grid` writes a mask (text, blank, unknown, cursor), never characters.

Reactions to the screen can be turned off with `react = false`.
