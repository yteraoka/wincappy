# 使い方（cappy CLI）

[English](./usage.md) | 日本語

タスクトレイ常駐アプリは [wincappy（タスクトレイアプリ）](./tray.ja.md) を参照してください。どちらで録音しても同じものができ、`cappy mic` / `cappy shot` はトレイから始めた録音にも使えます。

```powershell
cappy config edit          # 設定ファイルを全画面で作成・編集
cappy config show          # 実際に使う設定を表示（--profile・--raw・--path）
cappy doctor               # Windows・デバイス・認証・設定・バケットを確認
cappy apps                 # 音声を扱うプロセスの一覧（PID、プロセス、再生中か、指定する --app）
cappy devices [--outputs]  # 入力デバイスの一覧（名前、ID、* が既定）
cappy record --app teams --name weekly-sync [--transcribe] [--summarize]
cappy transcribe <dir>     # 文字起こし（中断しても同じコマンドで再開）
cappy summarize <dir>      # 文字起こし済みのセッションを要約
cappy speakers <dir>       # 話者の名前を推定（要約の前にも自動で実行）
cappy speakers <dir> --set "相手 2=鈴木"
cappy mic off|on|toggle    # 録音中のマイクをミュート / 解除
cappy shot                 # 録音対象のウインドウのスクリーンショット
cappy recover <dir>        # 異常終了したセッションを修復
cappy version
```

オプションはセッションディレクトリの前後どちらにも書けます。すべてのコマンドで `--profile <名前>`、`--config <パス>`、`-v` を使えます。

## record

| オプション | 説明 |
| --- | --- |
| `--app <名前>` | 実行ファイル名でアプリを録音: `Zoom.exe`、`ms-teams.exe`、`chrome.exe`（`.exe` は省略可）。別名: `zoom`、`teams`（新旧の Teams）、`webex`、`slack`、`discord`、`chrome`、`edge`、`firefox`、`brave`。その名前で動いているすべてのプロセスを、子プロセスごと録音します。複数可 |
| `--pid <pid>` | プロセスとその子プロセスを録音。複数可 |
| `--system` | 録音しているプロセス自身を除くシステム全体の出力を録音 |
| `--no-mic` / `--mic <名前か ID>` | マイクを録音しない / 入力デバイスを選ぶ（`cappy devices` の名前の一部か ID）。既定は既定の入力デバイスで、変更に追従 |
| `--muted` | マイクをミュートした状態で始める |
| `--shot-title <正規表現>` | スクリーンショットで優先する会議ウインドウのタイトル。複数可（既定はプロファイルの `screenshot.window_titles`） |
| `--out <dir>` / `--name <名前>` | 出力先 / セッション名 |
| `--duration 90m` | この時間で自動停止（`1h30m`、`45s`、`90` は分） |
| `--wait` | 対象のアプリが起動するまで待つ |
| `--transcribe`（`--mix`、`--format md,json,srt`） | 録音後に文字起こし |
| `--summarize` / `--no-summarize` | `--transcribe` の後に要約（既定はプロファイルの `summary.auto`） |
| `--summary-model <id>` / `--summary-prompt <名前\|パス>` | 要約のモデル / テンプレート |
| `--quiet` | 録音の告知メッセージを表示しない |

- Enter で `session.json` の `markers` にマーカーを記録します。先に文字を入力するとラベル付きになります（Backspace で 1 文字削除、Ctrl-U で全消去）。
- 何も入力していないときの Space でマイクをミュート / 解除します。IME の全角スペースでも動きます。
- 何も入力していないときの s でスクリーンショットを保存します（全角の ｓ でも動きます）。
- Ctrl-C で録音を止め、WAV を確定して送信用ファイルまで作ります。停止中の 2 回目の Ctrl-C で変換を省きます（後で `recover` で作れます）。
- WAV のヘッダーは 5 秒ごとに更新するため、強制終了した録音も `cappy recover` で修復できます。
- 録音開始から 1 分たっても相手側に音がないときは、録音対象が違う可能性を警告し、音が来るまでステータス行に `⚠️ 音声なし` を表示します。
- すべてのトラックが完全に無音だったときは、`--transcribe` / `--summarize` を省きます。それでも文字起こしするには `cappy transcribe <dir>` を実行してください。
- 入力デバイスが外れたときは、マイクのトラックを無音で埋めながら 1 秒ごとにデバイスを開き直します（その期間は `gaps` に記録）。既定のデバイスを使っているときは、既定のデバイスの切り替え（ヘッドセットへの切り替えなど）にも途切れなく追従します。
- ディスクの空きが `disk_stop_mb` を下回ると、録音を安全に停止します。

