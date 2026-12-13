# Setup

English | [日本語](./setup.ja.md)

## Config file

`cappy config edit` creates and edits `%APPDATA%\wincappy\config.toml` (`WINCAPPY_CONFIG` to use another path). [config.example.toml](../config.example.toml) lists every setting. The layout is the same as cappy's: profiles `[profiles.<name>]` with `google` / `aws` / `azure` accounts, `transcribe`, `summary`, `speakers` and `screenshot` sections. Choose a profile with `--profile <name>`.

Do not write credentials in the config file.

### Editing the settings (`cappy config edit`)

`cappy config edit` opens a full-screen editor in the terminal. Choose a profile (or `+ New profile`), then the service to transcribe and summarize with:

- **Google Cloud**: the projects your Application Default Credentials can see, the Cloud Storage buckets of the project and the Gemini transcription models on Vertex AI are listed. The projects of the gcloud configurations in `CLOUDSDK_CONFIG` (or `%APPDATA%\gcloud`) and `CLOUDSDK_CORE_PROJECT` / `GOOGLE_CLOUD_PROJECT` come first.
- **AWS**: the profiles in `%USERPROFILE%\.aws\config` and `credentials` (`AWS_CONFIG_FILE` / `AWS_SHARED_CREDENTIALS_FILE`) and the S3 buckets of the profile are listed. The profile written in the config file is used; leave it unset to use `AWS_PROFILE` (then `AWS_DEFAULT_PROFILE`, then `default`).
- **Azure**: enter the Speech endpoint and choose the MAI-Transcribe model.
- **Summary**: the Claude / Gemini models of Vertex AI, or the models of Amazon Bedrock that the account can actually call (each is checked with a request that is not charged), or the models of a local LLM server.

Keys: ↑↓ move, Enter choose or edit, ←→ change the value, type to filter a list, `s` save, Esc back, Ctrl-C quit without saving. A value that is not listed can be typed with "Enter manually…". Add `--ascii` (or set `WINCAPPY_TUI_ASCII=1`) if the console font cannot show the symbols.

Only the settings you change are rewritten; other settings and comments stay as they are, and the previous file is kept as `config.toml.bak`. `cappy init` still works and opens the same editor.

### Showing the settings (`cappy config show`)

`cappy config show` prints the settings each profile actually uses, including the defaults and the values from the environment (`AWS_PROFILE`, `AWS_REGION`, the region of the AWS profile), each marked with a comment. `--profile <name>` shows one profile, `--raw` prints the file as it is, and `--path` prints its path.

The UI language follows `WINCAPPY_LANG` (`en` / `ja`), then `LANG`, then the Windows display language. The headings and speaker labels in `transcript.md` and `summary.md` follow the meeting language (`language`).

## Google Cloud (Gemini transcription, Claude / Gemini summaries)

See [Google Cloud credentials on Windows](./google-cloud.md) for installing the Google Cloud CLI, signing in, the roles to grant, service accounts and troubleshooting. In short:

```powershell
gcloud auth application-default login
gcloud services enable aiplatform.googleapis.com storage.googleapis.com --project my-project
gcloud storage buckets create gs://my-wincappy-bucket --project my-project --location us --uniform-bucket-level-access
```

- Required permissions: Vertex AI (`roles/aiplatform.user`) and `storage.objects.create/get/delete` on the bucket.
- The audio to send (16 kHz mono WAV) is uploaded to `gs://<bucket>/wincappy/<session id>/` and deleted after transcription (`delete_remote_after`). A lifecycle rule that deletes objects after a day is a good safety net.
- Long recordings are split into chunks of `chunk_minutes` (default 14) and sent in parallel; the results are cached in the session directory, so an interrupted transcription resumes where it stopped.
- To use Claude for summaries, enable the model in Model Garden first.
- `cappy doctor` checks the credentials, the bucket and access to the models.

## AWS (Amazon Transcribe, Bedrock summaries)

See [AWS credentials on Windows](./aws.md) for signing in (SSO, access keys, roles), the bucket, the IAM policy and troubleshooting. In short:

```toml
[profiles.aws.aws]
region = "ap-northeast-1"
bucket = "my-wincappy-bucket"   # same Region

[profiles.aws.transcribe]
provider = "aws"

[profiles.aws.summary]
region = "jp"                   # inference profile scope: global / jp / us / eu / au / apac, or a Region name
```

- Credentials come from the AWS SDK's default chain: the profile (`profile`, else `AWS_PROFILE`) in `%USERPROFILE%\.aws\config` (SSO: `aws sso login`), environment variables.
- Transcribe: `transcribe:StartTranscriptionJob` / `GetTranscriptionJob` / `DeleteTranscriptionJob` / `ListTranscriptionJobs`, and `s3:PutObject` / `GetObject` / `DeleteObject` on the bucket. The audio goes to `s3://<bucket>/wincappy/<session id>/`.
- Bedrock: `bedrock:InvokeModel` and `bedrock:InvokeModelWithResponseStream`, and the model enabled in "Model access". Non-Claude models (`global.moonshotai.kimi-k3.1`, `global.zai.glm-5.3`, ...) are called through the OpenAI-compatible API.

## Azure (MAI-Transcribe)

See [Azure credentials on Windows](./azure.md) for creating the resource, saving the key in Credential Manager, signing in with the Azure CLI and troubleshooting. In short:

```toml
[profiles.azure.azure]
endpoint = "https://my-speech.cognitiveservices.azure.com"

[profiles.azure.transcribe]
provider = "azure"
```

The key is taken from, in order:

1. `AZURE_SPEECH_KEY`
2. Windows Credential Manager: `cmdkey /generic:wincappy-azure-speech:my-speech.cognitiveservices.azure.com /user:key /pass:<key>`
3. A Microsoft Entra ID token from the Azure CLI (`az login`; needs the "Cognitive Services User" role on the resource and a custom domain endpoint)

The audio is sent in the request (no storage). Azure cannot summarize; set `summary.provider` to `google`, `aws` or `local`.

## Local LLM summaries

See [Summaries with a local LLM on Windows](./local-llm.md) for Ollama, LM Studio and llama.cpp, the context length, a server on another PC and troubleshooting. In short:

```toml
[profiles.default.summary]
provider = "local"
base_url = "http://localhost:11434/v1"   # Ollama; LM Studio: http://localhost:1234/v1
model = "qwen3:30b"
```

Any OpenAI-compatible Chat Completions server works. Long meetings need a context length of 32K tokens or more.

## Microphone permission

Windows asks nothing the first time, but recording fails if microphone access is off. Turn on Settings > Privacy & security > Microphone > "Let desktop apps access your microphone". App audio capture (process loopback) needs no permission.
