# Resource Library

[中文](资源库.zh-CN) | English

The **Resource Library** (`/app/library`, sidebar entry below Online Chat) stores reusable product templates and images, so the same product can be published to several accounts in one pass. It has two tabs: **Product templates** and **Image library**.

## Image library

- Upload images once and reuse them as main images or spec images. Each image is limited to **10 MB**; PNG / JPG / GIF / WEBP are supported, several files can be selected, and at most 20 per upload. Identical content is stored once; re-uploading shows it as already existing.
- Files are stored under the upload root (`XIANYU_UPLOAD_DIR`, subfolder `library`); no extra Compose change is needed.
- Search by file name, preview a larger image, and delete single or multiple images.
- A badge shows how many product templates reference an image. The single-product publish dialog can also pick images from this library.
- Tick images to delete them with "Delete selected"; "Select all results" and "Clear selection" are available.

The image library can be filtered by format (JPG / PNG / WEBP / GIF) and usage (referenced by templates / not referenced), and sorted by newest, oldest, file name A→Z / Z→A, size large→small / small→large. Use "Reset filters" to clear them; images still referenced by a product template, keyword reply, account default reply, item first-reply rule, image card, quick reply, or delivery template cannot be deleted (HTTP 409; the message lists where they are used; remove the references first). The picker can also filter by format and sort.

Library images can be chosen directly when publishing items and editing product templates, in delivery-template image messages, image-type cards, keyword/default replies, item first-reply messages, and when sending images or quick-reply images in online chat.

## Product templates

On phones, templates appear in one column. Long names, titles, and action buttons can wrap.

### Clone an Existing Product

On Product Management, choose **Save as template** on a product card or table row, confirm the library name, then open the Resource Library to edit or reuse the result. This reads the source product but does not edit or publish it. Only products in your authorized accounts can be copied; this operation requires a signed-in session and is not available to access tokens.

The helper reads the platform edit detail once, copies the supported title, description, price, stock, postage, category, images and complete SKU combinations, and imports image bytes through the existing outbound policy and image validation. Source product/SKU IDs and enabled automation are not copied. The existing publisher's spec and stock restrictions still apply; incomplete or unsupported content is rejected rather than guessed. A source with zero stock (or zero total across all specs) is refused with “源商品库存为 0” and no template is created; add stock first. A product that only carries a default SKU row and no spec dimensions is copied as single-spec, while one whose rows carry spec combinations but no spec dimensions is rejected instead of being silently copied as a wrong single-spec template. If the read succeeds but only saving the account session (cookie write-back) fails, it is logged and the template is still created, so you are not forced to request the platform again for the same content.

Each operation allows up to 9 main images and 20 spec images, downloads one at a time, and shares a 90-second cancellation budget. Risk verification or session failure immediately stops source reading; nothing is automatically retried. If a later image or template step fails, no template is created, but already imported images remain reusable in the image library. Successful templates use the same editor and publish preflight as other library templates; publishing still requires a separate explicit action.

A template holds everything needed to publish a product:

- Template name, product title, description, price, stock, original price (optional) and postage (free / by distance / fixed / no shipping needed); new templates default to digital materials (电子资料), while cloned templates retain the supported source category. The ship-from location uses each account's platform default.
- **1-9 main images** (from the image library; the first one is the cover; reorder with the arrows) and optional images for each spec value.
- Multi-spec configuration (SKU combinations with price and stock).
- **Post-publish automation:** paid-delivery rules (card stock or delivery template, one per full spec combination), review-gift rules and review-request settings (hours after shipment, maximum sends, delay seconds, message). Multi-spec products must configure every spec combination. Next to every card-group dropdown (including the card variable bindings of a delivery-template action) there is a “New card group” button: it opens the same form as the Card Inventory page (bulk stock / text / image / API), and after creating the card group it is selected automatically while the template draft you are editing stays untouched.
- **Product group** (optional): newly published products are added to the chosen group. If the group was deleted before publishing, that row fails preflight and is not published; if adding to the group fails after publishing, the product is already live, so add it to a group on the Product Management page. Retrying failed rows does not publish again: a product you have already grouped by hand stays where it is, and if the group was deleted the row reports it once and completes on the next retry. Rows that were already stuck after publishing before upgrading did not keep their target group, so check their group after retrying.

The template list can be searched by template name, title, description or category, filtered by spec (single / multi), paid delivery (enabled / not enabled) and postage mode (free / by distance / fixed / no shipping needed), and sorted by recently updated, oldest updated, name A→Z, price low→high / high→low, stock high→low. Each template card has Edit, Duplicate and Delete; use "Select all results", or tick templates and click "Publish selected" or "Delete selected" (already published items are unaffected).

## Importing templates from Excel

To create many templates at once, import a sheet and choose accounts later:

1. On the Product templates tab click "从 Excel 导入" (Import from Excel); "下载导入模板" downloads a CSV template. Columns match [Bulk Listing](Bulk-Listing) but there is **no 账号ID (account) column**; the optional first column 模板名称 (template name) falls back to the first 100 characters of the title. `.xlsx`, `.csv` and `.tsv` are supported, up to 300 rows and 20 MiB.
2. The 图片 (images) column accepts paths inside an uploaded image zip (up to 200 MiB) or `http/https` URLs. URL images are downloaded into the image library during import, so later publishing no longer depends on the remote link; identical images are deduplicated.
3. Paid-delivery content supports `T<templateID>` and `变量.xxx` columns as in Bulk Listing, so one cloud-drive link per row needs no card group or template per product. Postage mode `none` means no shipping required; `free` means free shipping.
4. Click "预检" (Preview): each row shows whether it can be imported and why not (invalid price, image missing from the zip, delivery-template variable missing…). Titles matching an existing template or another row get a warning but are still importable. Preview writes nothing and downloads nothing.
5. Click "导入 N 个模板" (Import N templates): only valid rows are imported, progress advances in segments, and "停止导入" (Stop) keeps the templates already created. A failed row (for example an image that cannot be downloaded) does not affect the others; failures are listed.
6. When done, the new templates are selected in the list — click "发布所选" (Publish selected) and choose accounts. If every row fails, the list keeps your existing filters and selection.

For drive resources, click 用网盘助手导入 (import with Drive Assistant) next to 从 Excel 导入 to open the tutorial: [Ydisks Drive Assistant](https://www.ydisks.com/drive-assistant) can turn share links into product templates in bulk and upload them here. See the steps in [Card Inventory](Card-Inventory#use-with-ydisks-drive-assistant).

Importing never calls Xianyu platform APIs. Unfinished import tasks are cleaned up after 24 hours.

## Publishing templates to accounts

1. Tick one or more templates and click "Publish selected".
2. Choose target accounts (only available accounts are listed) and the publish interval (seconds, 0–3600; 0 uses the default of 5).
3. The system builds a **template × account preview**. Invalid rows show their reason and can be filtered with "Only show rows to fix" (只看需修正).
4. Confirm. Publishing then follows the [Bulk Listing](Bulk-Listing) pipeline: serial publishing with the enforced interval, progress display and failed-row retry. There is no cap on rows per batch (templates × accounts): everything is queued and published one by one, and the dialog shows the estimated duration for the chosen interval. If the platform returns a risk-control check, an expired session or exhausted token refresh, the rest of the batch stops immediately.

Automation rules defined on the template are written for each published item using its full spec combination.
