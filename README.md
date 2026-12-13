# Ghost Mailgun Proxy

Ghost sends newsletters only through Mailgun. This service accepts Ghost's Mailgun requests and delivers the mail through another provider. It ships as two binaries:

- **`stub`** forwards messages to [Mailpit](https://github.com/axllent/mailpit) for local previews. Nothing leaves your machine.
- **`ses`** sends messages through Amazon SES.

It implements only the part of Mailgun's API that Ghost's bulk email uses. Transactional mail still goes through Ghost's SMTP settings.

```mermaid
flowchart LR
  Ghost["Ghost<br/>bulk email"] -->|"Mailgun v3 POST"| Proxy["ghost-mailgun-proxy"]
  Proxy -->|"stub · local"| Mailpit["Mailpit<br/>web UI :8025"]
  Proxy -->|"ses · production"| SES["Amazon SES<br/>SendEmail v2"]
```

## Endpoints

| Method | Path | Purpose |
| --- | --- | --- |
| `POST` | `/v3/{domain}/messages` | Ghost's newsletter request: multipart form data, basic auth with `api:<key>`. The domain appears only in logs and message IDs. |
| `GET` | `/v3/{domain}/events` | Returns stored SES events in Mailgun's format, paged, so Ghost's email stats work. Empty until `SES_EVENTS_QUEUE_URL` is set. |
| `GET` | `/health` | Returns `200` and basic status. Needs no credentials, so Docker health checks work with `API_KEY` set. |

## Configuration

The relay checks numeric settings at startup. An invalid value stops it with an error that names the variable. Empty values count as unset.

### Common

| Variable | Default | Description |
| --- | --- | --- |
| `PORT` | `3000` | HTTP port. |
| `API_KEY` | _(empty)_ | Password Ghost must send. Empty accepts any key. Set it to Ghost's `bulkEmail__mailgun__apiKey`. |

### Local stub (`stub`)

| Variable | Default | Description |
| --- | --- | --- |
| `MAILPIT_URL` | `http://mailpit:8025` | Mailpit's base URL. |

### SES relay (`ses`)

The relay needs at least `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, and `MAIL_FROM`. `.env.example` lists every variable with a placeholder value.

| Variable | Default | Description |
| --- | --- | --- |
| `AWS_ACCESS_KEY_ID` | _(required)_ | SES credentials. |
| `AWS_SECRET_ACCESS_KEY` | _(required)_ | SES credentials. |
| `AWS_SESSION_TOKEN` | _(empty)_ | For temporary credentials. |
| `AWS_DEFAULT_REGION` | `us-east-1` | Region of the SES endpoint. Falls back to `AWS_REGION`. |
| `SES_ENDPOINT` | `https://email.{region}.amazonaws.com` | Override for tests or VPC endpoints. |
| `SES_CONFIGURATION_SET` | _(empty)_ | Attached to each send. Its event destination feeds the queue below; see [Bounce and complaint events](#bounce-and-complaint-events). |
| `MAIL_FROM` | _(empty)_ | `From` address used when the request has none. |
| `SES_EVENTS_QUEUE_URL` | _(empty)_ | HTTPS URL of the SQS queue that carries SES events. See [Bounce and complaint events](#bounce-and-complaint-events). |
| `CONCURRENCY` | `8` | Sends in flight per batch. Must be at least 1. |
| `SEND_RATE` | `0` | Maximum sends per second: a finite number, 0 or more. `0` disables pacing. The SES sandbox allows 1 per second; production accounts are typically around 14. |
| `BATCH_WORKERS` | `2` | Batches sent at the same time. Must be at least 1. |
| `QUEUE_DIR` | `queue` | Directory for the queue database. Mount a volume here. |
| `SHUTDOWN_GRACE_MS` | `8000` | Must not be negative. Time to wait for batches to finish after `SIGTERM` or `SIGINT`. HTTP shutdown gets up to 5 more seconds first. Set the container's stop timeout above the total. |

## Preparing Amazon SES

1. **Verify the sender.** Verify the domain (with DKIM) or the `MAIL_FROM` address in the SES console.
2. **Leave the sandbox.** Until SES production access is granted, sends go only to verified addresses, at one per second.
3. **Grant permissions.** The relay's credentials need `ses:SendEmail`. Add the SQS permissions in [Bounce and complaint events](#bounce-and-complaint-events) if you enable event ingestion.
4. **Enable the account-level suppression list.** SES then stops sending to addresses that hard-bounced or complained. This is a second line of defence: the relay keeps its own suppression list when events are enabled. Run this once in each region:

   ```bash
   aws sesv2 put-account-suppression-attributes \
     --suppressed-reasons BOUNCE COMPLAINT \
     --region us-east-1
   ```

SES suspends accounts whose bounce or complaint rates are too high. With `SES_EVENTS_QUEUE_URL` set, the relay suppresses bad addresses itself; either way, watch the rates in the SES console.

Accepted batches wait in `QUEUE_DIR/queue.db` (SQLite) until they're sent. Each batch stores the full message and attachments, so size the volume for the largest batches you expect to queue. To back up the database while the relay runs, use `sqlite3 queue.db ".backup backup.db"`.

## Setup with Ghost

Point Ghost at the proxy with its Mailgun options. With environment variables:

```yaml
bulkEmail__mailgun__baseUrl: http://mailgun-proxy:3000
bulkEmail__mailgun__apiKey: ${MAIL_PROXY_API_KEY}
bulkEmail__mailgun__domain: ${SITE_DOMAIN}
```

Or in `config.production.json`:

```json
"bulkEmail": {
  "mailgun": {
    "baseUrl": "http://mailgun-proxy:3000",
    "apiKey": "your-shared-secret",
    "domain": "example.com"
  }
}
```

Ghost and the proxy must share a Docker network. `docker-compose.example.yml` shows a complete setup.

## Running it

The image's default command is `stub`. Override it to run `ses` in production:

```yaml
mailgun-proxy:
  image: ghcr.io/fisayoafolayan/ghost-mailgun-proxy:latest
  command: ["ses"]
  environment:
    API_KEY: ${MAIL_PROXY_API_KEY}
    AWS_ACCESS_KEY_ID: ${AWS_ACCESS_KEY_ID}
    AWS_SECRET_ACCESS_KEY: ${AWS_SECRET_ACCESS_KEY}
    MAIL_FROM: newsletter@example.com
```

If the relay restarts repeatedly, read its logs. A configuration error stops it at startup, and the error names the variable. With `restart: unless-stopped`, Docker retries until the value is fixed.

Build and run the image locally:

```bash
docker build -t ghost-mailgun-proxy:latest .
docker run --rm -p 3000:3000 -e API_KEY=local-only ghost-mailgun-proxy:latest
```

Build the binaries without Docker (Go 1.26.12 or newer):

```bash
go build -o bin/ses ./cmd/ses
go build -o bin/stub ./cmd/stub
```

## How it behaves

- **Batches.** Ghost sends up to 1,000 recipients per request. Each recipient gets one message, built once. Retries reuse the same bytes.
- **Production responses.** The relay stores each batch in `QUEUE_DIR` and answers `200`, then sends in the background. It answers `503` only if the batch can't be stored. Recipients that fail after retries are logged; Ghost is not told.
- **Restarts.** A stored batch is never dropped. After a restart, it resumes, and recipients already handled are skipped.
- **Duplicates.** Each recipient's outcome is recorded before the next send starts. If the process dies after SES accepts a message but before the outcome is recorded, that recipient gets the message again. SES's `SendEmail` has no idempotency key, so this window can't be closed.
- **Local responses.** The stub waits for Mailpit. If any recipient fails, it answers `502` and lists the failed addresses.
- **Rejected requests.** The relay answers `400` when there are no recipients, when there is no sender and no `MAIL_FROM`, or when `recipient-variables` is invalid JSON. A body over 25 MiB gets `413`.
- **Retries.** SES throttling (`429`), server errors (`5xx`), and dropped connections or timeouts are retried up to four times with exponential backoff. Other SES errors skip the recipient. A `200` whose body can't be parsed counts as sent.
- **Shutdown.** On `SIGTERM` or `SIGINT` the server stops accepting requests, then the relay waits up to `SHUTDOWN_GRACE_MS`. Batches still running at the deadline stay in `QUEUE_DIR` and resume on the next start.
- **Placeholders.** `%recipient.<key>%` tokens expand per address from Ghost's `recipient-variables`. Custom headers such as `List-Unsubscribe` arrive as `h:<Name>` fields and expand the same way.
- **Statistics.** Ghost tracks clicks itself. Delivery, open and bounce statistics come from the events endpoint and need `SES_EVENTS_QUEUE_URL` and the matching event types enabled on the configuration set; without them those stats stay empty, and suppression falls to SES's account-level list.

### Production request flow

```mermaid
sequenceDiagram
  participant G as Ghost
  participant P as ses
  participant D as SQLite queue
  participant S as Amazon SES

  G->>P: POST /v3/{domain}/messages (up to 1,000 recipients)
  P->>P: check sender and recipients
  alt batch stored
    P->>D: store batch
    P-->>G: 200 Queued
  else storage fails
    P-->>G: 503 retry later
  end
  loop each recipient, paced by CONCURRENCY and SEND_RATE
    P->>P: build MIME message
    P->>S: SendEmail (SigV4 signed)
    alt accepted
      S-->>P: MessageId
      P->>D: record outcome
    else throttled, server error, or dropped connection
      S-->>P: error
      P->>P: retry with backoff (up to 4 attempts)
    else other error, or retries exhausted
      S-->>P: error
      P->>D: record outcome as failed
    end
  end
  P->>D: remove batch once every recipient is handled
```

### Local request flow

```mermaid
sequenceDiagram
  participant G as Ghost
  participant P as stub
  participant M as Mailpit

  G->>P: POST /v3/{domain}/messages
  loop each recipient
    P->>M: POST /api/v1/send
    M-->>P: ID or error
  end
  alt every recipient delivered
    P-->>G: 200 Queued
  else any recipient failed
    P-->>G: 502 with failed addresses
  end
```

## Bounce and complaint events

With `SES_EVENTS_QUEUE_URL` set, the relay reads SES delivery, open, bounce and
complaint events from an SQS queue. Permanent bounces and complaints suppress the
address, so later sends skip it. Everything else is recorded only.

The relay only makes outbound calls to AWS, so nothing needs to be reachable from
the internet.

1. Point `SES_CONFIGURATION_SET` at a configuration set whose events publish to an
   SNS topic.
2. Create an SQS queue, with a dead-letter queue attached so messages that keep
   failing are kept for inspection.
3. Allow the topic to send to the queue, and subscribe the queue to the topic.
   Raw message delivery is optional; both forms are accepted.
4. Give the relay's credentials `sqs:ReceiveMessage` and `sqs:DeleteMessage` on the
   queue.
5. Set `SES_EVENTS_QUEUE_URL` to the queue's HTTPS URL.

A message is deleted only after its events are stored, so a crash or a store
failure leaves it in the queue for redelivery. Redelivered events are stored once.

Recorded events live in the queue database: `events` keeps the kind, SES message
ID and recipient address, and `suppressions` keeps the blocked addresses. Both hold
personal data, so the same rules as the queue apply.

The events endpoint serves these rows to Ghost as `delivered`, `opened`, `failed`
(with a `permanent` or `temporary` severity) and `complained` events, so Ghost's
email statistics show deliveries, opens and bounces. Enable **Deliveries** on the
configuration set's event destination, or delivery rows never arrive. Opens need
**Opens** enabled under the configuration set's open and click tracking; leave
Clicks off, because Ghost tracks clicks itself. Open tracking covers every message
through the configuration set, including newsletters where Ghost's tracking switch
is off. Only events whose message ID matches a newsletter the relay sent are
served; transactional and other mail stay out of Ghost's stats.

## Project layout

- `cmd/ses` and `cmd/stub`: entrypoints.
- `internal/httpapi`: routing, auth, body limit, health.
- `internal/eventapi`: serves stored events in Mailgun's format.
- `internal/payload`: parses Ghost's multipart request and expands placeholders.
- `internal/ses`: SES client, relay, and MIME building ([go-mail](https://github.com/wneessen/go-mail)).
- `internal/spool`: the SQLite queue.
- `internal/sesevents`: SES event parsing and the SQS poller.
- `internal/sqs`: a minimal signed SQS client.
- `internal/sigv4`: SigV4 signer, tested against AWS's published example.
- `internal/stub` and `internal/mailpit`: local path.

## Tests

```bash
go test ./...
go test -race ./...
```

The tests run against a fake Mailpit and a fake SES endpoint, and include a SIGKILL crash test. They need no network access or AWS credentials. The race detector needs a C compiler.

## Security

- **Use TLS outside the Docker network.** Ghost sends the API key as HTTP basic auth.
- **Don't publish the port.** The container listens on every interface on `PORT`. Keep it on the compose network.
- **Event access is by IAM.** The relay needs only `sqs:ReceiveMessage` and `sqs:DeleteMessage` on the events queue, and exposes no inbound endpoint for events.
- **Logs don't identify recipients.** Logs never include addresses, subjects, or upstream response text. A failed send is identified by batch ID and recipient number, which map to the batch in `queue.db` while it's pending.
- **Protect the queue.** `QUEUE_DIR` holds message bodies, attachments, and recipient addresses until they're sent. Batches are deleted once every recipient is handled. Recorded events and suppressions are kept after that, and the events include recipient addresses.
- **Enable the SES suppression list.** See [Preparing Amazon SES](#preparing-amazon-ses).

To report a vulnerability, follow [SECURITY.md](SECURITY.md).

## License

MIT. See [LICENSE](LICENSE).
