# Windows での Google Cloud の認証設定

[English](./google-cloud.md) | 日本語

wincappy（`cappy.exe` とタスクトレイアプリ `wincappy.exe` の両方）は、Gemini の文字起こし、Claude / Gemini の要約、Cloud Storage のバケットに Google Cloud の **Application Default Credentials**（ADC）を使います。`config.toml` に認証情報は書きません。ADC は次の順に探します:

1. 環境変数 `GOOGLE_APPLICATION_CREDENTIALS` で指定した JSON ファイル
2. `gcloud auth application-default login` で作られる `%APPDATA%\gcloud\application_default_credentials.json`（gcloud と同じく、`CLOUDSDK_CONFIG` を設定していれば `%CLOUDSDK_CONFIG%\application_default_credentials.json`）
3. Google Cloud の VM で動かしている場合はメタデータサーバー

自分の PC では Google アカウントでログインする方法（下の 1）がおすすめです。組織でサービスアカウントを使う決まりがある場合は 2 か 3 を使ってください。

## 1. Google アカウントでログインする（おすすめ）

### Google Cloud CLI をインストールする

[gcloud CLI のインストール](https://cloud.google.com/sdk/docs/install?hl=ja#windows) のインストーラーを使うか、winget でインストールします:

```powershell
winget install --id Google.CloudSDK
```

インストール後は、`gcloud` に `PATH` が通るように新しいターミナルを開いてください。

> `gcloud` は WSL ではなく Windows（PowerShell かコマンドプロンプト）で実行してください。WSL で作った認証情報は Linux のホームディレクトリに保存され、wincappy からは見えません。

### ログインする

```powershell
gcloud auth login                         # gcloud コマンド自体の認証（下のコマンド用）
gcloud config set project my-project
gcloud auth application-default login     # wincappy が使う認証情報（ADC）
```

`gcloud auth application-default login` を実行するとブラウザが開くので、ログインしてアクセスを許可します。認証情報は `%APPDATA%\gcloud\application_default_credentials.json` に保存されます。ブラウザのない PC では `--no-browser` を付けて、表示される手順に従ってください。

`gcloud auth login` と `gcloud auth application-default login` は別物です。前者は `gcloud` コマンド用、後者が wincappy の使う認証情報です。前者を済ませていても後者が必要です。

### プロジェクトを準備する

```powershell
gcloud services enable aiplatform.googleapis.com storage.googleapis.com --project my-project
gcloud storage buckets create gs://my-wincappy-bucket --project my-project --location us --uniform-bucket-level-access
```

Google アカウントには、プロジェクトで次のロールが必要です（オーナーや編集者には含まれています）:

| ロール | 用途 |
| --- | --- |
| Vertex AI ユーザー（`roles/aiplatform.user`） | Gemini の文字起こし、Claude / Gemini の要約 |
| バケットの Storage オブジェクト ユーザー（`roles/storage.objectUser`） | 文字起こしする音声のアップロードと削除 |
| Service Usage ユーザー（`roles/serviceusage.serviceUsageConsumer`） | アカウントの認証情報では `project_id` を割り当てプロジェクト（`x-goog-user-project`）として送るため |

要約に Claude を使うときは、先に Vertex AI の Model Garden でモデルを有効にしてください。

### 設定ファイルにプロジェクトを書く

`cappy config edit` でアカウントから見えるプロジェクトとバケットを一覧から選ぶか、`%APPDATA%\wincappy\config.toml` を編集します:

```toml
[profiles.default.google]
project_id = "my-project"
bucket = "my-wincappy-bucket"
```

### 確認する

```powershell
cappy doctor
```

認証、バケット、モデルへのアクセスを確認します。タスクトレイアプリを起動済みだった場合は、メニューから終了して起動し直してください。

## 2. サービスアカウントの権限を借用する

直接の権限ではなくサービスアカウントが用意されている場合は、自分のアカウントでログインしてサービスアカウントを借用します。キーファイルは不要です。

```powershell
gcloud auth application-default login --impersonate-service-account wincappy@my-project.iam.gserviceaccount.com
```

自分のアカウントにはそのサービスアカウントに対する「サービス アカウント トークン作成者」（`roles/iam.serviceAccountTokenCreator`）が、サービスアカウントには上の Vertex AI とバケットのロールが必要です。

## 3. サービスアカウントのキーファイルを使う

上の方法が使えない場合だけキーファイルを使ってください。キーには有効期限がなく、厳重に管理する必要があります。キーの作成を禁止している組織も多くあります。

```powershell
mkdir "$env:APPDATA\wincappy\keys" -Force
gcloud iam service-accounts keys create "$env:APPDATA\wincappy\keys\wincappy-sa.json" --iam-account wincappy@my-project.iam.gserviceaccount.com

# Windows のユーザー環境変数に設定（サインアウトしても残ります）
[Environment]::SetEnvironmentVariable('GOOGLE_APPLICATION_CREDENTIALS', "$env:APPDATA\wincappy\keys\wincappy-sa.json", 'User')
```

環境変数は、設定した後に起動したプログラムから有効になります。新しいターミナルを開き、タスクトレイアプリは終了して起動し直してください。`GOOGLE_APPLICATION_CREDENTIALS` が設定されていると、`gcloud auth application-default login` の認証情報より優先されます。

キーを使うのをやめるときは、環境変数を消してキーを削除します:

```powershell
[Environment]::SetEnvironmentVariable('GOOGLE_APPLICATION_CREDENTIALS', $null, 'User')
gcloud iam service-accounts keys list --iam-account wincappy@my-project.iam.gserviceaccount.com
gcloud iam service-accounts keys delete <KEY_ID> --iam-account wincappy@my-project.iam.gserviceaccount.com
```

## うまくいかないとき

| メッセージ・症状 | 対処 |
| --- | --- |
| 「Application Default Credentials が設定されていません」 | `gcloud auth application-default login` を実行してください。`GOOGLE_APPLICATION_CREDENTIALS` を設定している場合は、そのファイルがあるか確認してください（`echo $env:GOOGLE_APPLICATION_CREDENTIALS`）。 |
| 「アクセストークンを取得できません」、`invalid_grant`、`reauth related error` | ログインの期限切れです（組織でセッションの長さを制限している場合があります）。`gcloud auth application-default login` をもう一度実行してください。 |
| `403` / `PERMISSION_DENIED` | 上のロール、API の有効化、`project_id` を確認してください。Claude の場合は Model Garden でモデルが有効か確認してください。 |
| ターミナルでは動くがタスクトレイアプリでは動かない | トレイアプリは起動したときの環境変数を使い続けます。メニューから終了して起動し直してください。 |
| プロキシの内側にいる | `HTTPS_PROXY` を設定してください（例: `[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`）。その後、新しいターミナルを開き、トレイアプリを起動し直します。 |

wincappy を使わずに認証情報を確認するには:

```powershell
gcloud auth application-default print-access-token
```

保存した認証情報を削除するには:

```powershell
gcloud auth application-default revoke
```
