# Changelog

## 0.1.1 (unreleased)

- The `To` header is written as `user@example.com` instead of `<user@example.com>`, matching what Mailgun and the earlier Node version sent.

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
