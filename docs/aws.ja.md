# Windows での AWS の認証設定

[English](./aws.md) | 日本語

wincappy（`cappy.exe` とタスクトレイアプリ `wincappy.exe` の両方）は、Amazon Transcribe での文字起こしと Amazon Bedrock での要約に AWS を使います。認証情報は AWS SDK を使って AWS CLI と同じ場所から読みます。`config.toml` に認証情報は書きません。

**使うプロファイル:** `AWS_PROFILE`、`[profiles.<名前>.aws]` の `profile`、`AWS_DEFAULT_PROFILE`、`default` の順です。

**使うリージョン:** `[profiles.<名前>.aws]` の `region`、`AWS_REGION` / `AWS_DEFAULT_REGION`、プロファイルの `region` の順です。

プロファイルには、`%USERPROFILE%\.aws\config` と `%USERPROFILE%\.aws\credentials` で AWS SDK が対応しているものをすべて使えます: IAM Identity Center（SSO）、アクセスキー、ロールの引き受け、`credential_process`。環境変数 `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_SESSION_TOKEN` も使えます。

## AWS CLI をインストールする

wincappy 自体は AWS CLI を使いませんが、ログインや上のファイルの作成には AWS CLI を使うのが簡単です。[AWS CLI のインストール](https://docs.aws.amazon.com/ja_jp/cli/latest/userguide/getting-started-install.html) のインストーラーを使うか、winget でインストールします:

```powershell
winget install --id Amazon.AWSCLI
```

インストール後は、`aws` に `PATH` が通るように新しいターミナルを開いてください。

> `aws` は WSL ではなく Windows（PowerShell かコマンドプロンプト）で実行してください。WSL で作ったファイルは Linux のホームディレクトリにあり、wincappy からは見えません。

## 1. IAM Identity Center（SSO）（おすすめ）

組織で IAM Identity Center を使って AWS にログインしている場合は、最初に一度プロファイルを作ります:

```powershell
aws configure sso
# SSO session name: my-sso
# SSO start URL: https://my-org.awsapps.com/start
# SSO region: ap-northeast-1
# （ブラウザが開くのでログインし、アカウントとロールを選ぶ）
# Default client Region: ap-northeast-1
# Profile name: wincappy
```

その後は、セッションが切れたら（通常 8〜12 時間ごと）ログインし直します:

```powershell
aws sso login --profile wincappy
```

設定ファイルにプロファイルを書きます:

```toml
[profiles.aws.aws]
profile = "wincappy"
region = "ap-northeast-1"
bucket = "my-wincappy-bucket"   # 同じリージョン
```

## 2. IAM ユーザーのアクセスキー

SSO を使えない場合だけアクセスキーを使ってください。アクセスキーには有効期限がなく、厳重に管理する必要があります。

```powershell
aws configure --profile wincappy
# AWS Access Key ID: AKIA...
# AWS Secret Access Key: ...
# Default region name: ap-northeast-1
# Default output format: json
```

キーは `%USERPROFILE%\.aws\credentials` に保存されます。設定ファイルには上と同じく `profile = "wincappy"` を書きます。

## 3. ロールを引き受ける

別のアカウントのロールを使うときは、`%USERPROFILE%\.aws\config` にロールを引き受けるプロファイルを追加します:

```ini
[profile wincappy]
role_arn = arn:aws:iam::123456789012:role/wincappy
source_profile = my-base-profile     # SSO かアクセスキーのプロファイル
region = ap-northeast-1
```

## アカウントを準備する

### S3 バケット

Amazon Transcribe は S3 から音声を読みます。文字起こしするリージョンにバケットを作ってください:

```powershell
aws s3 mb s3://my-wincappy-bucket --region ap-northeast-1 --profile wincappy
```

音声は `s3://<バケット>/wincappy/<セッション ID>/` に置き、文字起こしの後に削除します（`delete_remote_after`）。念のため `wincappy/` 以下を 1 日で削除するライフサイクルルールを付けておくと安心です。

### Bedrock のモデルアクセス

Bedrock で要約するときは、使う推論プロファイルのリージョンで、Amazon Bedrock コンソールの **モデルアクセス** からモデルを有効にしてください。`[profiles.<名前>.summary]` の `region` は推論プロファイルの範囲（`global`、`jp`、`us`、`eu`、`au`、`apac`）かリージョン名です。リージョン名の場合はそのリージョンの Bedrock を呼びます。

```toml
[profiles.aws.summary]
region = "jp"
```

### IAM の権限

ユーザーまたはロールに次のようなポリシーが必要です（バケット名は置き換えてください。Bedrock で一部のモデルだけを許可したい場合は `Resource` を絞ってください）:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "Transcribe",
      "Effect": "Allow",
      "Action": [
        "transcribe:StartTranscriptionJob",
        "transcribe:GetTranscriptionJob",
        "transcribe:DeleteTranscriptionJob",
        "transcribe:ListTranscriptionJobs"
      ],
      "Resource": "*"
    },
    {
      "Sid": "Audio",
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject", "s3:DeleteObject"],
      "Resource": "arn:aws:s3:::my-wincappy-bucket/wincappy/*"
    },
    {
      "Sid": "Bedrock",
      "Effect": "Allow",
      "Action": ["bedrock:InvokeModel", "bedrock:InvokeModelWithResponseStream"],
      "Resource": "*"
    }
  ]
}
```

使わないサービスの部分は省いてください（たとえば文字起こしは Google か Azure で、要約だけ Bedrock を使う場合は `Bedrock` だけ）。

## 確認する

```powershell
aws sts get-caller-identity --profile wincappy   # 認証情報が使えるか
cappy doctor --profile aws                       # wincappy の設定、Amazon Transcribe、要約のモデル
```

環境変数を変えたときは、タスクトレイアプリをメニューから終了して起動し直してください。

## うまくいかないとき

| メッセージ・症状 | 対処 |
| --- | --- |
| 「AWS の設定を読み込めません」 | `config.toml` と `%USERPROFILE%\.aws\config` のプロファイル名を確認してください。`AWS_PROFILE` を設定していると、`config.toml` の `profile` よりそちらが使われます。 |
| 「AWS の認証情報がありません」、`token has expired`、`InvalidGrantException` | SSO のセッションが切れています。`aws sso login --profile <プロファイル>` を実行してください。 |
| `AccessDenied` / `not authorized to perform` | 上の IAM ポリシーを確認してください。S3 の場合は、バケット名と、同じリージョンにあるかを確認してください。 |
| Bedrock でモデルについての `AccessDeniedException`、またはモデルが見つからない | **モデルアクセス** でモデルを有効にし、`[summary]` の `region` を確認してください（その推論プロファイルの範囲でモデルが提供されている必要があります）。 |
| ターミナルでは動くがタスクトレイアプリでは動かない | トレイアプリは起動したときの環境変数を使い続けます。メニューから終了して起動し直してください。 |
| プロキシの内側にいる | ユーザーの環境変数に `HTTPS_PROXY` を設定してください（`[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`）。その後、新しいターミナルを開き、トレイアプリを起動し直します。 |
