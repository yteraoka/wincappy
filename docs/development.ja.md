# 開発

[English](./development.md) | 日本語

```text
cmd/cappy              CLI（コマンド、キー入力、ステータス行）
cmd/wincappy           タスクトレイアプリ（通知領域のアイコン、メニュー、ホットキー、通知）
internal/recorder      両方で使う録音セッション（ストリーム、トラック、ミュート、マーカー、スクリーンショット）
internal/pipeline      セッションの文字起こし・話者の名前の推定・要約（両方で使用）
internal/capture       WASAPI のプロセスループバックとマイクの取り込み、ストリームをそろえてミックスするレコーダー
internal/screenshot    ウインドウの取り込み（EnumWindows / PrintWindow）と PNG
internal/control       `cappy mic` / `cappy shot` のためのランタイムファイル
internal/audio         WAV の読み書き・修復、16 kHz への変換、分割、ミックス、タイムライン
internal/session       session.json、変換と修復
internal/transcript    セグメント、話者ラベル、md / json / srt
internal/transcribe    Gemini・Amazon Transcribe・Azure のプロバイダと、再開できる文字起こし
internal/summary       プロンプト、Vertex AI / Bedrock / 手元のクライアント、要約、話者の名前の推定
internal/cloud         HTTP の再試行とエラー。Google の ADC と GCS、AWS の SigV4 と S3、Azure の認証情報
internal/config        config.toml
internal/core          エラーと終了コード、コンソール、ログ、ファイル、時刻の書式
internal/l10n          英語・日本語のメッセージ
```

## ツール

Go、golangci-lint、govulncheck、GoReleaser のバージョンは [mise](https://mise.jdx.dev/) の `mise.toml` で管理しています。CI とリリースも同じバージョンを使います。

```sh
mise install                       # mise.toml のツールをインストール
mise run test                      # go test ./...（どの OS でも動きます。Windows 専用のコードはビルドタグで分けています）
mise run vet                       # Linux と Windows 向けの go vet
mise run lint                      # Linux と Windows 向けの golangci-lint（設定は .golangci.yml）
mise run vulncheck                 # Linux と Windows 向けの govulncheck
mise run check                     # 上記すべて
mise run snapshot                  # GoReleaser でリリース用の zip を dist/ に作成
make windows                       # dist/windows-amd64/{cappy,wincappy}.exe、dist/windows-arm64/...
```

Go を新しいリリースに上げるときは、`mise.toml` の `go` と `go.mod` の `toolchain` 行（`go mod edit -toolchain=goX.Y.Z`）を一緒に変更してください。

レコーダー（`internal/capture/recorder.go`）はプラットフォームに依存せず、偽のストリームでテストしています。COM のコードは `*_windows.go` にあります。

## CI

`.github/workflows/ci.yml` は `main` へのプッシュとプルリクエストで実行されます。各ジョブは `jdx/mise-action` で `mise.toml` のツールをインストールします。

- **test**: Ubuntu と Windows で `go vet`、`go test`、`go build`
- **lint**: `GOOS=linux` と `GOOS=windows` で golangci-lint
- **vulncheck**: `GOOS=linux` と `GOOS=windows` で govulncheck
- **goreleaser-check**: `.goreleaser.yaml` でスナップショットビルドを行い、リリース設定が壊れていないことを確認
- **installer**: `install.ps1` に PSScriptAnalyzer をかけ、Windows PowerShell 5.1 と PowerShell 7 で最新版のインストール、バージョン指定での更新、アンインストールを確認

## リリース

リリースには [tagpr](https://github.com/Songmu/tagpr) と [GoReleaser](https://goreleaser.com/) を使います。

1. `main` にプッシュするたびに、tagpr がリリース用のプルリクエストを作成・更新します。最新のタグからバージョンを上げ、`CHANGELOG.md` を更新します。パッチより大きく上げるときは、プルリクエストに `minor` または `major` ラベルを付けます。
2. リリース用のプルリクエストをマージすると、tagpr がタグ `vX.Y.Z` をプッシュし、そのタグのプッシュで `release.yml` が実行されます。
3. `release.yml` は GoReleaser を実行し、windows/amd64 と windows/arm64 の `cappy.exe` と `wincappy.exe` をビルドして、ドキュメントと一緒に zip にまとめ、`checksums.txt` を付けて GitHub リリースを公開します。

`v*` タグを手動でプッシュしても `release.yml` が実行されます。リリースに失敗したときは、Actions タブから `release.yml` をタグを指定して実行してください。

`GITHUB_TOKEN` で作成したプルリクエストやタグでは他のワークフローが起動しないため、tagpr は GitHub App のトークンで実行します。次の設定が必要です。

- GitHub App のリポジトリ変数 `TAGPR_APP_ID` とリポジトリシークレット `TAGPR_APP_PRIVATE_KEY`
- このリポジトリへの GitHub App のインストール（**Contents**、**Pull requests**、**Issues** を read and write にする）
