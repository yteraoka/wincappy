# セットアップ

[English](./setup.md) | 日本語

## 設定ファイル

`cappy config edit` で `%APPDATA%\wincappy\config.toml` を作成・編集します（別の場所を使うには `WINCAPPY_CONFIG`）。すべての項目は [config.example.toml](../config.example.toml) にあります。構成は cappy と同じで、`[profiles.<名前>]` のプロファイルに `google` / `aws` / `azure` のアカウント、`transcribe`、`summary`、`speakers`、`screenshot` の各セクションを書きます。プロファイルは `--profile <名前>` で選びます。

設定ファイルに認証情報は書かないでください。

### 設定の編集（`cappy config edit`）

`cappy config edit` はターミナルに全画面のエディターを開きます。プロファイル（または `+ 新しいプロファイル`）を選び、文字起こしと要約に使うサービスを選びます:

- **Google Cloud**: アプリケーションデフォルト認証情報から見えるプロジェクト、そのプロジェクトの Cloud Storage バケット、Vertex AI の Gemini の文字起こしモデルを一覧から選べます。`CLOUDSDK_CONFIG`（なければ `%APPDATA%\gcloud`）の gcloud の構成のプロジェクトと、`CLOUDSDK_CORE_PROJECT` / `GOOGLE_CLOUD_PROJECT` を先頭に出します。
- **AWS**: `%USERPROFILE%\.aws\config` と `credentials`（`AWS_CONFIG_FILE` / `AWS_SHARED_CREDENTIALS_FILE`）のプロファイルと、そのプロファイルの S3 バケットを一覧から選べます。設定ファイルに書いたプロファイルを使います。未設定にすると `AWS_PROFILE`（なければ `AWS_DEFAULT_PROFILE`、`default`）を使います。
- **Azure**: Speech のエンドポイントを入力し、MAI-Transcribe のモデルを選びます。
- **要約**: Vertex AI の Claude / Gemini、Amazon Bedrock のモデルのうち、そのアカウントで実際に呼べるもの（課金されない方法で 1 つずつ確かめます）、または手元の LLM サーバーのモデルを一覧から選べます。

キー: ↑↓ 移動、Enter 選ぶ・編集、←→ 値を変える、文字を入力して一覧を絞り込み、`s` 保存、Esc 戻る、Ctrl-C 保存せずに終了。一覧にない値は「直接入力…」で入力できます。コンソールのフォントで記号が表示できない場合は `--ascii`（または `WINCAPPY_TUI_ASCII=1`）を付けてください。

変更した設定だけを書き換え、ほかの設定やコメントはそのまま残します。元のファイルは `config.toml.bak` に残します。`cappy init` も引き続き使え、同じエディターを開きます。

### 設定の表示（`cappy config show`）

`cappy config show` は、各プロファイルが実際に使う設定を、既定値や環境変数（`AWS_PROFILE`・`AWS_REGION`・AWS プロファイルの region）から決まる値も含めて表示します。どこから決まった値かはコメントで示します。`--profile <名前>` で 1 つのプロファイルだけ、`--raw` でファイルをそのまま、`--path` でファイルのパスを表示します。

表示の言語は `WINCAPPY_LANG`（`en` / `ja`）、`LANG`、Windows の表示言語の順に決まります。`transcript.md` と `summary.md` の見出しや話者名は会議の言語（`language`）に合わせます。

## Google Cloud（Gemini の文字起こし、Claude / Gemini の要約）

Google Cloud CLI のインストール、ログイン、付与するロール、サービスアカウント、うまくいかないときの対処は [Windows での Google Cloud の認証設定](./google-cloud.ja.md) を参照してください。手順の概要:

```powershell
gcloud auth application-default login
gcloud services enable aiplatform.googleapis.com storage.googleapis.com --project my-project
gcloud storage buckets create gs://my-wincappy-bucket --project my-project --location us --uniform-bucket-level-access
```

