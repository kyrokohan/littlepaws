# Design

littlepaws starts your shell on a pseudo-terminal and copies every byte through unchanged, both ways, with two exceptions on the way in: the terminal's answers to littlepaws' own question about where the cursor is, and littlepaws' own hotkey. It keeps both. It also plays the shell's output onto a shadow copy of the screen, which tells it where text and the cursor are. Between the shell's writes it draws the pet, which may stand in front of text, and a small `lp` badge at the top right. Before the shell's next bytes go on, it writes the covered text back from the shadow.

```
keys:    real terminal -> littlepaws -> PTY -> zsh, vim, ...    (copied untouched, less the answers to littlepaws' own cursor question and its hotkey)
output:  zsh, vim, ... -> PTY -> littlepaws -> real terminal    (copied untouched)
                                    |-> shadow screen: where text and the cursor are
                                    '-> pet frames, written only between the shell's writes
```

Text is ground. When the text under the pet goes away, after `clear` for example, the pet startles and falls.

## Injection rules

`internal/overlay` owns these. Its writer goroutine is the only thing that writes to the terminal. The pump hands the child's output to the shadow and queues it; the writer sends it on in frames. The shadow catches up in batches, before each frame at the latest. In a flood of plain text it skips the lines that have already scrolled off.

1. Inject only where the child's output is between sequences, never inside an unfinished escape sequence or UTF-8 character. A frame ends at the last such point. An unfinished sequence waits for its end, for at most one frame interval, and then goes on with the pets put back.
2. Put every pet back before passing on any child byte. So no pet cell scrolls into scrollback, shifts with an insert, or is saved with the main screen when a full-screen app starts.
3. One frame is: synchronized update begin, `ESC 7` (save cursor), put back, `ESC 8` (restore), the child's bytes untouched, `ESC 7`, draw, `ESC 8`, end. The terminal restores the cursor and colours itself, so a wrong shadow cannot misplace the user's cursor. Ours never ends the child's own synchronized update: while the child's is open no end is sent, and when the child ends one inside a frame, ours begins again. When the child's bytes begin with a repeat (`CSI b`), the put-back ends by writing again the character before the cursor, so the terminal repeats the child's character and not ours.
4. A pet may cover any cell the shadow is sure of. When it draws, littlepaws takes from the shadow the bytes that put each covered cell back: a move, the cell's whole style from a reset, its link, and its character. A blank cell is erased, not typed as a space. A wide character is put back whole. The bytes are kept only until the pet is put back.

   A cell is sure when it, and everything left of it on its row, is one code point whose width terminals agree on: a narrow character of the basic plane, or a long-standing wide CJK character. Emoji, joined sequences and combining marks are not sure, nor is anything to their right. Pets pass behind those cells.
5. While a pet or the badge is drawn, at most one frame goes out per about 8 ms, and the first output after a pause goes out at once. The badge stays while the pets are hidden (`littlepaws shoo`), so output is framed then too. With nothing drawn, as while rule 6 holds, the child's bytes go on as they are. `-bare` is the plain relay.
6. Draw nothing new, pet or badge, while any of these holds. What is already drawn is still put back first.
   - the child has saved the cursor on this screen and not restored it (`ESC 7`, `CSI s`, `?1048`);
   - origin mode, insert mode, a line-drawing character set or an open hyperlink is in effect;
   - the cursor is at the right edge, where it may be waiting to wrap;
   - the shadow may not match this screen: the terminal's cursor is on another row than the shadow's (rule 8), or the child used a sequence the emulator does not follow (shift-out line drawing, insert mode, next line, soft reset, the old `?47` screen switch, the UK character set). This ends at the next full clear of that screen;
   - the window was resized: until rule 9 has this screen again, and for a quarter of a second after the last resize.
7. With no pet moving and no output, littlepaws writes zero bytes, and sleeps until the next output, command or end of a pet's rest. With the pets hidden it sleeps until the next output or command. Output wakes it at most 12 times a second. The one exception is rule 9's request after a resize: four bytes, once.
8. Ask where the cursor is. A terminal can change its screen without telling any program: Cmd+K in Ghostty deletes the rows above the cursor. So a frame that draws a pet or the badge ends with a cursor position request (`CSI 6 n`) when it leaves none of the child's output waiting, no request of littlepaws' is unanswered, and it carries no output or the first output after a pause. A still pet and a flood ask nothing. The answer is used only if nothing was written since the request. Rule 9 sends one more, alone, after a resize.
   - The same row as the shadow's: nothing happens.
   - The top row, with the shadow's cursor lower and the column as expected: the terminal cleared to the cursor. The shadow drops the rows above its cursor. The next frame writes the shadow's text into every cell a pet or the badge touched since the last matching answer, and into the cells the terminal moved those to.
   - Any other row: rule 6.

   The answer arrives with your keys. `internal/input` takes it out, and otherwise only the hotkey (How pets behave). It keeps the order in which littlepaws and the child asked, and passes the child's own answers on untouched. While no answer is awaited it looks at input only for the hotkey. A terminal that never answers is asked once.
