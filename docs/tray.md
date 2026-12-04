# wincappy (tray app)

English | [日本語](./tray.ja.md)

`wincappy.exe` lives in the notification area and records meetings without a terminal. When a recording stops, it transcribes and summarizes it in the background and tells you when `summary.md` is ready. It uses the same config file, profiles and session format as the `cappy` CLI, and the same recording engine.

Start `wincappy.exe` (put `cappy.exe` in the same folder for "Check setup"). Only one instance runs at a time.

## Icon

| Icon | State |
| --- | --- |
| Gray ring | Ready to record |
| Red circle | Recording |
| Red circle with a white slash | Recording, microphone muted |
| Blue circle | Starting, saving, transcribing or summarizing |

Hover over the icon to see the elapsed time and the target. Double-click opens the last session folder.

## Menu (right- or left-click)

- **Record ▸** lists the apps that are using audio right now (meeting apps first, "(playing)" when they are playing sound), and **All system audio**. Choosing one starts recording it with its child processes, exactly like `cappy record --app <exe>`.
- While recording: **Stop recording**, **Mute microphone**, **Take screenshot**, **Add marker**.
- **Record the microphone**, **Start with the microphone muted**: like `--no-mic` and `--muted`.
- **Transcribe after recording**, **Summarize after transcribing**: what happens after you stop. The summary also needs `summary.provider` other than `none` in the profile.
- **Profile ▸** chooses the profile of `config.toml`.
- **Open recordings folder**, **Open last session**, **Edit config file** (creates a starter file in Notepad when there is none), **Check setup** (runs `cappy doctor` in a console), **Start with Windows**, **Quit**.

The choices are kept in `tray.json` next to `config.toml`.

## Hotkeys

| Keys | Action |
| --- | --- |
| Ctrl+Alt+R | Start recording / stop. Starts the app you recorded last if it is using audio, otherwise the first meeting app found (Zoom, Teams, Webex, Slack, Discord, then browsers) |
| Ctrl+Alt+M | Mute / unmute the microphone |
| Ctrl+Alt+S | Screenshot of the meeting window |
| Ctrl+Alt+K | Add a marker |

If another app already uses one of them, wincappy tells you when it starts. Meeting apps do not let other apps read their own mute state, so mute both (for example, bind one key to the meeting app's mute shortcut and Ctrl+Alt+M with PowerToys or AutoHotkey).

## Notifications

wincappy shows a notification when recording starts (with the reminder to get the participants' consent), for screenshots and markers, for warnings (no audio from the remote side after a minute, a device lost, the disk getting full), and when the recording is saved, the transcript is ready or the summary is created. Click the notification to open the file or the session folder.

If transcription or summarization fails, the recording is kept; finish with `cappy transcribe <dir>` or `cappy summarize <dir>`. Quitting while recording stops and saves the recording first; quitting while transcribing interrupts it (resume with `cappy transcribe`).

## Working with the CLI

- `cappy mic off|on|toggle` and `cappy shot` also control a recording started from the tray (useful for hotkey tools).
- `cappy transcribe`, `summarize`, `speakers` and `recover` work on sessions recorded by the tray.
