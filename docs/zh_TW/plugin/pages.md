---
outline: [2, 3]
---

# 靜態頁面

外掛不需撰寫瀏覽器套件，也可以顯示一般的 HTML 頁面。每個頁面在 Nginx UI 中都有一個路由，並在沙箱框架中顯示。

```json [plugin.json]
"webapp": {
  "pages": [
    { "path": "status", "file": "pages/status.html", "title": { "en": "MyDNS Status", "zh_TW": "MyDNS 狀態" } }
  ]
}
```

| 欄位 | 意義 |
| --- | --- |
| `path` | 頁面的路由，位於 `plugins/<外掛 ID>/pages/` 之下。不能為空。 |
| `file` | 外掛套件中的 HTML 檔案，相對於外掛套件根目錄，並從外掛套件的 `pages/` 目錄提供。 |
| `title` | 各語言的頁面標題，至少包含 `en`。 |

一個外掛可以同時使用頁面和瀏覽器套件。

## 沙箱 {#sandbox}

靜態頁面執行在帶有 `sandbox="allow-scripts"` 的框架中，靜態路由也會隨 HTML 檔案傳送 `Content-Security-Policy: sandbox allow-scripts`。因此無論頁面嵌入 Nginx UI，還是直接開啟 HTML 檔案，它都擁有非透明來源（opaque origin）：

- 它無法讀取 Nginx UI 的儲存空間、Cookie 或 DOM；
- 它無法使用已登入的會話呼叫 Nginx UI 的 REST API；
- 它無法存取其他外掛，只能存取擁有該頁面的外掛自己的 HTTP 介面。

`allow-scripts` 讓指令碼可以執行；`allow-same-origin` 永遠不會被授予，因此頁面無法自行解除沙箱。唯一的出路是下面的訊息橋接，而且只有在外掛已載入時 Nginx UI 才會回覆。

## 佈景主題 {#theme}

頁面向父視窗要求目前的佈景主題，並以目標來源 `*` 傳送訊息，因為頁面自身的來源是非透明的：

```js
parent.postMessage({ type: 'nginx-ui:theme' }, '*')

window.addEventListener('message', (event) => {
  if (event.source !== parent || event.data?.type !== 'nginx-ui:theme')
    return
  document.documentElement.dataset.theme = event.data.theme
})
```

回覆為 `{ type: 'nginx-ui:theme', theme }`，其中 `theme` 為 `light` 或 `dark`。佈景主題變化時，Nginx UI 也會主動傳送佈景主題訊息。不要假定回覆會立即到達，或只到達一次。回覆的來源是 `null`；請改為比較 `event.source` 與 `parent`。

## 呼叫外掛 {#calling-the-plugin}

頁面透過 `nginx-ui:http` 訊息呼叫自己所屬外掛的 HTTP 介面。主機會加入身分驗證、節點和安全會話要求標頭並轉送要求，因此頁面自身從不持有認證。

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

### 要求

| 欄位 | 類型 | 意義 |
| --- | --- | --- |
| `type` | string | 必須正好是 `nginx-ui:http`。 |
| `id` | string 或 number | 關聯 ID，最多 64 個字元，會在回覆中原樣傳回。 |
| `method` | string | `GET`、`HEAD`、`POST`、`PUT`、`PATCH` 或 `DELETE`，必須大寫。 |
| `path` | string | 外掛 HTTP 介面下的路徑，規則見下文。 |
| `body` | 任意 JSON 值 | 選用的要求本文。 |

### 回覆

| 欄位 | 類型 | 意義 |
| --- | --- | --- |
| `type` | string | `nginx-ui:http`。 |
| `id` | string 或 number | 要求的 ID。 |
| `ok` | boolean | 介面以 2xx 狀態回應時為 `true`。 |
| `status` | number | 回應的 HTTP 狀態；未收到回應時為 `undefined`。 |
| `data` | JSON 或文字 | 介面的回應本文；`ok` 為 `false` 時為錯誤回應本文；沒有內容時為 `undefined`。 |
| `error` | string | 呼叫失敗的原因，`ok` 為 `false` 時存在。 |

外掛未載入、路徑被拒絕或要求失敗時，主機回覆 `ok: false`。請透過 `id` 關聯回覆：頁面可能同時有多個呼叫，外掛也可能以任意順序回應。

### 路徑與方法規則

- 路徑必須是字串，最多 2048 個字元。
- 路徑以正好一個 `/` 開頭，可以包含查詢字串。單獨的 `/` 指向外掛介面的根。
- 路徑不能包含反斜線、控制字元或 `//`。
- 路徑解析在 `/api/plugins/<外掛 ID>/http/` 之下；`..` 片段永遠無法離開該前綴，主機會拒絕這樣的要求。
- 只接受上面列出的方法，且必須大寫。
- 要求標頭由主機設定。頁面無法設定自訂要求標頭，要求本文和回應本文必須是 JSON 或文字，不支援二進位內容。

頁面無法存取其他外掛或 Nginx UI 的 REST API。被主機拒絕的呼叫不會轉送到任何地方。

## 從權杖訊息遷移 {#migration-from-the-token-message}

舊版本的橋接會用 `nginx-ui:token` 傳回已登入的會話權杖。該訊息已被移除：Nginx UI 只記錄一則警告，不再傳送任何內容。以前使用該權杖呼叫外掛 HTTP 介面的頁面，請改用 `nginx-ui:http`；以前用它呼叫 Nginx UI REST API 的頁面，需要改由外掛自己的 HTTP 介面提供所需資料。