9. Forget the screen after a resize. A terminal wraps its lines again and moves its rows when the window changes size, before any program hears of it, and does not say how. So what was drawn then is not put back, where other text may now be, and the shadow starts again from a point where its cursor is the terminal's:
   - the child's first cursor position (`CSI H` or `CSI f`) after the resize, which a full-screen program sends when it paints again; or
   - the terminal's answer to a cursor position request, sent alone once the window has kept its size for a quarter of a second and the child has been quiet. The shadow's cursor moves to the answer. It is used only if nothing was written since the request and it is not in the last two columns.

   From that point every cell is unsure until the child writes or erases it, so pets and the badge come back where the screen has been drawn since. A screen that was fully cleared since the resize and is still blank stays known. A screen that was not showing at the resize starts again when it shows.

Pets and the badge never use the last column, where a character leaves the cursor waiting to wrap. At start, littlepaws scrolls the terminal's old screen into scrollback, so the terminal and the blank shadow agree. Pets show on the alternate screen too (vim, less, htop). This relies on the terminal keeping a saved cursor per screen, as Ghostty and xterm do, so frames there leave the shell's alone.

Known limits:
- Where the shadow is wrong, the text put back is wrong until that text is drawn again. The damage stays in cells a pet crossed.
- Styles are written again from what the shadow kept. An attribute the emulator does not keep, such as overline, is lost from a cell a pet crossed.
- The shadow cannot see inline images. A pet crossing one erases the cells it crossed.
- A program that saves the cursor once and restores it several times gets its later restores in the wrong place if a pet drew in between.
- Selecting text under a pet copies the pet's blocks, and a moving pet can clear a selection.
- A terminal can change its screen by itself. littlepaws catches a clear to the cursor (Cmd+K in Ghostty). For about a frame a pet may put back old text, which is then repaired. Not caught: a clear while the pet is still, followed by a whole line of output before any key is echoed, and a clear while output is pouring. Pets then hide until the next full clear, and a leftover can stay until it scrolls off.
- A sequence the emulator does not follow hides the pets until the next full clear (rule 6). A few it follows wrongly in small ways: a link whose address holds `;` is lost from a cell a pet crossed, and a repeat (`CSI b`) of a non-ASCII character is put back as the ASCII one before it.
- For a few milliseconds after each request, a key with the shape of the answer (a modified F3 in the old encoding) is taken for it.
- What was drawn when the window changed size stays where the terminal moved it, until that text is drawn again or scrolls off: at most one pet and one `lp` for each resize. If its row scrolled off the top, it is in scrollback.
- After a resize at a shell prompt, pets and the badge return on the rows printed since. Until the old rows have scrolled off, the badge sits below them. A line printed over an old row is known only as far as it reaches, so on a screen that is not full they may stay away until it fills, unless the shell erases its prompt's row.

## How pets stand

Positions are whole columns across and half rows down, the pixels of a half-block character.

- A pet lands on the top edge of a row where a column under its feet holds text with a blank cell above it, or on the bottom edge of the window.
- Once standing, it stays while text is under a foot. Text that scrolls runs under it, like a treadmill. With nothing under its feet it falls.
- A falling or jumping pet passes in front of text, which is put back behind it (rule 4).
- It rests where it can be drawn whole, off the cursor's row, covering the fewest cells of text, and where no other pet is. On a full screen it covers text.
- It jumps up at most three times its own height, and down from any height. Text higher up is out of its reach.
- It never stands above the top row, in the last column, or on a cell the shadow is unsure of.

Known limit: a space with a background colour counts as text. In a program that paints every cell, a pet has only the bottom edge.

## How pets behave

Each pet has a mind, stepped with the time gone by and what it senses: the terrain, whether the terrain or the cursor changed since its last step, and how many times keys went to the shell. It never learns which keys.

