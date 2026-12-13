# wincappy

[English](./README.md) | 日本語

wincappy は、Windows で会議アプリの音声（相手）とマイク（自分）を、仮想オーディオデバイスやステレオミキサーなしで別々のトラックに録音し、文字起こしと要約まで行うツールです。macOS 版の [cappy](https://github.com/yteraoka/cappy) を Windows に移植したもので、セッションの形式・設定ファイルの構成・使うクラウドサービスは cappy と同じです。

2 つのプログラムがあります:

- **wincappy.exe** — 通知領域に常駐するタスクトレイアプリ。メニューで会議アプリを選ぶ（または Ctrl+Alt+R）だけで録音し、停止後はバックグラウンドで文字起こしと要約を行います。[wincappy（タスクトレイアプリ）](./docs/tray.ja.md) を参照してください。
- **cappy.exe** — コマンドラインツール。macOS の cappy と同じコマンドです（`cappy record`、`cappy transcribe`、`cappy summarize` など）。

機能:

- 文字起こし: Vertex AI の Gemini（`gemini-3.5-transcribe`、既定）、Amazon Transcribe、Azure Speech の MAI-Transcribe（`MAI-Transcribe-2.5`）
- 要約: Vertex AI の Claude / Gemini、Amazon Bedrock のモデル（Claude、Kimi K3.1、GLM-5.3 など）、手元の LLM サーバー（Ollama、LM Studio など）
- 話者の名前: 発言の内容から「相手 1」「相手 2」が誰かを推定するか、指定した名前を使います

しくみ:

- 相手側は WASAPI の**プロセスループバック**で会議アプリのプロセスからだけ取り込みます（プロセスツリー単位なので Teams の WebView2 なども含みます）。他のアプリの音や通知音は入りません。`--system` は録音しているプロセス自身を除くすべての音を録音します。
- 自分の声は既定の入力デバイス（既定の変更に追従）か、指定したデバイスから録音します。
- 2 つのストリームにパフォーマンスカウンタの時刻を付けて 1 本のタイムラインに並べるため、トラック同士がずれません（アプリが音を出していない間は無音を書きます）。
- 録音から要約までの状態はすべて `session.json` に残ります。途中で止まっても `cappy transcribe <dir>` で再開でき、異常終了したセッションは `cappy recover <dir>` で修復できます。

## 動作環境

- Windows 11、または Windows 10 build 20348 以降（プロセスループバックのため）。x64 / Arm64
- 外部ツールは不要です（ffmpeg も不要）。クラウドの認証には Google Cloud CLI（`gcloud auth application-default login`）、`%USERPROFILE%\.aws` の AWS のプロファイル、Azure Speech のキーのいずれかを使います

## インストール

PowerShell で次を実行してください（管理者権限は不要です）:

```powershell
irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1 | iex
```

スクリプトは [Releases](https://github.com/yteraoka/wincappy/releases) から CPU（x64 / Arm64）に合った最新版をダウンロードして `checksums.txt` で検証し、`%LOCALAPPDATA%\Programs\wincappy` にインストールします。そのフォルダをユーザーの `PATH` に追加し、スタートメニューに `wincappy` を追加します。`cappy` が見つからない場合は新しいターミナルを開いてください。更新するときも同じコマンドを実行します（起動中のトレイアプリは再起動されます）。

オプションは次のように渡します:

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/yteraoka/wincappy/main/install.ps1))) -Version v0.0.1
```

| オプション | 意味 |
| --- | --- |
| `-Version vX.Y.Z` | 最新版ではなく指定したリリースをインストール（`WINCAPPY_VERSION` でも可） |
| `-InstallDir <dir>` | インストール先を変更（`WINCAPPY_INSTALL_DIR` でも可） |
| `-NoPath` | ユーザーの `PATH` を変更しない |
| `-NoShortcut` | スタートメニューのショートカットを作らない |
| `-Start` | インストール後にトレイアプリを起動 |
| `-Uninstall` | wincappy を削除（インストール先、ショートカット、「Windows の起動時に開始」、`PATH` の登録。設定と録音は残します） |

手動でインストールする場合は、[Releases](https://github.com/yteraoka/wincappy/releases) から CPU に合った zip（`windows_amd64` または `windows_arm64`）をダウンロードし、`cappy.exe` と `wincappy.exe` を `PATH` の通ったフォルダに置いてください。

または、Go 1.27 以降でビルドしてください（どの OS からでも Windows 向けにクロスコンパイルできます）:

```powershell
go install github.com/yteraoka/wincappy/cmd/...@latest
# または
make windows   # dist\windows-amd64\{cappy,wincappy}.exe、dist\windows-arm64\...
```

`go install` でも両方できますが、`wincappy.exe` がコンソールプログラムになります。コンソールウインドウの出ないトレイアプリにするには `-ldflags -H=windowsgui` を付けてビルドしてください（`make windows` は付けています）:

```powershell
go build -ldflags -H=windowsgui -o wincappy.exe ./cmd/wincappy
```

## クイックスタート

タスクトレイアプリ: `wincappy.exe` を起動して会議に参加し、アイコンを右クリック > 録音 > 会議アプリ（または Ctrl+Alt+R）。停止はメニューか Ctrl+Alt+R です。

コマンドライン:

```powershell
cappy config edit  # %APPDATA%\wincappy\config.toml を全画面で作成・編集
cappy config show  # 実際に使う設定を表示（既定値や AWS_PROFILE などを含む）
cappy doctor    # Windows・デバイス・認証・設定・バケットを確認
cappy apps      # 会議アプリを探す（PID、プロセス名、指定する --app）

