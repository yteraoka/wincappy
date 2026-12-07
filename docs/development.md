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

## Tools

[mise](https://mise.jdx.dev/) manages the versions of Go, golangci-lint, govulncheck and GoReleaser in `mise.toml`. CI and releases use the same versions.

```sh
mise install                       # install the tools in mise.toml
mise run test                      # go test ./... (runs on any OS; Windows-only code is behind build tags)
mise run vet                       # go vet for Linux and Windows
mise run lint                      # golangci-lint for Linux and Windows (settings in .golangci.yml)
mise run vulncheck                 # govulncheck for Linux and Windows
mise run check                     # all of the above
mise run snapshot                  # build the release zips into dist/ with GoReleaser
make windows                       # dist/windows-amd64/{cappy,wincappy}.exe, dist/windows-arm64/...
```

To move to a new Go release, change `go` in `mise.toml` and the `toolchain` line in `go.mod` (`go mod edit -toolchain=goX.Y.Z`) together.

The recorder (`internal/capture/recorder.go`) is platform independent and tested with fake streams; the COM code is in `*_windows.go` files.

## CI

`.github/workflows/ci.yml` runs on pushes to `main` and on pull requests. Each job installs the tools from `mise.toml` with `jdx/mise-action`.

- **test**: `go vet`, `go test` and `go build` on Ubuntu and Windows
- **lint**: golangci-lint with `GOOS=linux` and `GOOS=windows`
- **vulncheck**: govulncheck with `GOOS=linux` and `GOOS=windows`
- **goreleaser-check**: a snapshot build with `.goreleaser.yaml`, so the release config stays valid
- **installer**: PSScriptAnalyzer on `install.ps1`, then install the latest release, update to a given version and uninstall with it, in Windows PowerShell 5.1 and PowerShell 7

## Releases

Releases are made with [tagpr](https://github.com/Songmu/tagpr) and [GoReleaser](https://goreleaser.com/).

1. Each push to `main` makes tagpr open or update a release pull request. It bumps the version from the latest tag and updates `CHANGELOG.md`. Label the pull request `minor` or `major` for a bigger bump than a patch.
2. Merging the release pull request makes tagpr push the tag `vX.Y.Z`. The tag push starts `release.yml`.
3. `release.yml` runs GoReleaser. It builds `cappy.exe` and `wincappy.exe` for windows/amd64 and windows/arm64, packs them into zip files with the docs, and publishes a GitHub release with `checksums.txt`.

Pushing a `v*` tag by hand also starts `release.yml`. If a release fails, run `release.yml` from the Actions tab with the tag.

tagpr runs with a GitHub App token, because pull requests and tags made with `GITHUB_TOKEN` do not start other workflows. The workflow needs:

- the repository variable `TAGPR_APP_ID` and the repository secret `TAGPR_APP_PRIVATE_KEY` of the GitHub App
- the GitHub App installed on this repository with **Contents**, **Pull requests** and **Issues** set to read and write