- It falls in from the top, lands and rests.
- After a rest of a few seconds it jumps to a better spot in reach, or strolls a few columns along its ground.
- At rest it stands, sits after a few seconds, and loafs after a few more. One rest in four is a nap of half a minute or more.
- A sitting or loafing pet does not move, so it writes nothing (rule 7).
- It is curious. When a key comes or the screen changes after ten seconds with neither, a resting pet stands up, faces the cursor, and moves on a few seconds later.
- It gets sleepy. After a minute and a half with no key and no change it stays where it is, loafing, until there is one. A sleepy pet writes nothing (rule 7).
- It crouches before a jump and as it lands.
- When the text under it goes, as after `clear`, it startles for a moment, in place, and then falls.
- Its choices come from a seed set at start.
- When you type with the cursor on its rows and a few columns away, it leaves: to a spot off the cursor's row, or along the ground away from the cursor.
- Pets are stepped 12 times a second while one moves or output arrives.
- `littlepaws shoo`, run inside littlepaws, hides the pets; run again, it shows them where they were. Hidden, they do not age. It signals the littlepaws named in its environment, after checking that the process is one.
- `Ctrl-]` is the hotkey, in every program. The config file can name another key, `Ctrl` with a letter, or none. Pressed alone, the hotkey waits for the next key:
  - `s` hides the pets, or shows them again where they were, as `littlepaws shoo` does;
  - `p` pets the cat, which shows a heart over its head for a moment;
  - the hotkey again sends one to the program;
  - any other key goes to the program after the hotkey, both unchanged.
- The hotkey is known in three encodings: the plain byte, and the two a terminal sends when a program asks for fuller key reports (for `Ctrl-]`, `CSI 93 ; 5 u` and `CSI 27 ; 5 ; 93 ~`).
- A shell can mark where a command starts and where it ends, with its exit status (`OSC 133 ; C` and `OSC 133 ; D ; status`). `eval "$(littlepaws init zsh)"` in `~/.zshrc` makes zsh send both, inside littlepaws only. The pet reacts to a marked command:
  - one that fails, with a status other than 0, makes a pet on the ground flinch: startled, in place, for a moment;
  - one that ran five seconds or more and ends with 0 makes a resting pet hop.
- When a listed word newly shows on the main screen, a resting pet pounces: it jumps at the word, and stands on it if it can, or falls to the ground below. A word too high to reach it only looks at. It pounces at most once in ten seconds. The words are `error`, `fail`, `panic`, `mouse`, `bird` and `fish`, in any case, inside longer words too.
- `react = false` in the config file turns reactions off.

Known limits:
- A pet with no spot off the cursor's row and no room to walk stays where it is.
- A pet sees the screen change only as cells turning blank, text or unsure, or as the cursor moving. Text that changes in place, such as a clock, neither wakes a sleepy pet nor makes it curious.
- `shoo` reaches only the littlepaws named in its environment: not through ssh, or a shell started without that variable.
- The hotkey counts only when it arrives alone, as a typed key does. Inside a paste, or typed so fast that it arrives with the next key, it goes to the program.
- A program can ask the terminal for other key encodings, with lock keys or key releases. There the hotkey is not recognised and goes to the program; `littlepaws shoo` still works.
- One press of the hotkey reaches a program only with the next key. Press it twice.
- `Ctrl` with `h`, `i`, `j` or `m` cannot be the hotkey: a terminal sends the same bytes for Backspace, Tab and Enter.
- The marks go on to the terminal unchanged, like every byte. In Ghostty these two leave Cmd+K as it is (rule 8). The prompt marks, `A` and `B`, would change it: at a marked prompt Ghostty clears the whole screen itself and sends Ctrl-L to the shell. littlepaws never sends them, and that path is not tested.
- No marks, no command reactions: a shell without the line, a shell on another host, and a shell inside tmux, which keeps the marks.
- An interrupted command ends with status 130, a failure to the pet. Leaving a program you sat in for a while, such as an editor, is a long command ending.
- What happens while the pets are hidden is not reacted to.
- Words are counted at each look at the screen, at most 12 times a second, and a pet hears of a word when its count goes up. A word that scrolls off as another arrives is missed, and one that only passes in a flood is never seen.
- The cursor's row and full-screen programs are not compared. What you type is compared once you press Enter.

## The badge

A two-letter `lp` at the top right shows that littlepaws is on: orange while the pets show, whatever the cat's colour, and grey while they are hidden.

- It is two cells, drawn as a pet's are, so every injection rule holds for it.
- It sits in the two cells before the last column, on the topmost row where both are blank and neither is the cursor's. With no such row it sits on the topmost row where both are sure, and covers text there.
- It is placed at each look at the screen, at most 12 times a second.
- A pet passes in front of it.
- While the pets are hidden, littlepaws still frames output around the badge and still asks where the cursor is (rules 5 and 8).