### マイクのミュート

会議アプリはミュート中もマイクを開いたままなので、そのままでは会議アプリでミュートしている間の声も録音されます。会議アプリと一緒に録音もミュートしてください。

- 録音中のターミナルで Space、または別の場所から `cappy mic off` / `on` / `toggle`（`cappy mic` で状態を表示）。複数の録音があるときは `--pid` で選びます。
- 両方をそろえるには、1 つのホットキー（PowerToys の Keyboard Manager や AutoHotkey など）に会議アプリのミュートと `cappy mic toggle` の両方を割り当ててください。
- ミュート中はマイクのトラックを無音で記録するため、トラックの長さは変わりません。ミュートした期間は `session.json` の `mic_mutes` に記録します。
- `cappy mic` と `cappy shot` は `%TEMP%\wincappy\` のファイルで録音を見つけます（`WINCAPPY_RUNTIME_DIR` で変更可）。

### スクリーンショット

- 録音中のターミナルで s、または別の場所から `cappy shot`。`screenshots\001_00-12-34.png`（連番と録音開始からの時刻）に保存します。
- 録音しているプロセスの、表示中のトップレベルウインドウから次の順で選びます: 同じ録音で前に選んだウインドウ（開いている間）、会議のタイトルに一致する最前面のウインドウ、それもなければ最前面のウインドウ（その旨を表示）。
- ほかのウインドウの後ろにあるウインドウも中身ごと撮れます（`PrintWindow`）。最小化したウインドウは撮れません。`--system` のときはプライマリ画面全体を撮ります。
- 会議のタイトルは大文字・小文字を区別しない正規表現で、既定は Google Meet、Zoom、Microsoft Teams、Webex、Whereby / Jitsi Meet です。

## transcribe

| オプション | 説明 |
| --- | --- |
| `--provider google\|aws\|azure\|none` | 既定はプロファイルの `transcribe.provider` |
| `--model <id>` | google: `gemini-*` のモデル、azure: MAI-Transcribe のモデル |
| `--language ja-JP` | 既定はプロファイルの `language` |
| `--mix` | 2 トラックをミックスして送る（課金される音声は約半分。ただし自分と相手を区別できなくなります） |
| `--format md,json,srt` | 出力形式 |
| `--force` | 既存のジョブを破棄してやり直す |
| `--keep-remote` | バケットの音声を残す |
| `--summarize` / `--no-summarize` | 続けて要約（既定は `summary.auto`） |

## summarize

| オプション | 説明 |
| --- | --- |
| `--model <id>` | `gemini-*` は Gemini、`claude-*` は Claude。Bedrock では `global.moonshotai.kimi-k3.1` のような Bedrock のモデル ID も使えます |
| `--effort low\|medium\|high\|xhigh\|max` | 思考の深さ |
| `--force` | 同じ文字起こしとプロンプトの要約があっても作り直す |
| `--prompt <名前\|パス>` | テンプレート: `config.toml` の隣の `prompts\<名前>.md`、またはパス。`{{language}}` と `{{language_code}}` を置き換えます |
| `--print-prompt` | テンプレートを表示して終了（`cappy summarize --print-prompt > %APPDATA%\wincappy\prompts\minutes.md` で雛形を作れます） |
| `--print-system-prompt` | システムプロンプト全体を表示して終了 |

## speakers

| オプション | 説明 |
| --- | --- |
| `--set "<ラベル>=<名前>"` | 名前を指定（複数可）。ラベルは「相手 1」「Remote 1」、またはいまの名前。名前を空にすると名前なしにします |
| `--unset "<ラベル>"` | `--set` で指定した名前を取り消す |
| `--clear` | すべての名前を消す（自動の推定もしなくなります） |
| `--list` | いまの名前と根拠を表示 |
| `--force` / `--model` / `--effort` | 推定し直す / モデル / 思考の深さ |

## 終了コード

| コード | 意味 |
| --- | --- |
| 0 | 成功 |
| 1 | 使い方・設定の誤り |
| 2 | 権限（マイクへのアクセス） |
| 3 | 対象が見つからない（アプリが起動していない、`mic` / `shot` の録音がない） |
| 4 | ファイル・ディスクのエラー |
| 5 | クラウドサービスのエラー |
| 130 | 中断 |
