# Differences from cappy

English | [日本語](./differences.ja.md)

## The same

- Commands and options of `record`, `transcribe`, `summarize`, `speakers`, `mic`, `shot`, `recover`, `doctor`, `init`, `apps`, `devices`
- The config file layout (profiles, `google` / `aws` / `azure` / `transcribe` / `summary` / `speakers` / `screenshot`)
- `session.json`, `transcript.{json,md,srt}`, `summary.md` and their processing states (resume, digests to skip work already done)
- Transcription with Gemini on Vertex AI, Amazon Transcribe and MAI-Transcribe on Azure Speech; summaries with Claude / Gemini on Vertex AI, Bedrock and local LLM servers; speaker naming; summary templates; exit codes
- Prompts of the summary and the speaker naming

## Windows specific

| cappy (macOS) | cappy / wincappy (Windows) |
| --- | --- |
| Core Audio Process Tap, by bundle ID prefix | WASAPI process loopback, by executable name (with aliases) and the process tree |
| Aggregate device with one clock | Two WASAPI streams aligned by their performance counter timestamps |
| `remote.caf` / `mic.caf` (Float32), `remote.flac` to send | `remote.wav` / `mic.wav` (16-bit PCM), `remote-16k.wav` to send |
| Screen Recording / System Audio Recording permissions | No permission for app audio; microphone access for desktop apps must be on |
| `cappy mic` sends signals | `cappy mic` / `shot` send commands through files in `%TEMP%\wincappy` |
| Keychain (`cappy-azure-speech`) | Windows Credential Manager (`wincappy-azure-speech:<host>`) |
| `~/.config/cappy/config.toml` | `%APPDATA%\wincappy\config.toml` |
| Stops before the Mac sleeps | No sleep handling yet: keep the PC awake while recording |

## Not available yet

- `cappy tui` (full-screen UI); the tray app wincappy takes the place of the menu bar app gcappy
- Live transcription (`record --live`)
- Transcription on the device (`provider = "local"`, WhisperKit / Apple SpeechTranscriber)
- Google Speech-to-Text v2 (`chirp_3`); use a `gemini-*` model
- Shell completion

## Why Go

cappy is written in Swift because Core Audio delivers the audio on a real-time IOProc thread, where a garbage-collected runtime is unsafe. WASAPI has no such callback: wincappy reads both streams from an ordinary goroutine every 10 ms with buffers of 1 second, so a GC pause cannot drop audio. Go builds a single static `cappy.exe` without a C toolchain, and calls COM directly through `golang.org/x/sys/windows`.
