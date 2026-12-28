# Card Inventory Guide

[中文](卡密库存.zh-CN) | English

## Create a card group

1. Open Card Inventory and click Add New Card.
2. Enter a card name and optional description.
3. Select a delivery type and enter its content:

| Type | Use | How to enter content |
| --- | --- | --- |
| Text | Fixed instructions, links, or text | The same content is sent on every delivery. |
| Batch inventory | Redemption codes, serial numbers, or account credentials | Enter one value per line; values are consumed one by one. |
| Image | A fixed image resource | Pick an image from the image library in the [Resource Library](Resource-Library) (read by the server at delivery), or enter an accessible external image URL (downloaded temporarily and uploaded to Xianyu at delivery); the two are mutually exclusive. |
| API (shown as "API 接口") | Dynamic code retrieval from an external system | Enter the API URL, method (GET/POST), timeout (1-60 seconds, default 10), headers, query parameters, body and optional response extraction path. |

4. Optionally set delivery delay from 0 to 3600 seconds; `0` means send immediately.
5. Click Add Card to save. New groups are enabled by default; later switch them with the status toggle in the list or "Enabled" in the edit dialog.
6. Record the card-group ID (click the ID in the list to copy it) for automation rules and bulk listing. The list can be filtered by type and name.

## Add batch cards

- Enter one card per line when creating a batch-inventory group.
- For an existing batch-inventory group, click Batch Import, switch to the "Add cards to one group" tab (往单个组充卡密), choose the target group, enter one card per line and click Append; blank lines are ignored, repeated lines in one submission are kept once, and cards already in stock or already sold are skipped automatically; the result shows how many were added and skipped.
- Check the success and failed-row counts after import. Do not import the same batch twice.

## Batch-create card groups

In the import dialog switch to "Batch create card groups" and upload an `.xlsx`, `.csv` or `.tsv` table: one group per row with headers `名称,类型,内容,描述,启用,延迟秒,多规格,规格名,规格值` (Chinese headers exactly as shown; download the template first). Type is `text`, `data` or `image`; for `data` the content holds one card per line (wrap multi-line CSV cells in quotes); an empty enabled column means enabled and an empty delay column means 0 (range 0-3600). At most 200 rows per upload and the file must not exceed 6 MiB. Check the success and failed rows afterwards; fix failed rows and retry without re-importing rows that already succeeded. The card group ID needed by bulk-listing tables can be copied from the card list.

## API cards

API cards are suitable for external code-delivery systems that issue a code per order. You can paste a cURL command to fill in the request (`-u`, `-b` and `-A` become the matching headers; options that cannot be reproduced exactly are reported and the import is refused), and an existing card can be reopened for editing and tested without retyping its secrets. When idempotent retry is enabled, `{idempotency_key}` must appear in a header, query parameter, or body that is actually sent; otherwise saving is rejected and delivery makes only one request. Test the endpoint with non-sensitive data and confirm the response shape before enabling production automation. Saved headers, parameters and keys are not shown in the list; when reopening a card for editing, leaving a sensitive template empty keeps the saved value. Request headers, parameters, and keys are sensitive; do not expose them in screenshots or chat.

