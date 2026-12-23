# Knotera

**Open-source, self-hosted workflow automation.** Connect your apps on a visual canvas and let Knotera do the repetitive work: a small alternative to Zapier, Make, and n8n that runs as one Go program with PostgreSQL and Redis.

![The Knotera editor: a webhook opens a GitHub issue, then posts to Slack](.github/images/editor.png)

[Features](#features) · [Quick start](#quick-start) · [Expressions](#expressions) · [Configuration](#configuration) · [Production](#production) · [How it works](#how-it-works) · [Development](#development)

## Features

- **Visual editor.** Add steps, connect them, and publish when ready. Every save is a new version, so running workflows never change underneath you.
- **Full history.** See which path each execution took, and what went into and came out of every step. Cancel an execution or run it again.
- **Survives crashes.** State is in PostgreSQL. After a restart, executions continue where they stopped, and finished steps are not repeated.
- **Safe by default.** Credentials are encrypted and hidden from the history, and workflows cannot reach your private network unless you allow it.

| | Steps |
|---|---|
| **Start with** | Webhook (with optional signatures), Schedule, Manual |
| **Decide** | If / Else, Switch, Filter, Merge, Delay, Loop |
| **Do** | HTTP Request, Send Email (SMTP), Slack, Discord, Telegram, GitHub Issue, GitHub Comment, Gmail, Add Sheet Row, Read Sheet, PostgreSQL |

![The history of an execution, with the input and output of a step](.github/images/history.png)

## Quick start

You need [Go 1.26](https://go.dev/dl/), [Node 24](https://nodejs.org/), and [Docker](https://docs.docker.com/get-docker/).

**1. Get the code and start PostgreSQL and Redis**

```sh
git clone https://github.com/amr-abdeltawab-ahmed/knotera.git
cd knotera
docker compose up -d --wait
```

**2. Start the backend**

```sh
cd backend
cp .env.example .env
echo "ENCRYPTION_KEY=$(openssl rand -base64 32)" >> .env
set -a; . ./.env; set +a
go run .
```

**3. Start the frontend** in a second terminal, from the project folder

```sh
cd frontend
npm install
npm run dev
```

Open <http://localhost:5173> and create your account. The first account closes registration.

**Your first workflow:** add a Webhook and an HTTP Request, turn the workflow on, then use **Copy curl example** in the webhook's settings to send it a request. The result appears under History.

## Expressions

Steps can use data from earlier ones. Put an expression in `{{ }}` in any text field; conditions are written without the braces.

| Expression | Value |
|---|---|
| `{{ trigger.body.email }}` | A field of the request that started the workflow |
| `{{ nodes.http_1.body.id }}` | A field from the output of an earlier step |
| `trigger.body.amount > 100` | A condition for If / Else or Filter |
| `{{ nodes.loop_1.item.name }}` | A field of the current item, inside a loop |

The editor lists the names that each step can use. The language is [Expr](https://expr-lang.org/docs/language-definition).

## Configuration

Knotera reads environment variables and reports every problem at startup.

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_URL` | required | PostgreSQL 18 connection |
| `REDIS_URL` | required | Redis connection |
| `PUBLIC_URL` | required | Address where people open Knotera; used in webhook URLs |
| `ENCRYPTION_KEY` | required | 32 random bytes in base64, to encrypt credentials |
| `PORT` | `8080` | Port to listen on |
| `ALLOW_SIGNUP` | `false` | Allow more accounts after the first |
| `EXECUTION_RETENTION_DAYS` | `30` | Delete finished executions after this many days; `0` keeps them |
| `WORKER_CONCURRENCY` | `10` | Executions that run at the same time |
| `ALLOWED_PRIVATE_CIDRS` | none | Private networks that workflows may reach, such as `10.0.0.0/8` |
| `TRUST_PROXY` | `false` | Read the client's address from `X-Forwarded-For` |

> [!IMPORTANT]
> Back up `ENCRYPTION_KEY` separately from the database. Without it, saved credentials cannot be recovered and must be entered again.

## Production

The image contains the backend and the built frontend. Database migrations run at startup.

```sh
docker build -t knotera .
docker run -d -p 8080:8080 \
  -e DATABASE_URL=postgres://... \
  -e REDIS_URL=redis://... \
  -e PUBLIC_URL=https://knotera.example.com \
  -e ENCRYPTION_KEY=... \
  knotera
```

- Put it behind a reverse proxy with HTTPS. Set `TRUST_PROXY=true` only if that proxy sets `X-Forwarded-For`.
- You can run several instances with the same database, Redis, and key. A schedule still fires only once.
- `GET /healthz` reports whether PostgreSQL and Redis can be reached.

### Gmail and Google Sheets

Create an OAuth client of the type "Web application" in Google Cloud, and add the redirect address that Knotera shows when you create the credential. Then publish the app there: while it is in testing, Google ends the connection after 7 days.

## How it works

```mermaid
flowchart LR
  Browser -->|REST| API
  Service[External service] -->|Webhook| API
  subgraph Knotera
    API --> Engine[Workers and engine]
  end
  API <--> PG[(PostgreSQL)]
  API -->|Queue| Redis[(Redis)]
  Redis --> Engine
  Engine <--> PG
  Engine --> Apps[Your apps]
```

PostgreSQL holds the truth, and Redis only wakes the workers. If Redis loses its data, executions are delayed but not lost.

**Can an action happen twice?** By default a step acts at most once. If Knotera is stopped in the middle of an action, that step fails and you decide what to do. If you allow retries, the action may be repeated; HTTP requests then carry the same `Idempotency-Key`, so the receiver can ignore the repeat.

**Built with** Go, PostgreSQL, Redis, and [asynq](https://github.com/hibiken/asynq); React, TypeScript, Vite, [React Flow](https://reactflow.dev), Tailwind CSS, Zustand, and TanStack Query.

## Development

```plaintext
backend/
  main.go        configuration and startup
  migrations/    database schema
  internal/      controller → service → repository, engine, nodes, worker
frontend/
  src/           pages, editor, API hooks
  e2e/           browser tests
```

Run the tests with the Docker services started:

```sh
(cd backend && go vet ./... && go test -race ./...)
(cd frontend && npm test && npm run build)
(cd frontend && npx playwright install chromium && npm run e2e)   # against the production image
```

### Add an integration

An integration is one Go file. The editor builds its form from the fields you describe, so it needs no frontend code.

1. Copy [`discord.go`](backend/internal/node/discord.go), a short and complete example, and describe your step and its credential.
2. Write `Run`. Use `callJSON` for JSON APIs, and wrap errors in `Permanent` when trying again cannot help.
3. Add the step to `All` in [`node.go`](backend/internal/node/node.go), and the credential to `CredentialTypes` in [`credential.go`](backend/internal/node/credential.go).
4. Add a case to [`services_test.go`](backend/internal/node/services_test.go).

## License

[MIT](LICENSE)
