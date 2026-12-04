# cappy との違い

[English](./differences.md) | 日本語

## 同じところ

- `record`、`transcribe`、`summarize`、`speakers`、`mic`、`shot`、`recover`、`doctor`、`init`、`apps`、`devices` のコマンドとオプション
- 設定ファイルの構成（プロファイル、`google` / `aws` / `azure` / `transcribe` / `summary` / `speakers` / `screenshot`）
- `session.json`、`transcript.{json,md,srt}`、`summary.md` と処理の状態（再開、済んだ処理を省くダイジェスト）
- Vertex AI の Gemini、Amazon Transcribe、Azure Speech の MAI-Transcribe での文字起こし。Vertex AI の Claude / Gemini、Bedrock、手元の LLM サーバーでの要約。話者の名前の推定。要約のテンプレート。終了コード
- 要約と話者の名前の推定のプロンプト

## Windows 固有のところ

| cappy（macOS） | cappy / wincappy（Windows） |
| --- | --- |
| Core Audio の Process Tap。バンドル ID の前方一致 | WASAPI のプロセスループバック。実行ファイル名（別名あり）とプロセスツリー |
| 1 つのクロックの集約デバイス | 2 つの WASAPI ストリームをパフォーマンスカウンタの時刻でそろえる |
| `remote.caf` / `mic.caf`（Float32）、送信用は `remote.flac` | `remote.wav` / `mic.wav`（16 ビット PCM）、送信用は `remote-16k.wav` |
| 画面収録・システムオーディオ録音の許可 | アプリの音声には許可は不要。デスクトップアプリのマイクへのアクセスはオンが必要 |
| `cappy mic` はシグナルを送る | `cappy mic` / `shot` は `%TEMP%\wincappy` のファイルでコマンドを送る |
| キーチェーン（`cappy-azure-speech`） | Windows の資格情報マネージャー（`wincappy-azure-speech:<ホスト>`） |
| `~/.config/cappy/config.toml` | `%APPDATA%\wincappy\config.toml` |
| Mac のスリープの前に停止 | スリープへの対応はまだありません。録音中は PC をスリープさせないでください |

## まだ使えない機能

- `cappy tui`（フルスクリーンの UI）。メニューバーアプリの gcappy の代わりにはタスクトレイアプリの wincappy があります
- リアルタイム文字起こし（`record --live`）
- 端末内での文字起こし（`provider = "local"`、WhisperKit / Apple SpeechTranscriber）
- Google Speech-to-Text v2（`chirp_3`）。`gemini-*` のモデルを使ってください
- シェル補完

## Go で書いた理由

cappy が Swift なのは、Core Audio がリアルタイムの IOProc スレッドで音声を渡すため、GC のあるランタイムが使えないからです。WASAPI にはそのようなコールバックがなく、wincappy は普通の goroutine から 10 ms ごとに 1 秒のバッファを読むため、GC の停止で音が欠けることはありません。Go なら C のツールチェーンなしで 1 つの `cappy.exe` を作れ、COM も `golang.org/x/sys/windows` から直接呼べます。
