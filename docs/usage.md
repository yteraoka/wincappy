# Usage (cappy CLI)

English | [日本語](./usage.ja.md)

The tray app is described in [wincappy (tray app)](./tray.md). Recordings made with either are the same, and `cappy mic` / `cappy shot` also control a recording started from the tray.

```powershell
cappy config edit          # create or edit the config file on a full screen
cappy config show          # show the settings in use (--profile, --raw, --path)
cappy doctor               # check Windows, devices, authentication, settings and buckets
cappy apps                 # list processes with audio sessions (PID, process, playing, --app to use)
cappy devices [--outputs]  # list input devices (name, ID, * = default)
cappy record --app teams --name weekly-sync [--transcribe] [--summarize]
cappy transcribe <dir>     # transcribe (resume with the same command if interrupted)
cappy summarize <dir>      # summarize a transcribed session
cappy speakers <dir>       # work out the speakers' names (also runs before summarizing)
cappy speakers <dir> --set "Remote 2=Suzuki"
cappy mic off|on|toggle    # mute / unmute the mic of a running recording
cappy shot                 # screenshot of the recording target's window
cappy recover <dir>        # repair a session that ended abnormally
cappy version
```

Options can be written before or after the session directory. Every command accepts `--profile <name>`, `--config <path>` and `-v`.

## record

| Option | Description |
| --- | --- |
| `--app <name>` | Record an app by executable name: `Zoom.exe`, `ms-teams.exe`, `chrome.exe` (`.exe` may be omitted). Aliases: `zoom`, `teams` (new and classic Teams), `webex`, `slack`, `discord`, `chrome`, `edge`, `firefox`, `brave`. Every running process with that name is recorded together with its child processes. Repeatable |
| `--pid <pid>` | Record a process and its child processes. Repeatable |
| `--system` | Record all system output except the recording process itself |
| `--no-mic` / `--mic <name or ID>` | Disable microphone recording / choose the input device (part of the name or the ID from `cappy devices`). Default: the default input device, following changes |
| `--muted` | Start with the microphone muted |
| `--shot-title <regex>` | Title pattern of the meeting window that screenshots prefer. Repeatable (default: `screenshot.window_titles` of the profile) |
| `--out <dir>` / `--name <title>` | Output directory / session name |
| `--duration 90m` | Stop automatically after this duration (`1h30m`, `45s`, `90` = minutes) |
| `--wait` | Wait until the target app starts |
| `--transcribe` (`--mix`, `--format md,json,srt`) | Transcribe after recording |
| `--summarize` / `--no-summarize` | Summarize after `--transcribe` (default: `summary.auto` of the profile) |
| `--summary-model <id>` / `--summary-prompt <name\|path>` | Model / template for the summary |
| `--quiet` | Do not show the recording notice |

- Enter adds a marker to `markers` in `session.json`. Type some text before Enter to give it a label (Backspace deletes a character, Ctrl-U clears it).
- Space (with nothing typed) mutes / unmutes the microphone. A full-width space from the Japanese IME works too.
- s (with nothing typed) saves a screenshot.
- Ctrl-C stops recording, finalizes the WAV files and creates the files to send. A second Ctrl-C while stopping skips the conversion (create the files later with `recover`).
- The WAV headers are updated every 5 seconds, so a recording that was killed can be repaired with `cappy recover`.
- If the remote track has had no sound 1 minute after the start, cappy warns that the target may be wrong and shows `⚠️ no audio` on the status line until sound arrives.
- If every track was completely silent, `--transcribe` / `--summarize` are skipped. Run `cappy transcribe <dir>` to transcribe anyway.
- When the input device is unplugged, the mic track is filled with silence and cappy reopens a device every second (the period is recorded in `gaps`). With the default device, switching the default device (e.g. to a headset) is followed without a gap.
- When free disk space drops below `disk_stop_mb`, recording stops safely.

### Muting the microphone

Meeting apps keep the microphone open while you are muted in them, so it would otherwise be recorded. Mute the recording together with the meeting app.

- Space in the recording terminal, or `cappy mic off` / `on` / `toggle` from elsewhere (`cappy mic` shows the state). With several recordings, choose one with `--pid`.
- To keep both in sync, bind one hotkey (e.g. with PowerToys Keyboard Manager or AutoHotkey) to both the meeting app's mute shortcut and `cappy mic toggle`.
- While muted, the mic track is recorded as silence, so it keeps its length. The muted periods are recorded in `mic_mutes` of `session.json`.
- `cappy mic` and `cappy shot` find the recording through a file in `%TEMP%\wincappy\` (`WINCAPPY_RUNTIME_DIR` to change it).

### Screenshots

- s in the recording terminal, or `cappy shot` from elsewhere. Saved as `screenshots\001_00-12-34.png` (sequence number and time from the start).
- The window is a visible top-level window of the recorded processes, chosen in this order: the window chosen earlier in the same recording (while still open), the front-most window whose title matches a meeting pattern, otherwise the front-most window (cappy tells you so).
- Windows behind others are captured with their content (`PrintWindow`); minimized windows cannot be captured. With `--system`, the whole primary screen is captured.
- The meeting patterns are case-insensitive regular expressions: Google Meet, Zoom, Microsoft Teams, Webex, Whereby / Jitsi Meet by default.

## transcribe

| Option | Description |
| --- | --- |
| `--provider google\|aws\|azure\|none` | Default: `transcribe.provider` of the profile |
| `--model <id>` | google: a `gemini-*` model; azure: a MAI-Transcribe model |
| `--language ja-JP` | Default: `language` of the profile |
| `--mix` | Send a single mix of the two tracks (about half the billed audio, but you and the remote side can no longer be told apart) |
| `--format md,json,srt` | Output formats |
| `--force` | Discard existing jobs and start over |
| `--keep-remote` | Keep the audio in the bucket |
| `--summarize` / `--no-summarize` | Then summarize (default: `summary.auto`) |

## summarize

| Option | Description |
| --- | --- |
| `--model <id>` | `gemini-*` uses Gemini, `claude-*` uses Claude. On Bedrock, Bedrock model IDs such as `global.moonshotai.kimi-k3.1` also work |
| `--effort low\|medium\|high\|xhigh\|max` | Thinking effort |
| `--force` | Regenerate even if a summary of the same transcript and prompt exists |
| `--prompt <name\|path>` | Template: `prompts\<name>.md` next to `config.toml`, or a path. `{{language}}` and `{{language_code}}` are replaced |
| `--print-prompt` | Print the template and exit (start a template with `cappy summarize --print-prompt > %APPDATA%\wincappy\prompts\minutes.md`) |
| `--print-system-prompt` | Print the whole system prompt and exit |

## speakers

| Option | Description |
| --- | --- |
| `--set "<label>=<name>"` | Give a name (repeatable). The label can be "Remote 1", "相手 1", or the current name. An empty name leaves the label without a name |
| `--unset "<label>"` | Drop a name given with `--set` |
| `--clear` | Remove all names (and do not infer again automatically) |
| `--list` | Show the current names and their evidence |
| `--force` / `--model` / `--effort` | Infer again / model / thinking effort |

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Usage or configuration error |
| 2 | Permission (microphone access) |
| 3 | Target not found (app not running, no recording for `mic` / `shot`) |
| 4 | File or disk error |
| 5 | Cloud service error |
| 130 | Interrupted |
