# Windows で手元の LLM を使って要約する

[English](./local-llm.md) | 日本語

wincappy は、Vertex AI や Amazon Bedrock の代わりに、自分の PC やネットワーク内で動かしている LLM で会議を要約（と話者の名前の推定）できます。OpenAI 互換の Chat Completions API を持つサーバーなら使えます: Ollama、LM Studio、llama.cpp の `llama-server`、vLLM など。

手元で動くのは要約と話者の名前の推定だけです。文字起こしは Google、AWS、Azure のどれかを使うため（Windows では端末内での文字起こしは使えません。[cappy との違い](./differences.ja.md) を参照）、音声はそのクラウドに送られます。

## wincappy からサーバーへの呼び出し

- `POST <base_url>/chat/completions` を `stream: true` で呼びます。システムメッセージとユーザーメッセージ（文字起こしと指示）、`[summary]` の `max_tokens`（既定 32000）を送ります。
- `cappy doctor` は `GET <base_url>/models` で、サーバーにモデルがあるかを確認します。
- API キーや `Authorization` ヘッダーは送りません。キーなしでリクエストを受け付けるサーバーを使ってください（Ollama、LM Studio、`llama-server` は既定でそうなっています）。
- モデルの回答は `content` から取ります。サーバーが別に返す推論（`reasoning_content` など）は使いません。

## 必要なもの

- **コンテキスト長: 32K トークン以上。** 文字起こし全体を 1 回のリクエストで送ります。1 時間の会議でおおよそ 1.5 万〜3 万トークン（英語より日本語のほうが多い）で、これに指示と要約が加わります。サーバーのコンテキストが短いと文字起こしの先頭が切り捨てられ、エラーにならないまま要約から抜け落ちることがよくあります。
- **会議の言語をうまく書けるモデル。** 要約は会議の言語（`language`）で書きます。日本語の会議なら、Qwen 系など日本語の得意なモデルを選んでください。
- **メモリ。** 30B クラスのモデルを 4 ビット量子化で動かすと、GPU のメモリがおよそ 20 GB 必要です（共有メモリやメインメモリでも動きますが、かなり遅くなります）。長いコンテキストにはさらに必要です。小さいモデル（7B〜14B）は速いですが、長い会議の要約の質は落ちます。

## Ollama

