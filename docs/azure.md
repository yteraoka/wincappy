# Azure credentials on Windows

English | [日本語](./azure.ja.md)

wincappy (both `cappy.exe` and the tray app `wincappy.exe`) can transcribe with MAI-Transcribe on an Azure Speech resource. Azure is used only for transcription: for summaries, set `[summary] provider` to `google`, `aws` or `local` (or leave summaries out).

The audio is sent in the request, so no storage account is needed. No credentials go in `config.toml`. The credentials are taken from, in order:

1. The environment variable `AZURE_SPEECH_KEY` (the resource key)
2. Windows Credential Manager: a generic credential named `wincappy-azure-speech:<endpoint host>` holding the resource key
3. A Microsoft Entra ID token from the Azure CLI (`az account get-access-token`), after `az login`

## Create the Speech resource

Create an **Azure AI Speech** (or Azure AI services / Foundry) resource in a Region where MAI-Transcribe is offered, in the Azure portal or with the Azure CLI:

```powershell
az group create --name my-rg --location eastus
az cognitiveservices account create --name my-speech --resource-group my-rg --kind SpeechServices --sku S0 --location eastus --custom-domain my-speech --yes
```

`--custom-domain` gives the resource the endpoint `https://my-speech.cognitiveservices.azure.com`, which Microsoft Entra ID sign-in needs. Write it in the config:

```toml
[profiles.azure.azure]
endpoint = "https://my-speech.cognitiveservices.azure.com"
# region = "eastus"          # instead of endpoint, with a key only

[profiles.azure.transcribe]
provider = "azure"
model = "MAI-Transcribe-2.5"

[profiles.azure.summary]
provider = "google"          # azure cannot summarize
```

The endpoint of a Foundry project (`.../api/projects/<name>`) works too; only the host name is used.

## 1. Resource key in Windows Credential Manager (recommended)

The key is kept encrypted for your Windows user and is not in an environment variable.

Get the key from **Keys and Endpoint** of the resource in the Azure portal, or:

```powershell
az cognitiveservices account keys list --name my-speech --resource-group my-rg --query key1 --output tsv
```

Save it. The name is `wincappy-azure-speech:` followed by the host of `endpoint` (with `region` instead of `endpoint`, the host is `<region>.api.cognitive.microsoft.com`):

```powershell
cmdkey /generic:wincappy-azure-speech:my-speech.cognitiveservices.azure.com /user:key /pass
# Password: (paste the key; it is not shown)
```

`/pass` without a value asks for the key, so that it is not left in the PowerShell history. You can see it in **Control Panel > Credential Manager > Windows Credentials** too.

To check or remove it:

```powershell
cmdkey /list:wincappy-azure-speech*
cmdkey /delete:wincappy-azure-speech:my-speech.cognitiveservices.azure.com
```

After you regenerate the key in Azure, save the new one with the same command.

## 2. Microsoft Entra ID with the Azure CLI (no key)

When keys are disabled for the resource (`disableLocalAuth`), or you do not want to handle keys, sign in with the Azure CLI. wincappy runs `az account get-access-token` when it needs a token.

Install the Azure CLI from [Install the Azure CLI on Windows](https://learn.microsoft.com/cli/azure/install-azure-cli-windows), or with winget:

```powershell
winget install --id Microsoft.AzureCLI
```

Open a new terminal window afterwards, then sign in:

```powershell
az login
```

Give your account the **Cognitive Services User** role on the resource (an owner of the resource can do this; it may take a few minutes to apply):

```powershell
$id = az cognitiveservices account show --name my-speech --resource-group my-rg --query id --output tsv
az role assignment create --assignee user@example.com --role "Cognitive Services User" --scope $id
```

- The resource needs a custom domain endpoint (`https://<name>.cognitiveservices.azure.com`); `region` alone does not work with Entra ID.
- No key must be found first: if `AZURE_SPEECH_KEY` is set or a Credential Manager entry exists, the key is used instead.
- The tray app finds `az` on the `PATH` it was started with. If you installed the Azure CLI while the tray app was running, quit it from its menu and start it again.

## 3. Environment variable `AZURE_SPEECH_KEY`

Simple, but every program you run can read the key. Set it for your Windows user:

```powershell
[Environment]::SetEnvironmentVariable('AZURE_SPEECH_KEY', '<key>', 'User')
```

It applies to programs started afterwards: open a new terminal window, and restart the tray app. It is used before Credential Manager and the Azure CLI. To remove it:

```powershell
[Environment]::SetEnvironmentVariable('AZURE_SPEECH_KEY', $null, 'User')
```

## Check

```powershell
cappy doctor --profile azure
```

It sends one second of silence to MAI-Transcribe to check the endpoint, the credentials and the model.

## Troubleshooting

| Message or symptom | What to do |
| --- | --- |
| "No credentials for Azure Speech" | Save the key in Credential Manager (check that the name matches the host of `endpoint`: `cmdkey /list:wincappy-azure-speech*`), set `AZURE_SPEECH_KEY`, or run `az login`. |
| "The Azure Speech endpoint is not set" / "Invalid ... azure.endpoint" | Set `endpoint = "https://<name>.cognitiveservices.azure.com"` (or `region`) in `[profiles.<name>.azure]`. |
| `401` | The key does not belong to this resource, or was regenerated. Save the current key again. |
| `403` with the Azure CLI | Check the **Cognitive Services User** role on the resource (wait a few minutes after assigning it), that you are signed in to the right tenant (`az account show`), and that `endpoint` is the custom domain. |
| `az` errors such as `AADSTS...` or "Please run 'az login'" | The sign-in has expired. Run `az login` again. |
| The model is not found | Check that MAI-Transcribe is offered in the resource's Region, and `model` in `[transcribe]`. |
| Works in the terminal but not in the tray app | The tray app keeps the environment it was started with. Quit it from the menu and start it again. |
| Behind a proxy | Set `HTTPS_PROXY` for your user (`[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`), then open a new terminal and restart the tray app. The Azure CLI uses it too. |
