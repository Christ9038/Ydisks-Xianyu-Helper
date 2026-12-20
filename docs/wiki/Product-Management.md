# Product Management Guide

[中文](商品管理.zh-CN) | English

## Sync existing products

1. Open Product List in the sidebar; the page title is Product Management.
2. Select the accounts to sync in Sync Product Accounts.
3. Click Sync Products and wait for completion.
4. Use the product-list filter by account and confirm titles, prices, images, and product IDs.

The page also offers an automation-rule filter (to find products with no trade automation at all, or missing one of paid delivery, review gift, review reminder, or order-created price change) and a display mode (card or list; the list mode shows 20 products per page with the rule count for each of the four trade automations and the AI customer-service state).

The button at the bottom of a product card reads “Link Delivery Rule” when the product has no associated rule at all, “View Delivery Rules” when it has rules but no paid-delivery rule, and “N delivery rules” when it has paid-delivery rules. The card also shows “N rules” or “Not configured”.

## Add a product manually

Add Product creates a local association for a product that already exists on Xianyu but is not recorded in the system. Select the owning account and enter the Xianyu product ID (both required), optionally fill price, title, and image URL, then save and configure automation.

## Publish one product

1. Click Publish Product and select the publishing account.
2. Enter title, inventory, description (the title is used when blank), price, original price (optional), and postage mode. The optional shipping origin may be omitted for a virtual product. The title and description are submitted to Xianyu separately, so the item page shows the title you entered (bulk listing behaves the same).
3. Optionally enter a category keyword and fetch a category. One request returns the recommended category plus the other candidates Xianyu offers; when more than one exists, candidate buttons appear under the selected category so you can switch to another. If blank, Xianyu attempts automatic recognition, then uses Electronic Materials as the fallback.
4. Add specifications when needed. Up to two specification types are supported, with at least two values per type, and at most 1500 combinations in total.
5. Fill price and inventory for each generated combination; upload specification images when needed.
6. Upload product images. Up to nine are supported; the first is the main image. Images can be added, removed, or reordered.
7. Recheck account, category, inventory, and images, then click Publish to Xianyu. After a successful publish, the product’s delivery-rule configuration opens automatically.

Single-specification products use one total inventory value. Multi-specification inventory is the sum of combination inventory. After publishing, associate paid-delivery, review-gift, or review-reminder rules in Automation.

### Postage mode

A single listing offers four modes: **free shipping**, **by distance**, **fixed postage** (enter an amount greater than 0) and **no shipping needed** (typical for virtual goods). Through the API or CLI, `postage_mode` accepts only `free`, `distance`, `fixed`, `none` and the synonyms used by bulk tables; it defaults to free when omitted, and unrecognised values are rejected (previously they were published as free shipping). Product templates and bulk listing support the same modes; see [Bulk Listing](Bulk-Listing) for the table values.

## Edit and delete

- Edit on a product card changes title, price, category, or description.
- AI Customer Service on a product card sets whether AI replies for that product (Inherit Account, Force Enable, or Force Disable) and stores product-specific reference material for AI.
- Stock on a product card adjusts the quantity on Xianyu (single-variant: one number from 1 to 999999; multi-variant: one number per variant from 0 to 999999, at least one above 0). Opening the dialog sends one read request to Xianyu; saving sends one read and one write request, never retried automatically. If the stock changed on Xianyu in the meantime the dialog asks you to reload instead of overwriting. Some categories cannot be edited from the web edition; the dialog then asks you to change the stock in the Xianyu app. To sell out a product, take it off the shelf instead of setting the stock to 0. If Xianyu asks for security verification or the account session has expired, complete verification in the Xianyu app or sign the account in again before retrying.
- Delete (the trash icon shown on hover on a card, or in the actions column in list mode) removes only the local record; it does not delete the product on Xianyu. A confirmation prompt appears; confirm that orders and rules will not be affected. Deleting a product, or a product sync removing one that no longer exists on the platform, also deletes that product's automation rules and their run history, and they are not restored if the product reappears. Rules with running, review-pending or retryable runs are only disabled and hidden.
- Use Link Delivery Rule/View Delivery Rules/N delivery rules to inspect the product rules. For specification products, verify every specification match.

## Product groups

Groups let different products use different Agent replies (see [Automated Delivery and Replies](Automated-Delivery-and-Replies#a-separate-agent-per-product-group)).

- The group tabs above the list filter by All / Ungrouped / one group. Creating a group only needs a name; rename or delete it from the tab menu.
- Select products to add them to a group or remove them in bulk; more than 1000 are submitted automatically in batches (if one batch fails, earlier batches have already applied). A product belongs to at most one group, and the page asks for confirmation before a bulk add moves products out of another group. Deleted products are not counted; if they are synced again they are still in their group.
- One user's accounts can share a group. Deleting a group removes the group and its Agent configuration only; its products become ungrouped and nothing changes on Xianyu.
- Group operations read and write local data only and make no Xianyu request.

## Export the product list

**导出商品** (Export products), next to the list filters, downloads the products matching the current account filter as CSV (all accounts when "全部账号" is selected). Columns: account, product ID, title, price, category, multi-spec, multi-quantity delivery, description. Deleted products and the raw product detail data are not exported. It reads local records only and makes no Xianyu request; run Sync products first for the latest data. Card inventory is exported per card group on the Cards page (see [Card Inventory](Card-Inventory)); for a full backup or migration, back up the database. Endpoint: `GET /api/v1/items/export?cookie_id=` (`cookie_id` optional).

## Bulk listing

See [Bulk Listing](Bulk-Listing). A bulk task runs preflight validation first; each row is marked publishable or needing correction. After start only publishable rows are published, and rows needing correction are not published, so fix the table and run preflight again. Its automatic-delivery columns reference card-group IDs from Card Inventory.
