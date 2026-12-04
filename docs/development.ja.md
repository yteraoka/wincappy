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

```sh
go test ./...                      # どの OS でも動きます（Windows 専用のコードはビルドタグで分けています）
GOOS=windows go vet ./...
make windows                       # dist/windows-amd64/{cappy,wincappy}.exe、dist/windows-arm64/...
```

レコーダー（`internal/capture/recorder.go`）はプラットフォームに依存せず、偽のストリームでテストしています。COM のコードは `*_windows.go` にあります。