- 必要な権限: Vertex AI（`roles/aiplatform.user`）と、バケットの `storage.objects.create/get/delete`。
- 送信する音声（16 kHz・モノラルの WAV）は `gs://<バケット>/wincappy/<セッション ID>/` に置き、文字起こしの後に削除します（`delete_remote_after`）。念のため 1 日で削除するライフサイクルルールを付けておくと安心です。
- 長い録音は `chunk_minutes`（既定 14 分）ごとに分けて並行して送ります。結果はセッションディレクトリにキャッシュするため、中断しても続きから再開します。
- 要約に Claude を使うときは、先に Model Garden でモデルを有効にしてください。
- `cappy doctor` で認証、バケット、モデルへのアクセスを確認できます。

## AWS（Amazon Transcribe、Bedrock の要約）

ログイン（SSO、アクセスキー、ロール）、バケット、IAM ポリシー、うまくいかないときの対処は [Windows での AWS の認証設定](./aws.ja.md) を参照してください。概要:

```toml
[profiles.aws.aws]
region = "ap-northeast-1"
bucket = "my-wincappy-bucket"   # 同じリージョン

[profiles.aws.transcribe]
provider = "aws"

[profiles.aws.summary]
region = "jp"                   # 推論プロファイルの範囲: global / jp / us / eu / au / apac、またはリージョン名
```

- 認証情報は AWS SDK の既定の順に探します: `%USERPROFILE%\.aws\config` のプロファイル（`profile`、なければ `AWS_PROFILE`）（SSO は `aws sso login`）、環境変数。
- Transcribe: `transcribe:StartTranscriptionJob` / `GetTranscriptionJob` / `DeleteTranscriptionJob` / `ListTranscriptionJobs` と、バケットの `s3:PutObject` / `GetObject` / `DeleteObject`。音声は `s3://<バケット>/wincappy/<セッション ID>/` に置きます。
- Bedrock: `bedrock:InvokeModel` と `bedrock:InvokeModelWithResponseStream`、「モデルアクセス」でのモデルの有効化。Claude 以外のモデル（`global.moonshotai.kimi-k3.1`、`global.zai.glm-5.3` など）は OpenAI 互換 API で呼び出します。

## Azure（MAI-Transcribe）

リソースの作成、資格情報マネージャーへのキーの保存、Azure CLI でのログイン、うまくいかないときの対処は [Windows での Azure の認証設定](./azure.ja.md) を参照してください。概要:

```toml
[profiles.azure.azure]
endpoint = "https://my-speech.cognitiveservices.azure.com"

[profiles.azure.transcribe]
provider = "azure"
```

キーは次の順に探します:

1. `AZURE_SPEECH_KEY`
2. Windows の資格情報マネージャー: `cmdkey /generic:wincappy-azure-speech:my-speech.cognitiveservices.azure.com /user:key /pass:<キー>`
3. Azure CLI（`az login`）の Microsoft Entra ID トークン（リソースに「Cognitive Services User」ロールと、カスタムドメインのエンドポイントが必要）

音声はリクエストに入れて送ります（ストレージは使いません）。Azure では要約できないため、`summary.provider` を `google`、`aws`、`local` のいずれかにしてください。

## 手元の LLM での要約

Ollama、LM Studio、llama.cpp の設定、コンテキスト長、別の PC のサーバー、うまくいかないときの対処は [Windows で手元の LLM を使って要約する](./local-llm.ja.md) を参照してください。概要:

```toml
[profiles.default.summary]
provider = "local"
base_url = "http://localhost:11434/v1"   # Ollama。LM Studio は http://localhost:1234/v1
model = "qwen3:30b"
```

OpenAI 互換の Chat Completions のサーバーなら使えます。長い会議には 32K トークン以上のコンテキスト長が必要です。

## マイクの許可

初回に確認は出ませんが、マイクへのアクセスがオフだと録音に失敗します。設定 > プライバシーとセキュリティ > マイク で「デスクトップ アプリがマイクにアクセスできるようにする」をオンにしてください。アプリの音声の取り込み（プロセスループバック）には許可は要りません。
