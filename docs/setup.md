# Setup

English | [日本語](./setup.ja.md)

## Config file

`cappy init` creates `%APPDATA%\wincappy\config.toml` (`WINCAPPY_CONFIG` to use another path). [config.example.toml](../config.example.toml) lists every setting. The layout is the same as cappy's: profiles `[profiles.<name>]` with `google` / `aws` / `azure` accounts, `transcribe`, `summary`, `speakers` and `screenshot` sections. Choose a profile with `--profile <name>`.

Do not write credentials in the config file.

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

- Credentials come from the AWS SDK's default chain: `AWS_PROFILE`, `%USERPROFILE%\.aws\config` (SSO: `aws sso login`), environment variables.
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
