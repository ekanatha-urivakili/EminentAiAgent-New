# Cloud models and Railway

The gateway can answer with OpenAI, Anthropic Claude, Google Gemini, OpenRouter or any OpenAI-compatible service instead of Ollama. That makes it possible to run it on a server without a GPU, such as Railway. It also works on your Mac, next to Ollama.

Messages, attached files and pictures of a chat go to the provider of the chosen model. The page names that provider above the message box.

## Choose a provider

Set one or more keys. Models are then named `provider/model`, and the model menu groups them by provider.

| Variable | Models are named | Default model |
| --- | --- | --- |
| `ANTHROPIC_API_KEY` | `anthropic/…` | `anthropic/claude-opus-5-6` |
| `OPENAI_API_KEY` | `openai/…` | `openai/gpt-6.2-sol` |
| `GEMINI_API_KEY` | `gemini/…` | none, set `DEFAULT_MODEL` |
| `OPENROUTER_API_KEY` | `openrouter/vendor/…` | none, set `DEFAULT_MODEL` |
| `MODEL_API_BASE_URL`, `MODEL_API_KEY`, `MODEL_API_NAME` | `<name>/…` | none, set `DEFAULT_MODEL` |

`MODEL_API_*` is for any other service with an OpenAI-compatible `/chat/completions` API: Groq, Mistral, DeepSeek, a vLLM server and so on. Take the base URL from its documentation, up to but not including `/chat/completions`. It must use https, except on a private network.

Every key can also come from a file: `ANTHROPIC_API_KEY_FILE=/run/secrets/anthropic`.

Anthropic requires 30-day data retention for `claude-opus-5-6`. If your organization has zero data retention, set `DEFAULT_MODEL=anthropic/claude-opus-5-5`.

## Control the cost

Everyone with an account spends on your key.

| Variable | Default | Effect |
| --- | --- | --- |
| `CLOUD_MODELS` | every model of the key | Comma-separated list of the only cloud models people may use. The gateway enforces it. |
| `CLOUD_CONTEXT_TOKENS` | `128000` | Most context sent with one message. A long chat sends its history again each time, so a lower value costs less. |
| `CLOUD_CONCURRENCY` | `8` | Replies at the same time, when Ollama and image generation are off. |

Also set a spending limit in the provider's console. The gateway has none.

## Deploy on Railway

1. Create a project and add **PostgreSQL** and **Redis**.
2. Add a service from your GitHub repository. [railway.json](../railway.json) selects the gateway's Dockerfile and the health check.
3. Under **Settings → Networking**, generate a domain.
4. Set these variables on the gateway service, then deploy:

   ```bash
   DATABASE_URL=${{Postgres.DATABASE_URL}}
   REDIS_URL=${{Redis.REDIS_URL}}
   ANTHROPIC_API_KEY=…            # or another provider from the table above
   SETUP_TOKEN=…                  # openssl rand -hex 32
   DATA_KEY=…                     # openssl rand -hex 32
   ```

5. Open the domain, choose **Sign up** and enter the setup token. The first account is the admin.

Railway provides the port and the domain itself. If you add or change the domain later, redeploy, because the gateway only answers to the address it knew at startup. For a custom domain also set `PUBLIC_URL=https://chat.example.com`.

Keep `DATA_KEY` safe. It encrypts the authenticator secrets, and those cannot be read without it.

### What a public address changes

- The gateway does not start without a database, so nobody can chat without an account.
- **Every** new account needs `SETUP_TOKEN`. Give it to the people you invite. `OPEN_SIGNUP=true` lets anyone register and spend on your key.
- Without `SETUP_TOKEN` no account can be created.
- The session cookie is only sent over https.

### What does not work there

| Feature | Reason |
| --- | --- |
| PDF and Word attachments | They need `doc-runner`, which shares a Unix socket with the gateway. Text files and pictures work. |
| Agents on a workspace | `workspace-runner` needs a mounted project folder. |
| Images, GIFs, video, voice input | They need the engines on a Mac. |
| Password reset emails, the digest of the job search by mail | The gateway sends mail without a login, which public mail servers refuse. New jobs are still noted in Dot. |
| Mail page | It reads Mailpit, which runs only in `compose.yaml`. |
| A CV as PDF or Word | It needs `doc-runner`. A text file works. |

Run one replica. A reply that is being written lives in the memory of the instance that started it. For the same reason, a deploy cuts off replies that are not finished within 15 seconds.

## Use a cloud model on your Mac

Add the key to `.env` and run `docker compose up -d --build`. Ollama stays the default, and the cloud models appear in the menu. To make one the default, set `DEFAULT_MODEL=anthropic/claude-opus-5-6`.

To run without Ollama, set `OLLAMA_BASE_URL=off` and make sure that `DEFAULT_MODEL` is empty or names a cloud model.

## When something fails

| Message | What to do |
| --- | --- |
| `configuration_invalid` in the deploy log | The text next to it names the variable to fix. |
| `host not allowed` | The domain changed after the last deploy. Redeploy, or set `PUBLIC_URL`. |
| "refused the API key" | Check the variable that the message names. |
| "does not offer this model to your account" | Choose another model, or check the name in `DEFAULT_MODEL`. |
| "out of credit or over its limit" | Add credit in the provider's console. |

**Logs** in the left menu shows failed requests to the admin with the status and error code, never with the text of a chat.
