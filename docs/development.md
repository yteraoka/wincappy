# Development

English | [日本語](./development.ja.md)

```text
cmd/cappy              the CLI (commands, key input, status line)
cmd/wincappy           the tray app (notification area icon, menu, hotkeys, notifications)
internal/recorder      the recording session shared by both (streams, tracks, mute, markers, screenshots)
internal/pipeline      transcription, speaker naming and summary of a session, shared by both
internal/capture       WASAPI process loopback and microphone capture, the recorder that aligns and mixes streams
internal/screenshot    window capture (EnumWindows / PrintWindow) to PNG
internal/control       runtime files for `cappy mic` / `cappy shot`
internal/audio         WAV read / write / repair, resampling to 16 kHz, split, mix, timeline
internal/session       session.json, conversion and recovery
internal/transcript    segments, speaker labels, md / json / srt
internal/transcribe    Gemini, Amazon Transcribe, Azure providers and the resumable transcriber
internal/summary       prompts, Vertex AI / Bedrock / local clients, summarizer, speaker naming
internal/cloud         HTTP retries and errors; Google ADC and GCS, AWS SigV4 and S3, Azure credentials
internal/config        config.toml
internal/core          errors and exit codes, console, log, files, time formats
internal/l10n          English / Japanese messages
```

```sh
go test ./...                      # runs on any OS (Windows-only code is behind build tags)
GOOS=windows go vet ./...
make windows                       # dist/windows-amd64/{cappy,wincappy}.exe, dist/windows-arm64/...
```

The recorder (`internal/capture/recorder.go`) is platform independent and tested with fake streams; the COM code is in `*_windows.go` files.
