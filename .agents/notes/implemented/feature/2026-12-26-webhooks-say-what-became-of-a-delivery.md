# Agent Note: Webhooks say what became of each delivery

Status: implemented

## Problem

A schedule or workflow with a webhook that did not start gave no hint. The endpoint only knew when it last accepted a delivery, and a sender is told "invalid signature" and nothing else, which is right towards a stranger and useless to the owner. The event filter, a paused schedule and an old secret all looked the same: nothing happened. The only way to try an endpoint was to make the sender send. And the senders that make the secret themselves, such as Stripe, Slack and everything built on Svix, could not be used at all, because an endpoint only knew its own secret and three ways to sign.

## Decision

- **Each endpoint keeps a delivery log** of its latest 50 deliveries, for a week: when, what became of it (started, repeated, not an accepted event, paused, refused), the reason of a refusal and the status the sender got.
- **The log keeps the names of the event and nothing else**: no body, no header, no secret. The names pass the same cleaning as the metadata of a run. Of a delivery that did not prove its sender it keeps only the time and the reason, since the rest is text of a stranger.
- **Refusals in a row with the same reason are one line with a count**, and past a rate they are not written. A sender with an old secret does not push the good deliveries out, and unsigned traffic does not keep the disk busy.
- **The sender still learns nothing new.** The reason is for the owner, over the same permission as the schedules.
- **A test delivery goes the whole way.** The daemon signs a delivery as the sender would and posts it to the endpoint's own address, through the tunnel when one is open, so it also tests that the address reaches the computer. The receiving side knows it by a random id that only this daemon has and answers what a real one would have done. It starts nothing.
- **Stripe, Slack and Standard Webhooks are senders** next to GitHub, GitLab and plain HMAC. Their secret is given to the endpoint: in the form, or on the standard input of `kaji schedule hooks --set-secret`, never as an argument. Slack's check of a new address is answered.
- **A secret belongs to one sender.** Another sender on the same endpoint starts without it.

## Alternatives considered

- **Keeping bodies for a while, to send a delivery again**: they hold customers' and employees' data, and every sender can send again from its own side.
- **The SDKs of Stripe, Slack and Svix**: each brings a client for a whole API for one HMAC, which the standard library has. The checks are tested with the examples that Slack and Standard Webhooks publish.
- **A test that starts a run**: "Run now" does that already, and a test should be free.

## Consequences

- The app offers the new senders and the log only on daemons that have them; an older app shows such a schedule with the sender's id and cannot store its secret.
- Slack's slash commands and buttons are sent as forms and carry no event name, so they pass only a trigger without an event filter.

## Verification

`webhook_senders_test.go` in the package `schedule` covers the published examples, changed and captured deliveries, a change of secrets and the test delivery of every sender, `webhook_log_test.go` in the package `store` the limits of the log and the secrets, `TestWebhookLogAndTestDelivery` the way through the daemon, `schedule_hooks_test.go` in `apps/cli` the command, and `TestKajiScheduleWebhookTriggersVisual` the form.