1. [ollama.com/download](https://ollama.com/download/windows) から、または winget で Ollama をインストールします:

   ```powershell
   winget install --id Ollama.Ollama
   ```

   Ollama は通知領域に常駐し、`http://localhost:11434` で待ち受けます。

2. モデルをダウンロードします:

   ```powershell
   ollama pull qwen3:30b
   ```

3. コンテキストを十分な長さにします。Ollama の既定のコンテキストは短く、OpenAI 互換 API ではリクエストごとに変えられません。Ollama アプリの設定（**Context length**）で変えるか、ユーザーの環境変数を設定して Ollama を再起動します（通知領域から終了して起動し直す）:

   ```powershell
   [Environment]::SetEnvironmentVariable('OLLAMA_CONTEXT_LENGTH', '32768', 'User')
   ```

   読み込まれているモデルのコンテキストは `ollama ps` で確認できます。

4. 設定ファイル:

   ```toml
   [profiles.default.summary]
   provider = "local"
   base_url = "http://localhost:11434/v1"   # provider = "local" のときの既定値
   model = "qwen3:30b"                      # `ollama list` に出る名前
   ```

## LM Studio

1. [LM Studio](https://lmstudio.ai/) をインストールし、アプリでモデルをダウンロードします。
2. サーバーを起動します。**Developer** タブで **Start server**（ポート 1234）をオンにするか、コマンドラインで:

   ```powershell
   lms server start
   ```

3. コンテキストを 32K トークン以上にしてモデルを読み込みます。アプリで読み込むときに **Context Length** を設定するか:

   ```powershell
   lms load qwen/qwen3-30b-a3b --context-length 32768
   ```

4. 設定ファイル。`model` はサーバーが返すモデル ID です（`lms ls`、または `http://localhost:1234/v1/models`）:

   ```toml
   [profiles.default.summary]
   provider = "local"
   base_url = "http://localhost:1234/v1"
   model = "qwen/qwen3-30b-a3b"
   ```

## llama.cpp（`llama-server`）

```powershell
llama-server -m C:\models\Qwen3-30B-A3B-Q4_K_M.gguf -c 32768 --port 8080
```

```toml
[profiles.default.summary]
provider = "local"
base_url = "http://localhost:8080/v1"
model = "Qwen3-30B-A3B-Q4_K_M"    # llama-server は 1 つのモデルを提供します。ID は http://localhost:8080/v1/models で確認
```

## 別の PC のサーバーを使う

`base_url` には別のマシンも指定できます。たとえばネットワーク内の大きな GPU を積んだ PC です:

```toml
base_url = "http://gpu-box.example.lan:11434/v1"
```

- サーバーをネットワークで待ち受けるようにし（Ollama: そのマシンで `OLLAMA_HOST=0.0.0.0:11434` を設定、LM Studio: **Serve on Local Network**）、そのマシンのファイアウォールでポートを許可してください。
- 文字起こしはそのマシンに送られます。`http://` では暗号化されないので、信頼できるネットワークだけで使うか、サーバーを HTTPS の後ろに置いてください。
- `HTTPS_PROXY` / `HTTP_PROXY` を設定している場合は、サーバーを `NO_PROXY` に追加してください（`localhost` と `127.0.0.1` はプロキシを通りません）。

## 設定

すべて `[profiles.<名前>.summary]` に書きます:

| 設定 | 意味 |
| --- | --- |
| `provider = "local"` | 手元のサーバーを使う |
| `base_url` | サーバーの OpenAI 互換のベース URL（`/v1` で終わる）。既定: `http://localhost:11434/v1` |
| `model` | サーバー上のモデル名。必須 |
| `max_tokens` | 回答の最大長（既定 32000、1024 以上）。サーバーに拒否される場合は小さくしてください |
| `auto`、`prompt`、`instructions_file` | クラウドの場合と同じです（[config.example.toml](../config.example.toml) と [使い方](./usage.ja.md) を参照） |

`provider = "local"` では `effort` と `fallback_model` は使いません。話者の名前の推定（`[speakers]`）も同じサーバーを使います。`[speakers]` の `model` で、同じサーバーの別の（たとえば小さい）モデルを指定できます。

## 確認する

```powershell
cappy doctor
```

`<base_url>/models` に接続して、`model` があるかを確認します。その後、1 つのセッションで試してください:

```powershell
cappy summarize <セッションのディレクトリ>
```

## うまくいかないとき

| メッセージ・症状 | 対処 |
| --- | --- |
| 「手元の LLM サーバーにつながりません」 | サーバー（通知領域の Ollama、LM Studio のサーバー、`llama-server`）を起動し、`base_url`（ホスト、ポート、`/v1`）を確認してください。 |
| 「手元のサーバーにモデル ... がありません」 | メッセージに出ている一覧の名前を使ってください。Ollama なら `ollama pull <モデル>`。 |
| 「summary.model が設定されていません」 | `[profiles.<名前>.summary]` に `model` を書いてください。 |
| HTTP 404 | `base_url` が `/v1` で終わっているか、サーバーにモデルがあるかを確認してください。 |
| 長さやトークンについての HTTP 400 | `max_tokens` を小さくするか、コンテキストを長くしてモデルを読み込んでください。 |
| 要約に会議の最初のほうが入らない、途中で切れる | コンテキストが短すぎます。32K トークン以上にしてください（上の各サーバーの節を参照）。 |
| とても遅い | モデルが GPU のメモリに収まらず CPU で動いています。小さいモデルか、小さい量子化を使ってください。最初のリクエストはモデルの読み込みも待ちます。 |
| 要約に `<think>` ... が入る | モデルが推論を回答に書いています。サーバーやモデルの設定で思考をオフにするか、思考しないモデルを使ってください。 |
