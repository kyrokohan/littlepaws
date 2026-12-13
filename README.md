# littlepaws

A little cat that lives in your terminal. It walks on the text your programs print, naps on it, and falls when you `clear`.

## Install

With Go 1.27.2 or newer:

```
go install github.com/kyrokohan/littlepaws@latest
```

Or from the [latest release](https://github.com/kyrokohan/littlepaws/releases/latest): take the archive for your system, `littlepaws_OS_ARCH.tar.gz` (`darwin` or `linux`, `arm64` or `amd64`), unpack it, and put `littlepaws` where your shell finds it. The archive holds the program, its `LICENSE` and its `NOTICES`. On a Mac, a program downloaded in a browser is held back until you allow it: `xattr -d com.apple.quarantine littlepaws`.

## Start it

```
littlepaws
```

It starts your shell inside itself, and the cat falls in. `exit` leaves both.

To have it in every new terminal, put this line at the end of `~/.zshrc`:

```
if [[ -o interactive && -z $LITTLEPAWS_PID ]] && command -v littlepaws >/dev/null; then littlepaws; fi
```

For bash, in `~/.bashrc`:

```
if [[ $- == *i* && -z $LITTLEPAWS_PID ]] && command -v littlepaws >/dev/null; then littlepaws; fi
```

`exit` then leaves littlepaws for the plain shell below it. To close the window in one go, write `littlepaws && exit` in place of `littlepaws`. The window then stays open only when the last command before `exit` failed, or littlepaws could not start.

## Keys

`Ctrl-]` is the hotkey, in every program, vim included. Press it, then:

| Key | Does |
|---|---|
| `s` | Hides the cat, or shows it again |
| `p` | Pets the cat: a heart shows over its head |
| `Ctrl-]` | Sends one `Ctrl-]` to the program |

Any other key goes to the program after the `Ctrl-]`, both unchanged.

`littlepaws shoo`, run inside littlepaws, hides or shows the cat as `Ctrl-]` `s` does.

To use another key, or none, see [Config](#config).

## Flags

| Flag | Does |
|---|---|
| `-size 4` | A bigger cat, 4 rows tall, whatever the config file says. The default is 3 |
| `-bare` | Copies bytes through and nothing else: no cat, no badge, no hotkey, no copy of the screen |
| `-poses` | Prints every frame of every colour and size, and leaves |
| `-version` | Prints the version, and leaves |

## Config

littlepaws reads `~/.config/littlepaws/config.toml` once, when it starts (or `$XDG_CONFIG_HOME/littlepaws/config.toml`, if you set that). With no file you get the orange cat, 3 rows tall, and `Ctrl-]`.

```toml
hotkey = "ctrl-]"

[[pet]]
kind = "cat"
color = "black"
size = 4
```

| Key | Values | Default |
|---|---|---|
| `hotkey` | `"ctrl-]"`, `"ctrl-a"` to `"ctrl-z"`, or `"none"` for no hotkey. Not `h`, `i`, `j` or `m`, which are Backspace, Tab and Enter to a terminal | `"ctrl-]"` |
| `react` | `true`, or `false` for a cat that does not react (see [Reactions](#reactions)) | `true` |
| `kind` | `"cat"` | `"cat"` |
| `color` | `"orange"`, `"black"`, `"grey"`, `"white"`, `"calico"` | `"orange"` |
| `size` | `3` or `4` | `3` |

`hotkey` and `react` go above `[[pet]]`, the other three under it. `littlepaws -poses` shows every colour.

If the file has a mistake, littlepaws says so in one line when it starts and again when it leaves, and runs with the defaults.

## Reactions

The cat can tell when a command fails and when a long one ends. For that, zsh has to mark its commands. Put this line anywhere in `~/.zshrc`:

```
eval "$(littlepaws init zsh)"
```

- A command that fails makes the cat flinch.
- A command that ran five seconds or more and ends well makes it hop.

The line makes zsh print two invisible marks, one as a command starts and one as it ends, with its exit status. They are marks many terminals already know (`OSC 133`), and they go on to yours. Outside littlepaws the line does nothing. `littlepaws init zsh` prints what it adds. Only zsh for now.

The cat also pounces at a few words when they show up on screen: `error`, `fail`, `panic`, `mouse`, `bird`, `fish`. That needs no line in `~/.zshrc`. littlepaws looks for them on the main screen after output arrives: not in full-screen programs, and not on the line you are typing. [What littlepaws reads](#what-littlepaws-reads) says what that takes.

`react = false` in the [config file](#config) turns reactions off.

## The `lp` badge

The `lp` at the top right says littlepaws is on: orange while the cat shows, grey while it is hidden. Hidden, littlepaws still reads the screen to place the badge. `-bare` is the one way to run with no reading at all.

## Limits

- **A resize** leaves what was drawn at that moment, at most one cat and one `lp`, where the terminal moved it, until that text is drawn again or scrolls off. The cat comes back on what is drawn after.
- **Selecting text** under the cat copies the cat. Hide it first.
- **A program that asks the terminal to report key releases or lock keys** gets a `Ctrl-]` the hotkey does not recognise, so it goes to the program. `littlepaws shoo` still works there.
- **tmux** keeps the environment it was started with. Add this to `tmux.conf` so new panes know which littlepaws they are in:

  ```
  set -ga update-environment LITTLEPAWS_PID
  ```

  Inside tmux, programs that draw lines hide the cat until the next `clear`, and the cat does not react to commands.
- **ssh** needs nothing on the far host.
- **Terminal.app** is not supported. littlepaws runs there, but nothing is checked or fixed for it.
- **Killed with `kill -9`**, littlepaws leaves the cat on screen and the terminal in raw mode. Type `reset`.

The full list, and the rules littlepaws draws by, are in [docs/DESIGN.md](docs/DESIGN.md).

## What littlepaws reads

| | Keys you type | What programs print |
|---|---|---|
| Read as content | Never | The cells under a pet or the badge are copied, so they can be put back. After output, the rows of the main screen, all but the cursor's, are compared with a short list of words built into littlepaws; a match reaches the pet as a number and a place, never as text. With `react = false` no row is compared. Nothing else |
| Recognised by shape | While a cursor position answer is awaited, input is searched for that answer's shape: littlepaws' own is taken out, a program's own is passed on. A read that holds the hotkey and nothing else is kept, and the next read is checked for being `s`, `p` or the hotkey again. Nothing else is looked at | Blank, text or unsure, per cell. Where each escape sequence ends, and which of a few modes it sets (rule 6). String sequences (titles, clipboard writes, images) are followed only to find their end: their text is not kept, except a link's address, which the shadow needs to put a link back. A command mark (`OSC 133`) is read for two things: whether a command starts or ends, and its exit status |
| Reaches pet code as | How many times keys were passed on since the pet last looked, and the hotkey's two commands, hide and pet. Never which keys | Which cells are blank, text or unsure and where the cursor is. When a marked command ends, its exit status and how long it ran. When a listed word newly shows, its number in the list and the cell it starts in. Never text |
| Held in memory | At most an unfinished cursor answer, for milliseconds, and the hotkey's own bytes until the next key | The two screens a terminal holds, the main one and a full-screen program's, and no scrollback of either. Output on its way: up to 1 MB waiting for your terminal, and up to 64 KB waiting for the shadow, for at most one frame once output stops. The put-back bytes for the cells a pet or the badge covers, until it is put back. These buffers are reused, not wiped. For reactions: when the marked command now running started, the exit status and length of the last one that ended, and how many times each listed word showed at the last look. The emulator library also keeps the address of the last link printed, and up to 4,096 distinct non-ASCII characters it has seen. |
| Written | To your shell, unchanged, less the answers to littlepaws' own cursor requests, the hotkey, and an `s` or `p` after it | To your terminal, unchanged. The shadow's text for a cell a pet or the badge covered, or was moved onto by the terminal, is written again to your terminal, at that cell, and nowhere else. When it leaves it writes a fixed reset of the style, the cursor and the screen, which holds no text. |
| Stored, logged or sent | Never | Never. littlepaws has no network code. |

The rule it names, and the tests that hold this line, are in [docs/DESIGN.md](docs/DESIGN.md#what-littlepaws-reads).

## Tested on

macOS, in Ghostty, with zsh, by hand. The tests run on Linux, and the Linux builds have not yet been run in a real terminal. There is no Windows build.

## License

MIT. See [LICENSE](LICENSE). The licences of the libraries it is built from are in [NOTICES](NOTICES).
