---
outline: [2, 3]
---

# Certificate Deployment

A `cert.deploy` plugin pushes certificates Nginx UI issued or renewed to
places that terminate TLS outside Nginx UI: a CDN, a cloud load balancer, a
mail server, a NAS. It declares kinds of target; a person configures targets
and binds them to certificates, and Nginx UI calls the plugin with the
certificate, its private key and its chain whenever a bound certificate is
issued or renewed, and whenever the person asks.

| Method | Required | Purpose |
| --- | --- | --- |
| `deploy.push` | yes | Push one certificate to one target, or check that it could be pushed. |
| `deploy.validate` | no | Check a target configuration without contacting it. |

The plugin receives private keys, so it must request the `cert.deploy`
permission, which tells the person approving it exactly that. It should also
request `network`.

## Declaring Target Kinds

```json [plugin.json]
"capabilities": ["cert.deploy"],
"permissions": ["cert.deploy", "network"],
"deploy": {
  "targets": [
    {
      "code": "mycdn",
      "name": "MyCDN",
      "configuration": {
        "fields": [
          { "key": "api_token", "display_name": "API token", "required": true, "secret": true },
          { "key": "zone_id", "display_name": "Zone ID", "help_text": "Zone the certificate is bound to", "required": true }
        ]
      }
    }
  ]
}
```

