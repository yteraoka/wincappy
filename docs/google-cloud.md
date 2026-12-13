# Google Cloud credentials on Windows

English | [日本語](./google-cloud.ja.md)

wincappy (both `cappy.exe` and the tray app `wincappy.exe`) uses Google Cloud's **Application Default Credentials** (ADC) for Gemini transcription, Claude / Gemini summaries and the Cloud Storage bucket. No credentials go in `config.toml`. ADC are looked up in this order:

1. The JSON file named by the environment variable `GOOGLE_APPLICATION_CREDENTIALS`
2. `%APPDATA%\gcloud\application_default_credentials.json`, made by `gcloud auth application-default login` (`%CLOUDSDK_CONFIG%\application_default_credentials.json` when `CLOUDSDK_CONFIG` is set, as gcloud does)
3. The metadata server, when wincappy runs on a Google Cloud VM

For your own PC, sign in with your Google account (1 below). Use a service account (2 or 3) when your organization requires one.

## 1. Sign in with your Google account (recommended)

### Install the Google Cloud CLI

Use the installer from [Install the gcloud CLI](https://cloud.google.com/sdk/docs/install#windows), or winget:

```powershell
winget install --id Google.CloudSDK
```

Open a new terminal window afterwards so that `gcloud` is on the `PATH`.

> Run `gcloud` in Windows (PowerShell or Command Prompt), not in WSL. Credentials made in WSL are saved in the Linux home directory, where wincappy does not look.

### Sign in

```powershell
gcloud auth login                         # the gcloud CLI itself (for the commands below)
gcloud config set project my-project
gcloud auth application-default login     # the credentials for wincappy (ADC)
```

`gcloud auth application-default login` opens the browser; sign in and allow access. The credentials are saved in `%APPDATA%\gcloud\application_default_credentials.json`. On a PC without a browser, add `--no-browser` and follow the instructions.

`gcloud auth login` and `gcloud auth application-default login` are separate: the first is for the `gcloud` command, the second is what wincappy uses. You need the second even if you have done the first.

### Prepare the project

```powershell
gcloud services enable aiplatform.googleapis.com storage.googleapis.com --project my-project
gcloud storage buckets create gs://my-wincappy-bucket --project my-project --location us --uniform-bucket-level-access
```

Your Google account needs these roles on the project (an owner or editor already has them):

| Role | For |
| --- | --- |
| Vertex AI User (`roles/aiplatform.user`) | Gemini transcription, Claude / Gemini summaries |
| Storage Object User (`roles/storage.objectUser`) on the bucket | uploading and deleting the audio to transcribe |
| Service Usage Consumer (`roles/serviceusage.serviceUsageConsumer`) | `project_id` is sent as the quota project (`x-goog-user-project`) with your account's credentials |

To use Claude for summaries, enable the model in Vertex AI Model Garden first.

### Write the project in the config

`cappy config edit` lists the projects and buckets your account can see, or edit `%APPDATA%\wincappy\config.toml`:

```toml
[profiles.default.google]
project_id = "my-project"
bucket = "my-wincappy-bucket"
```

### Check

```powershell
cappy doctor
```

It checks the credentials, the bucket and access to the models. If the tray app was already running, quit it from its menu and start it again.

## 2. Impersonate a service account

If your organization gives you a service account instead of direct access, sign in with your account and impersonate the service account. No key file is needed.

```powershell
gcloud auth application-default login --impersonate-service-account wincappy@my-project.iam.gserviceaccount.com
```

Your account needs Service Account Token Creator (`roles/iam.serviceAccountTokenCreator`) on the service account, and the service account needs the Vertex AI and bucket roles above.

## 3. Service account key file

Use a key file only when the methods above are not possible: a key does not expire and must be kept safe. Many organizations do not allow key creation.

```powershell
mkdir "$env:APPDATA\wincappy\keys" -Force
gcloud iam service-accounts keys create "$env:APPDATA\wincappy\keys\wincappy-sa.json" --iam-account wincappy@my-project.iam.gserviceaccount.com

# Set the variable for your Windows user (kept after sign-out)
[Environment]::SetEnvironmentVariable('GOOGLE_APPLICATION_CREDENTIALS', "$env:APPDATA\wincappy\keys\wincappy-sa.json", 'User')
```

The variable applies to programs started afterwards: open a new terminal window, and quit and start the tray app again. When `GOOGLE_APPLICATION_CREDENTIALS` is set, it is used instead of the credentials from `gcloud auth application-default login`.

To stop using the key, remove the variable and delete the key:

```powershell
[Environment]::SetEnvironmentVariable('GOOGLE_APPLICATION_CREDENTIALS', $null, 'User')
gcloud iam service-accounts keys list --iam-account wincappy@my-project.iam.gserviceaccount.com
gcloud iam service-accounts keys delete <KEY_ID> --iam-account wincappy@my-project.iam.gserviceaccount.com
```

## Troubleshooting

| Message or symptom | What to do |
| --- | --- |
| "Application Default Credentials are not set up" | Run `gcloud auth application-default login`. If `GOOGLE_APPLICATION_CREDENTIALS` is set, check that the file exists (`echo $env:GOOGLE_APPLICATION_CREDENTIALS`). |
| "Cannot get a Google Cloud access token", `invalid_grant`, `reauth related error` | The sign-in has expired (your organization may limit the session length). Run `gcloud auth application-default login` again. |
| `403` / `PERMISSION_DENIED` | Check the roles above, that the APIs are enabled and that `project_id` is right. For Claude, check that the model is enabled in Model Garden. |
| Works in the terminal but not in the tray app | The tray app keeps the environment it was started with. Quit it from the menu and start it again. |
| Behind a proxy | Set `HTTPS_PROXY` (for example `[Environment]::SetEnvironmentVariable('HTTPS_PROXY', 'http://proxy.example.com:8080', 'User')`), then open a new terminal and restart the tray app. |

To check the credentials without wincappy:

```powershell
gcloud auth application-default print-access-token
```

To remove the saved credentials:

```powershell
gcloud auth application-default revoke
```