# Teams を録音し（Ctrl-C で停止）、文字起こしと要約まで行う
cappy record --app teams --name weekly-sync --transcribe --summarize

# Zoom を最長 90 分録音
cappy record --app zoom --duration 90m

# Chrome の Meet（Chrome のすべてのタブの音が入ります）
cappy record --app chrome --transcribe
```

結果は `%USERPROFILE%\Recordings\wincappy\<日時>_<名前>\` に保存されます（`transcript.md`、`summary.md` など）。

録音中は Enter でマーカー（先に文字を入力するとラベル付き）、Space でマイクのミュート / 解除、s で会議ウインドウのスクリーンショット、Ctrl-C で停止です。別のターミナルやホットキーのツールからは `cappy mic off|on|toggle`、`cappy shot` を使えます。

## ドキュメント

| ドキュメント | 内容 |
| --- | --- |
| [wincappy（タスクトレイアプリ）](./docs/tray.ja.md) | メニュー、ホットキー、通知 |
| [使い方（cappy CLI）](./docs/usage.ja.md) | コマンドとオプション、マイクのミュート、スクリーンショット、終了コード |
| [セットアップ](./docs/setup.ja.md) | 設定ファイル、Google Cloud、AWS、Azure、手元の LLM |
| [Google Cloud の認証設定](./docs/google-cloud.ja.md) | Windows での gcloud CLI のログイン、ロール、サービスアカウント、うまくいかないとき |
| [AWS の認証設定](./docs/aws.ja.md) | Windows での SSO・アクセスキー・ロール、S3 バケット、IAM ポリシー、うまくいかないとき |
| [Azure の認証設定](./docs/azure.ja.md) | Speech リソース、資格情報マネージャーへのキーの保存、Azure CLI での Microsoft Entra ID、うまくいかないとき |
| [手元の LLM での要約](./docs/local-llm.ja.md) | Windows での Ollama・LM Studio・llama.cpp、コンテキスト長、別の PC のサーバー、うまくいかないとき |
| [出力](./docs/output.ja.md) | セッションディレクトリのファイル |
| [cappy との違い](./docs/differences.ja.md) | 同じところ、Windows 固有のところ、まだ使えない機能 |
| [開発](./docs/development.ja.md) | パッケージ構成、テスト、ビルド |

録音は参加者への告知と同意を得たうえで行ってください。

## ライセンス

MIT