`code`, `name` and `configuration.fields` work as for
[notification channels](./notify.md#configuration-form). The `code` arrives as
`kind`.

`deploy.targets` is in display order: Nginx UI lists one plugin's target kinds
in the order they are declared, and across plugins by plugin id.

## Pushing

```json
{
  "jsonrpc": "2.0", "id": 47, "method": "deploy.push",
  "params": {
    "kind": "mycdn",
    "config": { "api_token": "tok_live_xxx", "zone_id": "zone_123" },
    "certificate": {
      "name": "example.com",
      "domains": ["example.com", "www.example.com"],
      "certificate_pem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
      "private_key_pem": "-----BEGIN EC PRIVATE KEY-----\n...\n-----END EC PRIVATE KEY-----\n",
      "chain_pem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
      "not_after": "2026-12-20T08:15:00Z"
    },
    "dry_run": false
  }
}
```

| Field | Meaning |
| --- | --- |
| `kind`, `config` | The target kind and the values of its form. |
| `certificate.name` | Name of the certificate in Nginx UI. |
| `certificate.domains` | The domains and IP addresses it covers. |
| `certificate.certificate_pem` | The leaf certificate. |
| `certificate.private_key_pem` | The private key of the leaf (PKCS #1, SEC 1 or PKCS #8). |
| `certificate.chain_pem` | The intermediate certificates, issuer of the leaf first. Empty when there is none. |
| `certificate.not_after` | Expiry of the leaf, RFC 3339. |
| `dry_run` | Check only, see below. |
| `locale` | Optional interface language of the person who triggered the push, see Locale below. |

Concatenate `certificate_pem` and `chain_pem` when the target wants the full
chain in one piece.

Answer `{ "message": "..." }` once the target accepted the certificate, with a
short summary of what changed, such as the resource created or replaced. A
push must be idempotent: pushing a certificate the target already serves
succeeds, since Nginx UI retries and people push again. Errors are `-32003`
with `data.field` for causes in the configuration (a revoked token, a zone
that does not exist) and `-32000` otherwise.

### Dry Run

With `dry_run: true`, change nothing at the target. Check what a real push
needs with read-only calls (the target answers, the credentials work, the
resource exists), reject a configuration with an empty required field with
`-32003`, and answer with a `message` saying what a real push would do.

### Protecting the Key

::: danger
- The private key and every `config` value are secrets: never in a log, an
  error or the `message`.
- Do not write the key to disk, except where the target itself needs a file
  (a plugin pushing over SSH writes it on the target, not in its data
  directory).
- Do not keep the key after answering, and push only to what the call's
  `config` names.
:::

## Validating

`deploy.validate` has `kind`, `config`, an optional `certificate` and an
optional `locale` (see Locale below). Check the configuration without
contacting the target: `-32003` with `data.field` for the first problem, `{}`
otherwise. Nginx UI calls it before saving a
target and does not save one it rejects.

```json
{
  "jsonrpc": "2.0", "id": 48, "method": "deploy.validate",
  "params": {
    "kind": "mycdn",
    "config": { "cdn_domain": "cdn.example.com" },
    "certificate": {
      "name": "example.com",
      "domains": ["example.com", "www.example.com"],
      "certificate_pem": "-----BEGIN CERTIFICATE-----\n...\n-----END CERTIFICATE-----\n",
      "not_after": "2026-12-20T08:15:00Z"
    }
  }
}
```

`certificate` describes the certificate the target will serve, without the
private key. Nginx UI sends it when the target is bound to one certificate,
both when a target is saved and when a saved configuration is tested. It is
absent when the target serves all certificates, when Nginx UI cannot read the
certificate file, and when an older Nginx UI calls a plugin.

Check the values against the certificate where they depend on it, such as a
domain the target serves: answer `-32003` with `data.field` naming the field
when the configuration names a domain the certificate does not cover. Compare
a configured wildcard exactly with a DNS SAN and ordinary names with hostname
verification, since a certificate covers only the wildcards it lists. A
plugin that does not implement `deploy.validate`, or an older plugin that
reads only `kind` and `config`, keeps working: Nginx UI falls back to the
configuration alone.

The check is advisory. Nginx UI re-reads the certificate file before every
push, so a certificate replaced between a save and a push is checked then.

## Locale

`deploy.push` and `deploy.validate` accept an optional `locale`: one of the
interface language codes Nginx UI ships, such as `zh_CN`, `zh_TW` or `fr_FR`.
Nginx UI sends the language of the person who triggered a save, test or push
when it knows it, and omits the field for the background pushes that follow an
issuance or renewal. An empty or unknown value means English.

Localize only the detail text of the `-32003` configuration error, which Nginx
UI shows as error `55204`: keep `data.field` as the configuration key and write
every other message in English. A plugin that ignores the field keeps working.

## Stored Values

A target configuration is encrypted at rest, but no read returns the stored
values. A read shows declared non-secret fields as stored; a declared secret
field and every value the current schema does not declare (the plugin is
disabled or uninstalled, or renamed or removed the field) read as the
redaction placeholder `__NGINX_UI_REDACTED__`.

A target remembers the form it was saved with. When the form changes (a field
is added, removed or retyped, its secret flag changes, or another plugin serves
the kind), every non-empty value, not only the secrets, reads as the
placeholder, and a save requires entering every declared value again. This
keeps a value that stopped being secret from becoming readable.

An edit may echo placeholders only for declared secret fields of the stored
kind, and only while the target form is still the one the values were saved
with. The host resolves each placeholder to the stored plaintext and uses
every other submitted value as sent, so a changed non-secret value and an
explicitly typed new secret apply while the credentials the editor left as
placeholders keep their stored value.

The submission need not repeat the stored fields, with or without
placeholders. A declared field the form adds is saved, and a placeholder on
such a field is refused because there is no stored value it could stand for.
A declared non-secret field the form leaves out is cleared, and a stored key
the kind no longer declares is dropped when the form leaves it out. A
declared secret field the form leaves out is refused instead of deleting the
credential when it has a stored value, since an editor echoes the placeholder
for every stored secret; one with an empty stored value is dropped like an
empty non-secret field. Changing the kind requires entering every value of
the new kind.

A placeholder echoed for a key the stored configuration carries and the kind
does not declare is the echo of a redacted read, not a submitted value: it
keeps the stored value. Leave the key out to drop the stored value.

::: warning
Stored credentials follow the non-secret destination fields an edit changes:
keeping a placeholder while changing the zone, endpoint or region keeps the
same secret and points it at the new destination. A credential is replaced
only when someone explicitly types a new value, so type a destination's own
credential instead of keeping the placeholder when a target changes owner.
:::

A value submitted for a field the kind does not declare, a placeholder with
no stored value behind it, or a placeholder on a non-secret field, is
rejected without comparing it with the stored value, so the answer cannot
reveal whether it matches the stored credential.

Testing a saved target with a dry run sends the target id (`target_id`), so
the host resolves the placeholders a redacted form carries without the client
resubmitting the credentials. An administrator can also read stored secret
fields explicitly with `POST /api/cert_deploy_targets/:id/reveal`: the request
names only declared secret fields to return, never the whole configuration.
That endpoint works only on the node that stores the target and requires a
step-up (a second factor such as 2FA or a passkey, or password re-entry only
for an account without one). It allows 5 requests per minute per user and
records audit metadata, including the requested fields, without the values.
The response carries `Cache-Control: no-store`, and the normal list, get,
create and update responses never return secret values.

## How Nginx UI Uses It

- Target kinds are offered only while the plugin is enabled and holds the
  `cert.deploy` permission.
- A target is bound to one certificate or to all of them. When a bound
  certificate is issued or renewed, Nginx UI pushes it to every enabled target
  and retries a failed push after 30 seconds, 2 minutes and 10 minutes.
  Nginx UI reads the certificate afresh for every attempt.
- A person can push on demand (one attempt, no retries) and test a target
  with a dry run.
- Every push is recorded with its message or error and the number of attempts,
  and shown next to the certificate.

Nginx UI waits 5 minutes for `deploy.push` and 30 seconds for
`deploy.validate`.
