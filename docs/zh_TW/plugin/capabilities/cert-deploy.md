---
outline: [2, 3]
---

# 憑證部署

`cert.deploy` 外掛把 Nginx UI 簽發或續期的憑證推送到在 Nginx UI 之外終結 TLS 的地方：CDN、雲端負載平衡器、郵件伺服器、NAS。它宣告目標類型；使用者設定目標並把它們繫結到憑證，每當繫結的憑證簽發或續期，以及使用者手動觸發時，Nginx UI 都會呼叫外掛，並傳入憑證、私鑰和憑證鏈。

| 方法 | 必要 | 用途 |
| --- | --- | --- |
| `deploy.push` | 是 | 把一張憑證推送到一個目標，或檢查能否推送。 |
| `deploy.validate` | 否 | 在不存取目標的情況下檢查目標設定。 |

外掛會收到私鑰，因此必須請求 `cert.deploy` 權限，它會如實告訴核准外掛的人這一點。外掛還應請求 `network`。

## 宣告目標類型 {#declaring-target-kinds}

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

`code`、`name` 和 `configuration.fields` 的用法與[通知通道](./notify.md#configuration-form)相同。`code` 以 `kind` 的形式傳入。

`deploy.targets` 依顯示順序排列：Nginx UI 依宣告順序列出一個外掛的目標類型，跨外掛時依外掛 id 排列。

## 推送 {#pushing}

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

| 欄位 | 意義 |
| --- | --- |
| `kind`、`config` | 目標類型及其表單的值。 |
| `certificate.name` | 憑證在 Nginx UI 中的名稱。 |
| `certificate.domains` | 憑證涵蓋的網域名稱和 IP 位址。 |
| `certificate.certificate_pem` | 葉憑證。 |
| `certificate.private_key_pem` | 葉憑證的私鑰（PKCS #1、SEC 1 或 PKCS #8）。 |
| `certificate.chain_pem` | 中繼憑證，葉憑證的簽發者在前。沒有時為空。 |
| `certificate.not_after` | 葉憑證的到期時間，RFC 3339。 |
| `dry_run` | 只檢查，參見下文。 |
| `locale` | 選用，觸發推送的人使用的介面語言，參見下文「語言」。 |

目標需要完整憑證鏈時，把 `certificate_pem` 和 `chain_pem` 串接起來。

目標接受憑證後回覆 `{ "message": "..." }`，附上一段變更摘要，例如建立或取代了哪個資源。推送必須是冪等的：推送目標已經在使用的憑證也要成功，因為 Nginx UI 會重試，使用者也可能再次推送。原因在於設定（權杖已撤銷、區域不存在）時回覆帶 `data.field` 的 `-32003`，其他情況回覆 `-32000`。

### 試執行 {#dry-run}

`dry_run: true` 時，不要修改目標上的任何內容。用唯讀呼叫檢查真正推送所需的條件（目標可存取、認證有效、資源存在），對必填欄位為空的設定回覆 `-32003`，並在 `message` 中說明真正推送時會做什麼。

### 保護私鑰 {#protecting-the-key}

::: danger 警告
- 私鑰和 `config` 中的每個值都是機密：絕不能出現在日誌、錯誤或 `message` 中。
- 不要把私鑰寫入磁碟，除非目標本身需要檔案（透過 SSH 推送的外掛把它寫到目標上，而不是自己的資料目錄中）。
- 回覆之後不要保留私鑰，並且只推送到本次呼叫的 `config` 指定的地方。
:::

## 驗證 {#validating}

`deploy.validate` 包含 `kind`、`config`、可選的 `certificate` 和可選的 `locale`（參見下文「語言」）。在不存取目標的情況下檢查設定：對第一個問題回覆帶 `data.field` 的 `-32003`，否則回覆 `{}`。Nginx UI 在儲存目標前呼叫它，並且不會儲存被它拒絕的目標。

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

`certificate` 描述目標將要提供的憑證，不含私鑰。當目標繫結到一張憑證時，Nginx UI 會在儲存目標和測試已儲存的設定時傳送它。當目標服務所有憑證、Nginx UI 無法讀取憑證檔案，或舊版 Nginx UI 呼叫外掛時，該欄位缺省。

在設定依賴憑證的地方對照憑證檢查這些值，例如目標提供的網域名稱：設定中的網域名稱不被憑證涵蓋時，回覆 `-32003`，並在 `data.field` 中給出欄位名稱。設定的萬用字元應與 DNS SAN 精確比較，一般網域名稱應使用主機名稱驗證，因為憑證只涵蓋它列出的萬用字元。未實作 `deploy.validate` 的外掛，或只讀取 `kind` 和 `config` 的舊外掛仍可正常運作：Nginx UI 會退回只檢查設定。

這個檢查只是建議性的。Nginx UI 在每次推送前都會重新讀取憑證檔案，因此儲存與推送之間被取代的憑證會在推送時接受檢查。

## 語言 {#locale}

`deploy.push` 和 `deploy.validate` 接受可選的 `locale`：Nginx UI 內建的介面語言代碼之一，例如 `zh_CN`、`zh_TW` 或 `fr_FR`。Nginx UI 在知道觸發儲存、測試或推送的人的語言時傳送它，憑證簽發或續期後的背景推送不攜帶該欄位。空值或未知值表示英語。

只在地化 `-32003` 設定錯誤的詳細文字（Nginx UI 以錯誤 `55204` 顯示它）：`data.field` 仍使用設定欄位鍵，其他訊息一律使用英語。忽略該欄位的外掛仍可正常運作。

## 儲存的值 {#stored-values}

目標設定在靜態儲存時加密，但任何讀取都不會回傳儲存的值。讀取時，宣告為非機密的欄位按儲存值顯示；宣告為機密的欄位以及目前 schema 未宣告的所有值（外掛被停用或解除安裝，或重新命名、移除了欄位）都以脫敏佔位符 `__NGINX_UI_REDACTED__` 顯示。

目標會記住儲存這些值時的表單。表單發生變化時（新增、移除或變更欄位類型，機密標記變化，或由另一個外掛提供該類型），每個非空值（而不僅是機密值）都會顯示為佔位符，儲存時必須重新輸入每個已宣告欄位的值。這樣，不再宣告為機密的欄位，其儲存值也不會變得可讀。

編輯只有在目標仍是儲存這些值時的同一個表單時，才可以為儲存類型的已宣告機密欄位回顯佔位符。宿主把每個佔位符解析為儲存的明文，並原樣使用其他每個提交值，因此變更的非機密值和明確輸入的新機密值會生效，而編輯者保留為佔位符的憑據仍使用儲存的值。

提交無需重複儲存的欄位，無論是否帶有佔位符。表單新增的已宣告欄位會被儲存；此類欄位上的佔位符會被拒絕，因為沒有可對應的儲存值。表單省略的已宣告非機密欄位會被清除，類型不再宣告的儲存鍵在表單省略它時會被丟棄。表單省略的已宣告機密欄位在有儲存值時會被拒絕，而不會刪除該憑據，因為編輯器會為每個儲存的機密欄位回顯佔位符；儲存值為空的機密欄位會像空非機密欄位一樣被丟棄。變更類型需要重新輸入新類型的每個值。

對儲存設定中存在、而類型未宣告的鍵回顯佔位符時，這只是脫敏讀取的回顯，不是提交值：它會保留儲存值。省略該鍵即可丟棄該儲存值。

::: warning
儲存的憑據會跟隨一次編輯所變更的非機密目標欄位：保留佔位符並變更區域、端點或地區時，同一個機密會指向新的目標。只有明確輸入新值時才會取代憑據，因此目標易主時應輸入該目標自己的憑據，而不是保留佔位符。
:::

為類型未宣告的欄位提交值、在欄位上使用沒有對應儲存值的佔位符，或在非機密欄位上使用佔位符時，請求會被拒絕，且不會把該值與儲存值比較，因此回應無法洩露它是否與儲存的憑據相符。

## Nginx UI 如何使用它 {#how-nginx-ui-uses-it}

- 只有在外掛已啟用並持有 `cert.deploy` 權限時才提供它的目標類型。
- 目標可以繫結到一張憑證或所有憑證。繫結的憑證簽發或續期時，Nginx UI 把它推送到每個已啟用的目標，推送失敗時在 30 秒、2 分鐘和 10 分鐘後重試。每次嘗試都會重新讀取憑證。
- 使用者可以手動推送（嘗試一次，不重試），也可以用試執行測試目標。
- 每次推送都會連同訊息或錯誤以及嘗試次數一起記錄，並顯示在憑證旁邊。

`deploy.push` 最多等待 5 分鐘，`deploy.validate` 最多等待 30 秒。
