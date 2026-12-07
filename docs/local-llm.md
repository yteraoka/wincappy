# Summaries with a local LLM on Windows

English | [日本語](./local-llm.ja.md)

wincappy can summarize meetings (and name the speakers) with an LLM running on your PC or on your network, instead of Vertex AI or Amazon Bedrock. Any server with an OpenAI-compatible Chat Completions API works: Ollama, LM Studio, llama.cpp's `llama-server`, vLLM, and others.

Only the summary and the speaker naming run locally. Transcription still uses Google, AWS or Azure (local transcription is not available on Windows; see [Differences from cappy](./differences.md)), so the audio is still sent to that cloud.

## How wincappy calls the server

- `POST <base_url>/chat/completions` with `stream: true`, a system message and a user message (the transcript and the instructions), and `max_tokens` from `[summary]` (default 32000).
- `GET <base_url>/models` from `cappy doctor`, to check that the model is on the server.
- No API key or `Authorization` header is sent. Use a server that accepts requests without a key (Ollama, LM Studio and `llama-server` do by default).
- The model's answer is taken from `content`. Reasoning that the server returns separately (for example in `reasoning_content`) is not used.

## Requirements

- **Context length: 32K tokens or more.** The whole transcript goes in one request. A one-hour meeting is roughly 15K to 30K tokens (more in Japanese than in English), plus the instructions and the summary. If the server's context is shorter, the start of the transcript is cut off and the summary misses it, often without an error.
- **A model that writes the meeting language well.** The summary is written in the language of the meeting (`language`). For Japanese meetings, choose a model with good Japanese, such as the Qwen family.
- **Memory.** A 30B-class model at 4-bit quantization needs roughly 20 GB of GPU memory (or unified / system memory, much more slowly). A long context needs more on top. Smaller models (7B to 14B) are faster but summarize long meetings less well.

## Ollama

1. Install Ollama from [ollama.com/download](https://ollama.com/download/windows), or with winget:

   ```powershell
   winget install --id Ollama.Ollama
   ```

   Ollama runs in the notification area and listens on `http://localhost:11434`.

2. Download a model:

   ```powershell
   ollama pull qwen3:30b
   ```

3. Make the context long enough. Ollama's default context is short, and the OpenAI-compatible API cannot change it per request. Either set it in the Ollama app's settings (**Context length**), or set the environment variable for your user and restart Ollama (quit it from the notification area, then start it again):

   ```powershell
   [Environment]::SetEnvironmentVariable('OLLAMA_CONTEXT_LENGTH', '32768', 'User')
   ```

   `ollama ps` shows the context of the loaded model.

4. Config:

   ```toml
   [profiles.default.summary]
   provider = "local"
   base_url = "http://localhost:11434/v1"   # the default with provider = "local"
   model = "qwen3:30b"                      # as in `ollama list`
   ```

## LM Studio

1. Install [LM Studio](https://lmstudio.ai/) and download a model in the app.
2. Start the server: in the **Developer** tab, turn on **Start server** (port 1234), or from the command line:

   ```powershell
   lms server start
   ```

3. Load the model with a context of 32K tokens or more: in the app, set **Context Length** when loading, or:

   ```powershell
   lms load qwen/qwen3-30b-a3b --context-length 32768
   ```

4. Config. `model` is the model ID the server lists (`lms ls`, or `http://localhost:1234/v1/models`):

   ```toml
   [profiles.default.summary]
   provider = "local"
   base_url = "http://localhost:1234/v1"
   model = "qwen/qwen3-30b-a3b"
   ```

## llama.cpp (`llama-server`)

```powershell
llama-server -m C:\models\Qwen3-30B-A3B-Q4_K_M.gguf -c 32768 --port 8080
```

```toml
[profiles.default.summary]
provider = "local"
base_url = "http://localhost:8080/v1"
model = "Qwen3-30B-A3B-Q4_K_M"    # llama-server serves one model; check the ID at http://localhost:8080/v1/models
```

## A server on another PC

`base_url` can point to another machine, for example a PC with a large GPU on your network:

```toml
base_url = "http://gpu-box.example.lan:11434/v1"
```

- Make the server listen on the network (Ollama: set `OLLAMA_HOST=0.0.0.0:11434` on that machine; LM Studio: **Serve on Local Network**), and allow the port in its firewall.
- The transcript is sent to that machine. With `http://`, it is not encrypted: use it only on a network you trust, or put the server behind HTTPS.
- If you set `HTTPS_PROXY` / `HTTP_PROXY`, add the server to `NO_PROXY` (`localhost` and `127.0.0.1` never go through the proxy).

## Settings

All in `[profiles.<name>.summary]`:

| Setting | Meaning |
| --- | --- |
| `provider = "local"` | Use the local server |
| `base_url` | The server's OpenAI-compatible base URL, ending with `/v1`. Default: `http://localhost:11434/v1` |
| `model` | The model name on the server. Required |
| `max_tokens` | Maximum length of the answer (default 32000, at least 1024). Lower it if the server rejects it |
| `auto`, `prompt`, `instructions_file` | The same as with the cloud providers (see [config.example.toml](../config.example.toml) and [Usage](./usage.md)) |

`effort` and `fallback_model` are not used with `provider = "local"`. Speaker naming (`[speakers]`) uses the same server; `[speakers] model` can name a different (for example smaller) model on it.

## Check

```powershell
cappy doctor
```

It connects to `<base_url>/models` and checks that `model` is there. Then try one session:

```powershell
cappy summarize <session dir>
```

## Troubleshooting

| Message or symptom | What to do |
| --- | --- |
| "Cannot connect to the local LLM server" | Start the server (Ollama in the notification area, the LM Studio server, `llama-server`) and check `base_url` (host, port, `/v1`). |
| "The local server does not have the model" | Use a name from the list in the message. For Ollama, `ollama pull <model>`. |
| "summary.model is not set" | Set `model` in `[profiles.<name>.summary]`. |
| HTTP 404 | Check that `base_url` ends with `/v1` and that the model is on the server. |
| HTTP 400 about the length or tokens | Lower `max_tokens`, or load the model with a longer context. |
| The summary misses the start of the meeting, or is cut short | The context is too short: set 32K tokens or more (see the server's section above). |
| Very slow | The model does not fit in GPU memory and runs on the CPU. Use a smaller model or a smaller quantization. The first request also waits for the model to load. |
| `<think>` ... in the summary | The model writes its reasoning into the answer. Turn thinking off in the server or the model's settings, or use a model without it. |
