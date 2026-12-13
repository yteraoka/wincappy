# wincappy

English | [日本語](./README.ja.md)

wincappy records a meeting app's audio (the remote side) and your microphone (you) as separate tracks, without a virtual audio device or Stereo Mix, then transcribes and summarizes the meeting, on Windows. It is the Windows version of [cappy](https://github.com/yteraoka/cappy) (macOS) and uses the same session format, config file layout and cloud services.

Two programs:

- **wincappy.exe** — a tray app in the notification area: choose the meeting app from the menu (or press Ctrl+Alt+R), and it transcribes and summarizes in the background after you stop. See [wincappy (tray app)](./docs/tray.md).
- **cappy.exe** — the command-line tool, with the same commands as cappy on macOS (`cappy record`, `cappy transcribe`, `cappy summarize`, ...).

Features:

- Transcription: Gemini on Vertex AI (`gemini-3.5-transcribe`, the default), Amazon Transcribe, or MAI-Transcribe on Azure Speech (`MAI-Transcribe-2.5`)
- Summary: Claude / Gemini on Vertex AI, models on Amazon Bedrock (Claude, Kimi K3.1, GLM-5.3, ...), or a local LLM server (Ollama, LM Studio, ...)
- Speaker names: works out who "Remote 1" and "Remote 2" are from what was said, or takes the names you give

How it works:

- The remote side is captured from the meeting app's processes only, with WASAPI **process loopback** (the app's process tree, so Teams' WebView2 processes are included). Other apps' sounds and notification sounds are not recorded. `--system` records everything except the recording process itself.
- Your voice comes from the default input device (following changes of the default device) or the device you choose.
- Both streams are stamped with the performance counter and placed on one timeline, so the two tracks stay aligned (silence is written while the app plays nothing).
- All state from recording to summary is kept in `session.json`. If it stops halfway, `cappy transcribe <dir>` resumes, and `cappy recover <dir>` repairs a session that ended abnormally.

## Requirements

- Windows 11, or Windows 10 build 20348 or later (process loopback capture), x64 or Arm64
- No external tools are needed (no ffmpeg). Cloud credentials: the Google Cloud CLI (`gcloud auth application-default login`), the AWS CLI profiles in `%USERPROFILE%\.aws`, or an Azure Speech key

## Install

Run this in PowerShell (no administrator rights needed):

```powershell
irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1 | iex
```

The script downloads the latest release for your CPU (x64 or Arm64) from [Releases](https://github.com/yteraoka/wincappy/releases), checks it against `checksums.txt`, installs it to `%LOCALAPPDATA%\Programs\wincappy`, adds that folder to your user `PATH` and adds `wincappy` to the Start menu. Open a new terminal window afterwards so that `cappy` is found. Run the same command again to update (a running tray app is restarted).

Options are passed like this:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1))) -Version v0.0.1
```

| Option | Meaning |
| --- | --- |
| `-Version vX.Y.Z` | Install this release instead of the latest (or set `WINCAPPY_VERSION`) |
| `-InstallDir <dir>` | Install somewhere else (or set `WINCAPPY_INSTALL_DIR`) |
| `-NoPath` | Do not change the user `PATH` |
| `-NoShortcut` | Do not create the Start menu shortcut |
| `-Start` | Start the tray app after installing |
| `-Uninstall` | Remove wincappy (the install folder, shortcut, "Start with Windows" entry and `PATH` entry; the config and recordings are kept) |

To install by hand, download the zip for your CPU (`windows_amd64` or `windows_arm64`) from [Releases](https://github.com/yteraoka/wincappy/releases) and put `cappy.exe` and `wincappy.exe` in a folder on your `PATH`.

Or build it with Go 1.27 or later (any OS can cross-compile the Windows binary):

```powershell
go install github.com/yteraoka/wincappy/cmd/...@latest
# or
make windows   # dist\windows-amd64\{cappy,wincappy}.exe, dist\windows-arm64\...
```

`go install` builds both, but builds `wincappy.exe` as a console program; for the tray app without a console window, build with `-ldflags -H=windowsgui` (as `make windows` does):

```powershell
go build -ldflags -H=windowsgui -o wincappy.exe ./cmd/wincappy
```

## Quick start

Tray app: start `wincappy.exe`, join the meeting, then right-click the icon > Record > the meeting app (or Ctrl+Alt+R). Stop from the menu or with Ctrl+Alt+R.

Command line:

```powershell
cappy config edit  # create or edit %APPDATA%\wincappy\config.toml on a full screen
cappy config show  # show the settings in use (with the defaults and AWS_PROFILE etc.)
cappy doctor    # check Windows, devices, authentication, settings and buckets
cappy apps      # find the meeting app (PID, process name, --app to use)

# Record Teams (stop with Ctrl-C), then transcribe and summarize
cappy record --app teams --name weekly-sync --transcribe --summarize

# Record Zoom for at most 90 minutes
cappy record --app zoom --duration 90m

# Meet in Chrome (all tabs of Chrome are recorded)
cappy record --app chrome --transcribe
```

Results are saved under `%USERPROFILE%\Recordings\wincappy\<date>_<name>\` (`transcript.md`, `summary.md`, ...).

While recording: Enter adds a marker (type a label first if you like), Space mutes / unmutes the microphone, s saves a screenshot of the meeting window, Ctrl-C stops. From another terminal or a hotkey tool: `cappy mic off|on|toggle`, `cappy shot`.

## Documentation

| Document | Contents |
| --- | --- |
| [wincappy (tray app)](./docs/tray.md) | Menu, hotkeys, notifications |
| [Usage (cappy CLI)](./docs/usage.md) | Commands and options, mic mute, screenshots, exit codes |
| [Setup](./docs/setup.md) | Config file, Google Cloud, AWS, Azure, local LLM |
| [Google Cloud credentials](./docs/google-cloud.md) | Signing in with the gcloud CLI on Windows, roles, service accounts, troubleshooting |
| [AWS credentials](./docs/aws.md) | SSO, access keys and roles on Windows, the S3 bucket, IAM policy, troubleshooting |
| [Azure credentials](./docs/azure.md) | The Speech resource, the key in Credential Manager, Microsoft Entra ID with the Azure CLI, troubleshooting |
| [Local LLM summaries](./docs/local-llm.md) | Ollama, LM Studio and llama.cpp on Windows, context length, a server on another PC, troubleshooting |
| [Output](./docs/output.md) | Files in the session directory |
| [Differences from cappy](./docs/differences.md) | What is the same, what is Windows specific, what is not available yet |
| [Development](./docs/development.md) | Package layout, tests, building |

Tell the participants and get their consent before recording.

## License

MIT
