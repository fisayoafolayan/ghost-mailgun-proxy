# Changelog

## 0.1.3

- The relay ingests SES `Open` events and serves them as `opened`, so Ghost's open statistics work when open tracking is enabled on the configuration set.

## 0.1.2

- Optional SES bounce and complaint ingestion from an SQS queue (`SES_EVENTS_QUEUE_URL`). The relay polls the queue, stores events, and permanent bounces and complaints suppress later sends to that address.
- Sends skip suppressed recipients.
- The events endpoint serves stored deliveries, bounces and complaints in Mailgun's format, so Ghost's email statistics work.
- The relay reads Ghost's `v:email-id` and its per-recipient `Message-Id` header, and records the pair with each accepted send to match events to Ghost emails.

## 0.1.1

- The `To` header is written as `user@example.com` instead of `<user@example.com>`, matching what Mailgun sends.

## 0.1.0

First release. A Mailgun-compatible endpoint for Ghost that sends newsletters through Amazon SES.

- `ses` binary: sends each recipient's message through SES with SigV4 signing, retries throttling and transient errors, and paces sends with `SEND_RATE`.
- `stub` binary: forwards messages to Mailpit for local development.
- Accepted batches are stored in a SQLite database (`QUEUE_DIR/queue.db`) before Ghost gets a `200`, so they survive restarts. Recipient outcomes are recorded as they happen, so a restart doesn't resend recipients already handled.
- Corrupt batches are quarantined instead of blocking startup.
- Logs never include recipient addresses, subjects, or upstream response text.
- Invalid numeric settings (`CONCURRENCY`, `BATCH_WORKERS`, `SEND_RATE`, `SHUTDOWN_GRACE_MS`) stop startup with an error that names the variable.
- Graceful shutdown on `SIGTERM` or `SIGINT`. Batches still running at the deadline resume on the next start.
- Known limits: Ghost's delivery, open, and bounce statistics are not populated, and a crash after SES accepts a message but before its outcome is recorded can resend that one message.