Headers, query parameters and the body may use these variables (replaced with the current order's values at send time):

| Variable | Meaning |
| --- | --- |
| `{order_id}` `{item_id}` `{buyer_id}` `{chat_id}` | Order ID, item ID, buyer ID, chat ID |
| `{account_id}` (same as `{cookie_id}`) | Account ID |
| `{spec_name}` `{spec_value}` | Order specification name and value |
| `{quantity}` (same as `{order_quantity}`), `{amount}` (same as `{order_amount}`) | Purchased quantity, order amount |
| `{item_detail}` `{trigger_type}` `{timestamp}` | Item detail, trigger type, UTC timestamp (RFC3339, with nanoseconds) |
| `{delivery_unit_index}` `{delivery_total_count}` | Which unit this is and the total (each unit is requested separately when several are bought) |
| `{idempotency_key}` | Stable key per card unit across retries; must appear in the request when retry is enabled; at most 3 attempts |

With "enable idempotent retry" checked, the same card unit is requested at most 3 times; otherwise only once. The optional response extraction path may be `data.card.code`. If the external response changes, disable the group first so automatic delivery does not fail repeatedly.

### Refund API (optional)

An API card can also carry a "refund API" that helps decide whether a buyer's code has already been used when they request a refund. It lives on the same card as the delivery API and is encrypted the same way; the card list only shows that it is configured, and the template is echoed only in the edit dialog.

- **When it runs**: when a buyer requests a refund in chat (the platform pushes a "[我发起了退款申请]" or "[买家申请退款]" card), the helper finds the sale records this account delivered for that order with API cards, and calls each card group's enabled refund API once. The helper never calls Xianyu's refund-approval or order-close APIs; the seller handles the refund.
- **Request**: POST by default, timeout 1 to 60 seconds (default 10). Headers, parameters and body may use every order variable above, plus `{card_id}` (card group ID) and `{delivered_content}` (codes delivered for this order, newline-separated). When both parameters and body are empty, a default JSON body is sent: `event`, `order_id`, `item_id`, `buyer_id`, `chat_id`, `account_id`, `card_id`, `spec_name`, `spec_value`, `quantity`, `amount`, `delivered_content` (array); a GET request puts these fields in the query string.
- **Response**: return the JSON boolean `true` (refundable) or `false` (not refundable), or an object `{"refundable": true, "message": "text for the buyer"}` (`refundable` may also sit inside `data`). A non-empty `message` is sent to the buyer in chat, up to 500 characters.
- **Failures**: a timeout, network error, non-2xx status or unexpected format is recorded as "cannot decide". It is never treated as refundable and nothing is sent to the buyer. A repeated push of the same refund card never calls again; a failed record is retried at most 2 more times for the same request. When the buyer withdraws and requests a refund again (the platform pushes a new refund card at least 30 seconds after the previous request arrived), the API is called once more, the buyer gets a reply based on the new answer, and Chat shows the new result. This covers a buyer who was told "not refundable", did what you asked and applied again. Other refund notices within those 30 seconds count as the same request; they never repeat a definite answer and only retry a failed call. An order with several card groups is judged as a whole, so a new request re-checks every group. If several card groups return the same message, the buyer gets it once. A call still unfinished after 5 minutes (for example after a restart) shows as "cannot decide (call interrupted)".
- **Seeing the result**: the refund notice in Chat shows the refund API result. The "去鱼小铺退货" button appears only when every API card group in the order has a refund API and answered refundable; if some group has none, the notice says only part of the codes could be checked. While a call is still running, the page refreshes the result by itself.

## Edit, disable, or delete

On phones, each card group shows its name, group ID, type, and stock in a separate card. Tap the group ID to copy it.

- Disabling a group prevents automation from using it; use this during maintenance or when inventory is low.
- Changing the delay affects future deliveries only.
- Deleting asks for confirmation. A group still referenced by an automation rule (a delivery action or a delivery-template variable) is not deleted; the message states how many rules reference it, so remove those references first. If it mentions rules removed together with a product, those rules still have pending runs: cancel them in the manual-handling panel on the automation page, then delete (in-progress runs may take a few minutes to appear). Bulk-listing references are not checked, so confirm those yourself.
- Before launch, check that the group is enabled, inventory is sufficient, and card values contain no unintended spaces or blank lines.

### Enable, disable or delete in bulk

Tick card groups, or use "Select all current results" (全选当前结果) in the filter bar, and a bulk toolbar appears above the list.

- Select all covers only the current filter results. Selected groups hidden by the filter stay selected, and the toolbar shows how many there are.
- Before deleting, the confirmation states how many groups and unsold cards will be removed. Deletion cannot be undone.
- Groups still referenced by an automation rule are not deleted. Failed groups are listed with the reason and stay selected.

If a spreadsheet import created wrong groups, search by name, select all results and delete them.

### Delete unsold cards in bulk

If wrong cards were added to a group, open its sales records (库存记录) and use the **Unsold** (未售) tab:

1. Click 粘贴选中 (select by pasting) and paste the wrong batch, one card per line. You can also search and select all current results, which includes matches not shown in the preview.
2. Turn on 只看已选 (selected only) to review. Cards that the import skipped because they were already in stock are matched too, so untick them first.
3. Click 删除所选 (delete selected). Export the unsold TXT first if you want a backup.

Deletion cannot be undone and does not create sold records. Cards taken by automatic delivery in the meantime are skipped and counted in the result. When stock contains duplicate lines, only as many lines as you ticked are removed. This requires a web login session; access tokens cannot use it.

## Use with Ydisks Drive Assistant

[Ydisks Drive Assistant](https://www.ydisks.com/drive-assistant) is the official Ydisks tool for managing Quark, Baidu and Xunlei drive resources; full functionality needs a subscription. This project is an open-source third-party component that works with it. Drive Assistant 1.1.1 or later can turn share links into virtual products in bulk and upload them to this project. See the [video tutorial](https://www.bilibili.com/video/BV1EzUkz4EVT/) (Chinese).

1. **Collect share links**: in Drive Assistant, click 导出为虚拟商品 (export as virtual products) in the bulk share results, 我的分享 (my shares) or the transfer history.
2. **Set up products**: export to 本地资源库 (resource library) and give each link a title, price and images. This step needs the desktop version.
3. **Automated delivery**: click 直传闲鱼助手 (upload to Xianyu Helper) and either write the link and access code into the card or use a delivery template. Each product gets one card group and one library template.
4. **Publish**: in this project's [resource library](Resource-Library), select the uploaded products and click 发布所选 (publish selected).

Before the first upload, issue an access token under API 管理 (API management) with `cards:manage` and `library:manage`, plus `automation:read` and `automation:manage` when using delivery templates. Then enter the service address and token in Drive Assistant under 设置 → 闲鱼助手 (Settings → Xianyu Helper).

Without uploading directly, use 打包导出 (export package) in Drive Assistant, then 从 Excel 导入 (import from Excel) in the resource library, and upload the matching CSV and image ZIP together. If you only need cards, export to 卡密组 (card groups) and use 批量导入 (batch import) on the card page.

The introduction at the top of the card page can be dismissed, after which the 网盘链接导入 (import drive links) button next to the title opens the tutorial. The 用网盘助手导入 (import with Drive Assistant) button in the resource library opens the same tutorial.

## Unit cost

Batch-data and API card groups have an optional **成本单价** (unit cost, in yuan, 0–10,000,000 with up to two decimals) in the create and edit dialogs; leave it empty for zero. Every card sent records the group's unit cost at that moment, so changing the cost later only affects cards sent afterwards; recorded sales can be corrected explicitly (see "Correct sold costs" below). Sales Statistics uses these records for total cost and gross profit (see [Sales Statistics](Sales-Statistics)). Text and image cards have no cost field. The API field is `unit_cost` (a yuan string) on card create/update and in the card list.

## Sales ledger (sold / unsold)

Click the "Inventory records" icon in the list's action column to open the **Inventory records** dialog (available for batch-data and API cards):

- **Unsold** tab (batch-data cards only; API cards fetch codes remotely at delivery and only have the Sold tab): remaining cards (preview shows the first part only) and **Export unsold TXT**, one card per line, ready to import again.
- **Sold** tab: every card sent, with status, order ID and time; filter by status (all / sold / pending check) and search by order ID (exact match) or card text; **export sold CSV** (columns: card, status, card group, account, order ID, item ID, buyer ID, sold time in Beijing time, cost in yuan, source; the headers are in Chinese).
- Status **sold** means the send was confirmed. **Pending check** (`reserved`) means the send result was uncertain and needs manual verification; do not resend blindly.
- Stock deduction and the ledger entry are written in one transaction. Cards sent before the ledger existed are not listed; add them with "Mark as sold manually" below.
- Records are visible only to the owning user. The cards sent for one order can also be viewed in Orders (see [Orders](Orders)).

### Mark as sold manually

Cards you sent outside the helper can be added to the ledger. Only batch-data groups support this: click **标记已售** (mark as sold) next to a card on the **Unsold** tab, or **补录已售** (add a sale) on the **Sold** tab to type one in.

- If the card is still in stock, it is removed from stock and recorded as sold. If the stock contains duplicate lines, only one is removed.
- If the card is no longer in stock, you are asked to confirm before only the record is added.
- Duplicate lines still in stock can be marked one by one; a card that is no longer in stock and already has a sold or pending-check record cannot be added again.
- The order ID is optional and must be one of your shipped or completed orders; the account, item and buyer are read from the order. Orders awaiting shipment cannot be linked, because they may still be delivered automatically.
- Without an order ID, only the card record is added and its cost is not counted in Sales Statistics.
- An empty sold time means now. The cost defaults to the group's current unit cost.
- No message is sent to the buyer and the order status does not change. Running full delivery on a linked order later asks for a second confirmation.

These records are labelled **手动补录** (added manually). They cannot be undone in the page, so check them before submitting.

### Correct sold costs

Available for batch-data and API groups. It only affects sales records and Sales Statistics, not the group's unit cost or later deliveries:

- **Single record**: click the cost of a record on the **Sold** tab and edit it.
- **Bulk**: click **批量修正成本** (bulk cost correction), choose a sold-date range (empty means unlimited, browser time zone) and a unit cost, preview the affected records, orders and amounts, then confirm. By default only records with zero cost are changed; tick the box to overwrite existing costs too. Only records linked to shipped or completed orders are included. If the records change after the preview, the submission is rejected and you need to preview again.

Every change keeps the old cost, new cost and time in the database. Text and image cards have no sales records, so their cost cannot be corrected. These actions require a web login session; access tokens cannot use them.
