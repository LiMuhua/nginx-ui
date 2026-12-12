---
outline: [2, 3]
---

# Static Pages

A plugin can show plain HTML pages without writing a bundle. Each page gets a
route in Nginx UI and is shown in a sandboxed frame.

```json [plugin.json]
"webapp": {
  "pages": [
    { "path": "status", "file": "pages/status.html", "title": { "en": "MyDNS Status", "zh_CN": "MyDNS 状态" } }
  ]
}
```

| Field | Meaning |
| --- | --- |
| `path` | Route of the page, below `plugins/<plugin id>/pages/`. Not empty. |
| `file` | The HTML file in the package, relative to the package root; it is served from the package's `pages/` directory. |
| `title` | Title of the page by language. Include at least `en`. |

Pages and a bundle can be combined in one plugin.

## Sandbox {#sandbox}

A static page runs in a frame with `sandbox="allow-scripts"`, and the static
route sends `Content-Security-Policy: sandbox allow-scripts` with the HTML
file. The page therefore has an opaque origin, both inside Nginx UI and when
the HTML file is opened directly:

- it cannot read the storage, cookies or DOM of Nginx UI;
- it cannot call the REST API of Nginx UI with the signed-in session;
- it cannot reach another plugin, only the HTTP endpoints of the plugin that
  owns the page.

`allow-scripts` keeps scripts working; `allow-same-origin` is never granted, so
the page cannot lift its own sandbox. The only way out is the message bridge
below, and Nginx UI answers a message only while the plugin is loaded.

## Theme {#theme}

A page asks for the current theme and posts messages to its parent with the
target origin `*`, because its own origin is opaque:

```js
parent.postMessage({ type: 'nginx-ui:theme' }, '*')

window.addEventListener('message', (event) => {
  if (event.source !== parent || event.data?.type !== 'nginx-ui:theme')
    return
  document.documentElement.dataset.theme = event.data.theme
})
```

The answer is `{ type: 'nginx-ui:theme', theme }`, where `theme` is `light` or
`dark`. Nginx UI also sends the theme message on its own whenever the theme
changes. Do not assume an answer arrives at once or only once. The reply
origin is `null`; compare `event.source` with `parent` instead.

## Calling the Plugin {#calling-the-plugin}

A page calls the HTTP endpoints of its own plugin with an `nginx-ui:http`
message. The host adds the authentication, node and secure session headers and
forwards the request, so the page never holds a credential itself.

```html
<!doctype html>
<html>
<body>
<pre id="status">loading</pre>
<script>
  let nextId = 0

  function callPlugin(method, path, body) {
    const id = ++nextId
    return new Promise((resolve, reject) => {
      function onMessage(event) {
        if (event.source !== parent || event.data?.type !== 'nginx-ui:http' || event.data.id !== id)
          return
        window.removeEventListener('message', onMessage)
        if (event.data.ok)
          resolve(event.data)
        else
          reject(new Error(event.data.error))
      }
      window.addEventListener('message', onMessage)
      parent.postMessage({ type: 'nginx-ui:http', id, method, path, body }, '*')
    })
  }

  parent.postMessage({ type: 'nginx-ui:theme' }, '*')
  window.addEventListener('message', (event) => {
    if (event.source === parent && event.data?.type === 'nginx-ui:theme')
      document.documentElement.dataset.theme = event.data.theme
  })

  callPlugin('GET', '/status?verbose=1')
    .then((reply) => {
      document.getElementById('status').textContent = JSON.stringify(reply.data)
    })
    .catch((error) => {
      document.getElementById('status').textContent = error.message
    })
</script>
</body>
</html>
```

### Request

| Field | Type | Meaning |
| --- | --- | --- |
| `type` | string | Exactly `nginx-ui:http`. |
| `id` | string or number | Correlation id of at most 64 characters, echoed in the reply. |
| `method` | string | `GET`, `HEAD`, `POST`, `PUT`, `PATCH` or `DELETE`, upper case. |
| `path` | string | Path below the plugin's HTTP endpoints, see the rules below. |
| `body` | any JSON value | Optional request body. |

### Reply

| Field | Type | Meaning |
| --- | --- | --- |
| `type` | string | `nginx-ui:http`. |
| `id` | string or number | The id of the request. |
| `ok` | boolean | `true` when the endpoint answered with a 2xx status. |
| `status` | number | HTTP status of the response; `undefined` when no response arrived. |
| `data` | JSON or text | Response body of the endpoint, or its error body when `ok` is `false`; `undefined` when there is none. |
| `error` | string | Why the call failed, present when `ok` is `false`. |

The host answers with an `ok: false` reply when the plugin is not loaded, the
path is refused or the request fails. Correlate replies by `id`: the page may
have several calls in flight, and the plugin may answer in any order.

### Path and Method Rules

- The path must be a string of at most 2048 characters.
- It starts with exactly one `/` and may include a query string. A bare `/`
  addresses the root of the plugin endpoints.
- It must not contain a backslash, a control character or `//`.
- The path is resolved below `/api/plugins/<plugin id>/http/`; `..` segments
  can never leave that prefix, and the host refuses such a request.
- Only the methods above are accepted, in upper case.
- The host sets the headers. A page cannot set custom headers, and the request
  and response bodies must be JSON or text; binary payloads are not supported.

A page cannot address another plugin or the REST API of Nginx UI. A call the
host refuses is not forwarded anywhere.

## Migration from the Token Message {#migration-from-the-token-message}

Earlier versions of this bridge answered `nginx-ui:token` with the signed-in
session token. That message is removed: Nginx UI logs a warning and sends
nothing. A page that used the token to call its plugin's HTTP endpoints sends
`nginx-ui:http` instead; a page that used it for the Nginx UI REST API has to
get what it needs from an HTTP endpoint of its own plugin.
