# LLMGATE

A single-user (admin-only), OpenAI-compatible gateway that routes all traffic through a shared pool of upstream API keys. Go + SQLite, single container, embedded admin UI.

```mermaid
flowchart LR
    CLI(["Client"])

    subgraph GW["llmgate"]
        direction LR
        A(["auth"]) --> R(["routing"]) --> F(["failover"])
    end

    CLI -- "OpenAI · SSE" --> A
    R -- "shared key pool" --> P1[("channel A")]
    F -. "fallback" .-> P2[("channel B")]

    style CLI fill:#fff7ed,stroke:#ea580c,stroke-width:2px
    style A fill:#e0f2fe,stroke:#0284c7
    style R fill:#e0f2fe,stroke:#0284c7
    style F fill:#e0f2fe,stroke:#0284c7
    style P1 fill:#f0fdf4,stroke:#16a34a
    style P2 fill:#f0fdf4,stroke:#16a34a
```

## Features

- Single-user: only the admin signs in (admin token); there is no user portal or account system.
- Shared upstream key pool: admins record API keys per channel. A key may be a plain value (`sk-...`) or an `AK:SK` pair; the admin can copy the full key, the AK, or the SK separately from the key list.
- Global gateway tokens: admins maintain multiple `sk-` tokens for different clients; all tokens grant access to the whole gateway.
- Channel key pools with priority / weight based routing; downstream switch on rate limit, quota exhaustion, or upstream error.
- Circuit breaker keyed to a consecutive-failure threshold (default 6 failures in 30s) with exponential backoff, cleared automatically after a successful probe.
- API keys and gateway tokens stored AES-256-GCM encrypted; disabling a channel deactivates all of its keys and routes.
- The admin UI covers channels, routes, gateway tokens, request logs, and settings. Request logs keep token usage per request for observability only (no billing).

## Deploy

```bash
cp config.example.yaml config.yaml   # set admin_token and encrypt_seed
docker compose up -d --build   # open http://localhost:3210
```

Setup: sign in with the admin token, create a channel with its upstream API keys and (optionally) test it, then create one or more gateway tokens under **API Key** for your clients.

```bash
curl http://localhost:3210/v1/chat/completions \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"deepseek/deepseek-v4-flash","messages":[{"role":"user","content":"hello"}]}'
```

### Audio endpoints

The gateway also proxies OpenAI-compatible audio APIs:

```bash
# File transcription (multipart/form-data)
curl http://localhost:3210/v1/audio/transcriptions \
  -H "Authorization: Bearer sk-your-token" \
  -F model="qwen/qwen3-asr-flash" \
  -F file=@sample.wav

# Text-to-speech (JSON -> audio bytes)
curl http://localhost:3210/v1/audio/speech \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"google/gemini-3.8-flash-tts","input":"hello","voice":"alloy"}' \
  -o out.mp3

# Realtime (WebSocket); pass model as a query parameter
# ws://localhost:3210/v1/realtime?model=openai/gpt-realtime

# Deepgram-compatible streaming ASR (WebSocket)
# ws://localhost:3210/v1/listen?model=nova-3&language=en
# add &aggregate=1 to receive gateway_transcript/gateway_final on every message

# Deepgram-compatible pre-recorded transcription (raw audio body)
curl "http://localhost:3210/v1/listen?model=nova-3&language=en" \
  -H "Authorization: Token sk-your-token" -H "Content-Type: audio/wav" \
  --data-binary @sample.wav

# Realtime session creation (issued locally, no upstream call)
curl http://localhost:3210/v1/realtime/transcription_sessions \
  -H "Authorization: Bearer sk-your-token" -H "Content-Type: application/json" \
  -d '{"model":"gpt-4o-transcribe","input_audio_format":"pcm16"}'
```

Gateway tokens are accepted with either `Authorization: Bearer sk-...` or
`Authorization: Token sk-...` (the latter matches Deepgram-style clients).

Transcription first forwards to the upstream `/v1/audio/transcriptions`; if the upstream
does not expose that endpoint, it falls back to `/v1/chat/completions` with `input_audio`
(works with chat-audio ASR models such as `qwen3-asr-flash`). That chat fallback is
one-shot and cannot emit partials; use `/v1/realtime` (OpenAI-compatible) or `/v1/listen`
(Deepgram-compatible) for streaming partial results.

Deepgram channels use `Adapter: deepgram` in the channel dialog and authenticate upstream
with `Authorization: Token <key>`. Deepgram has no `/v1/models`, so channel sync uses a
built-in catalog (`nova-3`, `nova-2`, `enhanced`, ...) instead of calling upstream.

Realtime session endpoints (`/v1/realtime/sessions` and
`/v1/realtime/transcription_sessions`) are issued by the gateway itself: they return an
`id`, `expires_at` (10 minutes) and `client_secret.value` (`ek_...`). Browsers can then
connect to `/v1/realtime?api_key=ek_...` or `/v1/listen?api_key=ek_...` without custom
headers. Session tokens are model-bound and are rejected on non-WebSocket requests.

`/v1/listen?aggregate=1` keeps Deepgram's native partial/final messages untouched and adds
`gateway_transcript` (accumulated text with word-level overlap dedup) plus `gateway_final`.
Without `aggregate=1` the gateway is a pure pass-through.

For TTS upstreams that return PCM inside JSON (qwen/grok style), the gateway unwraps and
wraps PCM as WAV; pass `"response_format":"pcm"` to receive raw PCM instead.

Request logs only record token usage per request for observability (no billing):

- transcription: upstream `usage` tokens when returned, otherwise WAV duration × 1000 tokens/s;
- Deepgram pre-recorded: upstream `metadata.duration`, otherwise WAV header duration × 1000 tokens/s;
- speech: upstream usage tokens when returned, otherwise input characters ÷ 4;
- realtime / Deepgram streaming: connection seconds × 1000 tokens/s.

Upstream support is required for each endpoint; if a provider only offers chat-based audio
(e.g. `qwen3-asr-flash` via `input_audio`), use `/v1/chat/completions` instead.

## Configuration

All settings live in `config.yaml` at the repository root (mounted read‑only as `/app/config.yaml` in Docker; the binary reads it via `-config /app/config.yaml`, default `config.yaml`). Copy [`config.example.yaml`](config.example.yaml) to `config.yaml` and fill it in — the real file is git‑ignored because it holds secrets, and must be readable by the container user (uid 10001, e.g. `chmod 644 config.yaml`).

Keys: `http_addr`, `db_path`, `admin_token`, `encrypt_seed`, `gateway_prefix`, `log_level`, `tz`, `proxy`, `trusted_proxies`, `session_ttl_hours`, `shutdown_grace`. `encrypt_seed` must stay unchanged once data exists, otherwise existing channel keys can no longer be decrypted. Apply changes with `make restart`. Circuit-breaker parameters can be tuned in the admin Settings.

## Docs

- Deployment & operations: [deploy.md](docs/deploy.md)
- Design: [design.md](docs/design.md)

## License

[MIT](LICENSE) © 2026 Ma Tianyi