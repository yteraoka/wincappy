# wincappy

[English](./README.md) | 日本語

wincappy は、会議アプリの音声（相手）とマイク（自分）を、仮想オーディオデバイスやステレオミキサーなしで別々のトラックに録音し、文字起こしと要約まで行う Windows 向けの CLI です。macOS 版の [cappy](https://github.com/yteraoka/cappy) を Windows に移植したもので、セッションの形式・設定ファイルの構成・使うクラウドサービスは cappy と同じです。

- 文字起こし: Vertex AI の Gemini（`gemini-3.5-transcribe`、既定）、Amazon Transcribe、Azure Speech の MAI-Transcribe（`MAI-Transcribe-2.5`）
- 要約: Vertex AI の Claude / Gemini、Amazon Bedrock のモデル（Claude、Kimi K3.1、GLM-5.3 など）、手元の LLM サーバー（Ollama、LM Studio など）
- 話者の名前: 発言の内容から「相手 1」「相手 2」が誰かを推定するか、指定した名前を使います

しくみ:

- 相手側は WASAPI の**プロセスループバック**で会議アプリのプロセスからだけ取り込みます（プロセスツリー単位なので Teams の WebView2 なども含みます）。他のアプリの音や通知音は入りません。`--system` は wincappy 自身を除くすべての音を録音します。
- 自分の声は既定の入力デバイス（既定の変更に追従）か、指定したデバイスから録音します。
- 2 つのストリームにパフォーマンスカウンタの時刻を付けて 1 本のタイムラインに並べるため、トラック同士がずれません（アプリが音を出していない間は無音を書きます）。
- 録音から要約までの状態はすべて `session.json` に残ります。途中で止まっても `wincappy transcribe <dir>` で再開でき、異常終了したセッションは `wincappy recover <dir>` で修復できます。

## 動作環境

- Windows 11、または Windows 10 build 20348 以降（プロセスループバックのため）。x64 / Arm64
- 外部ツールは不要です（ffmpeg も不要）。クラウドの認証には Google Cloud CLI（`gcloud auth application-default login`）、`%USERPROFILE%\.aws` の AWS のプロファイル、Azure Speech のキーのいずれかを使います

## インストール

Go 1.26 以降でビルドしてください（どの OS からでも Windows 向けにクロスコンパイルできます）:

```powershell
go install github.com/yteraoka/wincappy/cmd/wincappy@latest
# または
make windows   # dist\wincappy-amd64.exe、dist\wincappy-arm64.exe
```

## クイックスタート

```powershell
wincappy init      # %APPDATA%\wincappy\config.toml を対話式で作成
wincappy doctor    # Windows・デバイス・認証・設定・バケットを確認
wincappy apps      # 会議アプリを探す（PID、プロセス名、指定する --app）

# Teams を録音し（Ctrl-C で停止）、文字起こしと要約まで行う
wincappy record --app teams --name weekly-sync --transcribe --summarize

# Zoom を最長 90 分録音
wincappy record --app zoom --duration 90m

# Chrome の Meet（Chrome のすべてのタブの音が入ります）
wincappy record --app chrome --transcribe
```

結果は `%USERPROFILE%\Recordings\wincappy\<日時>_<名前>\` に保存されます（`transcript.md`、`summary.md` など）。

録音中は Enter でマーカー（先に文字を入力するとラベル付き）、Space でマイクのミュート / 解除、s で会議ウインドウのスクリーンショット、Ctrl-C で停止です。別のターミナルやホットキーのツールからは `wincappy mic off|on|toggle`、`wincappy shot` を使えます。

## ドキュメント

| ドキュメント | 内容 |
| --- | --- |
| [使い方](./docs/usage.ja.md) | コマンドとオプション、マイクのミュート、スクリーンショット、終了コード |
| [セットアップ](./docs/setup.ja.md) | 設定ファイル、Google Cloud、AWS、Azure、手元の LLM |
| [出力](./docs/output.ja.md) | セッションディレクトリのファイル |
| [cappy との違い](./docs/differences.ja.md) | 同じところ、Windows 固有のところ、まだ使えない機能 |
| [開発](./docs/development.ja.md) | パッケージ構成、テスト、ビルド |

録音は参加者への告知と同意を得たうえで行ってください。

## ライセンス

MIT