Known limits:
- Text that reaches it is covered until the next look, at most a twelfth of a second.
- While rule 6 holds, the badge is not drawn, and cannot say why.
- On a background a program painted, its two cells show the terminal's own background.
- Copying the badge's row copies `lp` with it.
- Its letters are ASCII, which a character set can redraw. Rule 6 covers line drawing and shift-out; a set reached by a single shift, or through G2 or G3, is not followed.

## Starting and leaving

- littlepaws refuses to start inside itself: when `LITTLEPAWS_PID`, which it sets for its shell, names a littlepaws that is running.
- When the shell exits, or littlepaws gets SIGHUP or SIGTERM and hangs up on the shell, it puts the pets back, ends a synchronized update left open, leaves the alternate screen if a program left it on, resets the style, shows the cursor, and then gives the terminal its settings back. It leaves with the shell's exit status.
- If littlepaws' own code fails, it stops drawing and the shell runs on, as under `-bare`. The pets are put back where they still can be. The error is printed when the shell exits.
- `ssh host` inside littlepaws needs nothing on the host.
- `littlepaws init zsh` prints the lines that mark commands, and leaves. They do nothing in a shell that is not inside littlepaws.

Known limits:
- A tmux server keeps the `LITTLEPAWS_PID` it was started with. A pane that names a littlepaws still running elsewhere is refused, and `shoo` there reaches that one. `set -ga update-environment LITTLEPAWS_PID` in `tmux.conf` gives new panes the name from the terminal tmux was last attached from.
- Inside tmux, programs draw lines with shift-out and move with `ESC E`, so pets hide in them until the next full clear (rule 6).
- SIGKILL ends littlepaws at once: the pets and the terminal's raw mode stay until `reset`. So do SIGINT and SIGQUIT sent to littlepaws itself.
- Mouse reporting, bracketed paste and keyboard modes that a killed program left on are not reset.
- A shell that ignores the hang-up keeps littlepaws waiting.
- A failure while a frame is being built can leave a pet on screen until that text is drawn again.

## How pets look

A skin is a set of pictures, one for each frame of each pose, all the same size: W columns by H half rows. A pixel is one column by one half row, so a cell holds two, drawn with a half-block character.

- The art is text in the source of `internal/skin`: a letter is a pixel and a dot is see-through. Each skin maps its letters to fixed xterm-256 colours, 16 to 255, which no theme changes.
- A pet's feet are a centred span of columns on its bottom edge, so a frame facing left, which is the mirror of the one facing right, stands on the same columns.
- Poses: idle, walk, jump, fall, land, sit, sleep, startled.
- A frame's bottom edge is the pet's feet. In the air they may be half a row off the grid: the picture then sits one pixel lower and spans one more row.
- A cell with one pixel of the pet is a half block on the terminal's own background, so that cell loses its character while the pet is there. A cell with no pixel is not drawn, and its text shows.
- A walking pet shows the walk frame of its column, so its legs follow distance, and it faces the way it moves.
- The cat comes in two sizes, 3 rows tall (the default) and 4, and in five colours: orange (the default), black, grey, white and calico. A colour is another palette over the same art: the art marks where the calico's patches go, and the other coats colour those cells as the rest of their coat. The config file picks both; `-size` picks the size for one run.
- The heart over a petted cat is one character, `♥`, in the pink of its nose, on the terminal's own background.
- Terminal.app is not supported. littlepaws runs there, and glonk draws the pets in whole cells, but nothing is checked or fixed for it.
- `littlepaws -poses` prints every frame of every colour and size, under its name.

## Config

