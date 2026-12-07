# Windows での Azure の認証設定

[English](./azure.md) | 日本語

wincappy（`cappy.exe` とタスクトレイアプリ `wincappy.exe` の両方）は、Azure Speech リソースの MAI-Transcribe で文字起こしができます。Azure は文字起こしだけに使います。要約には `[summary]` の `provider` を `google`、`aws`、`local` のどれかにしてください（要約しないこともできます）。

音声はリクエストに入れて送るため、ストレージアカウントは不要です。`config.toml` に認証情報は書きません。認証情報は次の順に探します:

1. 環境変数 `AZURE_SPEECH_KEY`（リソースのキー）
2. Windows の資格情報マネージャー: リソースのキーを保存した `wincappy-azure-speech:<エンドポイントのホスト名>` という名前の汎用資格情報
3. `az login` 済みの Azure CLI から取得する Microsoft Entra ID のトークン（`az account get-access-token`）

## Speech リソースを作る

MAI-Transcribe が提供されているリージョンに **Azure AI Speech**（または Azure AI services / Foundry）のリソースを作ります。Azure portal か Azure CLI で作成します:

```powershell
az group create --name my-rg --location eastus
az cognitiveservices account create --name my-speech --resource-group my-rg --kind SpeechServices --sku S0 --location eastus --custom-domain my-speech --yes
```

`--custom-domain` を付けるとリソースのエンドポイントが `https://my-speech.cognitiveservices.azure.com` になります。Microsoft Entra ID でログインして使う場合に必要です。設定ファイルに書きます:

```toml
[profiles.azure.azure]
endpoint = "https://my-speech.cognitiveservices.azure.com"
# region = "eastus"          # endpoint の代わり（キーの場合のみ）

[profiles.azure.transcribe]
provider = "azure"
model = "MAI-Transcribe-2.5"

[profiles.azure.summary]
provider = "google"          # azure では要約できません
```

Foundry のプロジェクトのエンドポイント（`.../api/projects/<名前>`）を書いても使えます（ホスト名だけを使います）。

## 1. リソースのキーを資格情報マネージャーに保存する（おすすめ）

キーは Windows のユーザーごとに暗号化して保存され、環境変数にも残りません。

キーは Azure portal のリソースの **キーとエンドポイント** で確認するか、次のコマンドで取得します:

```powershell
az cognitiveservices account keys list --name my-speech --resource-group my-rg --query key1 --output tsv
```

保存します。名前は `wincappy-azure-speech:` の後に `endpoint` のホスト名を付けたものです（`endpoint` の代わりに `region` を書いた場合、ホスト名は `<リージョン>.api.cognitive.microsoft.com`）:

```powershell
cmdkey /generic:wincappy-azure-speech:my-speech.cognitiveservices.azure.com /user:key /pass
# Password: （キーを貼り付ける。表示はされません）
```

`/pass` に値を付けないとキーの入力を求められるので、PowerShell の履歴にキーが残りません。**コントロールパネル > 資格情報マネージャー > Windows 資格情報** でも確認できます。

確認と削除:

```powershell
cmdkey /list:wincappy-azure-speech*
cmdkey /delete:wincappy-azure-speech:my-speech.cognitiveservices.azure.com
```

Azure でキーを再生成したら、同じコマンドで新しいキーを保存してください。

## 2. Azure CLI で Microsoft Entra ID を使う（キー不要）

リソースでキーが無効になっている（`disableLocalAuth`）場合や、キーを扱いたくない場合は、Azure CLI でログインします。wincappy はトークンが必要になると `az account get-access-token` を実行します。

[Windows への Azure CLI のインストール](https://learn.microsoft.com/ja-jp/cli/azure/install-azure-cli-windows) から、または winget でインストールします:

```powershell
winget install --id Microsoft.AzureCLI
```

新しいターミナルを開いてからログインします:

```powershell
az login
```

自分のアカウントに、リソースの **Cognitive Services ユーザー**（Cognitive Services User）ロールを付けます（リソースのオーナーが付けられます。反映まで数分かかることがあります）:

```powershell
$id = az cognitiveservices account show --name my-speech --resource-group my-rg --query id --output tsv
az role assignment create --assignee user@example.com --role "Cognitive Services User" --scope $id
```

- リソースにカスタムドメインのエンドポイント（`https://<名前>.cognitiveservices.azure.com`）が必要です。`region` だけでは Entra ID は使えません。
- キーが見つからないことが条件です。`AZURE_SPEECH_KEY` を設定していたり、資格情報マネージャーに保存していたりすると、キーが優先されます。
- タスクトレイアプリは、起動したときの `PATH` から `az` を探します。トレイアプリの起動中に Azure CLI をインストールした場合は、メニューから終了して起動し直してください。

## 3. 環境変数 `AZURE_SPEECH_KEY`

簡単ですが、実行するすべてのプログラムからキーが見えます。Windows のユーザー環境変数に設定します:

```powershell
[Environment]::SetEnvironmentVariable('AZURE_SPEECH_KEY', '<キー>', 'User')
```

設定した後に起動したプログラムから有効になります。新しいターミナルを開き、トレイアプリは起動し直してください。資格情報マネージャーや Azure CLI より優先されます。削除するには:

```powershell
[Environment]::SetEnvironmentVariable('AZURE_SPEECH_KEY', $null, 'User')
```

## 確認する

```powershell
cappy doctor --profile azure
```

1 秒の無音を MAI-Transcribe に送って、エンドポイント、認証、モデルを確認します。

## うまくいかないとき

| メッセージ・症状 | 対処 |
| --- | --- |
| 「Azure Speech の認証情報がありません」 | 資格情報マネージャーにキーを保存する（名前が `endpoint` のホスト名と合っているか `cmdkey /list:wincappy-azure-speech*` で確認）、`AZURE_SPEECH_KEY` を設定する、`az login` を実行する、のどれかを行ってください。 |
| 「Azure Speech のエンドポイントが設定されていません」「... azure.endpoint が不正です」 | `[profiles.<名前>.azure]` に `endpoint = "https://<名前>.cognitiveservices.azure.com"`（または `region`）を書いてください。 |
| `401` | キーがこのリソースのものではないか、再生成されています。今のキーを保存し直してください。 |
| Azure CLI を使っていて `403` | リソースの **Cognitive Services ユーザー** ロール（付けてから数分待つ）、正しいテナントにログインしているか（`az account show`）、`endpoint` がカスタムドメインかを確認してください。 |
| `AADSTS...` や「Please run 'az login'」などの `az` のエラー | ログインの期限切れです。`az login` をもう一度実行してください。 |
| モデルが見つからない | リソースのリージョンで MAI-Transcribe が提供されているか、`[transcribe]` の `model` を確認してください。 |
| ターミナルでは動くがタスクトレイアプリでは動かない | トレイアプリは起動したときの環境変数を使い続けます。メニューから終了して起動し直してください。 |
| プロキシの内側にいる | ユーザーの環境変数に `HTTPS_PROXY` を設定してください（`[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`）。その後、新しいターミナルを開き、トレイアプリを起動し直します。Azure CLI もこの設定を使います。 |