- littlepaws reads one file, once, at start, and never writes it: `$XDG_CONFIG_HOME/littlepaws/config.toml`, or `~/.config/littlepaws/config.toml` when that variable is not set to an absolute path. The README lists its keys.
- The file is a small, strict part of TOML, read by hand, so any TOML reader can read the same file: comments, `key = value` lines whose value is a quoted string with no `\` in it, a whole number, or `true` or `false`, and `[[pet]]` tables.
- `[[pet]]` is a list, so a second pet later is a second table. For now one is taken.
- A flag wins over the file.
- A bad file never stops the shell. A file that cannot be read this way, or that holds a key or a value littlepaws does not know, changes nothing: littlepaws says so in one line at start, and again when it leaves, and runs with the defaults.
- Pets and colours ship in this repo. The file picks among them and cannot add one.

## Extension points

| Boundary | What it keeps cheap |
|---|---|
| `screen.Screen`: only `internal/screen` imports the emulator. Pet code sees `pet.Terrain`, a copy of the screen as blank, text or unsure per cell with the cursor's cell, and events that carry no text. | Swapping the emulator; new screen queries |
| The overlay is handed `overlay.Cell` values, a glyph in two colours at a cell, and puts back what they cover. It enforces every injection rule whatever the cells are. With one renderer there is no interface yet. | A second renderer, such as kitty graphics |
| `skin.Skin`: the size of its frames, its feet, and its frames by pose, facing either way. A palette per skin, so another palette is a colour variant. Frames are pixels; the renderer makes cells. | More pets and colours, shipped in this repo |
| `pet.Think` is a pure step: the mind, the pet, the terrain, `pet.Senses` and the elapsed time in; the mind (pose, frame, facing) and the moved pet out. | New behaviours, moods and reactions |
| Pets are a list of plain data, never a singleton. Physics is a pure step that takes the pet, the terrain, the boxes other pets hold and the elapsed time. | More than one pet |
| Flags, the environment and the config file are read in `main.go`. No other package reads them, or any file but the pseudo-terminal's: `internal/config` is handed the file's bytes. | New settings |
| `control.Command` values arrive on one channel in the pets' loop, from a signal (`shoo`) and from the hotkey. | Commands from a socket |
| The relay's input direction is its own goroutine, and every key passes through `internal/input`. | Mouse play |

Time is passed in, never read, so the whole pipeline replays from recorded sessions in tests.

## What littlepaws reads

| | Keys you type | What programs print |
|---|---|---|
| Read as content | Never | The cells under a pet or the badge are copied, so they can be put back. After output, the rows of the main screen, all but the cursor's, are compared with a short list of words built into littlepaws; a match reaches the pet as a number and a place, never as text. With `react = false` no row is compared. Nothing else |
| Recognised by shape | While a cursor position answer is awaited, input is searched for that answer's shape: littlepaws' own is taken out, a program's own is passed on. A read that holds the hotkey and nothing else is kept, and the next read is checked for being `s`, `p` or the hotkey again. Nothing else is looked at | Blank, text or unsure, per cell. Where each escape sequence ends, and which of a few modes it sets (rule 6). String sequences (titles, clipboard writes, images) are followed only to find their end: their text is not kept, except a link's address, which the shadow needs to put a link back. A command mark (`OSC 133`) is read for two things: whether a command starts or ends, and its exit status |
| Reaches pet code as | How many times keys were passed on since the pet last looked, and the hotkey's two commands, hide and pet. Never which keys | Which cells are blank, text or unsure and where the cursor is. When a marked command ends, its exit status and how long it ran. When a listed word newly shows, its number in the list and the cell it starts in. Never text |
| Held in memory | At most an unfinished cursor answer, for milliseconds, and the hotkey's own bytes until the next key | The two screens a terminal holds, the main one and a full-screen program's, and no scrollback of either. Output on its way: up to 1 MB waiting for your terminal, and up to 64 KB waiting for the shadow, for at most one frame once output stops. The put-back bytes for the cells a pet or the badge covers, until it is put back. These buffers are reused, not wiped. For reactions: when the marked command now running started, the exit status and length of the last one that ended, and how many times each listed word showed at the last look. The emulator library also keeps the address of the last link printed, and up to 4,096 distinct non-ASCII characters it has seen. |
| Written | To your shell, unchanged, less the answers to littlepaws' own cursor requests, the hotkey, and an `s` or `p` after it | To your terminal, unchanged. The shadow's text for a cell a pet or the badge covered, or was moved onto by the terminal, is written again to your terminal, at that cell, and nowhere else. When it leaves it writes a fixed reset of the style, the cursor and the screen, which holds no text. |
| Stored, logged or sent | Never | Never. littlepaws has no network code. |

Tests hold this line:
- No package imports `net`.
- `internal/screen`, `internal/overlay` and `internal/input`, the packages that can see text or keys, import neither `os` nor `log`. The overlay's only way out is the one writer it is handed, and the filter's is the shell's pseudo-terminal.
- With no answer awaited and no read that is the hotkey alone, the input filter passes every byte on unchanged (fuzzed).
- `internal/input` hands out a count of the writes it passed on and the hotkey's commands, and nothing else about the keys.
- The alternate screen keeps no scrollback.
- A string sequence that is not a link does not reach the emulator.
- Nothing outside `internal/overlay` calls `AppendRestore`, which turns cells into put-back bytes.
- With `react = false`, no command and no word reaches a pet.
- `-debug-grid` writes a mask (blank, text, unsure, cursor), never characters.
- `internal/pet` and `internal/skin` import neither `screen` nor `overlay`, and none of their types has a string, byte or rune field. A skin's art is constant text in the source, turned into pixels before `main` runs.
